package agent

import (
	"encoding/json"
	"slices"
	"strings"

	"github.com/Qxy0happy/learnharness-mobile/internal/domain"
	"github.com/Qxy0happy/learnharness-mobile/internal/msgs"
)

// Question call statuses.
const (
	StatusStreaming  = "streaming"
	StatusAnswerable = "answerable"
	StatusMalformed  = "malformed"
	StatusFailed     = "failed"
)

// QuestionCall is one unresolved question tool call in the newest assistant
// message, with its display-parse status.
type QuestionCall struct {
	ToolCallID   string         `json:"toolCallId"`
	Tool         string         `json:"tool"`
	Input        map[string]any `json:"input"`
	MessageID    string         `json:"messageId"`
	ContentIndex int            `json:"contentIndex"`
	Status       string         `json:"status"`
}

// ToolCallBlock is one decoded native toolCall content block.
type ToolCallBlock struct {
	ID             string
	Name           string
	Arguments      map[string]any
	ArgumentsRaw   json.RawMessage
	ArgumentsError bool
	ArgumentsOK    bool
	ContentIndex   int
}

type rawContentBlock struct {
	Type           string          `json:"type"`
	Text           string          `json:"text"`
	ID             string          `json:"id"`
	Name           string          `json:"name"`
	Arguments      json.RawMessage `json:"arguments"`
	ArgumentsError json.RawMessage `json:"argumentsError"`
}

func decodeContentBlocks(raw json.RawMessage) []rawContentBlock {
	if len(raw) == 0 {
		return nil
	}
	var blocks []rawContentBlock
	if err := json.Unmarshal(raw, &blocks); err != nil {
		return nil
	}
	return blocks
}

func argumentErrorTruthy(raw json.RawMessage) bool {
	if len(raw) == 0 {
		return false
	}
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" || trimmed == "false" || trimmed == `""` {
		return false
	}
	return true
}

func decodeToolArguments(raw json.RawMessage) (map[string]any, bool) {
	if len(raw) == 0 {
		return map[string]any{}, true
	}
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return map[string]any{}, true
	}
	var args map[string]any
	dec := json.NewDecoder(strings.NewReader(trimmed))
	dec.UseNumber()
	if err := dec.Decode(&args); err != nil {
		return nil, false
	}
	if args == nil {
		args = map[string]any{}
	}
	return normalizeJSONNumbersMap(args), true
}

func normalizeJSONNumbersMap(m map[string]any) map[string]any {
	for k, v := range m {
		switch x := v.(type) {
		case json.Number:
			if f, err := x.Float64(); err == nil {
				m[k] = f
			} else {
				m[k] = x.String()
			}
		default:
			if x != nil {
				m[k] = normalizeJSONNumber(x)
			}
		}
	}
	return m
}

// ToolCallsOfMessage decodes an assistant message's toolCall blocks in
// content order.
func ToolCallsOfMessage(msg domain.LhMessage) []ToolCallBlock {
	if msg.Role != domain.RoleAssistant {
		return nil
	}
	blocks := decodeContentBlocks(msg.Content)
	var out []ToolCallBlock
	for i, b := range blocks {
		if b.Type != "toolCall" {
			continue
		}
		args, ok := decodeToolArguments(b.Arguments)
		out = append(out, ToolCallBlock{
			ID:             b.ID,
			Name:           b.Name,
			Arguments:      args,
			ArgumentsRaw:   b.Arguments,
			ArgumentsError: argumentErrorTruthy(b.ArgumentsError),
			ArgumentsOK:    ok,
			ContentIndex:   i,
		})
	}
	return out
}

func resultIDsAfter(messages []domain.LhMessage, index int) map[string]bool {
	out := map[string]bool{}
	for i := index + 1; i < len(messages); i++ {
		if messages[i].Role == domain.RoleToolResult {
			out[messages[i].ToolCallID] = true
		}
	}
	return out
}

