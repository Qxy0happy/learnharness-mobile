package transcript

import (
	"bytes"
	"encoding/json"
	"maps"
	"strings"

	"github.com/Qxy0happy/learnharness-mobile/internal/agent"
	"github.com/Qxy0happy/learnharness-mobile/internal/domain"
)

type callOccurrence struct {
	messageIndex int
	contentIndex int
	toolCallID   string
}

// occurrenceCounters resolves every tool call to its stable OccurrenceKey:
// the plain toolCallId when unique, or the composite
// [messageId, contentIndex, toolCallId] when ids collide in the record.
type occurrenceCounters struct {
	keys map[callOccurrence]string
}

func newOccurrenceCounters(messages []domain.LhMessage) *occurrenceCounters {
	counts := make(map[string]int)
	for mi := range messages {
		m := messages[mi]
		if m.Role != domain.RoleAssistant || strings.HasPrefix(m.ID, "c_") {
			continue
		}
		for _, call := range agent.ToolCallsOfMessage(m) {
			if call.ID != "" {
				counts[call.ID]++
			}
		}
	}
	keys := make(map[callOccurrence]string)
	for mi := range messages {
		m := messages[mi]
		if m.Role != domain.RoleAssistant {
			continue
		}
		for _, call := range agent.ToolCallsOfMessage(m) {
			occ := callOccurrence{messageIndex: mi, contentIndex: call.ContentIndex, toolCallID: call.ID}
			keys[occ] = makeOccurrenceKey(m.ID, call.ContentIndex, call.ID, counts[call.ID])
		}
	}
	return &occurrenceCounters{keys: keys}
}

func (c *occurrenceCounters) key(messageIndex, contentIndex int, toolCallID string) string {
	if k, ok := c.keys[callOccurrence{messageIndex: messageIndex, contentIndex: contentIndex, toolCallID: toolCallID}]; ok {
		return k
	}
	return makeOccurrenceKey("", contentIndex, toolCallID, 0)
}

func makeOccurrenceKey(messageID string, contentIndex int, toolCallID string, count int) string {
	if toolCallID != "" && count <= 1 {
		return toolCallID
	}
	encoded, err := json.Marshal([]any{messageID, contentIndex, toolCallID})
	if err != nil {
		return toolCallID
	}
	return string(encoded)
}

// pairToolResults pairs each toolResult with the most recent unanswered call
// carrying the same toolCallId, matching desktop's newest-first healing so
// records with reused call ids keep each answer on its own occurrence.
func pairToolResults(messages []domain.LhMessage) map[callOccurrence]*domain.LhMessage {
	type waitingCall struct {
		occ callOccurrence
		id  string
	}
	pairs := make(map[callOccurrence]*domain.LhMessage)
	var waiting []waitingCall
	for mi := range messages {
		m := messages[mi]
		switch m.Role {
		case domain.RoleAssistant:
			for _, call := range agent.ToolCallsOfMessage(m) {
				waiting = append(waiting, waitingCall{
					occ: callOccurrence{messageIndex: mi, contentIndex: call.ContentIndex, toolCallID: call.ID},
					id:  call.ID,
				})
			}
		case domain.RoleToolResult:
			for i := len(waiting) - 1; i >= 0; i-- {
				if waiting[i].id != m.ToolCallID {
					continue
				}
				pairs[waiting[i].occ] = &messages[mi]
				waiting = append(waiting[:i], waiting[i+1:]...)
				break
			}
		}
	}
	return pairs
}

func newestPendingCalls(messages []domain.LhMessage) ([]agent.QuestionCall, int) {
	newestAssistant := -1
	for i := len(messages) - 1; i >= 0; i-- {
		if messages[i].Role == domain.RoleAssistant {
			newestAssistant = i
			break
		}
	}
	if newestAssistant < 0 {
		return nil, -1
	}
	return agent.PendingQuestions(messages), newestAssistant
}

