package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/Qxy0happy/learnharness-mobile/internal/agent"
	lhcontext "github.com/Qxy0happy/learnharness-mobile/internal/context"
	"github.com/Qxy0happy/learnharness-mobile/internal/domain"
	"github.com/Qxy0happy/learnharness-mobile/internal/msgs"
	"github.com/Qxy0happy/learnharness-mobile/internal/providers"
)

type turnSpec struct {
	sessionID          string
	turnID             string
	cfg                providers.Config
	compactionSnapshot []domain.LhMessage
	tree               *domain.PlanTree
	retryOmit          map[string]bool
	startedAt          time.Time
}

type turnRun struct {
	e            *Engine
	ctx          context.Context
	spec         turnSpec
	role         string
	systemPrompt string
	history      []domain.LhMessage
	turnMessages []domain.LhMessage
	tree         *domain.PlanTree
	gate         agent.PracticeGate
	record       *domain.ChatRecord
	usedCallIDs  map[string]bool
	startedAt    time.Time
	journalLast  time.Time
	journalErr   error
}

type admitPlan struct {
	sessionID          string
	cfg                providers.Config
	compactionSnapshot []domain.LhMessage
	tree               *domain.PlanTree
	retryOmit          map[string]bool
}

type turnOutcome struct {
	handoff bool
}

// StartTurn admits a learner Turn: validates input and readiness, persists the
// learner message and crash journal atomically, then runs inference
// asynchronously.
func (e *Engine) StartTurn(sessionID, text string, attachmentIDs []string) error {
	now := e.now()
	e.mu.Lock()
	if e.active != nil {
		e.mu.Unlock()
		return busyError()
	}
	var plan admitPlan
	var turnID string
	err := e.deps.Store.Update(sessionID, func(record *domain.ChatRecord) error {
		if len(agent.PendingQuestions(record.Messages)) > 0 {
			return domain.NewError(domain.CodeQuestionPending, "Answer the pending question before sending another message.")
		}
		if record.EffectiveKind() == domain.KindPractice && agent.ActiveProblemOf(record.Messages) != nil {
			return domain.NewError(domain.CodeInvalidState, "An active practice problem is waiting — submit your thinking instead of a new message.")
		}
		trimmed := strings.TrimSpace(text)
		if trimmed == "" && len(attachmentIDs) == 0 {
			return domain.NewError(domain.CodeInvalidInput, "Write a message or attach a file.")
		}
		attachments := slices.Clone(attachmentIDs)
		if appErr := validateAttachmentIDs(record, attachments); appErr != nil {
			return appErr
		}
		cfg, appErr := e.resolveReady(record)
		if appErr != nil {
			return appErr
		}
		snapshot := slices.Clone(record.Messages)
		turnID = e.newTurnID(now)
		record.Messages = append(record.Messages, domain.LhMessage{
			ID:            e.newMessageID(now),
			Role:          domain.RoleUser,
			Content:       msgs.RawString(text),
			Timestamp:     now.UnixMilli(),
			AttachmentIDs: attachments,
		})
		record.UpdatedAt = domain.FormatTimestamp(now)
		record.ActiveTurn = &domain.ActiveTurnJournal{
			TurnID:    turnID,
			StartedAt: domain.FormatTimestamp(now),
		}
		plan = admitPlan{
			sessionID:          sessionID,
			cfg:                cfg,
			compactionSnapshot: snapshot,
			tree:               record.Tree,
		}
		return nil
	})
	if err != nil {
		e.mu.Unlock()
		return err
	}
	active, spec := e.admitTurnLocked(plan, turnID, now)
	e.mu.Unlock()
	e.launchTurn(active, spec)
	return nil
}

