package engine

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/Qxy0happy/learnharness-mobile/internal/agent"
	"github.com/Qxy0happy/learnharness-mobile/internal/domain"
)

func questionCallAnswered(messages []domain.LhMessage, toolCallID string) bool {
	for _, m := range messages {
		if m.Role == domain.RoleToolResult && m.ToolCallID == toolCallID && isQuestionTool(m.ToolName) {
			return true
		}
	}
	return false
}

const codeAlreadyAnswered = "already_answered"

// SubmitQuestionAnswer validates and persists a learner's answer to one pending
// Question. Sibling pending questions may be answered in any order; when the
// last answerable pending sibling is answered a continuation Turn starts
// automatically.
func (e *Engine) SubmitQuestionAnswer(req domain.QuestionAnswerRequest) error {
	now := e.now()
	e.mu.Lock()
	if e.active != nil {
		e.mu.Unlock()
		return busyError()
	}
	var plan admitPlan
	var turnID string
	lastPending := false
	err := e.deps.Store.Update(req.SessionID, func(record *domain.ChatRecord) error {
		if strings.TrimSpace(req.ToolCallID) == "" {
			return domain.NewError(domain.CodeInvalidInput, "Missing question id.")
		}
		if questionCallAnswered(record.Messages, req.ToolCallID) {
			return domain.NewError(codeAlreadyAnswered, "This question has already been answered.")
		}
		call, ok := agent.MatchPendingQuestion(record.Messages, req.ToolCallID)
		if !ok {
			return domain.NewError(domain.CodeInvalidInput, "This question is no longer pending.")
		}
		qd, parseErr := agent.ParseQuestionData(call.Tool, call.ToolCallID, call.Input, now)
		if parseErr != nil {
			return domain.NewError(domain.CodeInvalidInput, "This question could not be read. Start a new message instead.")
		}
		answer, appErr := buildQuestionAnswer(qd, call.Tool, req, now)
		if appErr != nil {
			return appErr
		}
		result := agent.NewAnswerResult(call.ToolCallID, call.Tool, answer, now)
		result.ID = e.newMessageID(now)

		snapshot := slices.Clone(record.Messages)
		prospective := append(slices.Clone(record.Messages), result)
		lastPending = len(agent.PendingQuestions(prospective)) == 0

		record.Messages = prospective
		record.UpdatedAt = domain.FormatTimestamp(now)
		if lastPending {
			cfg, readyErr := e.resolveReady(record)
			if readyErr != nil {
				return readyErr
			}
			turnID = e.newTurnID(now)
			record.ActiveTurn = &domain.ActiveTurnJournal{
				TurnID:    turnID,
				StartedAt: domain.FormatTimestamp(now),
			}
			plan = admitPlan{
				sessionID:          req.SessionID,
				cfg:                cfg,
				compactionSnapshot: snapshot,
				tree:               record.Tree,
			}
		} else {
			record.ActiveTurn = nil
		}
		return nil
	})
	if err != nil {
		e.mu.Unlock()
		return err
	}
	if !lastPending {
		e.mu.Unlock()
		e.emit(domain.SessionEvent{SessionID: req.SessionID, Type: domain.EventStateChanged})
		return nil
	}
	active, spec := e.admitTurnLocked(plan, turnID, now)
	e.mu.Unlock()
	e.launchTurn(active, spec)
	return nil
}

