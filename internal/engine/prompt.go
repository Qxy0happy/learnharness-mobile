package engine

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"time"

	"github.com/Qxy0happy/learnharness-mobile/internal/agent"
	"github.com/Qxy0happy/learnharness-mobile/internal/context"
	"github.com/Qxy0happy/learnharness-mobile/internal/domain"
	"github.com/Qxy0happy/learnharness-mobile/internal/filesandbox"
	"github.com/Qxy0happy/learnharness-mobile/internal/msgs"
	"github.com/Qxy0happy/learnharness-mobile/internal/prompts"
	"github.com/Qxy0happy/learnharness-mobile/internal/providers"
)

// roleForRecord selects the agent kind for a Turn: Practice Sessions always use
// the Practitioner, Teaching Sessions use the Teacher once a clean probe_done
// exists, otherwise the Prober.
func roleForRecord(record *domain.ChatRecord) string {
	if record.EffectiveKind() == domain.KindPractice {
		return agent.KindPractice
	}
	if agent.HasProbeDone(record.Messages) {
		return agent.KindTeacher
	}
	return agent.KindProber
}

func promptAgentForRole(role string) prompts.Agent {
	switch role {
	case agent.KindPractice:
		return prompts.AgentPractice
	case agent.KindTeacher:
		return prompts.AgentTeacher
	default:
		return prompts.AgentProber
	}
}

// referencedAttachments returns the Session's attachment metadata referenced
// by learner messages (union of user-message attachmentIds), in first-reference
// order. Unreferenced imports are neither exposed to the sandbox nor listed in
// the prompt manifest.
func referencedAttachments(record *domain.ChatRecord) []domain.Attachment {
	seen := map[string]bool{}
	var order []string
	for _, m := range record.Messages {
		if m.Role != domain.RoleUser {
			continue
		}
		for _, id := range m.AttachmentIDs {
			if id == "" || seen[id] {
				continue
			}
			seen[id] = true
			order = append(order, id)
		}
	}
	byID := make(map[string]domain.Attachment, len(record.Attachments))
	for _, a := range record.Attachments {
		if _, exists := byID[a.ID]; !exists {
			byID[a.ID] = a
		}
	}
	out := make([]domain.Attachment, 0, len(order))
	for _, id := range order {
		if a, ok := byID[id]; ok {
			out = append(out, a)
		}
	}
	return out
}

// composeSystemPrompt builds the exact role prompt plus the referenced
// attachment manifest.
func composeSystemPrompt(role string, record *domain.ChatRecord) string {
	base := prompts.Compose(promptAgentForRole(role))
	return prompts.AppendAttachmentManifest(base, referencedAttachments(record))
}

// buildSandbox builds the read-only virtual root over the Session's referenced
// attachments.
func (e *Engine) buildSandbox(record *domain.ChatRecord) *filesandbox.Sandbox {
	attachments := referencedAttachments(record)
	entries := make([]filesandbox.Entry, len(attachments))
	for i, a := range attachments {
		entries[i] = filesandbox.Entry{RelPath: a.RelPath, Kind: a.Kind, Readable: a.Readable}
	}
	root := e.deps.AttachmentsRoot
	if root == "" && e.deps.Platform != nil {
		root = filepath.Join(e.deps.Platform.StorageRoot(), "attachments")
	}
	return filesandbox.New(root, entries)
}

func providerToolSpecs(role string) []providers.ToolSpec {
	specs := agent.ToolsFor(role)
	out := make([]providers.ToolSpec, len(specs))
	for i, spec := range specs {
		out[i] = providers.ToolSpec{
			Name:        spec.Name,
			Description: spec.Description,
			Parameters:  spec.ParametersJSON(),
		}
	}
	return out
}

