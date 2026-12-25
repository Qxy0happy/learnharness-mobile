package agent

import (
	"cmp"
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/Qxy0happy/learnharness-mobile/internal/domain"
	"github.com/Qxy0happy/learnharness-mobile/internal/msgs"
)

// Question kinds and modes.
const (
	KindQuiz    = "quiz"
	KindAsk     = "ask"
	KindExplain = "explain"

	ModeSingleSelect = "single-select"
	ModeMultiSelect  = "multi-select"
	ModeText         = "text"

	QuestionTypePredict = "predict"
	QuestionTypeCheck   = "check"
)

// QuestionOption is one normalized authored/display option.
type QuestionOption struct {
	Label       string `json:"label"`
	Value       string `json:"value"`
	Description string `json:"description,omitempty"`
}

// OptionInput is one raw option used by authoring validation.
type OptionInput struct {
	Label       string
	Value       string
	Description string
}

// QuestionData is the canonical dock-side question payload built from a valid
// tool call. Hidden fields (CorrectIndices, CommittedAnswer, Explanation) must
// never be projected to the learner before submission.
type QuestionData struct {
	ID              string           `json:"id"`
	Kind            string           `json:"kind"`
	QuestionType    string           `json:"questionType,omitempty"`
	Question        string           `json:"question"`
	Context         string           `json:"context,omitempty"`
	Mode            string           `json:"mode"`
	Options         []QuestionOption `json:"options"`
	OptionOrder     map[string]int   `json:"optionOrder,omitempty"`
	CorrectIndices  []int            `json:"correctIndices,omitempty"`
	CommittedAnswer string           `json:"committedAnswer,omitempty"`
	Explanation     string           `json:"explanation,omitempty"`
	CreatedAt       string           `json:"createdAt"`
}

// ClientQuestion is the pre-submission projection: no correctness, committed
// answer, or explanation.
type ClientQuestion struct {
	ID       string           `json:"id"`
	Kind     string           `json:"kind"`
	Question string           `json:"question"`
	Context  string           `json:"context,omitempty"`
	Mode     string           `json:"mode"`
	Options  []QuestionOption `json:"options"`
}

// ToClientQuestion strips hidden-until-submit fields.
func (q QuestionData) ToClientQuestion() ClientQuestion {
	return ClientQuestion{
		ID:       q.ID,
		Kind:     q.Kind,
		Question: q.Question,
		Context:  q.Context,
		Mode:     q.Mode,
		Options:  q.Options,
	}
}

// ToolQuestionKind maps any of the five question tool names to its dock kind.
func ToolQuestionKind(tool string) string {
	switch tool {
	case "quiz", "probe":
		return KindQuiz
	case "explain", "recall":
		return KindExplain
	default:
		return KindAsk
	}
}

// OptionProblems validates normalized options: non-empty labels and distinct
// resolved values. It returns all problems plus the resolved keys.
func OptionProblems(options []OptionInput) (problems []string, keys []string) {
	seen := map[string]bool{}
	for i, option := range options {
		label := strings.TrimSpace(option.Label)
		if label == "" {
			problems = append(problems, fmt.Sprintf("options[%d].label is empty — every option needs a label.", i))
			continue
		}
		key := strings.TrimSpace(option.Value)
		if key == "" {
			key = label
		}
		if seen[key] {
			problems = append(problems, fmt.Sprintf("Two options resolve to the same value %q — options must be distinct.", key))
		}
		seen[key] = true
		keys = append(keys, key)
	}
	return problems, keys
}

// AskOptionProblems validates ask options (ungraded: option sanity only).
func AskOptionProblems(options []OptionInput) []string {
	problems, _ := OptionProblems(options)
	return problems
}

