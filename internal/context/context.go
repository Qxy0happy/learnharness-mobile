// Package context projects the persisted chat record onto the single
// model-facing seam: provider-neutral wire messages with app-only metadata
// stripped, markers flattened, the active compaction cut applied, dangling
// tool calls repaired, and retry/continuation classification helpers.
package context

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/Qxy0happy/learnharness-mobile/internal/domain"
)

// InterruptedText is the synthetic result content for unanswered tool calls
// from completed assistant generations.
const InterruptedText = "The question was interrupted — the learner never answered; continue without holding a result for it."

// WireBlock is one provider-neutral content block preserving the native
// text/thinking/toolCall/image shapes.
type WireBlock struct {
	Type              string          `json:"type"`
	Text              string          `json:"text,omitempty"`
	Thinking          string          `json:"thinking,omitempty"`
	ThinkingSignature string          `json:"thinkingSignature,omitempty"`
	ID                string          `json:"id,omitempty"`
	Name              string          `json:"name,omitempty"`
	Arguments         json.RawMessage `json:"arguments,omitempty"`
	Data              string          `json:"data,omitempty"`
	MimeType          string          `json:"mimeType,omitempty"`
}

// WireMessage is one native-shaped model-facing message with app-only keys
// (id, cliContextWindow, cliContextUsed, lhQuestions, lhQuestionOccurrence,
// attachmentIds) stripped.
type WireMessage struct {
	Role         string          `json:"role"`
	Content      []WireBlock     `json:"content,omitempty"`
	ToolCallID   string          `json:"toolCallId,omitempty"`
	ToolName     string          `json:"toolName,omitempty"`
	IsError      bool            `json:"isError,omitzero"`
	Details      json.RawMessage `json:"details,omitempty"`
	Timestamp    int64           `json:"timestamp,omitempty"`
	API          string          `json:"api,omitempty"`
	Provider     string          `json:"provider,omitempty"`
	Model        string          `json:"model,omitempty"`
	Usage        json.RawMessage `json:"usage,omitempty"`
	StopReason   string          `json:"stopReason,omitempty"`
	ErrorMessage string          `json:"errorMessage,omitempty"`
}

type activeMarker struct {
	index       int
	marker      domain.LhMessage
	firstKeptID string
}

type compactionDetailsProbe struct {
	FirstKeptMessageID *string `json:"firstKeptMessageId"`
}

// activeCompactionOf returns the newest compaction marker carrying a string
// firstKeptMessageId.
func activeCompactionOf(messages []domain.LhMessage) (activeMarker, bool) {
	for i := len(messages) - 1; i >= 0; i-- {
		m := messages[i]
		if m.Role != domain.RoleCustom || m.CustomType != domain.MarkerCompaction {
			continue
		}
		var probe compactionDetailsProbe
		if len(bytes.TrimSpace(m.Details)) == 0 || json.Unmarshal(m.Details, &probe) != nil || probe.FirstKeptMessageID == nil {
			continue
		}
		return activeMarker{index: i, marker: m, firstKeptID: *probe.FirstKeptMessageID}, true
	}
	return activeMarker{}, false
}

func keptIndexFor(messages []domain.LhMessage, id string) int {
	for i := range messages {
		if messages[i].ID == id {
			return i
		}
	}
	return -1
}

func markerContent(m domain.LhMessage) string {
	trimmed := bytes.TrimSpace(m.Content)
	if len(trimmed) == 0 {
		return ""
	}
	var text string
	if err := json.Unmarshal(trimmed, &text); err != nil {
		return ""
	}
	return text
}