// wireToProviderMessages converts the app-facing wire projection into the
// provider client's flattened message shape. Failed/aborted assistant
// messages migrate no state to the provider (they are skipped together with
// any paired tool results), matching desktop transformMessages behavior.
func wireToProviderMessages(wires []context.WireMessage) []providers.Message {
	droppedCalls := map[string]bool{}
	out := make([]providers.Message, 0, len(wires))
	for _, w := range wires {
		if w.Role == domain.RoleAssistant && (w.StopReason == "error" || w.StopReason == "aborted" || w.StopReason == "interrupted") {
			for _, block := range w.Content {
				if block.Type == "toolCall" && block.ID != "" {
					droppedCalls[block.ID] = true
				}
			}
			continue
		}
		switch w.Role {
		case domain.RoleUser:
			out = append(out, providers.Message{Role: "user", Text: joinTextBlocks(w.Content)})
		case "system":
			if text := joinTextBlocks(w.Content); text != "" {
				out = append(out, providers.Message{Role: "system", Text: text})
			}
		case domain.RoleAssistant:
			msg := providers.Message{Role: "assistant", Text: joinTextBlocks(w.Content)}
			for _, block := range w.Content {
				if block.Type != "toolCall" {
					continue
				}
				args := block.Arguments
				if len(strings.TrimSpace(string(args))) == 0 {
					args = json.RawMessage(`{}`)
				}
				msg.ToolCalls = append(msg.ToolCalls, providers.ToolCall{
					ID:        block.ID,
					Name:      block.Name,
					Arguments: args,
				})
			}
			if msg.Text == "" && len(msg.ToolCalls) == 0 {
				continue
			}
			out = append(out, msg)
		case domain.RoleToolResult:
			if droppedCalls[w.ToolCallID] {
				continue
			}
			out = append(out, providers.Message{
				Role:       "tool",
				Text:       joinTextBlocks(w.Content),
				ToolCallID: w.ToolCallID,
				ToolName:   w.ToolName,
				IsError:    w.IsError,
			})
		}
	}
	return out
}

func joinTextBlocks(blocks []context.WireBlock) string {
	parts := make([]string, 0, len(blocks))
	for _, b := range blocks {
		switch b.Type {
		case "text":
			if b.Text != "" {
				parts = append(parts, b.Text)
			}
		case "image":
			parts = append(parts, "[image]")
		}
	}
	return strings.Join(parts, "\n")
}

func buildProviderRequest(cfg providers.Config, role, systemPrompt string, history, turnMessages []domain.LhMessage) providers.ChatRequest {
	all := make([]domain.LhMessage, 0, len(history)+len(turnMessages))
	all = append(all, history...)
	all = append(all, turnMessages...)
	wires := context.ToModelMessages(all)
	return providers.ChatRequest{
		Model:    cfg.ModelID,
		System:   systemPrompt,
		Messages: wireToProviderMessages(wires),
		Tools:    providerToolSpecs(role),
	}
}

// mapProviderStopReason converts the provider client's stop reasons to the
// persisted pi-style LhMessage stopReason values.
func mapProviderStopReason(stopReason string, hasToolCalls bool) string {
	switch stopReason {
	case "tool_use":
		return "toolUse"
	case "toolUse":
		return "toolUse"
	case "stop":
		if hasToolCalls {
			return "toolUse"
		}
		return "stop"
	case "length":
		return "length"
	case "aborted":
		return "aborted"
	case "error":
		return "error"
	default:
		if stopReason == "" {
			if hasToolCalls {
				return "toolUse"
			}
			return "stop"
		}
		return stopReason
	}
}

func apiName(kind providers.Kind) string {
	switch kind {
	case providers.KindOpenAICompatible:
		return "openai-completions"
	case providers.KindAnthropic:
		return "anthropic-messages"
	default:
		return string(kind)
	}
}

type textBlock struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

type toolCallBlock struct {
	Type           string          `json:"type"`
	ID             string          `json:"id"`
	Name           string          `json:"name"`
	Arguments      json.RawMessage `json:"arguments"`
	ArgumentsError string          `json:"argumentsError,omitempty"`
}