// CoerceCorrectAnswer mirrors desktop coerceCorrectAnswer: exact option keys
// are preserved (labels may contain punctuation), while copied quotes/colons
// are stripped for membership matching. JSON-stringified arrays are decoded.
func CoerceCorrectAnswer(correctAnswer any, optionValues []string) []string {
	contains := func(v string) bool {
		return slices.Contains(optionValues, v)
	}
	clean := func(value string) string {
		trimmed := strings.TrimSpace(value)
		if contains(trimmed) {
			return trimmed
		}
		return StripModelValueDebris(value)
	}
	toString := func(v any) string {
		switch x := v.(type) {
		case string:
			return x
		case nil:
			return ""
		default:
			return fmt.Sprint(x)
		}
	}
	switch v := correctAnswer.(type) {
	case nil:
		return nil
	case []string:
		out := make([]string, len(v))
		for i, item := range v {
			out[i] = clean(item)
		}
		return out
	case []any:
		out := make([]string, len(v))
		for i, item := range v {
			out[i] = clean(toString(item))
		}
		return out
	case string:
		trimmed := strings.TrimSpace(v)
		if contains(trimmed) {
			return []string{trimmed}
		}
		if strings.HasPrefix(trimmed, "[") && strings.HasSuffix(trimmed, "]") {
			var parsed []any
			dec := json.NewDecoder(strings.NewReader(trimmed))
			dec.UseNumber()
			if err := dec.Decode(&parsed); err == nil {
				out := make([]string, len(parsed))
				for i, item := range parsed {
					out[i] = clean(toString(normalizeJSONNumber(item)))
				}
				return out
			}
		}
		return []string{clean(v)}
	default:
		return []string{clean(toString(v))}
	}
}

// QuizInputProblems is the full quiz authoring contract: option sanity plus a
// gradeable correctAnswer membership/multi-select rule.
func QuizInputProblems(options []OptionInput, correctAnswer any, multiSelect bool) []string {
	problems, keys := OptionProblems(options)
	entries := CoerceCorrectAnswer(correctAnswer, keys)
	unique := make([]string, 0, len(entries))
	seen := map[string]bool{}
	hasEmpty := false
	for _, v := range entries {
		if v == "" {
			hasEmpty = true
		}
		if !seen[v] {
			seen[v] = true
			unique = append(unique, v)
		}
	}
	if len(unique) == 0 || hasEmpty {
		problems = append(problems, "correctAnswer is required — provide the value (or label) of the correct option(s).")
		return problems
	}
	for _, v := range unique {
		if !slices.Contains(keys, v) {
			quoted := make([]string, len(keys))
			for i, k := range keys {
				quoted[i] = fmt.Sprintf("%q", k)
			}
			problems = append(problems, fmt.Sprintf("correctAnswer %q does not match any option value. Valid values: %s. Copy the exact value (or label) of the intended option — never a paraphrase or slug.", v, strings.Join(quoted, ", ")))
		}
	}
	if len(unique) > 1 && !multiSelect {
		problems = append(problems, fmt.Sprintf("correctAnswer lists %d values but multiSelect is not true — a single-select question with several correct answers can never be answered correctly. Set multiSelect: true, or make exactly one option correct.", len(unique)))
	}
	return problems
}

// ExplainInputProblems validates the explain commitment.
func ExplainInputProblems(correctAnswer string) []string {
	if strings.TrimSpace(correctAnswer) == "" {
		return []string{"correctAnswer is required — commit to the full correct answer BEFORE posing the question."}
	}
	return nil
}

// ResolveCorrect resolves authored correctAnswer value(s) to 1-based display
// indices against the shuffled/display options.
func ResolveCorrect(correctAnswer any, options []QuestionOption) ([]int, string) {
	if correctAnswer == nil {
		return nil, "correctAnswer is required"
	}
	values := make([]string, len(options))
	for i, o := range options {
		values[i] = o.Value
	}
	arr := CoerceCorrectAnswer(correctAnswer, values)
	if len(arr) == 0 {
		return nil, "correctAnswer is required"
	}
	byValue := make(map[string]int, len(options))
	for i, o := range options {
		byValue[o.Value] = i + 1
	}
	var indices []int
	seen := map[int]bool{}
	for _, raw := range arr {
		v := strings.TrimSpace(raw)
		idx, ok := byValue[v]
		if !ok {
			known := make([]string, len(options))
			for i, o := range options {
				known[i] = fmt.Sprintf("%q", o.Value)
			}
			return nil, fmt.Sprintf("correctAnswer %q does not match any option value (%s)", v, strings.Join(known, ", "))
		}
		if !seen[idx] {
			seen[idx] = true
			indices = append(indices, idx)
		}
	}
	slices.Sort(indices)
	return indices, ""
}