func blocksFromRaw(raw json.RawMessage) []WireBlock {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return nil
	}
	if trimmed[0] == '"' {
		var text string
		if err := json.Unmarshal(trimmed, &text); err == nil {
			return []WireBlock{{Type: "text", Text: text}}
		}
		return nil
	}
	if trimmed[0] != '[' {
		return nil
	}
	var items []json.RawMessage
	if err := json.Unmarshal(trimmed, &items); err != nil {
		return nil
	}
	out := make([]WireBlock, 0, len(items))
	for _, item := range items {
		it := bytes.TrimSpace(item)
		if len(it) == 0 {
			continue
		}
		if it[0] == '"' {
			var text string
			if err := json.Unmarshal(it, &text); err == nil {
				out = append(out, WireBlock{Type: "text", Text: text})
			}
			continue
		}
		var block WireBlock
		if err := json.Unmarshal(it, &block); err != nil {
			continue
		}
		out = append(out, block)
	}
	return out
}

func expandUserContent(raw json.RawMessage) []WireBlock {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) > 0 && trimmed[0] == '"' {
		var text string
		if err := json.Unmarshal(trimmed, &text); err == nil {
			return []WireBlock{{Type: "text", Text: ExpandCitationsForModel(text)}}
		}
	}
	blocks := blocksFromRaw(raw)
	for i := range blocks {
		if blocks[i].Type == "text" {
			blocks[i].Text = ExpandCitationsForModel(blocks[i].Text)
		}
	}
	return blocks
}

func convertMessage(m domain.LhMessage) WireMessage {
	wire := WireMessage{
		Role:         m.Role,
		ToolCallID:   m.ToolCallID,
		ToolName:     m.ToolName,
		IsError:      m.IsError,
		Details:      m.Details,
		Timestamp:    m.Timestamp,
		API:          m.API,
		Provider:     m.Provider,
		Model:        m.Model,
		Usage:        m.Usage,
		StopReason:   m.StopReason,
		ErrorMessage: m.ErrorMessage,
	}
	if m.Role == domain.RoleUser {
		wire.Content = expandUserContent(m.Content)
	} else {
		wire.Content = blocksFromRaw(m.Content)
	}
	return wire
}

type submissionDetails struct {
	Images struct {
		Submission json.RawMessage `json:"submission"`
		Thinking   json.RawMessage `json:"thinking"`
	} `json:"images"`
}

func appendLabeledImages(blocks []WireBlock, label string, raw json.RawMessage) []WireBlock {
	images := blocksFromRaw(raw)
	var onlyImages []WireBlock
	for _, block := range images {
		if block.Type == "image" {
			onlyImages = append(onlyImages, block)
		}
	}
	if len(onlyImages) == 0 {
		return blocks
	}
	blocks = append(blocks, WireBlock{Type: "text", Text: label})
	return append(blocks, onlyImages...)
}

func flattenMarker(m domain.LhMessage, content string) []WireBlock {
	if m.CustomType == domain.MarkerPluginProblemSubmit {
		blocks := []WireBlock{{Type: "text", Text: content}}
		var details submissionDetails
		if len(bytes.TrimSpace(m.Details)) > 0 && json.Unmarshal(m.Details, &details) == nil {
			blocks = appendLabeledImages(blocks, "Answer images:", details.Images.Submission)
			blocks = appendLabeledImages(blocks, "Question thinking images:", details.Images.Thinking)
		}
		return blocks
	}
	text := content
	if m.CustomType == domain.MarkerPracticeThinking || m.CustomType == domain.MarkerSideQuestion {
		text = ExpandCitationsForModel(text)
	}
	blocks := []WireBlock{{Type: "text", Text: text}}
	if m.CustomType == domain.MarkerPracticeThinking {
		var details struct {
			Images json.RawMessage `json:"images"`
		}
		if len(bytes.TrimSpace(m.Details)) > 0 && json.Unmarshal(m.Details, &details) == nil && len(details.Images) > 0 {
			blocks = append(blocks, blocksFromRaw(details.Images)...)
		}
	}
	return blocks
}

func toolCallsOf(blocks []WireBlock) []WireBlock {
	var calls []WireBlock
	for _, block := range blocks {
		if block.Type == "toolCall" {
			calls = append(calls, block)
		}
	}
	return calls
}

