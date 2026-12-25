package agent

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/Qxy0happy/learnharness-mobile/internal/domain"
)

func TestToolRegistriesFixedV1Sets(t *testing.T) {
	want := map[string][]string{
		KindProber:   {"probe", "recall", "ask_user_question", "probe_done", "read", "ls", "find", "grep"},
		KindTeacher:  {"quiz", "explain", "ask_user_question", "plan_init", "read", "ls", "find", "grep"},
		KindPractice: {"problem", "conclude", "read", "ls", "find", "grep"},
	}
	forbidden := []string{"research", "pdf", "demo", "visual", "show_image", "list_sessions", "list_propositions", "query_sessions", "grep_sessions", "send_to_user", "problem_dismissed"}
	for kind, names := range want {
		got := ToolNames(kind)
		if !slices.Equal(got, names) {
			t.Fatalf("%s tools = %v, want %v", kind, got, names)
		}
		for _, name := range got {
			if slices.Contains(forbidden, name) {
				t.Fatalf("%s exposes forbidden tool %s", kind, name)
			}
			spec, ok := ToolFor(kind, name)
			if !ok || spec.Name != name || spec.Label != name || spec.Description == "" {
				t.Fatalf("%s tool %s spec = %+v", kind, name, spec)
			}
			var schema map[string]any
			if err := json.Unmarshal(spec.ParametersJSON(), &schema); err != nil {
				t.Fatalf("%s %s schema invalid: %v", kind, name, err)
			}
			if schema["type"] != "object" {
				t.Fatalf("%s %s schema type = %v", kind, name, schema["type"])
			}
		}
	}
	if AllowedTool(KindTeacher, "probe") || AllowedTool(KindPractice, "quiz") || AllowedTool(KindProber, "plan_init") {
		t.Fatal("role registry crossed")
	}
}

func schemaMap(t *testing.T, spec ToolSpec) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(spec.ParametersJSON(), &m); err != nil {
		t.Fatalf("%s schema: %v", spec.Name, err)
	}
	return m
}

func requiredOf(m map[string]any) []string {
	raw, _ := m["required"].([]any)
	if len(raw) == 0 {
		return nil
	}
	out := make([]string, len(raw))
	for i, v := range raw {
		out[i], _ = v.(string)
	}
	return out
}

func propsOf(t *testing.T, m map[string]any) map[string]any {
	t.Helper()
	p, ok := m["properties"].(map[string]any)
	if !ok {
		t.Fatalf("no properties: %v", m)
	}
	return p
}

func TestQuestionAndProbeSchemas(t *testing.T) {
	probe := schemaMap(t, mustTool(t, KindProber, "probe"))
	if !slices.Equal(requiredOf(probe), []string{"question", "options", "explanation", "correctAnswer"}) {
		t.Fatalf("probe required = %v", requiredOf(probe))
	}
	pp := propsOf(t, probe)
	if _, ok := pp["type"]; ok {
		t.Fatal("probe schema exposes type")
	}
	if _, ok := pp["nodeId"]; ok {
		t.Fatal("probe schema exposes nodeId")
	}

	quiz := schemaMap(t, mustTool(t, KindTeacher, "quiz"))
	if !slices.Equal(requiredOf(quiz), []string{"type", "nodeId", "question", "options", "explanation", "correctAnswer"}) {
		t.Fatalf("quiz required = %v", requiredOf(quiz))
	}
	qp := propsOf(t, quiz)
	if _, ok := qp["type"].(map[string]any)["anyOf"]; !ok {
		t.Fatal("quiz type not a union")
	}
	options := qp["options"].(map[string]any)
	if options["minItems"].(float64) != 2 {
		t.Fatalf("quiz options minItems = %v", options["minItems"])
	}
	optProps := options["items"].(map[string]any)["properties"].(map[string]any)
	if _, ok := optProps["description"]; ok {
		t.Fatal("quiz option exposes description")
	}
	if !slices.Equal(requiredOf(options["items"].(map[string]any)), []string{"label"}) {
		t.Fatalf("quiz option required = %v", requiredOf(options["items"].(map[string]any)))
	}
	correct := qp["correctAnswer"].(map[string]any)
	if len(correct["anyOf"].([]any)) != 2 {
		t.Fatalf("correctAnswer union = %v", correct)
	}

	recall := schemaMap(t, mustTool(t, KindProber, "recall"))
	if !slices.Equal(requiredOf(recall), []string{"question", "correctAnswer"}) {
		t.Fatalf("recall required = %v", requiredOf(recall))
	}
	if _, ok := propsOf(t, recall)["type"]; ok {
		t.Fatal("recall exposes type")
	}
	explain := schemaMap(t, mustTool(t, KindTeacher, "explain"))
	if !slices.Equal(requiredOf(explain), []string{"type", "nodeId", "question", "correctAnswer"}) {
		t.Fatalf("explain required = %v", requiredOf(explain))
	}

	ask := schemaMap(t, mustTool(t, KindProber, "ask_user_question"))
	if !slices.Equal(requiredOf(ask), []string{"question"}) {
		t.Fatalf("ask required = %v", requiredOf(ask))
	}
	ap := propsOf(t, ask)
	if _, ok := ap["options"].(map[string]any)["items"].(map[string]any)["properties"].(map[string]any)["description"]; !ok {
		t.Fatal("ask option missing description")
	}
	if _, ok := ap["multiSelect"]; !ok {
		t.Fatal("ask missing multiSelect")
	}

	probeDone := schemaMap(t, mustTool(t, KindProber, "probe_done"))
	if !slices.Equal(requiredOf(probeDone), []string{"assessment"}) {
		t.Fatalf("probe_done required = %v", requiredOf(probeDone))
	}
	assessment := propsOf(t, probeDone)["assessment"].(map[string]any)
	if !slices.Equal(requiredOf(assessment), []string{"strands"}) {
		t.Fatalf("assessment required = %v", requiredOf(assessment))
	}
	strands := propsOf(t, assessment)["strands"].(map[string]any)
	if strands["minItems"].(float64) != 1 {
		t.Fatalf("strands minItems = %v", strands["minItems"])
	}
	item := strands["items"].(map[string]any)
	if !slices.Equal(requiredOf(item), []string{"strand", "assessment"}) {
		t.Fatalf("strand required = %v", requiredOf(item))
	}
}