// IsCorrect is an exact-set comparison: same length and identical sorted
// indices. No partial credit.
func IsCorrect(selectedIndices, correctIndices []int) bool {
	if len(selectedIndices) != len(correctIndices) {
		return false
	}
	a := slices.Clone(selectedIndices)
	b := slices.Clone(correctIndices)
	slices.Sort(a)
	slices.Sort(b)
	return slices.Equal(a, b)
}

// SeededRandom mirrors desktop seededRandom(seed): FNV-1a 32-bit seeded
// mulberry32, used for hydration-stable per-tool-call option shuffles.
func SeededRandom(seed string) func() float64 {
	var h uint32 = 2166136261
	for _, r := range utf16Units(seed) {
		h ^= uint32(r)
		h *= 16777619
	}
	a := h
	return func() float64 {
		a += 0x6d2b79f5
		t := imul(a^(a>>15), 1|a)
		t = (t + imul(t^(t>>7), 61|t)) ^ t
		return float64(t^(t>>14)) / 4294967296.0
	}
}

func utf16Units(s string) []uint16 {
	out := make([]uint16, 0, len(s))
	for _, r := range s {
		if r <= 0xffff {
			out = append(out, uint16(r))
		} else {
			r -= 0x10000
			out = append(out, uint16(0xd800+(r>>10)), uint16(0xdc00+(r&0x3ff)))
		}
	}
	return out
}

func imul(a, b uint32) uint32 {
	return uint32(uint64(a) * uint64(b))
}

// ShuffleOptions returns a Fisher-Yates permutation of options.
func ShuffleOptions(options []QuestionOption, rand func() float64) []QuestionOption {
	out := slices.Clone(options)
	for i := len(out) - 1; i > 0; i-- {
		j := int(math.Floor(rand() * float64(i+1)))
		out[i], out[j] = out[j], out[i]
	}
	return out
}

const optionLetters = "ABCDEFGHIJKLMNOPQRSTUVWXYZ"

// OptionLetterAt returns the displayed letter for a 1-based display index.
func OptionLetterAt(displayIndex int) string {
	if displayIndex < 1 || displayIndex > len(optionLetters) {
		return ""
	}
	return string(optionLetters[displayIndex-1])
}

// DisplayedOptionLetter returns the letter only when the order map contains it.
func DisplayedOptionLetter(order map[string]int, displayIndex int) string {
	letter := OptionLetterAt(displayIndex)
	if letter == "" || order == nil {
		return ""
	}
	if _, ok := order[letter]; ok {
		return letter
	}
	return ""
}

// NormalizeOptions normalizes raw options (array or JSON-encoded string) with
// trim, default value from label, and description trimming. Empty-label entries
// are dropped; duplicate resolved values return an error.
func NormalizeOptions(raw any) ([]QuestionOption, error) {
	options, err := normalizeWithPositions(raw)
	if err != nil {
		return nil, err
	}
	out := make([]QuestionOption, len(options))
	for i, o := range options {
		out[i] = o.option
	}
	return out, nil
}

type positionedOption struct {
	option   QuestionOption
	position int
}

func rawOptionList(raw any) []any {
	switch v := raw.(type) {
	case string:
		parsed := parseOptionsIfString(v)
		if arr, ok := parsed.([]any); ok {
			return arr
		}
		return nil
	case []any:
		return v
	case []QuestionOption:
		out := make([]any, len(v))
		for i, o := range v {
			out[i] = map[string]any{"label": o.Label, "value": o.Value, "description": o.Description}
		}
		return out
	case []map[string]any:
		out := make([]any, len(v))
		for i, o := range v {
			out[i] = o
		}
		return out
	default:
		return nil
	}
}

