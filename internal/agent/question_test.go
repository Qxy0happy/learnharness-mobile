package agent

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/Qxy0happy/learnharness-mobile/internal/domain"
)

func quizArgs() map[string]any {
	return map[string]any{
		"type":     "check",
		"nodeId":   "chain-rule",
		"question": "What is $\\frac{dy}{dt}$?",
		"options": []any{
			map[string]any{"label": "$6\\cos(2x)$", "value": "a"},
			map[string]any{"label": "$2\\cos(2x)$", "value": "b"},
			map[string]any{"label": "$3\\cos(2x)$", "value": "c"},
		},
		"explanation":   "Chain rule.",
		"correctAnswer": "a",
	}
}

func TestQuestionOptionValidationStrings(t *testing.T) {
	problems, keys := OptionProblems([]OptionInput{
		{Label: " good ", Value: ""},
		{Label: " ", Value: "x"},
		{Label: "other", Value: "good"},
	})
	if keys[0] != "good" {
		t.Fatalf("keys = %v", keys)
	}
	if len(problems) != 2 ||
		problems[0] != "options[1].label is empty — every option needs a label." ||
		problems[1] != `Two options resolve to the same value "good" — options must be distinct.` {
		t.Fatalf("problems = %#v", problems)
	}

	quizProblems := QuizInputProblems([]OptionInput{
		{Label: "A", Value: "a"},
		{Label: "B", Value: "b"},
	}, "z", false)
	if len(quizProblems) != 1 || quizProblems[0] != `correctAnswer "z" does not match any option value. Valid values: "a", "b". Copy the exact value (or label) of the intended option — never a paraphrase or slug.` {
		t.Fatalf("unknown answer problem = %#v", quizProblems)
	}
	multiProblems := QuizInputProblems([]OptionInput{
		{Label: "A", Value: "a"},
		{Label: "B", Value: "b"},
	}, []any{"a", "b"}, false)
	if len(multiProblems) != 1 || multiProblems[0] != `correctAnswer lists 2 values but multiSelect is not true — a single-select question with several correct answers can never be answered correctly. Set multiSelect: true, or make exactly one option correct.` {
		t.Fatalf("multi problem = %#v", multiProblems)
	}
	emptyProblems := QuizInputProblems([]OptionInput{{Label: "A", Value: "a"}}, "  ", false)
	if len(emptyProblems) != 1 || emptyProblems[0] != "correctAnswer is required — provide the value (or label) of the correct option(s)." {
		t.Fatalf("empty problem = %#v", emptyProblems)
	}
	if got := ExplainInputProblems("  "); len(got) != 1 || got[0] != "correctAnswer is required — commit to the full correct answer BEFORE posing the question." {
		t.Fatalf("explain problem = %#v", got)
	}
}

func TestNodeIDProblemExact(t *testing.T) {
	tree := &domain.PlanTree{Nodes: []domain.PlanNode{
		{ID: "a", Title: "A"},
		{ID: "b", Title: "B"},
		{ID: "c", Title: "C"},
		{ID: "d", Title: "D"},
		{ID: "e", Title: "E"},
		{ID: "f", Title: "F"},
	}}
	if got := NodeIDProblem("x", tree); got != `nodeId "x" matches no node in this session's plan map. Copy one of your plan_init slugs exactly (a, b, c, d, e, …).` {
		t.Fatalf("nodeId problem = %q", got)
	}
	if got := NodeIDProblem("x", &domain.PlanTree{}); got != "No plan map exists yet — call plan_init before posing quizzes." {
		t.Fatalf("empty tree problem = %q", got)
	}
	if got := NodeIDProblem("a", tree); got != "" {
		t.Fatalf("valid nodeId problem = %q", got)
	}
}

