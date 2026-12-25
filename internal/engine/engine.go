// Package engine owns Turn admission and ordering, the agent loop over the
// streaming provider client, tool execution, question answering, practice
// state, compaction invocation, persistence/settlement and crash recovery.
// It depends on domain contracts and injected ports only (no Wails/Android
// imports) so it is fully host-testable.
package engine

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"sync"
	"time"

	"github.com/Qxy0happy/learnharness-mobile/internal/domain"
	"github.com/Qxy0happy/learnharness-mobile/internal/msgs"
	"github.com/Qxy0happy/learnharness-mobile/internal/platform"
	"github.com/Qxy0happy/learnharness-mobile/internal/providers"
	"github.com/Qxy0happy/learnharness-mobile/internal/store"
)

const (
	// DefaultCompactionThresholdTokens is the v1 compaction trigger threshold.
	DefaultCompactionThresholdTokens = 150_000
	// DefaultToolTimeout bounds one local tool execution.
	DefaultToolTimeout = 30 * time.Second
	// journalThrottle bounds crash-journal writes during streamed text.
	journalThrottle = 250 * time.Millisecond

	foregroundTitle = "LearnHarness"
	foregroundText  = "Running a turn"

	interruptedErrorMessage = "The app was closed before the Turn finished."
	outputLimitMessage      = "The model hit an output limit before this response produced a reply. Lower the thinking level if supported. If Retry isn't available, send a new message to continue."
)

// Deps are the injected ports and configuration for an Engine.
type Deps struct {
	Store           *store.SessionStore
	Client          *providers.Client
	Platform        platform.Platform
	AttachmentsRoot string
	// ResolveModel resolves the Session's current model (session override else
	// default) plus API-key readiness. It is called before any Turn is saved.
	ResolveModel func(record *domain.ChatRecord) (providers.Config, domain.Readiness)
	// Emit receives every Session event carrying a contiguous per-session
	// revision. Nil disables event emission.
	Emit func(domain.SessionEvent)
	// Clock defaults to time.Now. Rand defaults to crypto/rand.
	Clock func() time.Time
	Rand  io.Reader

	// Optional tunables (tests use smaller values).
	CompactionThresholdTokens int
	ToolTimeout               time.Duration
}

// Engine is the single host-testable Turn engine. At most one Turn is active
// app-wide; all exported methods are safe for concurrent use.
type Engine struct {
	deps Deps

	mu         sync.Mutex
	cond       *sync.Cond
	active     *activeTurn
	compacting map[string]bool

	emitMu sync.Mutex

	randMu sync.Mutex
	rand   io.Reader
}

type activeTurn struct {
	sessionID     string
	turnID        string
	startedAt     time.Time
	ctx           context.Context
	cancel        context.CancelFunc
	streamingText string
}

// New constructs an Engine. Store and Client are required; Platform, Emit,
// Clock and Rand may be nil.
func New(deps Deps) *Engine {
	e := &Engine{
		deps:       deps,
		compacting: map[string]bool{},
		rand:       deps.Rand,
	}
	if e.rand == nil {
		e.rand = rand.Reader
	}
	e.cond = sync.NewCond(&e.mu)
	return e
}

// IsBusy reports whether a Turn is currently active.
func (e *Engine) IsBusy() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.active != nil
}

// Compacting reports whether a compaction summarizer call is in flight for
// the Session.
func (e *Engine) Compacting(sessionID string) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.compacting[sessionID]
}

// ActiveTurn returns a copy of the in-flight Turn view for the Session, or
// nil when no Turn is active for it.
func (e *Engine) ActiveTurn(sessionID string) *domain.ActiveTurnView {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.active == nil || e.active.sessionID != sessionID {
		return nil
	}
	return &domain.ActiveTurnView{
		TurnID:        e.active.turnID,
		SessionID:     e.active.sessionID,
		Status:        "running",
		StreamingText: e.active.streamingText,
		StartedAt:     domain.FormatTimestamp(e.active.startedAt),
	}
}

// Wait blocks until no Turn, queued handoff or compaction is pending for the
// Session. It is primarily a test synchronization seam.
func (e *Engine) Wait(sessionID string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	for e.workPendingLocked(sessionID) {
		e.cond.Wait()
	}
}

func (e *Engine) workPendingLocked(sessionID string) bool {
	if e.active != nil && e.active.sessionID == sessionID {
		return true
	}
	return e.compacting[sessionID]
}

func (e *Engine) broadcastLocked() {
	e.cond.Broadcast()
}