func normalizeWithPositions(raw any) ([]positionedOption, error) {
	list := rawOptionList(raw)
	seen := map[string]bool{}
	out := make([]positionedOption, 0, len(list))
	for i, item := range list {
		m, _ := item.(map[string]any)
		var label, value, desc string
		if m != nil {
			label, _ = m["label"].(string)
			value, _ = m["value"].(string)
			desc, _ = m["description"].(string)
		}
		label = strings.TrimSpace(label)
		if label == "" {
			continue
		}
		value = strings.TrimSpace(value)
		if value == "" {
			value = label
		}
		if seen[value] {
			return nil, fmt.Errorf("duplicate option value %q", value)
		}
		seen[value] = true
		opt := QuestionOption{Label: label, Value: value}
		if d := strings.TrimSpace(desc); d != "" {
			opt.Description = d
		}
		out = append(out, positionedOption{option: opt, position: i + 1})
	}
	return out, nil
}

// QuestionDisplayOptions normalizes options, deterministically shuffles quiz
// options by toolCallId, and emits optionOrder for single-select 2..26-option
// questions (letter -> 1-based authored position).
func QuestionDisplayOptions(raw any, kind string, multi bool, toolCallID string) ([]QuestionOption, map[string]int, error) {
	authored, err := normalizeWithPositions(raw)
	if err != nil {
		return nil, nil, err
	}
	options := make([]QuestionOption, len(authored))
	for i, a := range authored {
		options[i] = a.option
	}
	displayed := options
	if kind == KindQuiz {
		displayed = ShuffleOptions(options, SeededRandom(toolCallID))
	}
	if kind == KindExplain || multi || len(displayed) == 0 || len(displayed) > len(optionLetters) {
		return displayed, nil, nil
	}
	positions := make(map[string]int, len(authored))
	for _, a := range authored {
		positions[a.option.Value] = a.position
	}
	order := make(map[string]int, len(displayed))
	for i, opt := range displayed {
		order[OptionLetterAt(i+1)] = positions[opt.Value]
	}
	return displayed, order, nil
}

// QuestionParseError carries the validation problems that made a persisted
// question call malformed/unparseable.
type QuestionParseError struct {
	Problems []string
}

func (e *QuestionParseError) Error() string {
	return strings.Join(e.Problems, "\n")
}

func displaySchemaForQuestion(tool string) *Schema {
	switch tool {
	case "quiz", "probe":
		return quizDisplayInputSchema()
	case "explain", "recall":
		return explainDisplayInputSchema()
	case "ask_user_question":
		return askInputSchema()
	default:
		return nil
	}
}

// ParseQuestionArguments mirrors desktop parseQuestionInput: heal, boundary
// convert/clean, then run the shared authoring refinements. It returns the
// cleaned display arguments and every problem.
func ParseQuestionArguments(tool string, raw map[string]any) (map[string]any, []string) {
	schema := displaySchemaForQuestion(tool)
	if schema == nil {
		return nil, []string{fmt.Sprintf("unknown question tool %q", tool)}
	}
	prepared := prepareArguments(tool, raw, schema)
	cleaned, structural := NormalizeArguments(schema, prepared)
	problems := slices.Clone(structural)
	if len(problems) > 0 {
		return cleaned, problems
	}
	problems = append(problems, questionToolProblems(tool, cleaned)...)
	return cleaned, problems
}

// questionToolProblems runs the semantic authoring checks shared by display
// parsing and live tool-call validation.
func questionToolProblems(tool string, cleaned map[string]any) []string {
	switch {
	case tool == "quiz" || tool == "probe":
		options := optionsFromArgs(cleaned["options"])
		multi, _ := cleaned["multiSelect"].(bool)
		return QuizInputProblems(options, cleaned["correctAnswer"], multi)
	case tool == "explain" || tool == "recall":
		correct, _ := cleaned["correctAnswer"].(string)
		return ExplainInputProblems(correct)
	case tool == "ask_user_question":
		if rawOpts, ok := cleaned["options"]; ok {
			return AskOptionProblems(optionsFromArgs(rawOpts))
		}
	}
	return nil
}