func TestParseQuestionDataQuizShuffleAndGrading(t *testing.T) {
	now := time.UnixMilli(1700000000000).UTC()
	qd, err := ParseQuestionData("quiz", "call_x", quizArgs(), now)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if qd.Kind != "quiz" || qd.QuestionType != "check" || qd.Mode != "single-select" || qd.Context != "" {
		t.Fatalf("qd = %+v", qd)
	}
	if qd.Explanation != "Chain rule." || len(qd.Options) != 3 || len(qd.CorrectIndices) != 1 {
		t.Fatalf("qd hidden fields = %+v", qd)
	}
	// Deterministic shuffle by toolCallId; optionOrder maps letters to authored positions.
	qd2, _ := ParseQuestionData("quiz", "call_x", quizArgs(), now)
	if qd.Options[0].Value != qd2.Options[0].Value {
		t.Fatal("shuffle not deterministic")
	}
	authored := map[string]int{"a": 1, "b": 2, "c": 3}
	if len(qd.OptionOrder) != 3 {
		t.Fatalf("optionOrder = %v", qd.OptionOrder)
	}
	for i, o := range qd.Options {
		letter := string(rune('A' + i))
		if qd.OptionOrder[letter] != authored[o.Value] {
			t.Fatalf("optionOrder[%s] = %d, want authored position %d", letter, qd.OptionOrder[letter], authored[o.Value])
		}
	}
	// Correct option index points to shuffled display position of authored "a".
	correctPos := -1
	for i, o := range qd.Options {
		if o.Value == "a" {
			correctPos = i + 1
		}
	}
	if len(qd.CorrectIndices) != 1 || qd.CorrectIndices[0] != correctPos {
		t.Fatalf("correctIndices = %v, correct position = %d", qd.CorrectIndices, correctPos)
	}
	// Client question must not carry hidden fields.
	cq := qd.ToClientQuestion()
	if cq.Kind != "quiz" || cq.Question != qd.Question || len(cq.Options) != 3 {
		t.Fatalf("client question = %+v", cq)
	}
	// Probe ignores type/nodeId.
	probe, err := ParseQuestionData("probe", "call_p", map[string]any{
		"question": "Q?", "options": []any{map[string]any{"label": "A"}, map[string]any{"label": "B"}},
		"explanation": "why", "correctAnswer": "A",
	}, now)
	if err != nil || probe.Kind != "quiz" || probe.QuestionType != "" {
		t.Fatalf("probe = %+v, err=%v", probe, err)
	}
}

func TestParseQuestionDataExplainAndAsk(t *testing.T) {
	now := time.UnixMilli(1700000000000).UTC()
	ex, err := ParseQuestionData("explain", "call_e", map[string]any{
		"type": `"predict"`, "nodeId": "n1", "question": "Explain?", "correctAnswer": " A full answer. ",
	}, now)
	if err != nil {
		t.Fatalf("explain parse: %v", err)
	}
	if ex.Kind != "explain" || ex.QuestionType != "" || ex.CommittedAnswer != " A full answer. " || ex.Mode != "text" || len(ex.Options) != 0 || ex.OptionOrder != nil {
		t.Fatalf("explain = %+v", ex)
	}

	ask, err := ParseQuestionData("ask_user_question", "call_a", map[string]any{
		"question": "Pick?", "details": "ctx",
		"options": []any{
			map[string]any{"label": "One", "value": "1", "description": "first"},
			map[string]any{"label": "Two", "value": "2"},
		},
	}, now)
	if err != nil {
		t.Fatalf("ask parse: %v", err)
	}
	if ask.Kind != "ask" || ask.Context != "ctx" || ask.Mode != "single-select" || ask.OptionOrder == nil {
		t.Fatalf("ask = %+v", ask)
	}
	if ask.Options[0].Label != "One" || ask.Options[0].Description != "first" || ask.OptionOrder["A"] != 1 {
		t.Fatalf("ask options = %+v order=%v", ask.Options, ask.OptionOrder)
	}
	free, err := ParseQuestionData("ask_user_question", "call_f", map[string]any{"question": "Free?"}, now)
	if err != nil || free.Mode != "text" || len(free.Options) != 0 {
		t.Fatalf("free ask = %+v err=%v", free, err)
	}
	if _, err := ParseQuestionData("quiz", "call_bad", map[string]any{"type": "check", "question": "Q", "options": []any{map[string]any{"label": "A"}}, "explanation": "e", "correctAnswer": "A"}, now); err == nil {
		t.Fatal("expected parse failure for one option")
	}
}