// AnsweredCallIDs returns every toolResult toolCallId in the transcript.
func AnsweredCallIDs(messages []domain.LhMessage) map[string]bool {
	out := map[string]bool{}
	for _, m := range messages {
		if m.Role == domain.RoleToolResult {
			out[m.ToolCallID] = true
		}
	}
	return out
}

// IsQuestionCallAnswered reports whether any toolResult already answers the
// given call id.
func IsQuestionCallAnswered(messages []domain.LhMessage, toolCallID string) bool {
	for _, m := range messages {
		if m.Role == domain.RoleToolResult && m.ToolCallID == toolCallID {
			return true
		}
	}
	return false
}

// QuestionCallsOf scans the newest assistant message only and returns every
// unanswered question tool call in content order with its status. Older
// messages are never revived.
func QuestionCallsOf(messages []domain.LhMessage) []QuestionCall {
	for mi := len(messages) - 1; mi >= 0; mi-- {
		assistant := messages[mi]
		if assistant.Role != domain.RoleAssistant {
			continue
		}
		answered := resultIDsAfter(messages, mi)
		blocks := decodeContentBlocks(assistant.Content)
		var calls []QuestionCall
		for ci, b := range blocks {
			if b.Type != "toolCall" || !IsQuestionTool(b.Name) || answered[b.ID] {
				continue
			}
			args, argsOK := decodeToolArguments(b.Arguments)
			status := StatusAnswerable
			switch {
			case assistant.StopReason == "error" || assistant.StopReason == "aborted":
				status = StatusFailed
			case assistant.StopReason == "pending":
				status = StatusStreaming
			case assistant.StopReason == "length" || argumentErrorTruthy(b.ArgumentsError) || !argsOK:
				status = StatusMalformed
			default:
				if _, problems := ParseQuestionArguments(b.Name, args); len(problems) > 0 {
					status = StatusMalformed
				}
			}
			calls = append(calls, QuestionCall{
				ToolCallID:   b.ID,
				Tool:         b.Name,
				Input:        args,
				MessageID:    assistant.ID,
				ContentIndex: ci,
				Status:       status,
			})
		}
		return calls
	}
	return nil
}

// PendingQuestions returns all answerable sibling calls in call order.
func PendingQuestions(messages []domain.LhMessage) []QuestionCall {
	var out []QuestionCall
	for _, call := range QuestionCallsOf(messages) {
		if call.Status == StatusAnswerable {
			out = append(out, call)
		}
	}
	return out
}

// DanglingQuestionOf returns the first answerable pending question call.
func DanglingQuestionOf(messages []domain.LhMessage) (QuestionCall, bool) {
	for _, call := range QuestionCallsOf(messages) {
		if call.Status == StatusAnswerable {
			return call, true
		}
	}
	return QuestionCall{}, false
}

// MatchPendingQuestion finds an answerable call by toolCallId. Already
// answered or unknown ids return false (once-only/unknown rejection).
func MatchPendingQuestion(messages []domain.LhMessage, toolCallID string) (QuestionCall, bool) {
	if IsQuestionCallAnswered(messages, toolCallID) {
		return QuestionCall{}, false
	}
	for _, call := range QuestionCallsOf(messages) {
		if call.Status == StatusAnswerable && call.ToolCallID == toolCallID {
			return call, true
		}
	}
	return QuestionCall{}, false
}

// HasUnresolvedQuestion reports whether the newest assistant message carries
// any unresolved question call of ANY status (including malformed/failed).
func HasUnresolvedQuestion(messages []domain.LhMessage) bool {
	return len(QuestionCallsOf(messages)) > 0
}

// MalformedQuestionsOf returns the malformed calls in the newest assistant.
func MalformedQuestionsOf(messages []domain.LhMessage) []QuestionCall {
	var out []QuestionCall
	for _, call := range QuestionCallsOf(messages) {
		if call.Status == StatusMalformed {
			out = append(out, call)
		}
	}
	return out
}