func optionsFromArgs(raw any) []OptionInput {
	if opts, err := NormalizeOptions(raw); err == nil {
		out := make([]OptionInput, len(opts))
		for i, o := range opts {
			out[i] = OptionInput{Label: o.Label, Value: o.Value, Description: o.Description}
		}
		return out
	}
	// Duplicates/empty labels need to surface as problems; build raw inputs.
	list := rawOptionList(raw)
	out := make([]OptionInput, 0, len(list))
	for _, item := range list {
		m, _ := item.(map[string]any)
		if m == nil {
			out = append(out, OptionInput{})
			continue
		}
		label, _ := m["label"].(string)
		value, _ := m["value"].(string)
		desc, _ := m["description"].(string)
		out = append(out, OptionInput{Label: label, Value: value, Description: desc})
	}
	return out
}

// ParseQuestionData parses raw tool arguments into canonical QuestionData.
// It returns an error (with problems) when the call is not display-parseable.
func ParseQuestionData(tool, toolCallID string, raw map[string]any, now time.Time) (QuestionData, error) {
	cleaned, problems := ParseQuestionArguments(tool, raw)
	if len(problems) > 0 {
		return QuestionData{}, &QuestionParseError{Problems: problems}
	}
	kind := ToolQuestionKind(tool)
	question, _ := cleaned["question"].(string)
	context, _ := cleaned["details"].(string)
	multi, _ := cleaned["multiSelect"].(bool)

	qd := &QuestionData{
		ID:        toolCallID,
		Kind:      kind,
		Question:  question,
		Context:   context,
		Mode:      ModeText,
		Options:   []QuestionOption{},
		CreatedAt: isoTime(now),
	}
	switch kind {
	case KindQuiz:
		if multi {
			qd.Mode = ModeMultiSelect
		} else {
			qd.Mode = ModeSingleSelect
		}
		options, order, err := QuestionDisplayOptions(cleaned["options"], KindQuiz, multi, toolCallID)
		if err != nil {
			return QuestionData{}, &QuestionParseError{Problems: []string{err.Error()}}
		}
		qd.Options = options
		qd.OptionOrder = order
		qd.QuestionType = NormalizeQuizType(cleaned["type"])
		indices, errText := ResolveCorrect(cleaned["correctAnswer"], options)
		if errText != "" {
			return QuestionData{}, &QuestionParseError{Problems: []string{errText}}
		}
		qd.CorrectIndices = indices
		qd.Explanation, _ = cleaned["explanation"].(string)
	case KindExplain:
		qd.Mode = ModeText
		qd.CommittedAnswer, _ = cleaned["correctAnswer"].(string)
	case KindAsk:
		if rawOpts, ok := cleaned["options"]; ok && len(rawOptionList(rawOpts)) > 0 {
			if multi {
				qd.Mode = ModeMultiSelect
			} else {
				qd.Mode = ModeSingleSelect
			}
			options, order, err := QuestionDisplayOptions(rawOpts, KindAsk, multi, toolCallID)
			if err != nil {
				return QuestionData{}, &QuestionParseError{Problems: []string{err.Error()}}
			}
			qd.Options = options
			qd.OptionOrder = order
		}
	}
	return *qd, nil
}

// QuestionNeedsReveal is the reveal gate: teach-phase quiz/explain checks start
// collapsed behind the reveal; predictions never collapse; probe/plan/ask are
// always open.
func QuestionNeedsReveal(tool string, rawInput map[string]any, phase string) bool {
	if (tool != "quiz" && tool != "explain") || phase != "teach" {
		return false
	}
	var rawType any
	if rawInput != nil {
		rawType = rawInput["type"]
	}
	return NormalizeQuizType(rawType) != QuestionTypePredict
}

// AnswerRequest is a learner's structured submission.
type AnswerRequest struct {
	DontKnow        bool
	Values          []string
	Other           string
	Text            string
	Thinking        string
	ReadingThinking string
	Confidence      *int
}

// AnswerSnapshot optionally carries the client's displayed options/order snapshot.
type AnswerSnapshot struct {
	DisplayOptions []QuestionOption
	OptionOrder    map[string]int
}