// ToModelMessages is the single model-facing projection of the record. It
// never mutates its input and never fails; unresolved cuts degrade to the
// full history.
func ToModelMessages(messages []domain.LhMessage) []WireMessage {
	active, hasActive := activeCompactionOf(messages)
	start := 0
	var head *WireMessage
	if hasActive {
		kept := keptIndexFor(messages, active.firstKeptID)
		if kept > 0 {
			start = kept
			head = &WireMessage{
				Role:      "user",
				Content:   []WireBlock{{Type: "text", Text: markerContent(active.marker)}},
				Timestamp: active.marker.Timestamp,
			}
		}
	}

	out := make([]WireMessage, 0, len(messages)+1)
	leadingSystem := len(messages) > 0 && messages[0].Role == "system"
	if leadingSystem {
		out = append(out, convertMessage(messages[0]))
	}
	if head != nil {
		out = append(out, *head)
	}
	loopStart := start
	if leadingSystem && loopStart < 1 {
		loopStart = 1
	}
	for i := loopStart; i < len(messages); i++ {
		m := messages[i]
		if m.Role == domain.RoleCustom {
			content := markerContent(m)
			if m.CustomType == domain.MarkerPlanBlock || m.CustomType == domain.MarkerProblemDismissed {
				continue
			}
			if m.CustomType == domain.MarkerSideQuestion && content == "" {
				continue
			}
			if m.CustomType == domain.MarkerCompaction && head != nil {
				continue
			}
			out = append(out, WireMessage{
				Role:      "user",
				Content:   flattenMarker(m, content),
				Timestamp: m.Timestamp,
			})
			continue
		}
		converted := convertMessage(m)
		out = append(out, converted)
		if m.Role != domain.RoleAssistant {
			continue
		}
		if m.StopReason == "error" || m.StopReason == "aborted" || m.StopReason == "interrupted" {
			continue
		}
		calls := toolCallsOf(converted.Content)
		if len(calls) == 0 {
			continue
		}
		answered := make(map[string]bool)
		for j := i + 1; j < len(messages); j++ {
			if messages[j].Role == domain.RoleToolResult {
				answered[messages[j].ToolCallID] = true
			}
		}
		for _, call := range calls {
			if answered[call.ID] {
				continue
			}
			out = append(out, WireMessage{
				Role:       domain.RoleToolResult,
				ToolCallID: call.ID,
				ToolName:   call.Name,
				Content:    []WireBlock{{Type: "text", Text: InterruptedText}},
				Timestamp:  m.Timestamp,
			})
		}
	}
	return out
}

// FilterMessages returns the messages whose ids are not in omitIDs.
func FilterMessages(messages []domain.LhMessage, omitIDs map[string]bool) []domain.LhMessage {
	out := make([]domain.LhMessage, 0, len(messages))
	for _, m := range messages {
		if omitIDs[m.ID] {
			continue
		}
		out = append(out, m)
	}
	return out
}

func detailsMap(raw json.RawMessage) (map[string]json.RawMessage, bool) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return nil, false
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(trimmed, &fields); err != nil || fields == nil {
		return nil, false
	}
	return fields, true
}

func detailsBool(raw json.RawMessage, key string) (bool, bool) {
	fields, ok := detailsMap(raw)
	if !ok {
		return false, false
	}
	value, ok := fields[key]
	if !ok {
		return false, false
	}
	var result bool
	if err := json.Unmarshal(value, &result); err != nil {
		return false, false
	}
	return result, true
}

func detailsString(raw json.RawMessage, key string) (string, bool) {
	fields, ok := detailsMap(raw)
	if !ok {
		return "", false
	}
	value, ok := fields[key]
	if !ok {
		return "", false
	}
	var result string
	if err := json.Unmarshal(value, &result); err != nil {
		return "", false
	}
	return result, true
}

func isNullJSON(raw json.RawMessage) bool {
	trimmed := bytes.TrimSpace(raw)
	return len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null"))
}

