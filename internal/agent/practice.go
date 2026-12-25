package agent

import (
	"github.com/Qxy0happy/learnharness-mobile/internal/domain"
)

// PracticeGate is the turn-scoped practice slot state. It is seeded from the
// record at turn construction and flipped synchronously by admitted poses and
// conclusions within the turn.
type PracticeGate struct {
	ProblemActive bool
}

// NewPracticeGate seeds the gate from the record's honest active-problem fold.
func NewPracticeGate(messages []domain.LhMessage) PracticeGate {
	return PracticeGate{ProblemActive: ActiveProblemOf(messages) != nil}
}

// ActiveProblem describes the currently active cleanly-posed practice problem.
type ActiveProblem struct {
	ToolCallID   string         `json:"toolCallId"`
	ToolName     string         `json:"toolName"`
	MessageID    string         `json:"messageId"`
	ContentIndex int            `json:"contentIndex"`
	Input        map[string]any `json:"input"`
}

type practiceEvent struct {
	kind    string
	call    ToolCallBlock
	message *domain.LhMessage
}

// latestPracticeEvent folds the transcript backwards to the newest clean
// practice event: the latest cleanly-answered problem/conclude call, or an
// explicit next/dismissed marker. Shared by ActiveProblemOf and PracticePaused
// so both interpret the transcript identically.
func latestPracticeEvent(messages []domain.LhMessage) practiceEvent {
	cleanIDs := map[string]bool{}
	for _, m := range messages {
		if m.Role == domain.RoleToolResult && !m.IsError {
			cleanIDs[m.ToolCallID] = true
		}
	}
	for mi := len(messages) - 1; mi >= 0; mi-- {
		m := &messages[mi]
		if m.Role == domain.RoleCustom {
			switch m.CustomType {
			case domain.MarkerPracticeNext:
				return practiceEvent{kind: "next"}
			case domain.MarkerProblemDismissed:
				return practiceEvent{kind: "dismissed"}
			}
			continue
		}
		if m.Role != domain.RoleAssistant {
			continue
		}
		calls := ToolCallsOfMessage(*m)
		for i := len(calls) - 1; i >= 0; i-- {
			call := calls[i]
			if !cleanIDs[call.ID] {
				continue
			}
			switch call.Name {
			case "problem", "conclude":
				return practiceEvent{kind: call.Name, call: call, message: m}
			}
		}
	}
	return practiceEvent{}
}

// ActiveProblemOf folds the transcript to the newest cleanly-posed problem
// with nothing concluding after it. Only clean calls (having a non-error
// toolResult) count: errored/dangling poses and concludes never happened. A
// problem-dismissed marker deactivates the slot.
func ActiveProblemOf(messages []domain.LhMessage) *ActiveProblem {
	event := latestPracticeEvent(messages)
	if event.kind != "problem" || event.message == nil {
		return nil
	}
	return &ActiveProblem{
		ToolCallID:   event.call.ID,
		ToolName:     event.call.Name,
		MessageID:    event.message.ID,
		ContentIndex: event.call.ContentIndex,
		Input:        event.call.Arguments,
	}
}

// PracticePaused reports whether the latest practice event is a conclusion (or
// dismissal) that has not yet been followed by an explicit practice-next
// go-ahead. A session with no problems yet is not paused.
func PracticePaused(messages []domain.LhMessage) bool {
	switch latestPracticeEvent(messages).kind {
	case "conclude", "dismissed":
		return true
	default:
		return false
	}
}

// NextAllowed reports whether a new problem may be posed: no active problem
// and no post-conclusion pause awaiting the learner's explicit Next.
func NextAllowed(messages []domain.LhMessage) bool {
	if ActiveProblemOf(messages) != nil {
		return false
	}
	return !PracticePaused(messages)
}

// ProblemProblems validates the practice pose gates. Active takes precedence;
// paused enforces the no-next-problem-until-Next law.
func ProblemProblems(gate PracticeGate, paused bool) []string {
	if gate.ProblemActive {
		return []string{"a problem is already active — call conclude on it before posing the next one"}
	}
	if paused {
		return []string{"the last problem is concluded — wait for the learner's explicit go-ahead (a Next problem message) before posing the next one"}
	}
	return nil
}

// AdmitProblem validates gates and marks the problem active on success.
func AdmitProblem(gate *PracticeGate, paused bool) []string {
	problems := ProblemProblems(*gate, paused)
	if len(problems) == 0 {
		gate.ProblemActive = true
	}
	return problems
}

// ConcludeProblems validates that a problem is active before concluding.
func ConcludeProblems(gate *PracticeGate) []string {
	if !gate.ProblemActive {
		return []string{"no active problem to conclude — pose one first"}
	}
	return nil
}

// AdmitConclude validates and clears the active problem slot on success.
func AdmitConclude(gate *PracticeGate) []string {
	problems := ConcludeProblems(gate)
	if len(problems) == 0 {
		gate.ProblemActive = false
	}
	return problems
}

// ValidateProblemInput applies problem argument preparation and structural
// validation (v1 has no graph target map; non-empty targets pass through).
func ValidateProblemInput(args map[string]any) []string {
	schema := problemInputSchema()
	prepared := prepareArguments("problem", args, schema)
	_, problems := NormalizeArguments(schema, prepared)
	return problems
}

// ValidateConcludeInput validates a conclude call. The synthesized dismissal
// shape `{outcome:"dismissed"}` is accepted without the model-facing required
// fields.
func ValidateConcludeInput(args map[string]any) []string {
	schema := concludeInputSchema()
	healed := HealEncodedArguments(args, schema)
	if outcome, ok := healed["outcome"].(string); ok && StripModelValueDebris(outcome) == "dismissed" {
		return nil
	}
	_, problems := NormalizeArguments(schema, healed)
	return problems
}

// ConcludeCallProblems combines the active-problem gate with conclude input
// validation, collecting all problems.
func ConcludeCallProblems(gate *PracticeGate, args map[string]any) []string {
	problems := ConcludeProblems(gate)
	if len(problems) == 0 {
		problems = append(problems, ValidateConcludeInput(args)...)
	}
	return problems
}
