package agent

import (
	"encoding/json"
	"maps"
	"strings"
)

// Agent kinds/roles used for registry lookup.
const (
	KindProber   = "prober"
	KindTeacher  = "teacher"
	KindPractice = "practice"
)

// ToolSpec describes one model-facing tool: exact name, label, description
// and input JSON schema.
type ToolSpec struct {
	Name        string
	Label       string
	Description string
	Parameters  *Schema
}

// ParametersJSON renders the tool's JSON Schema parameters.
func (t ToolSpec) ParametersJSON() json.RawMessage {
	if t.Parameters == nil {
		return json.RawMessage(`{}`)
	}
	return t.Parameters.ParametersJSON()
}

// ToolsFor returns the fixed v1 tool registry for a role, in canonical order.
func ToolsFor(kind string) []ToolSpec {
	fileTools := []ToolSpec{ReadSpec(), LSSpec(), FindSpec(), GrepSpec()}
	var interaction []ToolSpec
	switch kind {
	case KindProber:
		interaction = []ToolSpec{
			{Name: "probe", Label: "probe", Description: quizDescription("probe", false, false), Parameters: probeQuizInputSchema()},
			{Name: "recall", Label: "recall", Description: explainDescription("recall", false), Parameters: explainInputBaseSchema()},
			{Name: "ask_user_question", Label: "ask_user_question", Description: askUserQuestionDescription, Parameters: askInputSchema()},
			{Name: "probe_done", Label: "probe_done", Description: probeDoneDescription, Parameters: probeDoneInputSchema()},
		}
	case KindTeacher:
		interaction = []ToolSpec{
			{Name: "quiz", Label: "quiz", Description: quizDescription("quiz", true, true), Parameters: quizInputObjectSchema()},
			{Name: "explain", Label: "explain", Description: explainDescription("explain", true), Parameters: explainInputObjectSchema()},
			{Name: "ask_user_question", Label: "ask_user_question", Description: askUserQuestionDescription, Parameters: askInputSchema()},
			{Name: "plan_init", Label: "plan_init", Description: planInitDescription, Parameters: planInitInputSchema()},
		}
	case KindPractice:
		interaction = []ToolSpec{
			{Name: "problem", Label: "problem", Description: problemDescription, Parameters: problemInputSchema()},
			{Name: "conclude", Label: "conclude", Description: concludeDescription, Parameters: concludeInputSchema()},
		}
	default:
		return nil
	}
	return append(interaction, fileTools...)
}

// ToolFor looks up one tool in a role's fixed registry.
func ToolFor(kind, name string) (ToolSpec, bool) {
	for _, t := range ToolsFor(kind) {
		if t.Name == name {
			return t, true
		}
	}
	return ToolSpec{}, false
}

// ToolNames returns the registry tool names for a role.
func ToolNames(kind string) []string {
	tools := ToolsFor(kind)
	names := make([]string, len(tools))
	for i, t := range tools {
		names[i] = t.Name
	}
	return names
}

// HealToolArguments applies a tool's prepareArguments step then the standard
// encoded-argument heal against its declared schema. Well-formed arguments
// pass through untouched.
func HealToolArguments(toolName string, args map[string]any) map[string]any {
	spec, ok := specForName(toolName)
	if !ok {
		return args
	}
	prepared := prepareArguments(toolName, args, spec.Parameters)
	return HealEncodedArguments(prepared, spec.Parameters)
}

func specForName(toolName string) (ToolSpec, bool) {
	for _, kind := range []string{KindProber, KindTeacher, KindPractice} {
		if t, ok := ToolFor(kind, toolName); ok {
			return t, true
		}
	}
	return ToolSpec{}, false
}

// prepareArguments mirrors per-tool prepareArguments from desktop.
func prepareArguments(toolName string, args map[string]any, schema *Schema) map[string]any {
	if args == nil {
		return nil
	}
	switch toolName {
	case "quiz", "probe", "explain", "recall", "ask_user_question":
		// GLM wobble guard: parse `options` when emitted as a JSON-encoded string.
		if opts, ok := args["options"].(string); ok {
			parsed := parseOptionsIfString(opts)
			if _, isArr := parsed.([]any); isArr {
				out := maps.Clone(args)
				out["options"] = parsed
				return out
			}
		}
		return args
	case "problem":
		healed := HealEncodedArguments(args, schema)
		if target, ok := healed["target"].([]any); ok && len(target) == 0 {
			out := maps.Clone(healed)
			delete(out, "target")
			return out
		}
		return healed
	case "conclude":
		return HealEncodedArguments(args, schema)
	}
	return args
}

func parseOptionsIfString(raw string) any {
	var parsed any
	dec := json.NewDecoder(strings.NewReader(raw))
	dec.UseNumber()
	if err := dec.Decode(&parsed); err != nil {
		return raw
	}
	arr, ok := parsed.([]any)
	if !ok {
		return raw
	}
	for i := range arr {
		arr[i] = normalizeJSONNumber(arr[i])
	}
	return arr
}
