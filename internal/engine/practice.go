package engine

import (
	"slices"
	"strings"

	"github.com/Qxy0happy/learnharness-mobile/internal/agent"
	"github.com/Qxy0happy/learnharness-mobile/internal/domain"
)

var learnerConcludeOutcomes = map[string]bool{
	"solved":          true,
	"solvedWithHints": true,
	"movedOn":         true,
	"surrendered":     true,
}

// SubmitPracticeThinking appends the learner's thinking marker for the active
// practice problem and starts a Turn. It does not itself conclude the problem.
func (e *Engine) SubmitPracticeThinking(sessionID, text, problemCallID string) error {
	now := e.now()
	e.mu.Lock()
	if e.active != nil {
		e.mu.Unlock()
		return busyError()
	}
	var plan admitPlan
	var turnID string
	err := e.deps.Store.Update(sessionID, func(record *domain.ChatRecord) error {
		if record.EffectiveKind() != domain.KindPractice {
			return domain.NewError(domain.CodeInvalidState, "Practice thinking is only available in Practice Sessions.")
		}
		if strings.TrimSpace(text) == "" {
			return domain.NewError(domain.CodeInvalidInput, "Write your thinking before submitting.")
		}
		active := agent.ActiveProblemOf(record.Messages)
		if active == nil {
			return domain.NewError(domain.CodeInvalidState, "There is no active problem to respond to.")
		}
		if id := strings.TrimSpace(problemCallID); id != "" && id != active.ToolCallID {
			return domain.NewError(domain.CodeInvalidState, "This problem is no longer active.")
		}
		cfg, appErr := e.resolveReady(record)
		if appErr != nil {
			return appErr
		}
		snapshot := slices.Clone(record.Messages)
		marker := agent.NewThinkingMessage(active.ToolCallID, text, now)
		marker.ID = e.newMessageID(now)
		record.Messages = append(record.Messages, marker)
		record.UpdatedAt = domain.FormatTimestamp(now)
		turnID = e.newTurnID(now)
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
	activeTurn, spec := e.admitTurnLocked(plan, turnID, now)
	e.mu.Unlock()
	e.launchTurn(activeTurn, spec)
	return nil
}

// ConcludePracticeProblem records a learner-initiated conclusion by
// synthesizing a clean conclude call/result pair in the record. It runs no
// inference and leaves practice paused until an explicit Next.
func (e *Engine) ConcludePracticeProblem(sessionID, outcome string) error {
	now := e.now()
	outcome = strings.TrimSpace(outcome)
	e.mu.Lock()
	if e.active != nil {
		e.mu.Unlock()
		return busyError()
	}
	err := e.deps.Store.Update(sessionID, func(record *domain.ChatRecord) error {
		if record.EffectiveKind() != domain.KindPractice {
			return domain.NewError(domain.CodeInvalidState, "Practice conclusions are only available in Practice Sessions.")
		}
		if !learnerConcludeOutcomes[outcome] {
			return domain.NewError(domain.CodeInvalidInput, "Choose an outcome: solved, solvedWithHints, movedOn, or surrendered.")
		}
		active := agent.ActiveProblemOf(record.Messages)
		if active == nil {
			return domain.NewError(domain.CodeInvalidState, "There is no active problem to conclude.")
		}
		pair := agent.ConcludedByLearnerPair(active.ToolCallID, outcome, now)
		for i := range pair {
			pair[i].ID = e.newMessageID(now)
		}
		record.Messages = append(record.Messages, pair...)
		record.UpdatedAt = domain.FormatTimestamp(now)
		record.ActiveTurn = nil
		return nil
	})
	e.mu.Unlock()
	if err != nil {
		return err
	}
	e.emit(domain.SessionEvent{SessionID: sessionID, Type: domain.EventStateChanged})
	return nil
}

// RequestNextPracticeProblem appends the explicit practice-next marker after a
// concluded problem and runs a Practitioner Turn.
func (e *Engine) RequestNextPracticeProblem(sessionID string) error {
	now := e.now()
	e.mu.Lock()
	if e.active != nil {
		e.mu.Unlock()
		return busyError()
	}
	var plan admitPlan
	var turnID string
	err := e.deps.Store.Update(sessionID, func(record *domain.ChatRecord) error {
		if record.EffectiveKind() != domain.KindPractice {
			return domain.NewError(domain.CodeInvalidState, "Next problem is only available in Practice Sessions.")
		}
		if len(agent.PendingQuestions(record.Messages)) > 0 {
			return domain.NewError(domain.CodeQuestionPending, "Answer the pending question before requesting the next problem.")
		}
		if agent.ActiveProblemOf(record.Messages) != nil {
			return domain.NewError(domain.CodeInvalidState, "Conclude the active problem before requesting the next one.")
		}
		if !agent.PracticePaused(record.Messages) {
			return domain.NewError(domain.CodeInvalidState, "There is no concluded problem to continue from.")
		}
		cfg, appErr := e.resolveReady(record)
		if appErr != nil {
			return appErr
		}
		snapshot := slices.Clone(record.Messages)
		marker := agent.NewNextMessage(now)
		marker.ID = e.newMessageID(now)
		record.Messages = append(record.Messages, marker)
		record.UpdatedAt = domain.FormatTimestamp(now)
		turnID = e.newTurnID(now)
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
	activeTurn, spec := e.admitTurnLocked(plan, turnID, now)
	e.mu.Unlock()
	e.launchTurn(activeTurn, spec)
	return nil
}