// OptionAnswer is one selected option in display order.
type OptionAnswer struct {
	Label string `json:"label"`
	Value string `json:"value"`
	Index int    `json:"index"`
}

// OptionSnapshot is one answered option-list entry ({index, label}).
type OptionSnapshot struct {
	Index int    `json:"index"`
	Label string `json:"label"`
}

// QuestionAnswerData is the full desktop-shaped learner answer stored as the
// answer toolResult's details.
type QuestionAnswerData struct {
	Kind            string           `json:"kind"`
	Tool            string           `json:"tool,omitempty"`
	QuestionType    string           `json:"questionType,omitempty"`
	QuestionText    string           `json:"questionText"`
	Options         []OptionSnapshot `json:"options,omitempty"`
	OptionOrder     map[string]int   `json:"optionOrder,omitempty"`
	DontKnow        bool             `json:"dontKnow"`
	Answers         []OptionAnswer   `json:"answers"`
	Other           string           `json:"other,omitempty"`
	Text            string           `json:"text,omitempty"`
	Thinking        string           `json:"thinking,omitempty"`
	Note            string           `json:"note,omitempty"`
	ReadingThinking string           `json:"readingThinking,omitempty"`
	Confidence      *int             `json:"confidence,omitempty"`
	Correct         *bool            `json:"correct,omitempty"`
	CorrectIndices  []int            `json:"correctIndices,omitempty"`
	Committed       string           `json:"committed,omitempty"`
	Explanation     *string          `json:"explanation,omitempty"`
	Dismissed       bool             `json:"dismissed,omitzero"`
	AnsweredAt      string           `json:"answeredAt"`
}

// BuildAnswer constructs the full QuestionAnswerData from canonical question
// data and a learner request.
func BuildAnswer(qd QuestionData, req AnswerRequest, tool string, now time.Time) QuestionAnswerData {
	return BuildAnswerWithSnapshot(qd, req, AnswerSnapshot{}, tool, now)
}

// BuildAnswerWithSnapshot builds an answer against the client's displayed
// option/order snapshot when supplied (empty snapshot falls back to qd).
func BuildAnswerWithSnapshot(qd QuestionData, req AnswerRequest, snapshot AnswerSnapshot, tool string, now time.Time) QuestionAnswerData {
	displayOptions := qd.Options
	if len(snapshot.DisplayOptions) > 0 {
		displayOptions = snapshot.DisplayOptions
	}
	optionOrder := qd.OptionOrder
	if snapshot.OptionOrder != nil {
		optionOrder = snapshot.OptionOrder
	}
	correctIndices := qd.CorrectIndices
	if len(snapshot.DisplayOptions) > 0 && len(qd.CorrectIndices) > 0 {
		// Remap correct display indices by option value when client snapshot order differs.
		byValue := make(map[string]int, len(displayOptions))
		for i, o := range displayOptions {
			byValue[o.Value] = i + 1
		}
		remapped := make([]int, 0, len(qd.CorrectIndices))
		okAll := true
		for _, idx := range qd.CorrectIndices {
			if idx < 1 || idx > len(qd.Options) {
				okAll = false
				break
			}
			pos, ok := byValue[qd.Options[idx-1].Value]
			if !ok {
				okAll = false
				break
			}
			remapped = append(remapped, pos)
		}
		if okAll {
			correctIndices = remapped
		}
	}

	ad := QuestionAnswerData{
		Kind:         qd.Kind,
		Tool:         tool,
		QuestionType: qd.QuestionType,
		QuestionText: qd.Question,
		Options:      make([]OptionSnapshot, len(displayOptions)),
		Answers:      []OptionAnswer{},
		DontKnow:     req.DontKnow,
		AnsweredAt:   isoTime(now),
	}
	for i, o := range displayOptions {
		ad.Options[i] = OptionSnapshot{Index: i + 1, Label: o.Label}
	}
	if len(optionOrder) > 0 {
		ad.OptionOrder = maps.Clone(optionOrder)
	}
	if len(req.Values) > 0 {
		byValue := make(map[string]OptionAnswer, len(displayOptions))
		for i, o := range displayOptions {
			byValue[o.Value] = OptionAnswer{Label: o.Label, Value: o.Value, Index: i + 1}
		}
		for _, v := range req.Values {
			if opt, ok := byValue[v]; ok {
				ad.Answers = append(ad.Answers, opt)
			}
		}
		slices.SortFunc(ad.Answers, func(a, b OptionAnswer) int { return cmp.Compare(a.Index, b.Index) })
	}
	if other := strings.TrimSpace(req.Other); other != "" {
		ad.Other = other
	}
	if text := strings.TrimSpace(req.Text); text != "" {
		ad.Text = text
	}
	if thinking := strings.TrimSpace(req.Thinking); thinking != "" {
		ad.Thinking = thinking
	}
	if rt := strings.TrimSpace(req.ReadingThinking); rt != "" {
		ad.ReadingThinking = rt
	}

	switch qd.Kind {
	case KindQuiz:
		ad.CorrectIndices = slices.Clone(correctIndices)
		explanation := qd.Explanation
		ad.Explanation = &explanation
		selected := make([]int, len(ad.Answers))
		for i, a := range ad.Answers {
			selected[i] = a.Index
		}
		correct := false
		if !ad.DontKnow {
			correct = IsCorrect(selected, correctIndices)
		}
		ad.Correct = &correct
		if !ad.DontKnow && req.Confidence != nil {
			c := int(math.Round(float64(*req.Confidence)))
			c = max(0, min(100, c))
			ad.Confidence = &c
		}
	case KindExplain:
		ad.Committed = qd.CommittedAnswer
	}
	return ad
}