func assistantContent(text string, calls []providers.ToolCall) json.RawMessage {
	blocks := make([]any, 0, len(calls)+1)
	if text != "" {
		blocks = append(blocks, textBlock{Type: "text", Text: text})
	}
	for _, call := range calls {
		args := call.Arguments
		if len(strings.TrimSpace(string(args))) == 0 {
			args = json.RawMessage(`{}`)
		}
		blocks = append(blocks, toolCallBlock{
			Type:           "toolCall",
			ID:             call.ID,
			Name:           call.Name,
			Arguments:      args,
			ArgumentsError: call.ArgumentsError,
		})
	}
	if len(blocks) == 0 {
		return json.RawMessage("[]")
	}
	return msgs.RawArray(blocks)
}

func usageJSON(u providers.Usage) json.RawMessage {
	total := u.TotalTokens
	if total == 0 {
		total = u.InputTokens + u.OutputTokens + u.CacheReadTokens + u.CacheWriteTokens
	}
	usage := map[string]any{
		"input":       u.InputTokens,
		"output":      u.OutputTokens,
		"cacheRead":   u.CacheReadTokens,
		"cacheWrite":  u.CacheWriteTokens,
		"totalTokens": total,
		"cost": map[string]any{
			"input": 0, "output": 0, "cacheRead": 0, "cacheWrite": 0, "total": 0,
		},
	}
	if u.ReasoningTokens > 0 {
		usage["reasoning"] = u.ReasoningTokens
	}
	b, _ := msgs.Marshal(usage)
	return b
}

func buildAssistantMessage(id string, cfg providers.Config, resp providers.Response, stopReason string, now time.Time) domain.LhMessage {
	return domain.LhMessage{
		ID:         id,
		Role:       domain.RoleAssistant,
		Content:    assistantContent(resp.Text, resp.ToolCalls),
		Timestamp:  now.UnixMilli(),
		API:        apiName(cfg.Kind),
		Provider:   string(cfg.Kind),
		Model:      cfg.ModelID,
		Usage:      usageJSON(resp.Usage),
		StopReason: stopReason,
	}
}

func errorAssistantMessage(id string, cfg providers.Config, resp providers.Response, message string, now time.Time) domain.LhMessage {
	// Provider errors retain any partial visible text/calls; failed assistants
	// are skipped in later provider contexts.
	msg := buildAssistantMessage(id, cfg, resp, "error", now)
	msg.ErrorMessage = message
	return msg
}

func abortedAssistantMessage(id string, cfg providers.Config, resp providers.Response, now time.Time) domain.LhMessage {
	msg := buildAssistantMessage(id, cfg, resp, "aborted", now)
	return msg
}

func toolResultContent(result agent.ToolResult) json.RawMessage {
	blocks := make([]any, 0, len(result.Content))
	for _, c := range result.Content {
		blocks = append(blocks, textBlock{Type: c.Type, Text: c.Text})
	}
	if len(blocks) == 0 {
		return json.RawMessage("[]")
	}
	return msgs.RawArray(blocks)
}

func isQuestionTool(name string) bool {
	return agent.IsQuestionTool(name)
}

func isQuestionPlaceholder(m domain.LhMessage) bool {
	if m.Role != domain.RoleToolResult || m.IsError || !isQuestionTool(m.ToolName) {
		return false
	}
	trimmed := strings.TrimSpace(string(m.Details))
	return trimmed == "" || trimmed == "null"
}

func isNullDetails(raw json.RawMessage) bool {
	trimmed := strings.TrimSpace(string(raw))
	return trimmed == "" || trimmed == "null"
}

// anonymizeJSONOrSelf renders details as raw JSON, leaving nil for absent
// details (tool results whose details are null).
func detailsRaw(value any) json.RawMessage {
	if value == nil {
		return nil
	}
	b, err := msgs.Marshal(value)
	if err != nil {
		return nil
	}
	return b
}