// RetryTurn re-runs the Session's retryable failed/aborted/interrupted tail
// with the failed attempts omitted only from the temporary provider context.
func (e *Engine) RetryTurn(sessionID string) error {
	now := e.now()
	e.mu.Lock()
	if e.active != nil {
		e.mu.Unlock()
		return busyError()
	}
	var plan admitPlan
	var turnID string
	err := e.deps.Store.Update(sessionID, func(record *domain.ChatRecord) error {
		omit, retryErr := lhcontext.RetryOmissions(record.Messages)
		if retryErr != nil {
			return domain.NewError(domain.CodeInvalidState, retryErr.Error())
		}
		cfg, appErr := e.resolveReady(record)
		if appErr != nil {
			return appErr
		}
		turnID = e.newTurnID(now)
		plan = admitPlan{
			sessionID:          sessionID,
			cfg:                cfg,
			compactionSnapshot: slices.Clone(record.Messages),
			tree:               record.Tree,
			retryOmit:          omit,
		}
		record.ActiveTurn = &domain.ActiveTurnJournal{
			TurnID:    turnID,
			StartedAt: domain.FormatTimestamp(now),
		}
		return nil
	})
	if err != nil {
		e.mu.Unlock()
		return err
	}
	active, spec := e.admitTurnLocked(plan, turnID, now)
	e.mu.Unlock()
	e.launchTurn(active, spec)
	return nil
}

func (e *Engine) admitTurnLocked(plan admitPlan, turnID string, now time.Time) (*activeTurn, turnSpec) {
	ctx, cancel := context.WithCancel(context.Background())
	active := &activeTurn{
		sessionID: plan.sessionID,
		turnID:    turnID,
		startedAt: now,
		ctx:       ctx,
		cancel:    cancel,
	}
	e.active = active
	e.broadcastLocked()
	return active, turnSpec{
		sessionID:          plan.sessionID,
		turnID:             turnID,
		cfg:                plan.cfg,
		compactionSnapshot: plan.compactionSnapshot,
		tree:               plan.tree,
		retryOmit:          plan.retryOmit,
		startedAt:          now,
	}
}

// launchTurn starts the foreground service, emits the Turn admission events and
// spawns the background turn chain.
func (e *Engine) launchTurn(active *activeTurn, spec turnSpec) {
	e.startForeground()
	e.emit(domain.SessionEvent{
		SessionID: spec.sessionID,
		Type:      domain.EventTurnStarted,
		TurnID:    spec.turnID,
	})
	e.emit(domain.SessionEvent{SessionID: spec.sessionID, Type: domain.EventStateChanged})
	go e.runChain(active, spec)
}

func (e *Engine) runChain(active *activeTurn, spec turnSpec) {
	defer active.cancel()
	ctx := active.ctx
	for {
		outcome := e.runTurn(ctx, active, spec)
		if !outcome.handoff || ctx.Err() != nil {
			break
		}
		next, ok := e.handoffSpec(active, spec)
		if !ok {
			break
		}
		spec = next
		e.mu.Lock()
		if e.active == active {
			active.turnID = spec.turnID
			active.startedAt = spec.startedAt
			active.streamingText = ""
			e.broadcastLocked()
		}
		e.mu.Unlock()
		e.startForeground()
		e.emit(domain.SessionEvent{
			SessionID: spec.sessionID,
			Type:      domain.EventTurnStarted,
			TurnID:    spec.turnID,
		})
		e.emit(domain.SessionEvent{SessionID: spec.sessionID, Type: domain.EventStateChanged})
	}

	e.mu.Lock()
	if e.active == active {
		e.active = nil
		e.broadcastLocked()
	}
	e.mu.Unlock()
}

func (e *Engine) handoffSpec(active *activeTurn, prev turnSpec) (turnSpec, bool) {
	now := e.now()
	e.mu.Lock()
	defer e.mu.Unlock()
	var spec turnSpec
	err := e.deps.Store.Update(prev.sessionID, func(record *domain.ChatRecord) error {
		cfg, appErr := e.resolveReady(record)
		if appErr != nil {
			return appErr
		}
		turnID := e.newTurnID(now)
		spec = turnSpec{
			sessionID:          prev.sessionID,
			turnID:             turnID,
			cfg:                cfg,
			compactionSnapshot: slices.Clone(record.Messages),
			tree:               record.Tree,
			startedAt:          now,
		}
		record.ActiveTurn = &domain.ActiveTurnJournal{
			TurnID:    turnID,
			StartedAt: domain.FormatTimestamp(now),
		}
		return nil
	})
	if err != nil {
		return turnSpec{}, false
	}
	return spec, true
}