func TestBuildAnswerMatrix(t *testing.T) {
	now := time.UnixMilli(1700000000000).UTC()
	qd, err := ParseQuestionData("quiz", "call_x", quizArgs(), now)
	if err != nil {
		t.Fatal(err)
	}
	correctPos := qd.CorrectIndices[0]
	correctValue := qd.Options[correctPos-1].Value
	conf := 88
	ad := BuildAnswer(qd, AnswerRequest{
		Values: []string{correctValue, "unknown-value"}, Other: "  custom  ", Thinking: "  my reason  ",
		ReadingThinking: "  reading  ", Confidence: &conf,
	}, "quiz", now)
	if ad.Kind != "quiz" || ad.Tool != "quiz" || ad.QuestionText != qd.Question || ad.DontKnow || ad.Correct == nil || !*ad.Correct {
		t.Fatalf("ad = %+v", ad)
	}
	if ad.Confidence == nil || *ad.Confidence != 88 {
		t.Fatalf("confidence = %v", ad.Confidence)
	}
	if len(ad.Answers) != 1 || ad.Answers[0].Value != correctValue || ad.Answers[0].Index != correctPos || ad.Answers[0].Label != qd.Options[correctPos-1].Label {
		t.Fatalf("answers = %+v", ad.Answers)
	}
	if ad.Other != "custom" || ad.Thinking != "my reason" || ad.ReadingThinking != "reading" {
		t.Fatalf("text fields = %+v", ad)
	}
	if len(ad.Options) != 3 || ad.Options[0].Index != 1 || ad.OptionOrder == nil {
		t.Fatalf("option snapshot = %+v order=%v", ad.Options, ad.OptionOrder)
	}
	if ad.Explanation == nil || *ad.Explanation != "Chain rule." || len(ad.CorrectIndices) != 1 || ad.CorrectIndices[0] != correctPos {
		t.Fatalf("hidden quiz fields = %+v", ad)
	}

	// Wrong single-select.
	wrongValue := qd.Options[0].Value
	if wrongValue == correctValue {
		wrongValue = qd.Options[1].Value
	}
	adWrong := BuildAnswer(qd, AnswerRequest{Values: []string{wrongValue}}, "quiz", now)
	if adWrong.Correct == nil || *adWrong.Correct {
		t.Fatalf("wrong answer graded correct: %+v", adWrong)
	}

	// I don't know: correct false, no confidence even if supplied; answers empty.
	conf2 := 70
	adDK := BuildAnswer(qd, AnswerRequest{DontKnow: true, Confidence: &conf2}, "quiz", now)
	if !adDK.DontKnow || adDK.Correct == nil || *adDK.Correct || adDK.Confidence != nil {
		t.Fatalf("IDK answer = %+v", adDK)
	}

	// Confidence clamping boundaries.
	low, high := -10, 120
	adLow := BuildAnswer(qd, AnswerRequest{Values: []string{correctValue}, Confidence: &low}, "quiz", now)
	adHigh := BuildAnswer(qd, AnswerRequest{Values: []string{correctValue}, Confidence: &high}, "quiz", now)
	if *adLow.Confidence != 0 || *adHigh.Confidence != 100 {
		t.Fatalf("confidence clamp = %d %d", *adLow.Confidence, *adHigh.Confidence)
	}

	// Multi-select exact set.
	multiArgs := quizArgs()
	multiArgs["multiSelect"] = true
	multiArgs["correctAnswer"] = []any{"a", "b"}
	mqd, err := ParseQuestionData("quiz", "call_m", multiArgs, now)
	if err != nil {
		t.Fatalf("multi parse: %v", err)
	}
	if mqd.Mode != "multi-select" || mqd.OptionOrder != nil {
		t.Fatalf("multi qd = %+v", mqd)
	}
	valsAB := []string{}
	for _, o := range mqd.Options {
		if o.Value == "a" || o.Value == "b" {
			valsAB = append(valsAB, o.Value)
		}
	}
	adMulti := BuildAnswer(mqd, AnswerRequest{Values: valsAB}, "quiz", now)
	if adMulti.Correct == nil || !*adMulti.Correct {
		t.Fatalf("multi exact set failed: %+v", adMulti)
	}
	adPartial := BuildAnswer(mqd, AnswerRequest{Values: []string{valsAB[0]}}, "quiz", now)
	if adPartial.Correct == nil || *adPartial.Correct {
		t.Fatalf("multi partial should be wrong: %+v", adPartial)
	}

	// Explain: committed snapshot, no client grading.
	exQD, _ := ParseQuestionData("explain", "call_e", map[string]any{"type": "check", "question": "Explain?", "correctAnswer": "committed words"}, now)
	exAD := BuildAnswer(exQD, AnswerRequest{Text: " my answer ", ReadingThinking: " rt "}, "explain", now)
	if exAD.Committed != "committed words" || exAD.Correct != nil || exAD.Text != "my answer" || exAD.ReadingThinking != "rt" || exAD.Explanation != nil {
		t.Fatalf("explain answer = %+v", exAD)
	}

	// Ask: ungraded, Other field.
	askQD, _ := ParseQuestionData("ask_user_question", "call_a", map[string]any{"question": "Pick?", "options": []any{map[string]any{"label": "A"}, map[string]any{"label": "B"}}}, now)
	askAD := BuildAnswer(askQD, AnswerRequest{Other: " mine "}, "ask_user_question", now)
	if askAD.Correct != nil || askAD.Committed != "" || askAD.Other != "mine" || askAD.Kind != "ask" {
		t.Fatalf("ask answer = %+v", askAD)
	}
}