func mustTool(t *testing.T, kind, name string) ToolSpec {
	t.Helper()
	spec, ok := ToolFor(kind, name)
	if !ok {
		t.Fatalf("missing tool %s/%s", kind, name)
	}
	return spec
}

func TestPlanFilePracticeSchemas(t *testing.T) {
	plan := schemaMap(t, mustTool(t, KindTeacher, "plan_init"))
	if !slices.Equal(requiredOf(plan), []string{"mermaid"}) {
		t.Fatalf("plan_init required = %v", requiredOf(plan))
	}
	if propsOf(t, plan)["mermaid"].(map[string]any)["minLength"].(float64) != 1 {
		t.Fatal("plan_init mermaid minLength")
	}
	read := schemaMap(t, mustTool(t, KindProber, "read"))
	if !slices.Equal(requiredOf(read), []string{"path"}) {
		t.Fatalf("read required = %v", requiredOf(read))
	}
	if requiredOf(schemaMap(t, mustTool(t, KindProber, "ls"))) != nil {
		t.Fatal("ls should have no required fields")
	}
	for _, name := range []string{"find", "grep"} {
		s := schemaMap(t, mustTool(t, KindProber, name))
		if !slices.Equal(requiredOf(s), []string{"pattern"}) {
			t.Fatalf("%s required = %v", name, requiredOf(s))
		}
	}
	grep := schemaMap(t, mustTool(t, KindProber, "grep"))
	gp := propsOf(t, grep)
	for _, field := range []string{"path", "glob", "ignoreCase", "literal", "context", "limit"} {
		if _, ok := gp[field]; !ok {
			t.Fatalf("grep missing %s", field)
		}
	}
	if v, ok := gp["context"].(map[string]any)["minimum"]; !ok || v.(float64) != 0 {
		t.Fatalf("grep context minimum = %v (present %v)", v, ok)
	}

	problem := schemaMap(t, mustTool(t, KindPractice, "problem"))
	if !slices.Equal(requiredOf(problem), []string{"statement", "mode", "modelSolution"}) {
		t.Fatalf("problem required = %v", requiredOf(problem))
	}
	problemProps := propsOf(t, problem)
	target := problemProps["target"].(map[string]any)
	if target["minItems"].(float64) != 1 {
		t.Fatalf("target minItems = %v", target["minItems"])
	}
	conclude := schemaMap(t, mustTool(t, KindPractice, "conclude"))
	if !slices.Equal(requiredOf(conclude), []string{"outcome", "verdict", "rung", "missClass", "retest"}) {
		t.Fatalf("conclude required = %v", requiredOf(conclude))
	}
	outcomeJSON, _ := json.Marshal(propsOf(t, conclude)["outcome"])
	for _, word := range []string{"solved", "solvedWithHints", "movedOn", "surrendered", "dismissed"} {
		if !strings.Contains(string(outcomeJSON), `"`+word+`"`) {
			t.Fatalf("conclude outcome missing %s: %s", word, outcomeJSON)
		}
	}
}