func buildQuestionCard(toolName, toolCallID, messageID, occurrenceKey string, args map[string]any, phase string, pending bool, answer *agent.QuestionAnswerData) (domain.QuestionCard, bool) {
	cleaned, problems := agent.ParseQuestionArguments(toolName, args)
	if len(problems) > 0 {
		return domain.QuestionCard{}, false
	}
	kind := agent.ToolQuestionKind(toolName)
	multi, _ := cleaned["multiSelect"].(bool)
	options, ok := authoredOptions(kind, cleaned)
	if !ok {
		return domain.QuestionCard{}, false
	}
	question, _ := cleaned["question"].(string)
	contextText, _ := cleaned["details"].(string)
	nodeID := strings.TrimSpace(stringArgument(args, "nodeId"))
	questionType := ""
	if kind == agent.KindQuiz {
		questionType = agent.NormalizeQuizType(args["type"])
	}
	card := domain.QuestionCard{
		ToolCallID:     toolCallID,
		MessageID:      messageID,
		OccurrenceKey:  occurrenceKey,
		Tool:           toolName,
		Kind:           kind,
		QuestionType:   questionType,
		Question:       question,
		Context:        contextText,
		Mode:           questionMode(kind, multi, len(options)),
		MultiSelect:    multi,
		Options:        options,
		NodeID:         nodeID,
		Phase:          phase,
		RevealRequired: agent.QuestionNeedsReveal(toolName, args, phase),
		Pending:        pending,
	}
	if pending || answer == nil {
		return card, true
	}
	card.Answer = buildAnswerView(*answer)
	switch kind {
	case agent.KindQuiz:
		card.Explanation, _ = cleaned["explanation"].(string)
		card.CorrectValues = correctValues(cleaned["correctAnswer"], options)
	case agent.KindExplain:
		card.CommittedAnswer, _ = cleaned["correctAnswer"].(string)
	}
	return card, true
}

func authoredOptions(kind string, cleaned map[string]any) ([]domain.QuestionOption, bool) {
	if kind == agent.KindExplain {
		return []domain.QuestionOption{}, true
	}
	raw, present := cleaned["options"]
	if !present || raw == nil {
		if kind == agent.KindAsk {
			return []domain.QuestionOption{}, true
		}
		return nil, false
	}
	opts, err := agent.NormalizeOptions(raw)
	if err != nil {
		return nil, false
	}
	out := make([]domain.QuestionOption, len(opts))
	for i, option := range opts {
		out[i] = domain.QuestionOption{Label: option.Label, Value: option.Value, Description: option.Description}
	}
	return out, true
}

func questionMode(kind string, multi bool, optionCount int) string {
	switch kind {
	case agent.KindQuiz:
		if multi {
			return agent.ModeMultiSelect
		}
		return agent.ModeSingleSelect
	case agent.KindAsk:
		if optionCount > 0 {
			if multi {
				return agent.ModeMultiSelect
			}
			return agent.ModeSingleSelect
		}
		return agent.ModeText
	default:
		return agent.ModeText
	}
}

func correctValues(correctAnswer any, options []domain.QuestionOption) []string {
	agentOptions := make([]agent.QuestionOption, len(options))
	for i, option := range options {
		agentOptions[i] = agent.QuestionOption{Label: option.Label, Value: option.Value, Description: option.Description}
	}
	indices, problem := agent.ResolveCorrect(correctAnswer, agentOptions)
	if problem != "" {
		return nil
	}
	values := make([]string, 0, len(indices))
	for _, index := range indices {
		if index >= 1 && index <= len(options) {
			values = append(values, options[index-1].Value)
		}
	}
	return values
}

func parseAnswerData(raw json.RawMessage) (*agent.QuestionAnswerData, bool) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) || bytes.Equal(trimmed, []byte(`""`)) {
		return nil, false
	}
	var answer agent.QuestionAnswerData
	if err := json.Unmarshal(trimmed, &answer); err != nil {
		var encoded string
		if json.Unmarshal(trimmed, &encoded) != nil || json.Unmarshal([]byte(encoded), &answer) != nil {
			return nil, false
		}
	}
	if answer.AnsweredAt == "" && answer.Kind == "" && !answer.Dismissed {
		return nil, false
	}
	return &answer, true
}

func buildAnswerView(answer agent.QuestionAnswerData) *domain.QuestionAnswerView {
	selectedValues := make([]string, 0, len(answer.Answers))
	selected := make([]domain.AnsweredOption, 0, len(answer.Answers))
	for _, item := range answer.Answers {
		value := item.Value
		if value == "" {
			value = item.Label
		}
		selectedValues = append(selectedValues, value)
		selected = append(selected, domain.AnsweredOption{Label: item.Label, Value: item.Value, Index: item.Index})
	}
	options := make([]domain.AnsweredOption, 0, len(answer.Options))
	for _, item := range answer.Options {
		options = append(options, domain.AnsweredOption{Label: item.Label, Index: item.Index})
	}
	thinking := answer.Thinking
	if thinking == "" {
		thinking = answer.Note
	}
	view := &domain.QuestionAnswerView{
		SelectedValues:  selectedValues,
		Selected:        selected,
		Options:         options,
		OptionOrder:     maps.Clone(answer.OptionOrder),
		DontKnow:        answer.DontKnow,
		Other:           answer.Other,
		Text:            answer.Text,
		Thinking:        thinking,
		ReadingThinking: answer.ReadingThinking,
		Dismissed:       answer.Dismissed,
		AnsweredAt:      answer.AnsweredAt,
	}
	if answer.Confidence != nil {
		view.Confidence = new(*answer.Confidence)
	}
	if answer.Correct != nil {
		view.Correct = new(*answer.Correct)
	}
	return view
}