// StopActiveTurn requests cancellation of the active Turn. It returns true
// when a Turn was active. Settlement happens asynchronously; use Wait to
// observe the persisted cancelled result.
func (e *Engine) StopActiveTurn() (bool, error) {
	e.mu.Lock()
	active := e.active
	if active == nil {
		e.mu.Unlock()
		return false, nil
	}
	active.cancel()
	e.mu.Unlock()
	return true, nil
}

// RecoverInterrupted scans every readable Session on startup and settles any
// crash journal (`activeTurn`) into an interrupted assistant message. It never
// auto-resumes a Turn; pending questions remain untouched and answerable.
func (e *Engine) RecoverInterrupted() error {
	now := e.now()
	records, err := e.deps.Store.List()
	if err != nil {
		return err
	}
	var recovered []string
	var errs []error
	for _, record := range records {
		if record.ActiveTurn == nil {
			continue
		}
		if e.active != nil && e.active.sessionID == record.ID {
			continue
		}
		changed := false
		saveErr := e.deps.Store.Update(record.ID, func(record *domain.ChatRecord) error {
			if record.ActiveTurn == nil {
				return nil
			}
			journal := record.ActiveTurn
			assistant := interruptedAssistant(journal, record.ID, now, e)
			record.Messages = append(record.Messages, assistant)
			record.ActiveTurn = nil
			record.UpdatedAt = domain.FormatTimestamp(now)
			changed = true
			return nil
		})
		if saveErr != nil {
			errs = append(errs, saveErr)
			continue
		}
		if changed {
			recovered = append(recovered, record.ID)
		}
	}
	for _, sessionID := range recovered {
		e.emit(domain.SessionEvent{SessionID: sessionID, Type: domain.EventStateChanged})
	}
	return errors.Join(errs...)
}

func interruptedAssistant(journal *domain.ActiveTurnJournal, sessionID string, now time.Time, e *Engine) domain.LhMessage {
	var assistant domain.LhMessage
	if journal.PartialAssistant != nil {
		assistant = *journal.PartialAssistant
	}
	if assistant.ID == "" {
		assistant.ID = e.newMessageID(now)
	}
	assistant.Role = domain.RoleAssistant
	if len(assistant.Content) == 0 {
		assistant.Content = json.RawMessage("[]")
	}
	if assistant.Timestamp == 0 {
		assistant.Timestamp = now.UnixMilli()
		if journal.StartedAt != "" {
			if started := domain.ParseTimestamp(journal.StartedAt); !started.IsZero() {
				assistant.Timestamp = started.UnixMilli()
			}
		}
	}
	assistant.StopReason = "interrupted"
	assistant.ErrorMessage = interruptedErrorMessage
	return assistant
}

// emit delivers one event; the app service owns the per-Session revision
// sequence so there is a single source of truth across engine and CRUD events.
func (e *Engine) emit(event domain.SessionEvent) {
	e.emitMu.Lock()
	defer e.emitMu.Unlock()
	if e.deps.Emit != nil {
		e.deps.Emit(event)
	}
}

func (e *Engine) now() time.Time {
	if e.deps.Clock != nil {
		return e.deps.Clock()
	}
	return time.Now()
}

func (e *Engine) toolTimeout() time.Duration {
	if e.deps.ToolTimeout > 0 {
		return e.deps.ToolTimeout
	}
	return DefaultToolTimeout
}

func (e *Engine) compactionThreshold() int {
	if e.deps.CompactionThresholdTokens > 0 {
		return e.deps.CompactionThresholdTokens
	}
	return DefaultCompactionThresholdTokens
}

func (e *Engine) randomHex(nBytes int) string {
	e.randMu.Lock()
	defer e.randMu.Unlock()
	return msgs.RandomHex(nBytes, e.rand)
}

func (e *Engine) newMessageID(now time.Time) string {
	return msgs.MessageID(now, e.randomHex(4))
}

func (e *Engine) newTurnID(now time.Time) string {
	return msgs.ID("turn", now, e.randomHex(4))
}

func (e *Engine) newPlanBlockID(now time.Time) string {
	return msgs.ID("pb", now, e.randomHex(4))
}

func (e *Engine) newPartialID(now time.Time) string {
	return e.newMessageID(now)
}

func (e *Engine) startForeground() {
	if e.deps.Platform != nil {
		_ = e.deps.Platform.StartForeground(foregroundTitle, foregroundText)
	}
}

func (e *Engine) stopForeground() {
	if e.deps.Platform != nil {
		_ = e.deps.Platform.StopForeground()
	}
}