func TestToolDescriptionsExactAnchors(t *testing.T) {
	ask := mustTool(t, KindProber, "ask_user_question")
	if ask.Description != askUserQuestionDescription || !strings.HasPrefix(ask.Description, "Ask the learner a single question. NOT graded — there is no correct answer.") {
		t.Fatalf("ask description = %q", ask.Description)
	}
	if !strings.Contains(ask.Description, optionLetterDescription) {
		t.Fatal("ask description missing optionOrder guidance")
	}
	probe := mustTool(t, KindProber, "probe")
	quiz := mustTool(t, KindTeacher, "quiz")
	if probe.Description != quizDescription("probe", false, false) || quiz.Description != quizDescription("quiz", true, true) {
		t.Fatal("quiz descriptions mismatch helpers")
	}
	if !strings.Contains(probe.Description, "Ask the learner a GRADED question") || !strings.Contains(probe.Description, "```json") {
		t.Fatal("probe description missing base/example")
	}
	if strings.Contains(probe.Description, `"type"`) || strings.Contains(probe.Description, `"nodeId"`) {
		t.Fatal("probe example/description carries teach metadata")
	}
	if !strings.Contains(quiz.Description, `"type": "check"`) || !strings.Contains(quiz.Description, `"nodeId": "chain-rule"`) {
		t.Fatal("quiz example missing teach metadata")
	}
	if !strings.Contains(quiz.Description, "The example's nodeId is illustrative — copy an exact id from this session's plan_init.") {
		t.Fatal("quiz description missing nodeId illustration note")
	}
	if !strings.Contains(probe.Description, `LaTeX backslash is \\ and a newline is \n`) {
		t.Fatalf("escaping guidance drift: %q", probe.Description)
	}
	if got := mustTool(t, KindProber, "recall").Description; got != explainDescription("recall", false) || strings.Contains(got, "nodeId") {
		t.Fatalf("recall description = %q", got)
	}
	if got := mustTool(t, KindTeacher, "explain").Description; got != explainDescription("explain", true) || !strings.Contains(got, "Set `nodeId` (required)") {
		t.Fatalf("explain description = %q", got)
	}
	if mustTool(t, KindProber, "probe_done").Description != probeDoneDescription {
		t.Fatal("probe_done description drift")
	}
	if mustTool(t, KindTeacher, "plan_init").Description != planInitDescription {
		t.Fatal("plan_init description drift")
	}
	if mustTool(t, KindPractice, "problem").Description != problemDescription {
		t.Fatal("problem description drift")
	}
	if mustTool(t, KindPractice, "conclude").Description != concludeDescription {
		t.Fatal("conclude description drift")
	}
	read := mustTool(t, KindProber, "read")
	if !strings.HasPrefix(read.Description, "Read the contents of a file.") || !strings.HasSuffix(read.Description, "use ls without a path to discover allowed folders when restricted.") {
		t.Fatalf("read description = %q", read.Description)
	}
	for _, tc := range []struct{ name, prefix string }{
		{"ls", "List directory contents, or list the allowed folder paths"},
		{"find", "Search for files by glob pattern."},
		{"grep", "Search file contents for a pattern."},
	} {
		if got := mustTool(t, KindProber, tc.name).Description; !strings.HasPrefix(got, tc.prefix) {
			t.Fatalf("%s description = %q", tc.name, got)
		}
	}
}