// DismissedAnswer constructs the minimal dismissal answer record.
func DismissedAnswer(kind, questionText string, now time.Time) QuestionAnswerData {
	return QuestionAnswerData{
		Kind:         kind,
		QuestionText: questionText,
		DontKnow:     false,
		Answers:      []OptionAnswer{},
		Dismissed:    true,
		AnsweredAt:   isoTime(now),
	}
}

type compactAnswer struct {
	Kind                 string                `json:"kind"`
	DontKnow             bool                  `json:"dontKnow,omitzero"`
	OptionOrder          map[string]int        `json:"optionOrder,omitempty"`
	Answers              []compactAnswerOption `json:"answers,omitempty"`
	Text                 string                `json:"text,omitempty"`
	Other                string                `json:"other,omitempty"`
	Correct              *bool                 `json:"correct,omitempty"`
	Confidence           *int                  `json:"confidence,omitempty"`
	Thinking             string                `json:"thinking,omitempty"`
	ThinkingWhileReading string                `json:"thinkingWhileReading,omitempty"`
	Dismissed            bool                  `json:"dismissed,omitzero"`
}

type compactAnswerOption struct {
	Index  int    `json:"index"`
	Label  string `json:"label"`
	Letter string `json:"letter,omitempty"`
}

func compactStruct(ad QuestionAnswerData) compactAnswer {
	if ad.Dismissed {
		return compactAnswer{Kind: ad.Kind, Dismissed: true}
	}
	out := compactAnswer{Kind: ad.Kind}
	if ad.DontKnow {
		out.DontKnow = true
	}
	if len(ad.OptionOrder) > 0 {
		out.OptionOrder = ad.OptionOrder
	}
	if len(ad.Answers) > 0 {
		out.Answers = make([]compactAnswerOption, len(ad.Answers))
		for i, a := range ad.Answers {
			out.Answers[i] = compactAnswerOption{
				Index:  a.Index,
				Label:  a.Label,
				Letter: DisplayedOptionLetter(ad.OptionOrder, a.Index),
			}
		}
	}
	if ad.Text != "" {
		out.Text = ad.Text
	}
	if ad.Other != "" {
		out.Other = ad.Other
	}
	if ad.Correct != nil && !ad.DontKnow {
		c := *ad.Correct
		out.Correct = &c
	}
	if ad.Confidence != nil {
		c := *ad.Confidence
		out.Confidence = &c
	}
	thinking := ad.Thinking
	if thinking == "" {
		thinking = ad.Note
	}
	if thinking != "" {
		out.Thinking = thinking
	}
	if ad.ReadingThinking != "" {
		out.ThinkingWhileReading = ad.ReadingThinking
	}
	return out
}

