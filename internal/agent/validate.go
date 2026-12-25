package agent

import (
	"fmt"

	"github.com/Qxy0happy/learnharness-mobile/internal/domain"
)

// CallState is the live context needed to validate a tool call: the current
// transcript, live plan tree, and turn-scoped practice gate.
type CallState struct {
	Messages []domain.LhMessage
	Tree     *domain.PlanTree
	Gate     *PracticeGate
}

// AllowedTool reports whether the role's fixed v1 registry includes name.
func AllowedTool(kind, name string) bool {
	_, ok := ToolFor(kind, name)
	return ok
}

// ValidateToolCall runs the full pipeline: prepareArguments + encoded-arg
// healing, schema conversion/structural validation, then semantic validation.
// It collects every semantic problem and returns the cleaned arguments.
// Tool-level normal results (probe_done refusals, plan_init parse/tree
// failures, practice gates) that desktop returns as normal results are handled
// by their Execute helpers; ValidateToolCall returns invalid-input problems for
// schema/authoring failures and practice authoring gates.
func ValidateToolCall(kind, toolName string, args map[string]any, state CallState) (map[string]any, []string) {
	spec, ok := ToolFor(kind, toolName)
	if !ok {
		return args, []string{fmt.Sprintf("tool %q is not available for this agent", toolName)}
	}
	prepared := HealToolArguments(toolName, args)

	switch toolName {
	case "conclude":
		if isDismissedConclude(prepared) {
			gate := state.gate()
			return prepared, ConcludeProblems(gate)
		}
	case "probe_done", "plan_init":
		// These tools' parse/refusal outcomes are normal JSON results
		// (ExecuteProbeDone / ExecutePlanInit), not invalid-input errors.
		cleaned, problems := NormalizeArguments(spec.Parameters, prepared)
		return cleaned, problems
	}

	cleaned, structural := NormalizeArguments(spec.Parameters, prepared)
	if len(structural) > 0 {
		return cleaned, structural
	}
	var problems []string
	switch toolName {
	case "quiz", "explain":
		problems = append(problems, questionToolProblems(toolName, cleaned)...)
		if nodeID, ok := cleaned["nodeId"].(string); ok {
			if p := NodeIDProblem(nodeID, state.Tree); p != "" {
				problems = append(problems, p)
			}
		}
	case "probe", "recall", "ask_user_question":
		problems = append(problems, questionToolProblems(toolName, cleaned)...)
	case "problem":
		gate := state.gate()
		paused := PracticePaused(state.Messages)
		problems = append(problems, ProblemProblems(*gate, paused)...)
	case "conclude":
		gate := state.gate()
		problems = append(problems, ConcludeProblems(gate)...)
	}
	return cleaned, problems
}

func (s CallState) gate() *PracticeGate {
	if s.Gate != nil {
		return s.Gate
	}
	g := NewPracticeGate(s.Messages)
	return &g
}

func isDismissedConclude(args map[string]any) bool {
	outcome, ok := args["outcome"].(string)
	return ok && StripModelValueDebris(outcome) == "dismissed"
}