func TestValidateToolCallQuestionSemantics(t *testing.T) {
	tree := &domain.PlanTree{Nodes: []domain.PlanNode{{ID: "chain-rule", Title: "Chain rule"}}}
	state := CallState{Tree: tree}

	// Healed type and encoded correctAnswer array; options encoded string.
	args := map[string]any{
		"type":          `"predict"`,
		"nodeId":        "chain-rule",
		"question":      "Q?",
		"options":       `[{"label":"A","value":"a"},{"label":"B","value":"b"}]`,
		"multiSelect":   true,
		"explanation":   "why",
		"correctAnswer": `["a","b"]`,
	}
	cleaned, problems := ValidateToolCall(KindTeacher, "quiz", args, state)
	if len(problems) != 0 {
		t.Fatalf("healed quiz problems = %v", problems)
	}
	if cleaned["type"] != "predict" || len(cleaned["options"].([]any)) != 2 || cleaned["correctAnswer"] != `["a","b"]` {
		t.Fatalf("cleaned quiz = %#v", cleaned)
	}

	// Semantic problems collected together: invalid answer + bad nodeId.
	bad := quizArgs()
	bad["nodeId"] = "missing"
	bad["type"] = "check"
	bad["correctAnswer"] = "z"
	_, problems = ValidateToolCall(KindTeacher, "quiz", bad, state)
	if len(problems) != 2 {
		t.Fatalf("collect problems = %#v", problems)
	}
	if !strings.Contains(problems[0], `correctAnswer "z" does not match any option value`) || !strings.Contains(problems[1], `nodeId "missing" matches no node in this session's plan map`) {
		t.Fatalf("problems = %#v", problems)
	}

	// Empty plan map nodeId error.
	_, problems = ValidateToolCall(KindTeacher, "quiz", quizArgs(), CallState{})
	if len(problems) != 1 || problems[0] != "No plan map exists yet — call plan_init before posing quizzes." {
		t.Fatalf("no plan problems = %#v", problems)
	}

	// Structural failure includes missing required fields.
	_, problems = ValidateToolCall(KindTeacher, "quiz", map[string]any{"question": "Q"}, state)
	if len(problems) < 4 {
		t.Fatalf("structural problems = %#v", problems)
	}

	// Explain: commitment problem + nodeId problem collected.
	_, problems = ValidateToolCall(KindTeacher, "explain", map[string]any{
		"type": "check", "nodeId": "missing", "question": "Q", "correctAnswer": "  ",
	}, state)
	if len(problems) != 2 || problems[0] != "correctAnswer is required — commit to the full correct answer BEFORE posing the question." || !strings.Contains(problems[1], `nodeId "missing"`) {
		t.Fatalf("explain problems = %#v", problems)
	}
	// Explain healable type accepted.
	_, problems = ValidateToolCall(KindTeacher, "explain", map[string]any{
		"type": `"predict"`, "nodeId": "chain-rule", "question": "Q", "correctAnswer": "committed",
	}, state)
	if len(problems) != 0 {
		t.Fatalf("explain healed = %v", problems)
	}

	// Probe has no nodeId/type requirement and strips unknown keys.
	probeArgs := quizArgs()
	delete(probeArgs, "type")
	delete(probeArgs, "nodeId")
	probeArgs["type"] = "nonsense"
	probeArgs["nodeId"] = "bogus"
	cleaned, problems = ValidateToolCall(KindProber, "probe", probeArgs, CallState{})
	if len(problems) != 0 {
		t.Fatalf("probe problems = %v", problems)
	}
	if _, ok := cleaned["type"]; ok {
		t.Fatal("probe cleaned kept type")
	}
	if _, ok := cleaned["nodeId"]; ok {
		t.Fatal("probe cleaned kept nodeId")
	}
	// Recall empty commitment rejected.
	_, problems = ValidateToolCall(KindProber, "recall", map[string]any{"question": "Q", "correctAnswer": " "}, CallState{})
	if len(problems) != 1 || problems[0] != "correctAnswer is required — commit to the full correct answer BEFORE posing the question." {
		t.Fatalf("recall problems = %#v", problems)
	}

	// Ask duplicate option values rejected.
	_, problems = ValidateToolCall(KindProber, "ask_user_question", map[string]any{
		"question": "Pick?", "options": []any{map[string]any{"label": "A"}, map[string]any{"label": "A"}},
	}, CallState{})
	if len(problems) != 1 || problems[0] != `Two options resolve to the same value "A" — options must be distinct.` {
		t.Fatalf("ask problems = %#v", problems)
	}
}