// CompactAnswerForModel returns the model-visible learner-added data only.
// Hidden fields (question text, options, explanation, committed answer,
// correctIndices) are never present.
func CompactAnswerForModel(ad QuestionAnswerData) map[string]any {
	if ad.Dismissed {
		return map[string]any{"kind": ad.Kind, "dismissed": true}
	}
	out := map[string]any{"kind": ad.Kind}
	if ad.DontKnow {
		out["dontKnow"] = true
	}
	if len(ad.OptionOrder) > 0 {
		out["optionOrder"] = maps.Clone(ad.OptionOrder)
	}
	if len(ad.Answers) > 0 {
		answers := make([]map[string]any, len(ad.Answers))
		for i, a := range ad.Answers {
			item := map[string]any{"index": a.Index, "label": a.Label}
			if letter := DisplayedOptionLetter(ad.OptionOrder, a.Index); letter != "" {
				item["letter"] = letter
			}
			answers[i] = item
		}
		out["answers"] = answers
	}
	if ad.Text != "" {
		out["text"] = ad.Text
	}
	if ad.Other != "" {
		out["other"] = ad.Other
	}
	if ad.Correct != nil && !ad.DontKnow {
		out["correct"] = *ad.Correct
	}
	if ad.Confidence != nil {
		out["confidence"] = *ad.Confidence
	}
	thinking := ad.Thinking
	if thinking == "" {
		thinking = ad.Note
	}
	if thinking != "" {
		out["thinking"] = thinking
	}
	if ad.ReadingThinking != "" {
		out["thinkingWhileReading"] = ad.ReadingThinking
	}
	return out
}

// CompactAnswerJSON returns the exact JSON text stored in an answer
// toolResult's content text block.
func CompactAnswerJSON(ad QuestionAnswerData) string {
	return string(msgs.Raw(compactStruct(ad)))
}

// NewAnswerResult constructs the learner answer's native toolResult message:
// model content is compact answer JSON; details is the full answer.
func NewAnswerResult(toolCallID, toolName string, answer QuestionAnswerData, now time.Time) domain.LhMessage {
	content := msgs.Raw([]map[string]any{{"type": "text", "text": CompactAnswerJSON(answer)}})
	return domain.LhMessage{
		ID:         NewMessageID(now),
		Role:       domain.RoleToolResult,
		ToolCallID: toolCallID,
		ToolName:   toolName,
		Content:    content,
		Details:    msgs.Raw(answer),
		IsError:    false,
		Timestamp:  nowMilli(now),
	}
}

// QuestionToolNames reports whether a tool name is one of the five question tools.
func IsQuestionTool(tool string) bool {
	switch tool {
	case "quiz", "probe", "ask_user_question", "explain", "recall":
		return true
	default:
		return false
	}
}

// NodeIDProblem validates a teacher quiz/explain nodeId against the live plan
// tree, returning the exact agent-readable problem or "".
func NodeIDProblem(nodeID string, tree *domain.PlanTree) string {
	var known []string
	if tree != nil {
		known = make([]string, 0, len(tree.Nodes))
		for _, n := range tree.Nodes {
			known = append(known, n.ID)
		}
	}
	if slices.ContainsFunc(known, func(id string) bool { return id == nodeID }) {
		return ""
	}
	if len(known) > 0 {
		shown := known
		if len(shown) > 5 {
			shown = shown[:5]
		}
		list := strings.Join(shown, ", ")
		if len(known) > 5 {
			list += ", …"
		}
		return fmt.Sprintf("nodeId %q matches no node in this session's plan map. Copy one of your plan_init slugs exactly (%s).", nodeID, list)
	}
	return "No plan map exists yet — call plan_init before posing quizzes."
}