func (e *Engine) runTurn(ctx context.Context, active *activeTurn, spec turnSpec) turnOutcome {
	startedAt := spec.startedAt
	if startedAt.IsZero() {
		startedAt = e.now()
	}

	e.mu.Lock()
	record, loadErr := e.deps.Store.Load(spec.sessionID)
	e.mu.Unlock()
	if loadErr != nil {
		e.settleTurn(spec.sessionID, spec.turnID, nil, nil, "failed", toAppError(loadErr), false)
		return turnOutcome{}
	}
	role := roleForRecord(record)
	systemPrompt := composeSystemPrompt(role, record)
	triggerMessages := record.Messages
	if spec.retryOmit != nil {
		triggerMessages = lhcontext.FilterMessages(triggerMessages, spec.retryOmit)
	}
	e.maybeCompact(ctx, &spec, systemPrompt, triggerMessages)

	e.mu.Lock()
	base, loadErr := e.deps.Store.Load(spec.sessionID)
	e.mu.Unlock()
	if loadErr != nil {
		e.settleTurn(spec.sessionID, spec.turnID, nil, nil, "failed", toAppError(loadErr), false)
		return turnOutcome{}
	}
	role = roleForRecord(base)
	systemPrompt = composeSystemPrompt(role, base)
	history := base.Messages
	if spec.retryOmit != nil {
		history = lhcontext.FilterMessages(history, spec.retryOmit)
	}
	run := &turnRun{
		e:            e,
		ctx:          ctx,
		spec:         spec,
		role:         role,
		systemPrompt: systemPrompt,
		history:      history,
		tree:         base.Tree,
		gate:         agent.NewPracticeGate(base.Messages),
		record:       base,
		usedCallIDs:  collectUsedCallIDs(base.Messages),
		startedAt:    startedAt,
	}

	for {
		now := e.now()
		partialID := e.newPartialID(now)
		if err := run.beginStreamingJournal(); err != nil {
			e.settleTurn(spec.sessionID, spec.turnID, run.turnMessages, run.tree, "failed", storageAppError(), false)
			return turnOutcome{}
		}
		req := buildProviderRequest(spec.cfg, run.role, run.systemPrompt, run.history, run.turnMessages)
		resp, err := e.deps.Client.StreamChat(ctx, spec.cfg, req, func(text string) {
			run.onStreamText(partialID, text)
		})

		if ctx.Err() != nil || resp.StopReason == "aborted" {
			aborted := abortedAssistantMessage(partialID, spec.cfg, resp, e.now())
			run.turnMessages = append(run.turnMessages, aborted)
			run.noteJournalError(run.persistJournalAssistant(aborted))
			e.settleTurn(spec.sessionID, spec.turnID, run.turnMessages, run.tree, "cancelled", nil, false)
			return turnOutcome{}
		}
		if run.journalErr != nil {
			message := storageSaveMessage
			failed := errorAssistantMessage(partialID, spec.cfg, providers.Response{Text: resp.Text, Usage: resp.Usage, ToolCalls: resp.ToolCalls}, message, e.now())
			run.turnMessages = append(run.turnMessages, failed)
			e.settleTurn(spec.sessionID, spec.turnID, run.turnMessages, run.tree, "failed", storageAppError(), false)
			return turnOutcome{}
		}
		if resp.StopReason == "length" && strings.TrimSpace(resp.Text) == "" && len(resp.ToolCalls) == 0 {
			failed := errorAssistantMessage(partialID, spec.cfg, providers.Response{Text: resp.Text, Usage: resp.Usage}, outputLimitMessage, e.now())
			run.turnMessages = append(run.turnMessages, failed)
			run.noteJournalError(run.persistJournalAssistant(failed))
			e.settleTurn(spec.sessionID, spec.turnID, run.turnMessages, run.tree, "failed",
				&domain.AppError{Code: domain.CodeProviderError, Message: outputLimitMessage}, false)
			return turnOutcome{}
		}
		if err != nil || resp.StopReason == "error" {
			message, code := providerFailureInfo(err, resp, spec.cfg)
			failed := errorAssistantMessage(partialID, spec.cfg, providers.Response{Text: resp.Text, Usage: resp.Usage, ToolCalls: resp.ToolCalls}, message, e.now())
			run.turnMessages = append(run.turnMessages, failed)
			run.noteJournalError(run.persistJournalAssistant(failed))
			e.settleTurn(spec.sessionID, spec.turnID, run.turnMessages, run.tree, "failed",
				&domain.AppError{Code: code, Message: message}, false)
			return turnOutcome{}
		}

		if len(resp.ToolCalls) > 0 {
			uniquifyToolCalls(resp.ToolCalls, run.usedCallIDs)
		}
		stopReason := mapProviderStopReason(resp.StopReason, len(resp.ToolCalls) > 0)
		assistant := buildAssistantMessage(partialID, spec.cfg, resp, stopReason, e.now())
		if err := run.persistJournalAssistant(assistant); err != nil {
			message := storageSaveMessage
			failed := errorAssistantMessage(partialID, spec.cfg, resp, message, e.now())
			run.turnMessages = append(run.turnMessages, failed)
			e.settleTurn(spec.sessionID, spec.turnID, run.turnMessages, run.tree, "failed", storageAppError(), false)
			return turnOutcome{}
		}
		run.turnMessages = append(run.turnMessages, assistant)
		run.setStreamingText(resp.Text)

		if len(resp.ToolCalls) == 0 {
			e.settleTurn(spec.sessionID, spec.turnID, run.turnMessages, run.tree, "completed", nil, false)
			return turnOutcome{}
		}

		outcome := run.executeToolCalls(&assistant)
		if outcome.aborted || ctx.Err() != nil {
			aborted := abortedAssistantMessage(e.newMessageID(e.now()), spec.cfg, providers.Response{}, e.now())
			run.turnMessages = append(run.turnMessages, aborted)
			e.settleTurn(spec.sessionID, spec.turnID, run.turnMessages, run.tree, "cancelled", nil, false)
			return turnOutcome{}
		}
		if outcome.termination != terminateNone {
			handoff := outcome.probeDone && ctx.Err() == nil
			e.settleTurn(spec.sessionID, spec.turnID, run.turnMessages, run.tree, "completed", nil, handoff)
			return turnOutcome{handoff: handoff}
		}
	}
}