func TestDismissedAnswerAndCompactModelJSON(t *testing.T) {
	now := time.UnixMilli(1700000000000).UTC()
	qd, _ := ParseQuestionData("quiz", "call_x", quizArgs(), now)
	correctPos := qd.CorrectIndices[0]
	correctValue := qd.Options[correctPos-1].Value
	conf := 90
	ad := BuildAnswer(qd, AnswerRequest{
		Values: []string{correctValue}, Thinking: "reason", ReadingThinking: "while reading",
		Confidence: &conf,
	}, "quiz", now)
	compact := CompactAnswerForModel(ad)
	if compact["kind"] != "quiz" || compact["correct"] != true || compact["confidence"] != 90 {
		t.Fatalf("compact = %#v", compact)
	}
	if _, ok := compact["questionText"]; ok {
		t.Fatal("leaked questionText")
	}
	rawJSON := CompactAnswerJSON(ad)
	for _, forbidden := range []string{"questionText", "explanation", "correctIndices", "committed", "correctAnswer", "Chain rule."} {
		if strings.Contains(rawJSON, forbidden) {
			t.Fatalf("compact JSON leaked %q: %s", forbidden, rawJSON)
		}
	}
	var parsed map[string]any
	if err := json.Unmarshal([]byte(rawJSON), &parsed); err != nil {
		t.Fatalf("compact JSON invalid: %v", err)
	}
	if parsed["thinking"] != "reason" || parsed["thinkingWhileReading"] != "while reading" {
		t.Fatalf("compact thinking = %s", rawJSON)
	}
	answers := parsed["answers"].([]any)
	answer := answers[0].(map[string]any)
	if answer["letter"] == nil || answer["index"].(float64) != float64(correctPos) || answer["label"] != qd.Options[correctPos-1].Label {
		t.Fatalf("compact answer = %#v", answer)
	}

	// IDK compact has no correct/confidence and answers absent.
	adDK := BuildAnswer(qd, AnswerRequest{DontKnow: true}, "quiz", now)
	dk := CompactAnswerForModel(adDK)
	if dk["dontKnow"] != true {
		t.Fatalf("dk compact = %#v", dk)
	}
	if _, ok := dk["correct"]; ok {
		t.Fatal("dontKnow leaked correct")
	}
	if _, ok := dk["confidence"]; ok {
		t.Fatal("dontKnow leaked confidence")
	}

	// Dismissal compact is only kind + dismissed.
	dismissed := DismissedAnswer("quiz", "Q?", now)
	dc := CompactAnswerForModel(dismissed)
	if len(dc) != 2 || dc["kind"] != "quiz" || dc["dismissed"] != true {
		t.Fatalf("dismissed compact = %#v", dc)
	}

	// Ask compact keeps other/text and no verdict.
	askQD, _ := ParseQuestionData("ask_user_question", "call_a", map[string]any{"question": "Pick?"}, now)
	askAD := BuildAnswer(askQD, AnswerRequest{Text: " free ", Other: " o ", Thinking: " t "}, "ask_user_question", now)
	ac := CompactAnswerForModel(askAD)
	if ac["text"] != "free" || ac["other"] != "o" || ac["thinking"] != "t" {
		t.Fatalf("ask compact = %#v", ac)
	}
	if _, ok := ac["correct"]; ok {
		t.Fatal("ask leaked correct")
	}
	if _, ok := ac["questionText"]; ok {
		t.Fatal("ask leaked questionText")
	}
}