// FailedResponseAtEnd reports the assistant failure owning the ephemeral
// banner, skipping UI-only and neutral markers. Substantive later records
// resolve it.
func FailedResponseAtEnd(messages []domain.LhMessage) *domain.LhMessage {
	for i := len(messages) - 1; i >= 0; i-- {
		m := messages[i]
		if m.Role == domain.RoleCustom && (m.CustomType == domain.MarkerPlanBlock || m.CustomType == domain.MarkerCompaction || IsSideQuestionMarker(&m)) {
			continue
		}
		if m.Role == domain.RoleAssistant && (m.StopReason == "error" || m.StopReason == "aborted" || m.StopReason == "interrupted") {
			return &messages[i]
		}
		return nil
	}
	return nil
}

func failedTail(messages []domain.LhMessage) (ids map[string]bool, failures int, before *domain.LhMessage) {
	ids = make(map[string]bool)
	i := len(messages) - 1
	for ; i >= 0; i-- {
		m := messages[i]
		if m.Role == domain.RoleAssistant && (m.StopReason == "error" || m.StopReason == "aborted" || m.StopReason == "interrupted") {
			failures++
			if m.ID != "" {
				ids[m.ID] = true
			}
			continue
		}
		if m.Role == domain.RoleCustom && (m.CustomType == domain.MarkerPlanBlock || IsSideQuestionMarker(&m)) {
			continue
		}
		break
	}
	if i >= 0 {
		before = &messages[i]
	}
	return ids, failures, before
}

// EndsInFailedTurn reports whether the record ends in a failure with input
// that can be retried.
func EndsInFailedTurn(messages []domain.LhMessage) bool {
	_, failures, before := failedTail(messages)
	return failures > 0 && before != nil && before.Role != domain.RoleAssistant
}

// RetryOmissions returns the failed assistant ids omitted ONLY from the
// retry's temporary context; the saved record keeps every failed attempt.
func RetryOmissions(messages []domain.LhMessage) (map[string]bool, error) {
	ids, failures, before := failedTail(messages)
	if failures == 0 {
		if failure := FailedResponseAtEnd(messages); failure != nil {
			message := failure.ErrorMessage
			if message == "" {
				message = "An error occurred."
			}
			return nil, fmt.Errorf("%s\n\nThis response cannot be retried after compaction. Send a new message to continue.", message)
		}
		return nil, errors.New("retry input requires a failed turn to retry")
	}
	if before == nil || before.Role == domain.RoleAssistant {
		return nil, errors.New("retry input leaves no input to continue from")
	}
	return ids, nil
}

// CanRetry reports whether RetryOmissions accepts the record.
func CanRetry(messages []domain.LhMessage) bool {
	_, err := RetryOmissions(messages)
	return err == nil
}

// IsSideQuestionMarker reports whether m is a side-question marker (open or
// told).
func IsSideQuestionMarker(m *domain.LhMessage) bool {
	if m == nil || m.Role != domain.RoleCustom {
		return false
	}
	return m.CustomType == domain.MarkerSideQuestion || m.CustomType == domain.MarkerSideQuestionTold
}

// IsNeutralTailMarker reports whether m never changes what a trailing
// tool-result batch means.
func IsNeutralTailMarker(m *domain.LhMessage) bool {
	if m == nil || m.Role != domain.RoleCustom {
		return false
	}
	switch m.CustomType {
	case domain.MarkerSideQuestion, domain.MarkerSideQuestionTold, domain.MarkerCompaction, domain.MarkerPlanBlock:
		return true
	default:
		return false
	}
}

// TailIgnoringNeutralMarkers returns messages without trailing neutral
// markers.
func TailIgnoringNeutralMarkers(messages []domain.LhMessage) []domain.LhMessage {
	end := len(messages)
	for end > 0 && IsNeutralTailMarker(&messages[end-1]) {
		end--
	}
	return messages[:end]
}