// detailsNotOK reports whether details explicitly carries ok:false.
func detailsNotOK(details any) bool {
	switch d := details.(type) {
	case nil:
		return false
	case ProbeDoneResult:
		return !d.OK
	case *ProbeDoneResult:
		return d != nil && !d.OK
	case json.RawMessage:
		return rawDetailsNotOK(d)
	case string:
		return rawDetailsNotOK(json.RawMessage(d))
	case map[string]any:
		if v, ok := d["ok"]; ok {
			if b, isBool := v.(bool); isBool {
				return !b
			}
		}
		return false
	default:
		b, err := json.Marshal(d)
		if err != nil {
			return false
		}
		return rawDetailsNotOK(b)
	}
}

func rawDetailsNotOK(raw json.RawMessage) bool {
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		return false
	}
	if v, ok := m["ok"]; ok {
		if b, isBool := v.(bool); isBool {
			return !b
		}
	}
	return false
}

// ProbeDoneResultIDs returns the message ids of clean probe_done results:
// matched to a probe_done call from a non-failed assistant, not an error
// result, and details.ok !== false.
func ProbeDoneResultIDs(messages []domain.LhMessage) map[string]bool {
	calls := map[string]bool{}
	results := map[string]bool{}
	for _, m := range messages {
		switch m.Role {
		case domain.RoleAssistant:
			if m.StopReason == "error" || m.StopReason == "aborted" {
				continue
			}
			for _, call := range ToolCallsOfMessage(m) {
				if call.Name == "probe_done" {
					calls[call.ID] = true
				}
			}
		case domain.RoleToolResult:
			if m.ToolName != "probe_done" || !calls[m.ToolCallID] || m.IsError {
				continue
			}
			if detailsNotOK(json.RawMessage(m.Details)) {
				continue
			}
			results[m.ID] = true
		}
	}
	return results
}

// HasProbeDone reports whether a clean probe_done conclusion exists.
func HasProbeDone(messages []domain.LhMessage) bool {
	return len(ProbeDoneResultIDs(messages)) > 0
}

// ProbeDoneResult is the probe_done tool output shape.
type ProbeDoneResult struct {
	OK    bool   `json:"ok"`
	Error string `json:"error,omitempty"`
}

// ValidateProbeDone applies probe_done's refusal semantics against the live
// transcript.
func ValidateProbeDone(messages []domain.LhMessage) ProbeDoneResult {
	if HasUnresolvedQuestion(messages) {
		return ProbeDoneResult{OK: false, Error: ProbeDoneOpenQuestionError}
	}
	if HasProbeDone(messages) {
		return ProbeDoneResult{OK: false, Error: ProbeDoneAlreadyConcludedError}
	}
	return ProbeDoneResult{OK: true}
}

// ExecuteProbeDone maps ValidateProbeDone to the desktop tool result: clean
// ack text with details {ok:true}, or JSON refusal with details ok:false.
func ExecuteProbeDone(messages []domain.LhMessage) ToolResult {
	res := ValidateProbeDone(messages)
	if !res.OK {
		content := msgs.Raw(struct {
			OK    bool   `json:"ok"`
			Error string `json:"error,omitempty"`
		}{OK: false, Error: res.Error})
		return ToolResult{
			Content: []ResultContent{{Type: "text", Text: string(content)}},
			Details: map[string]any{"ok": false, "error": res.Error},
		}
	}
	return ToolResult{
		Content: []ResultContent{{Type: "text", Text: PROBE_DONE_ACK_TEXT}},
		Details: map[string]any{"ok": true},
	}
}

// CleanProbeDoneResult reports whether a probe_done result stops the turn:
// !isError and details.ok !== false.
func CleanProbeDoneResult(result ToolResult) bool {
	return !result.IsError && !detailsNotOK(result.Details)
}

// CleanQuestionResult reports whether a question pose result is a clean
// terminating placeholder.
func CleanQuestionResult(result ToolResult) bool {
	return !result.IsError
}

// CleanProblemResult reports whether a practice problem pose succeeded.
func CleanProblemResult(result ToolResult) bool {
	return !result.IsError
}