func TestNewAnswerResultShape(t *testing.T) {
	now := time.UnixMilli(1700000000123).UTC()
	qd, _ := ParseQuestionData("quiz", "call_x", quizArgs(), now)
	ad := BuildAnswer(qd, AnswerRequest{Values: []string{qd.Options[0].Value}}, "quiz", now)
	msg := NewAnswerResult("call_x", "quiz", ad, now)
	if msg.Role != domain.RoleToolResult || msg.ToolCallID != "call_x" || msg.ToolName != "quiz" || msg.IsError || msg.Timestamp != now.UnixMilli() {
		t.Fatalf("answer message = %+v", msg)
	}
	if !strings.HasPrefix(msg.ID, "msg_") {
		t.Fatalf("id = %q", msg.ID)
	}
	var content []map[string]any
	if err := json.Unmarshal(msg.Content, &content); err != nil || len(content) != 1 || content[0]["type"] != "text" {
		t.Fatalf("content = %s", msg.Content)
	}
	if content[0]["text"] != CompactAnswerJSON(ad) {
		t.Fatalf("content text not compact JSON: %s", content[0]["text"])
	}
	var details QuestionAnswerData
	if err := json.Unmarshal(msg.Details, &details); err != nil {
		t.Fatalf("details = %s: %v", msg.Details, err)
	}
	if details.QuestionText != qd.Question || details.Kind != "quiz" {
		t.Fatalf("details = %+v", details)
	}
}

func TestQuestionNeedsReveal(t *testing.T) {
	cases := []struct {
		tool  string
		input map[string]any
		phase string
		want  bool
	}{
		{"quiz", map[string]any{"type": "check"}, "teach", true},
		{"quiz", map[string]any{"type": `"check"`}, "teach", true},
		{"explain", map[string]any{"type": "check"}, "teach", true},
		{"quiz", map[string]any{}, "teach", true},
		{"quiz", map[string]any{"type": "predict"}, "teach", false},
		{"explain", map[string]any{"type": "predict"}, "teach", false},
		{"quiz", map[string]any{"type": "check"}, "plan", false},
		{"explain", map[string]any{"type": "check"}, "probe", false},
		{"probe", map[string]any{"type": "check"}, "teach", false},
		{"recall", map[string]any{"type": "check"}, "teach", false},
		{"ask_user_question", map[string]any{"type": "check"}, "teach", false},
	}
	for _, tc := range cases {
		if got := QuestionNeedsReveal(tc.tool, tc.input, tc.phase); got != tc.want {
			t.Errorf("QuestionNeedsReveal(%q,%v,%q) = %v, want %v", tc.tool, tc.input, tc.phase, got, tc.want)
		}
	}
}

func TestBuildAnswerWithClientSnapshot(t *testing.T) {
	now := time.UnixMilli(1700000000000).UTC()
	qd, err := ParseQuestionData("quiz", "call_x", quizArgs(), now)
	if err != nil {
		t.Fatal(err)
	}
	// Client displays reversed options and supplies its own snapshot/order.
	reversed := []QuestionOption{qd.Options[2], qd.Options[1], qd.Options[0]}
	order := map[string]int{}
	for i := range reversed {
		order[string(rune('A'+i))] = 3 - i
	}
	correctValue := qd.Options[qd.CorrectIndices[0]-1].Value
	ad := BuildAnswerWithSnapshot(qd, AnswerRequest{Values: []string{correctValue}}, AnswerSnapshot{
		DisplayOptions: reversed, OptionOrder: order,
	}, "quiz", now)
	if ad.Correct == nil || !*ad.Correct {
		t.Fatalf("snapshot grading failed: %+v", ad)
	}
	if len(ad.Options) != 3 || ad.Options[0].Label != reversed[0].Label {
		t.Fatalf("snapshot options not recorded: %+v", ad.Options)
	}
	// Answer index must be the client's display index.
	wantIndex := 0
	for i, o := range reversed {
		if o.Value == correctValue {
			wantIndex = i + 1
		}
	}
	if len(ad.Answers) != 1 || ad.Answers[0].Index != wantIndex {
		t.Fatalf("answer index = %+v, want %d", ad.Answers, wantIndex)
	}
	// Compact answer uses snapshot optionOrder for displayed letter.
	compact := CompactAnswerForModel(ad)
	answers := compact["answers"].([]map[string]any)
	if answers[0]["letter"] == nil {
		t.Fatalf("snapshot letter missing: %#v", answers[0])
	}
}

func TestClientQuestionJSONOmitsHiddenFields(t *testing.T) {
	now := time.UnixMilli(1700000000000).UTC()
	qd, err := ParseQuestionData("quiz", "call_x", quizArgs(), now)
	if err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(qd.ToClientQuestion())
	if err != nil {
		t.Fatal(err)
	}
	for _, forbidden := range []string{"correctIndices", "explanation", "correctAnswer", "Chain rule."} {
		if strings.Contains(string(b), forbidden) {
			t.Fatalf("client question leaked %q: %s", forbidden, b)
		}
	}
}