func (r *turnRun) setStreamingText(text string) {
	r.e.mu.Lock()
	if r.e.active != nil && r.e.active.sessionID == r.spec.sessionID {
		r.e.active.streamingText = text
	}
	r.e.mu.Unlock()
}

func (r *turnRun) onStreamText(partialID, text string) {
	r.setStreamingText(text)
	r.e.emit(domain.SessionEvent{
		SessionID: r.spec.sessionID,
		Type:      domain.EventAssistantText,
		TurnID:    r.spec.turnID,
		Text:      text,
	})
	now := r.e.now()
	if r.journalLast.IsZero() || now.Sub(r.journalLast) >= journalThrottle {
		partial := r.partialAssistant(partialID, text, r.startedAt)
		r.noteJournalError(r.e.persistJournal(r.spec.sessionID, &domain.ActiveTurnJournal{
			TurnID:           r.spec.turnID,
			StartedAt:        domain.FormatTimestamp(r.startedAt),
			PartialAssistant: &partial,
		}))
		r.journalLast = now
	}
}

func (r *turnRun) noteJournalError(err error) {
	if err != nil && r.journalErr == nil {
		r.journalErr = err
	}
}

func (r *turnRun) partialAssistant(id, text string, startedAt time.Time) domain.LhMessage {
	content := json.RawMessage("[]")
	if text != "" {
		content = msgs.RawArray([]any{textBlock{Type: "text", Text: text}})
	}
	ts := startedAt
	if ts.IsZero() {
		ts = r.e.now()
	}
	return domain.LhMessage{
		ID:         id,
		Role:       domain.RoleAssistant,
		Content:    content,
		Timestamp:  ts.UnixMilli(),
		API:        apiName(r.spec.cfg.Kind),
		Provider:   string(r.spec.cfg.Kind),
		Model:      r.spec.cfg.ModelID,
		StopReason: "pending",
	}
}

func (r *turnRun) beginStreamingJournal() error {
	r.setStreamingText("")
	r.journalLast = time.Time{}
	return r.e.persistJournal(r.spec.sessionID, &domain.ActiveTurnJournal{
		TurnID:    r.spec.turnID,
		StartedAt: domain.FormatTimestamp(r.startedAt),
	})
}

