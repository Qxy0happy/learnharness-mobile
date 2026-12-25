package domain

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestChatRecordJSONMatchesDesktopShape(t *testing.T) {
	const raw = `{
		"id": "sess_1",
		"title": "T",
		"createdAt": "2026-12-25T10:00:00.000Z",
		"updatedAt": "2026-12-25T10:01:00.000Z",
		"messages": [
			{"id":"m1","role":"user","content":"hello","timestamp":1700000000000,"attachmentIds":["att_1"]},
			{"id":"m2","role":"assistant","content":[{"type":"text","text":"hi"}],"api":"openai-completions","provider":"openai","model":"gpt","usage":{"input":1},"stopReason":"stop","timestamp":1700000000001},
			{"id":"m3","role":"toolResult","toolCallId":"tc1","toolName":"quiz","content":[{"type":"text","text":"{}"}],"details":{"kind":"quiz"},"isError":false,"timestamp":1700000000002},
			{"id":"m4","role":"custom","customType":"plan-block","content":"","display":false,"details":{"planCallId":"pc1"},"timestamp":1700000000003},
			{"id":"m5","role":"custom","customType":"probe-handoff","content":"handoff","display":true,"details":{"chatId":"sess_1"},"timestamp":1700000000004}
		],
		"kind": "teach",
		"tree": {"nodes":[{"id":"n1","title":"Node","summary":"Sum"}],"edges":[{"from":"n1","to":"n2"}],"version":1},
		"settings": {"model":{"provider":"openai-compatible","id":"gpt-4o"},"thinkingLevel":"medium"},
		"version": 2,
		"attachments": [{"id":"att_1","displayName":"notes.md","relPath":"notes.md","kind":"markdown","readable":true,"bytes":12,"preview":"hello"}],
		"activeTurn": {"turnId":"turn_1","startedAt":"2026-12-25T10:00:30.000Z","partialAssistant":{"id":"m_partial","role":"assistant","content":[{"type":"text","text":"par"}]}}
	}`

	var record ChatRecord
	if err := json.Unmarshal([]byte(raw), &record); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if record.Version != 2 {
		t.Fatalf("version = %d, want 2", record.Version)
	}
	if record.Settings == nil || record.Settings.Model == nil {
		t.Fatal("settings.model not decoded")
	}
	if record.Settings.Model.ID != "gpt-4o" {
		t.Fatalf("settings.model.id = %q, want gpt-4o", record.Settings.Model.ID)
	}
	if len(record.Attachments) != 1 || record.Attachments[0].ID != "att_1" {
		t.Fatalf("attachments = %+v", record.Attachments)
	}
	if record.ActiveTurn == nil || record.ActiveTurn.TurnID != "turn_1" || record.ActiveTurn.PartialAssistant == nil {
		t.Fatalf("activeTurn = %+v", record.ActiveTurn)
	}
	if len(record.Messages) != 5 || len(record.Messages[0].AttachmentIDs) != 1 {
		t.Fatalf("messages = %+v", record.Messages)
	}

	out, err := json.Marshal(record)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var got map[string]any
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatalf("unmarshal output: %v", err)
	}
	settings := got["settings"].(map[string]any)
	model := settings["model"].(map[string]any)
	if model["id"] != "gpt-4o" {
		t.Fatalf("settings.model.id missing: %s", out)
	}
	if _, ok := model["modelId"]; ok {
		t.Fatalf("settings.model must not use modelId: %s", out)
	}
	messages := got["messages"].([]any)
	toolResult := messages[2].(map[string]any)
	if v, ok := toolResult["isError"]; !ok || v != false {
		t.Fatalf("toolResult isError = %v (present %v)", v, ok)
	}
	planBlock := messages[3].(map[string]any)
	if v, ok := planBlock["display"]; !ok || v != false {
		t.Fatalf("plan-block display = %v (present %v)", v, ok)
	}
	if planBlock["customType"] != "plan-block" || planBlock["content"] != "" {
		t.Fatalf("plan-block marker shape = %v", planBlock)
	}
	handoff := messages[4].(map[string]any)
	if handoff["display"] != true || handoff["customType"] != "probe-handoff" {
		t.Fatalf("handoff marker shape = %v", handoff)
	}
	if got["kind"] != "teach" || got["version"] != float64(2) {
		t.Fatalf("record metadata = %s", out)
	}
	if _, ok := got["attachments"]; !ok {
		t.Fatalf("attachments missing: %s", out)
	}
	if _, ok := got["activeTurn"]; !ok {
		t.Fatalf("activeTurn missing: %s", out)
	}
}