// TrailingToolResultStart returns the first index of the trailing tool-result
// batch, or false when the record does not end in a toolResult.
func TrailingToolResultStart(messages []domain.LhMessage) (int, bool) {
	if len(messages) == 0 || messages[len(messages)-1].Role != domain.RoleToolResult {
		return -1, false
	}
	start := len(messages) - 1
	for start > 0 && (messages[start-1].Role == domain.RoleToolResult || IsNeutralTailMarker(&messages[start-1])) {
		start--
	}
	return start, true
}

func isDismissedResult(m *domain.LhMessage) bool {
	if m == nil || m.Role != domain.RoleToolResult {
		return false
	}
	if dismissed, ok := detailsBool(m.Details, "dismissed"); ok && dismissed {
		return true
	}
	if kind, ok := detailsString(m.Details, "kind"); ok && kind == "plugin-question-cancelled" {
		return true
	}
	return false
}

// EndsInDismissal reports whether the record's meaningful tail is a
// learner-dismissed question result.
func EndsInDismissal(messages []domain.LhMessage) bool {
	tail := TailIgnoringNeutralMarkers(messages)
	if len(tail) == 0 {
		return false
	}
	return isDismissedResult(&tail[len(tail)-1])
}

// EndsInQuestionRecovery reports whether the record pauses on a malformed
// question's recovery error result.
func EndsInQuestionRecovery(messages []domain.LhMessage) bool {
	tail := TailIgnoringNeutralMarkers(messages)
	if len(tail) == 0 {
		return false
	}
	last := &tail[len(tail)-1]
	if last.Role != domain.RoleToolResult || !last.IsError {
		return false
	}
	recovery, ok := detailsBool(last.Details, "questionRecovery")
	return ok && recovery
}

func detailsOKNotFalse(raw json.RawMessage) bool {
	ok, present := detailsBool(raw, "ok")
	return !present || ok
}

// ProbeDoneResultIds returns the message ids of clean probe_done results
// matching a non-failed assistant call.
func ProbeDoneResultIds(messages []domain.LhMessage) map[string]bool {
	calls := make(map[string]bool)
	results := make(map[string]bool)
	for _, m := range messages {
		switch m.Role {
		case domain.RoleAssistant:
			if m.StopReason == "error" || m.StopReason == "aborted" || m.StopReason == "interrupted" {
				continue
			}
			for _, block := range blocksFromRaw(m.Content) {
				if block.Type == "toolCall" && block.Name == "probe_done" {
					calls[block.ID] = true
				}
			}
		case domain.RoleToolResult:
			if m.ToolName == "probe_done" && calls[m.ToolCallID] && !m.IsError && detailsOKNotFalse(m.Details) && m.ID != "" {
				results[m.ID] = true
			}
		}
	}
	return results
}

// ProbeHandoffOwed reports whether a clean probe conclusion at the tail still
// owes the server's probe-to-teaching handoff.
func ProbeHandoffOwed(record []domain.LhMessage) bool {
	messages := TailIgnoringNeutralMarkers(record)
	start, ok := TrailingToolResultStart(messages)
	if !ok || start == 0 || messages[start-1].Role != domain.RoleAssistant {
		return false
	}
	concluded := ProbeDoneResultIds(messages[start-1:])
	if len(concluded) == 0 {
		return false
	}
	concludedAt := -1
	for i := len(messages) - 1; i >= start-1; i-- {
		if concluded[messages[i].ID] {
			concludedAt = i
			break
		}
	}
	if concludedAt == -1 {
		return false
	}
	for i := concludedAt + 1; i < len(messages); i++ {
		if nativeInputCause(&messages[i]) == causeLearner {
			return false
		}
	}
	return true
}

const (
	causeLearner        = "learner"
	causeAutomatic      = "automatic"
	causeNeutral        = "neutral"
	causeUnrecognizable = "unrecognizable"
)

func isQuestionTool(name string) bool {
	switch name {
	case "quiz", "probe", "ask_user_question", "explain", "recall":
		return true
	default:
		return false
	}
}