func (r *turnRun) persistJournalAssistant(assistant domain.LhMessage) error {
	copied := assistant
	return r.e.persistJournal(r.spec.sessionID, &domain.ActiveTurnJournal{
		TurnID:           r.spec.turnID,
		StartedAt:        domain.FormatTimestamp(r.startedAt),
		PartialAssistant: &copied,
	})
}

func (e *Engine) persistJournal(sessionID string, journal *domain.ActiveTurnJournal) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.deps.Store.Update(sessionID, func(record *domain.ChatRecord) error {
		record.ActiveTurn = journal
		return nil
	})
}

const storageSaveMessage = "Your response could not be saved. Please try again."

func storageAppError() *domain.AppError {
	return &domain.AppError{Code: domain.CodeStorageError, Message: storageSaveMessage}
}

func (e *Engine) settleTurn(sessionID, turnID string, turnMessages []domain.LhMessage, tree *domain.PlanTree, status string, appErr *domain.AppError, probeHandoff bool) {
	now := e.now()
	e.mu.Lock()
	saveErr := e.deps.Store.Update(sessionID, func(fresh *domain.ChatRecord) error {
		newMessages := make([]domain.LhMessage, 0, len(turnMessages))
		for _, m := range turnMessages {
			if isQuestionPlaceholder(m) {
				continue
			}
			if m.ID == "" {
				m.ID = e.newMessageID(now)
			}
			if m.Role == domain.RoleAssistant && len(m.Content) == 0 {
				m.Content = json.RawMessage("[]")
			}
			newMessages = append(newMessages, m)
		}
		effectiveTree := tree
		if effectiveTree == nil {
			effectiveTree = fresh.Tree
		}
		transcript := make([]domain.LhMessage, 0, len(fresh.Messages)+len(newMessages))
		transcript = append(transcript, fresh.Messages...)
		transcript = append(transcript, newMessages...)
		blocks := agent.PlanBlocksFor(fresh.Messages, newMessages, effectiveTree, transcript, now)
		for i := range blocks {
			blocks[i].ID = e.newPlanBlockID(now)
		}
		newMessages = append(newMessages, blocks...)

		if probeHandoff {
			handoffID := "steer_probe_" + sessionID
			exists := slices.ContainsFunc(fresh.Messages, func(m domain.LhMessage) bool {
				return m.ID == handoffID
			}) || slices.ContainsFunc(newMessages, func(m domain.LhMessage) bool {
				return m.ID == handoffID
			})
			if !exists {
				newMessages = append(newMessages, agent.NewHandoffMessage(sessionID, now))
			}
		}

		fresh.Messages = append(fresh.Messages, newMessages...)
		if tree != nil {
			fresh.Tree = tree
		}
		fresh.ActiveTurn = nil
		fresh.UpdatedAt = domain.FormatTimestamp(now)
		return nil
	})
	e.mu.Unlock()

	e.stopForeground()
	if saveErr != nil {
		status = "failed"
		if appErr == nil {
			appErr = toAppError(saveErr)
		}
		appErr = storageAppError()
	}
	e.emit(domain.SessionEvent{SessionID: sessionID, Type: domain.EventStateChanged})
	e.emit(domain.SessionEvent{
		SessionID: sessionID,
		Type:      domain.EventTurnSettled,
		TurnID:    turnID,
		Status:    status,
		Error:     appErr,
	})
}

func busyError() error {
	return domain.NewError(domain.CodeBusy, "A turn is already running. Wait for it to finish or stop it first.")
}

func (e *Engine) resolveReady(record *domain.ChatRecord) (providers.Config, *domain.AppError) {
	if e.deps.ResolveModel == nil {
		return providers.Config{}, domain.NewError(domain.CodeNotReady, "No model is configured. Open Settings to choose a provider, API key, and model.")
	}
	cfg, readiness := e.deps.ResolveModel(record)
	if !readiness.Ready {
		message := strings.TrimSpace(readiness.Message)
		if message == "" {
			message = notReadyMessage(readiness.Code)
		}
		return providers.Config{}, domain.NewError(domain.CodeNotReady, message)
	}
	if strings.TrimSpace(cfg.ModelID) == "" {
		return providers.Config{}, domain.NewError(domain.CodeNotReady, "Choose a model in Settings before starting a turn.")
	}
	if strings.TrimSpace(string(cfg.Kind)) == "" {
		return providers.Config{}, domain.NewError(domain.CodeNotReady, "Choose a provider in Settings before starting a turn.")
	}
	return cfg, nil
}