func TestChatRecordMarshalsEmptyMessagesAsArray(t *testing.T) {
	record := ChatRecord{
		ID:        "s1",
		Title:     "T",
		CreatedAt: "2026-12-25T10:00:00.000Z",
		UpdatedAt: "2026-12-25T10:00:00.000Z",
		Messages:  []LhMessage{},
		Kind:      KindTeach,
		Version:   CURRENT_CHAT_VERSION,
	}
	out, err := json.Marshal(record)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if !strings.Contains(string(out), `"messages":[]`) {
		t.Fatalf("messages not empty array: %s", out)
	}
}

func TestAppErrorJSON(t *testing.T) {
	err := NewError(CodeNotFound, "Session not found.")
	if err.Error() != "Session not found." {
		t.Fatalf("Error() = %q", err.Error())
	}
	out, marshalErr := json.Marshal(err)
	if marshalErr != nil {
		t.Fatalf("marshal: %v", marshalErr)
	}
	var got map[string]string
	if unmarshalErr := json.Unmarshal(out, &got); unmarshalErr != nil {
		t.Fatalf("unmarshal: %v", unmarshalErr)
	}
	if got["code"] != "not_found" || got["message"] != "Session not found." {
		t.Fatalf("AppError JSON = %s", out)
	}
}

func TestModelRefUsesCamelCaseModelID(t *testing.T) {
	out, err := json.Marshal(ModelRef{Provider: ProviderAnthropic, ModelID: "claude"})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if !strings.Contains(string(out), `"modelId":"claude"`) {
		t.Fatalf("ModelRef JSON = %s", out)
	}
}

func TestNormalizeBaseURL(t *testing.T) {
	cases := []struct {
		name     string
		provider string
		raw      string
		want     string
		wantErr  bool
	}{
		{name: "empty allowed", provider: ProviderOpenAICompatible, raw: "   ", want: ""},
		{name: "trailing slash trimmed", provider: ProviderOpenAICompatible, raw: "https://api.example.com/v1/", want: "https://api.example.com/v1"},
		{name: "multiple slashes trimmed", provider: ProviderAnthropic, raw: "https://proxy.example.com///", want: "https://proxy.example.com"},
		{name: "scheme and host normalized", provider: ProviderAnthropic, raw: " HTTPS://Example.COM:8443/base/ ", want: "https://example.com:8443/base"},
		{name: "reject ftp", provider: ProviderOpenAICompatible, raw: "ftp://example.com", wantErr: true},
		{name: "reject relative", provider: ProviderOpenAICompatible, raw: "example.com/v1", wantErr: true},
		{name: "reject credentials", provider: ProviderOpenAICompatible, raw: "https://user:secret@example.com/v1", wantErr: true},
		{name: "reject query", provider: ProviderAnthropic, raw: "https://example.com/v1?x=1", wantErr: true},
		{name: "reject fragment", provider: ProviderAnthropic, raw: "https://example.com/v1#frag", wantErr: true},
		{name: "reject unsupported provider", provider: "bogus", raw: "https://example.com", wantErr: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := NormalizeBaseURL(tc.provider, tc.raw)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("NormalizeBaseURL(%q, %q) = %q, want error", tc.provider, tc.raw, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("NormalizeBaseURL(%q, %q) error: %v", tc.provider, tc.raw, err)
			}
			if got != tc.want {
				t.Fatalf("NormalizeBaseURL(%q, %q) = %q, want %q", tc.provider, tc.raw, got, tc.want)
			}
		})
	}
}

func TestDefaultBaseURLsAndKeyNames(t *testing.T) {
	if got := DefaultBaseURL(ProviderOpenAICompatible); got != "https://api.openai.com/v1" {
		t.Fatalf("openai default = %q", got)
	}
	if got := DefaultBaseURL(ProviderAnthropic); got != "https://api.anthropic.com" {
		t.Fatalf("anthropic default = %q", got)
	}
	if got := ProviderAPIKeyKey(ProviderAnthropic); got != "provider:anthropic:api-key" {
		t.Fatalf("key name = %q", got)
	}
}