func TestValidateToolCallGateAndStructural(t *testing.T) {
	// Problem: first allowed; active rejected; paused rejected; empty target canonicalized.
	gate := PracticeGate{}
	args := map[string]any{"statement": "S", "mode": `"recall"`, "modelSolution": "M", "target": []any{}}
	cleaned, problems := ValidateToolCall(KindPractice, "problem", args, CallState{Gate: &gate})
	if len(problems) != 0 {
		t.Fatalf("first problem = %v", problems)
	}
	if _, ok := cleaned["target"]; ok {
		t.Fatalf("target not canonicalized: %#v", cleaned)
	}
	if cleaned["mode"] != "recall" {
		t.Fatalf("mode not healed: %#v", cleaned["mode"])
	}
	activeGate := PracticeGate{ProblemActive: true}
	_, problems = ValidateToolCall(KindPractice, "problem", args, CallState{Gate: &activeGate})
	if len(problems) != 1 || problems[0] != "a problem is already active — call conclude on it before posing the next one" {
		t.Fatalf("active problem = %#v", problems)
	}
	pausedMessages := []domain.LhMessage{
		testAssistant("pm1", "toolUse", testToolCall("pc", "conclude", map[string]any{"outcome": "solved"})),
		testToolResult("pr1", "pc", "conclude", false, map[string]any{"outcome": "solved"}),
	}
	_, problems = ValidateToolCall(KindPractice, "problem", args, CallState{Gate: &PracticeGate{}, Messages: pausedMessages})
	if len(problems) != 1 || problems[0] != "the last problem is concluded — wait for the learner's explicit go-ahead (a Next problem message) before posing the next one" {
		t.Fatalf("paused problem = %#v", problems)
	}
	// Structural problem still rejected (missing modelSolution).
	_, problems = ValidateToolCall(KindPractice, "problem", map[string]any{"statement": "S", "mode": "recall"}, CallState{Gate: &PracticeGate{}})
	if len(problems) == 0 || !strings.Contains(strings.Join(problems, "|"), `missing required property "modelSolution"`) {
		t.Fatalf("problem structural = %#v", problems)
	}

	// Conclude: active valid ok; dismissed shape accepted; none active gate rejection; missing fields structural.
	active := PracticeGate{ProblemActive: true}
	_, problems = ValidateToolCall(KindPractice, "conclude", map[string]any{
		"outcome": "solved", "verdict": "v", "rung": "R1", "missClass": nil, "retest": true,
	}, CallState{Gate: &active})
	if len(problems) != 0 {
		t.Fatalf("valid conclude = %v", problems)
	}
	_, problems = ValidateToolCall(KindPractice, "conclude", map[string]any{"outcome": "dismissed"}, CallState{Gate: &active})
	if len(problems) != 0 {
		t.Fatalf("dismissed conclude = %v", problems)
	}
	_, problems = ValidateToolCall(KindPractice, "conclude", map[string]any{"outcome": "dismissed"}, CallState{Gate: &PracticeGate{}})
	if len(problems) != 1 || problems[0] != "no active problem to conclude — pose one first" {
		t.Fatalf("inactive conclude = %#v", problems)
	}
	_, problems = ValidateToolCall(KindPractice, "conclude", map[string]any{"outcome": "solved"}, CallState{Gate: &active})
	if len(problems) < 4 {
		t.Fatalf("conclude structural = %#v", problems)
	}

	// probe_done structural: string assessment rejected; valid shape accepted.
	_, problems = ValidateToolCall(KindProber, "probe_done", map[string]any{"assessment": "not object"}, CallState{})
	if len(problems) == 0 {
		t.Fatal("probe_done string assessment accepted")
	}
	_, problems = ValidateToolCall(KindProber, "probe_done", map[string]any{
		"assessment": map[string]any{"strands": []any{map[string]any{"strand": "s", "assessment": "a"}}},
	}, CallState{})
	if len(problems) != 0 {
		t.Fatalf("valid probe_done = %v", problems)
	}

	// plan_init structural minLength.
	_, problems = ValidateToolCall(KindTeacher, "plan_init", map[string]any{"mermaid": ""}, CallState{})
	if len(problems) == 0 {
		t.Fatal("empty mermaid accepted")
	}

	// File tools structural.
	_, problems = ValidateToolCall(KindProber, "read", map[string]any{}, CallState{})
	if len(problems) != 1 || problems[0] != `missing required property "path"` {
		t.Fatalf("read missing path = %#v", problems)
	}
	_, problems = ValidateToolCall(KindProber, "find", map[string]any{}, CallState{})
	if len(problems) != 1 || problems[0] != `missing required property "pattern"` {
		t.Fatalf("find missing pattern = %#v", problems)
	}
	_, problems = ValidateToolCall(KindProber, "grep", map[string]any{"pattern": "x", "context": -1}, CallState{})
	if len(problems) == 0 {
		t.Fatal("negative context accepted")
	}
	_, problems = ValidateToolCall(KindProber, "ls", map[string]any{}, CallState{})
	if len(problems) != 0 {
		t.Fatalf("ls empty args = %v", problems)
	}
	// Disallowed tool for role.
	_, problems = ValidateToolCall(KindProber, "quiz", quizArgs(), CallState{})
	if len(problems) != 1 || !strings.Contains(problems[0], "not available") {
		t.Fatalf("disallowed tool = %#v", problems)
	}
}