func notReadyMessage(code string) string {
	switch code {
	case domain.ReadinessProviderMissing:
		return "Choose a provider in Settings before starting a turn."
	case domain.ReadinessAPIKeyMissing:
		return "Add an API key for this provider in Settings before starting a turn."
	case domain.ReadinessModelMissing:
		return "Choose a model in Settings before starting a turn."
	case domain.ReadinessBaseURLInvalid:
		return "Fix the provider base URL in Settings before starting a turn."
	default:
		return "This session is not ready to start a turn. Check the model and API key in Settings."
	}
}

func validateAttachmentIDs(record *domain.ChatRecord, attachmentIDs []string) *domain.AppError {
	if len(attachmentIDs) == 0 {
		return nil
	}
	known := make(map[string]bool, len(record.Attachments))
	for _, a := range record.Attachments {
		known[a.ID] = true
	}
	for _, id := range attachmentIDs {
		if strings.TrimSpace(id) == "" || !known[id] {
			return domain.NewError(domain.CodeInvalidInput, "An attachment in this message does not belong to this session.")
		}
	}
	return nil
}

func collectUsedCallIDs(messages []domain.LhMessage) map[string]bool {
	used := map[string]bool{}
	for _, m := range messages {
		switch m.Role {
		case domain.RoleAssistant:
			for _, c := range agent.ToolCallsOfMessage(m) {
				if c.ID != "" {
					used[c.ID] = true
				}
			}
		case domain.RoleToolResult:
			if m.ToolCallID != "" {
				used[m.ToolCallID] = true
			}
		}
	}
	return used
}

func uniquifyToolCalls(calls []providers.ToolCall, used map[string]bool) {
	table := map[string]string{}
	for i := range calls {
		orig := strings.TrimSpace(calls[i].ID)
		if orig == "" {
			orig = fmt.Sprintf("call_%d", i+1)
		}
		mapped, ok := table[orig]
		if !ok {
			mapped = orig
			if used[mapped] {
				for n := 2; ; n++ {
					candidate := orig + "~" + strconv.Itoa(n)
					if !used[candidate] {
						mapped = candidate
						break
					}
				}
			}
			used[mapped] = true
			table[orig] = mapped
		}
		calls[i].ID = mapped
	}
}

func providerFailureInfo(err error, resp providers.Response, cfg providers.Config) (string, string) {
	code := domain.CodeProviderError
	message := ""
	if err != nil {
		if providerErr, ok := errors.AsType[*providers.ProviderError](err); ok && providerErr != nil {
			message = providerErr.Message
			if providerErr.Status == 0 && isTimeoutMessage(message) {
				code = domain.CodeProviderTimeout
			}
		} else {
			message = err.Error()
		}
	}
	if message == "" {
		message = "The model provider returned an error. Please try again."
	}
	if isTimeoutMessage(message) {
		code = domain.CodeProviderTimeout
	}
	return sanitizeErrorMessage(message, cfg.APIKey), code
}

func isTimeoutMessage(message string) bool {
	lower := strings.ToLower(message)
	return strings.Contains(lower, "timed out") || strings.Contains(lower, "timeout") || strings.Contains(lower, "deadline exceeded")
}

func sanitizeErrorMessage(message, apiKey string) string {
	if apiKey != "" {
		message = strings.ReplaceAll(message, apiKey, "[REDACTED]")
	}
	message = strings.Map(func(r rune) rune {
		if r == '\n' || r == '\r' || r == '\t' {
			return ' '
		}
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, message)
	message = strings.Join(strings.Fields(message), " ")
	runes := []rune(message)
	if len(runes) > 500 {
		message = string(runes[:500]) + "…"
	}
	return message
}

func toAppError(err error) *domain.AppError {
	if err == nil {
		return nil
	}
	if appErr, ok := errors.AsType[*domain.AppError](err); ok && appErr != nil {
		return appErr
	}
	return &domain.AppError{Code: domain.CodeError, Message: sanitizeErrorMessage(err.Error(), "")}
}