func nativeInputCause(m *domain.LhMessage) string {
	switch m.Role {
	case domain.RoleUser:
		return causeLearner
	case "system", domain.RoleAssistant:
		return causeNeutral
	case domain.RoleCustom:
		switch m.CustomType {
		case domain.MarkerProbeHandoff, domain.MarkerSubagentSteer, domain.MarkerSubagentAbort:
			return causeAutomatic
		case domain.MarkerPracticeThinking, domain.MarkerPluginProblemSubmit, domain.MarkerPracticeNext:
			return causeLearner
		case domain.MarkerGraphContext, domain.MarkerPlanBlock, domain.MarkerProblemDismissed,
			domain.MarkerCompaction, domain.MarkerSideQuestion, domain.MarkerSideQuestionTold:
			return causeNeutral
		default:
			return causeUnrecognizable
		}
	case domain.RoleToolResult:
		if kind, ok := detailsString(m.Details, "kind"); ok {
			if kind == "plugin-question-cancelled" {
				return causeNeutral
			}
			if kind == "plugin-question" {
				return causeUnrecognizable
			}
		}
		if m.IsError {
			if recovery, ok := detailsBool(m.Details, "questionRecovery"); ok && recovery {
				return causeLearner
			}
		}
		if !isQuestionTool(m.ToolName) || m.IsError || isNullJSON(m.Details) {
			return causeNeutral
		}
		if dismissed, ok := detailsBool(m.Details, "dismissed"); ok && dismissed {
			return causeNeutral
		}
		kind, _ := detailsString(m.Details, "kind")
		if kind != "quiz" && kind != "ask" && kind != "explain" {
			return causeUnrecognizable
		}
		if _, ok := detailsString(m.Details, "questionText"); !ok {
			return causeUnrecognizable
		}
		if _, ok := detailsBool(m.Details, "dontKnow"); !ok {
			return causeUnrecognizable
		}
		if _, ok := detailsString(m.Details, "answeredAt"); !ok {
			return causeUnrecognizable
		}
		answers, ok := detailsMap(m.Details)
		if !ok {
			return causeUnrecognizable
		}
		rawAnswers, ok := answers["answers"]
		if !ok || !bytes.HasPrefix(bytes.TrimSpace(rawAnswers), []byte("[")) {
			return causeUnrecognizable
		}
		return causeLearner
	default:
		return causeUnrecognizable
	}
}

// NeedsContinuation reports whether the record ends on an owned tool-result
// batch whose calls are all answered and that owes an automatic reaction.
func NeedsContinuation(record []domain.LhMessage) bool {
	messages := TailIgnoringNeutralMarkers(record)
	start, ok := TrailingToolResultStart(messages)
	if !ok {
		return false
	}
	if isDismissedResult(&messages[len(messages)-1]) || EndsInQuestionRecovery(messages) {
		return false
	}
	if start == 0 || messages[start-1].Role != domain.RoleAssistant {
		return false
	}
	owner := &messages[start-1]
	ownerBlocks := blocksFromRaw(owner.Content)
	if len(ownerBlocks) == 0 {
		return false
	}
	var results []*domain.LhMessage
	for i := start; i < len(messages); i++ {
		if messages[i].Role == domain.RoleToolResult {
			results = append(results, &messages[i])
		}
	}
	if ProbeHandoffOwed(messages) {
		return false
	}
	for _, result := range results {
		if !result.IsError && result.ToolName == "problem" && isNullJSON(result.Details) {
			return false
		}
	}
	answered := make(map[string]bool, len(results))
	for _, result := range results {
		answered[result.ToolCallID] = true
	}
	var calls []WireBlock
	for _, block := range ownerBlocks {
		if block.Type == "toolCall" && block.ID != "" {
			calls = append(calls, block)
		}
	}
	if len(calls) == 0 {
		return false
	}
	for _, call := range calls {
		if !answered[call.ID] {
			return false
		}
	}
	return true
}