// Phase constants for the probe → plan → teach fold.
const (
	PhaseProbe = "probe"
	PhasePlan  = "plan"
	PhaseTeach = "teach"
)

func taggedTeachCall(call ToolCallBlock) bool {
	if call.Name != "quiz" && call.Name != "explain" {
		return false
	}
	if call.Arguments == nil {
		return false
	}
	nodeID, ok := call.Arguments["nodeId"].(string)
	return ok && nodeID != ""
}

// PhaseAt derives the phase at an inclusive message index (-1 = last).
func PhaseAt(messages []domain.LhMessage, upToIndex int) string {
	if len(messages) == 0 {
		return PhaseProbe
	}
	last := upToIndex
	if last < 0 || last >= len(messages) {
		last = len(messages) - 1
	}
	phase := PhaseProbe
	concluded := ProbeDoneResultIDs(messages[:last+1])
	for i := 0; i <= last; i++ {
		m := messages[i]
		switch m.Role {
		case domain.RoleToolResult:
			if phase == PhaseProbe && concluded[m.ID] {
				phase = PhasePlan
			}
		case domain.RoleAssistant:
			if phase != PhasePlan {
				continue
			}
			for _, call := range ToolCallsOfMessage(m) {
				if taggedTeachCall(call) {
					phase = PhaseTeach
					break
				}
			}
		}
	}
	return phase
}

// Phase derives the phase after the full transcript.
func Phase(messages []domain.LhMessage) string { return PhaseAt(messages, -1) }

// PhaseTimeline returns the phase at every message index in one forward fold.
func PhaseTimeline(messages []domain.LhMessage) []string {
	out := make([]string, len(messages))
	for i := range messages {
		out[i] = PhaseAt(messages, i)
	}
	return out
}

// PlanStatuses is the call-derived plan position: current node and visited
// nodes. Empty Current means null/no tagged call yet.
type PlanStatuses struct {
	Current string   `json:"current,omitempty"`
	Visited []string `json:"visited,omitempty"`
}

// IsVisited reports whether a node is in the visited set.
func (s PlanStatuses) IsVisited(nodeID string) bool {
	return slices.Contains(s.Visited, nodeID)
}

// NodeStatus maps a node id to current/visited/upcoming; current wins over
// visited (revisit a→b→a).
func (s PlanStatuses) NodeStatus(nodeID string) string {
	if s.Current != "" && s.Current == nodeID {
		return "current"
	}
	if s.IsVisited(nodeID) {
		return "visited"
	}
	return "upcoming"
}

// DerivedPlanStatuses derives plan statuses from tagged quiz/explain CALLS
// only (any call state); results and grading feed nothing.
func DerivedPlanStatuses(tree *domain.PlanTree, messages []domain.LhMessage) PlanStatuses {
	if tree == nil || len(tree.Nodes) == 0 {
		return PlanStatuses{}
	}
	known := make(map[string]bool, len(tree.Nodes))
	for _, n := range tree.Nodes {
		known[n.ID] = true
	}
	var runs []string
	for _, m := range messages {
		if m.Role != domain.RoleAssistant {
			continue
		}
		for _, call := range ToolCallsOfMessage(m) {
			if call.Name != "quiz" && call.Name != "explain" || call.Arguments == nil {
				continue
			}
			nodeID, ok := call.Arguments["nodeId"].(string)
			if !ok || nodeID == "" || !known[nodeID] {
				continue
			}
			if len(runs) == 0 || runs[len(runs)-1] != nodeID {
				runs = append(runs, nodeID)
			}
		}
	}
	if len(runs) == 0 {
		return PlanStatuses{}
	}
	current := runs[len(runs)-1]
	visitedSet := map[string]bool{}
	var visited []string
	for _, id := range runs[:len(runs)-1] {
		if !visitedSet[id] {
			visitedSet[id] = true
			visited = append(visited, id)
		}
	}
	return PlanStatuses{Current: current, Visited: visited}
}