func buildQuestionAnswer(qd agent.QuestionData, tool string, req domain.QuestionAnswerRequest, now time.Time) (agent.QuestionAnswerData, *domain.AppError) {
	knownValues := make(map[string]bool, len(qd.Options))
	for _, opt := range qd.Options {
		knownValues[opt.Value] = true
	}
	displayOptions := slices.Clone(qd.Options)
	if len(req.DisplayOptions) > 0 {
		if len(req.DisplayOptions) != len(qd.Options) {
			return agent.QuestionAnswerData{}, domain.NewError(domain.CodeInvalidInput, "An option snapshot in this answer does not match the question.")
		}
		displayOptions = make([]agent.QuestionOption, len(req.DisplayOptions))
		seenDisplay := make(map[string]bool, len(req.DisplayOptions))
		for i, opt := range req.DisplayOptions {
			if !knownValues[opt.Value] || seenDisplay[opt.Value] {
				return agent.QuestionAnswerData{}, domain.NewError(domain.CodeInvalidInput, "An option snapshot in this answer does not match the question.")
			}
			seenDisplay[opt.Value] = true
			displayOptions[i] = agent.QuestionOption{Label: opt.Label, Value: opt.Value, Description: opt.Description}
		}
	}
	optionValues := make(map[string]bool, len(displayOptions))
	for _, opt := range displayOptions {
		optionValues[opt.Value] = true
	}

	selected := make([]string, 0, len(req.SelectedValues))
	seen := make(map[string]bool, len(req.SelectedValues))
	for _, raw := range req.SelectedValues {
		value := strings.TrimSpace(raw)
		if !optionValues[value] {
			return agent.QuestionAnswerData{}, domain.NewError(domain.CodeInvalidInput, fmt.Sprintf("Selected option %q is not available for this question.", value))
		}
		if seen[value] {
			return agent.QuestionAnswerData{}, domain.NewError(domain.CodeInvalidInput, "Each option can only be selected once.")
		}
		seen[value] = true
		selected = append(selected, value)
	}

	other := strings.TrimSpace(req.Other)
	text := strings.TrimSpace(req.Text)
	switch qd.Kind {
	case agent.KindQuiz:
		if req.DontKnow && len(selected) > 0 {
			return agent.QuestionAnswerData{}, domain.NewError(domain.CodeInvalidInput, `Choose either answer options or "I don't know", not both.`)
		}
		if !req.DontKnow && len(selected) == 0 {
			return agent.QuestionAnswerData{}, domain.NewError(domain.CodeInvalidInput, `Select an answer or choose "I don't know".`)
		}
		if qd.Mode != agent.ModeMultiSelect && len(selected) > 1 {
			return agent.QuestionAnswerData{}, domain.NewError(domain.CodeInvalidInput, "This question accepts a single answer.")
		}
		if other != "" || text != "" {
			return agent.QuestionAnswerData{}, domain.NewError(domain.CodeInvalidInput, "This question accepts option selections only.")
		}
		if req.Confidence != nil && (*req.Confidence < 0 || *req.Confidence > 100) {
			return agent.QuestionAnswerData{}, domain.NewError(domain.CodeInvalidInput, "Confidence must be between 0 and 100.")
		}
	case agent.KindExplain:
		if req.DontKnow {
			return agent.QuestionAnswerData{}, domain.NewError(domain.CodeInvalidInput, `"I don't know" is only available for graded option questions.`)
		}
		if len(selected) > 0 || other != "" {
			return agent.QuestionAnswerData{}, domain.NewError(domain.CodeInvalidInput, "This question accepts a written answer only.")
		}
		if text == "" {
			return agent.QuestionAnswerData{}, domain.NewError(domain.CodeInvalidInput, "Write an answer before submitting.")
		}
		if req.Confidence != nil {
			return agent.QuestionAnswerData{}, domain.NewError(domain.CodeInvalidInput, "Confidence is only available for graded option questions.")
		}
	case agent.KindAsk:
		if req.DontKnow {
			return agent.QuestionAnswerData{}, domain.NewError(domain.CodeInvalidInput, `"I don't know" is only available for graded option questions.`)
		}
		if req.Confidence != nil {
			return agent.QuestionAnswerData{}, domain.NewError(domain.CodeInvalidInput, "Confidence is only available for graded option questions.")
		}
		if len(displayOptions) == 0 && len(selected) > 0 {
			return agent.QuestionAnswerData{}, domain.NewError(domain.CodeInvalidInput, "This question accepts a written answer only.")
		}
		if len(displayOptions) > 0 && qd.Mode != agent.ModeMultiSelect && len(selected) > 1 {
			return agent.QuestionAnswerData{}, domain.NewError(domain.CodeInvalidInput, "This question accepts a single answer.")
		}
		if len(selected) == 0 && text == "" && other == "" {
			return agent.QuestionAnswerData{}, domain.NewError(domain.CodeInvalidInput, "Enter an answer to the question.")
		}
	}

	snapshot := agent.AnswerSnapshot{}
	if len(req.DisplayOptions) > 0 {
		snapshot.DisplayOptions = displayOptions
	}
	if req.OptionOrder != nil {
		snapshot.OptionOrder = req.OptionOrder
	}
	answerReq := agent.AnswerRequest{
		DontKnow:        req.DontKnow,
		Values:          selected,
		Other:           req.Other,
		Text:            req.Text,
		Thinking:        req.Thinking,
		ReadingThinking: req.ReadingThinking,
		Confidence:      req.Confidence,
	}
	answer := agent.BuildAnswerWithSnapshot(qd, answerReq, snapshot, tool, now)
	return answer, nil
}
