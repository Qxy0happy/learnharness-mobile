package integration_test

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Qxy0happy/learnharness-mobile/internal/app"
	"github.com/Qxy0happy/learnharness-mobile/internal/domain"
	"github.com/Qxy0happy/learnharness-mobile/internal/platform/platformtest"
	"github.com/Qxy0happy/learnharness-mobile/internal/store"
)

type recordingEmitter struct {
	mu     sync.Mutex
	events []domain.SessionEvent
	notify chan struct{}
}

func newRecordingEmitter() *recordingEmitter {
	return &recordingEmitter{notify: make(chan struct{}, 1)}
}

func (r *recordingEmitter) Emit(name string, data ...any) bool {
	if name != domain.SessionEventName {
		return false
	}
	r.mu.Lock()
	for _, item := range data {
		if event, ok := item.(domain.SessionEvent); ok {
			r.events = append(r.events, event)
		}
	}
	notify := r.notify
	r.mu.Unlock()
	if notify != nil {
		select {
		case notify <- struct{}{}:
		default:
		}
	}
	return false
}

func (r *recordingEmitter) snapshot() []domain.SessionEvent {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.events)
}

func (r *recordingEmitter) waitForEvent(t *testing.T, predicate func(domain.SessionEvent) bool) domain.SessionEvent {
	t.Helper()
	deadline := time.After(8 * time.Second)
	for {
		for _, event := range r.snapshot() {
			if predicate(event) {
				return event
			}
		}
		select {
		case <-r.notify:
		case <-deadline:
			t.Fatalf("timed out waiting for event; events=%+v", r.snapshot())
		}
	}
}

type fakeClock struct {
	mu sync.Mutex
	t  time.Time
}

func newFakeClock() *fakeClock {
	return &fakeClock{t: time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)}
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

type harness struct {
	root     string
	fake     *platformtest.Fake
	emitter  *recordingEmitter
	clock    *fakeClock
	provider *fakeProvider
	service  *app.Service
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	root := t.TempDir()
	h := &harness{
		root:     root,
		fake:     platformtest.New(root),
		emitter:  newRecordingEmitter(),
		clock:    newFakeClock(),
		provider: newFakeProvider(t),
	}
	h.service = h.newService()
	return h
}

func (h *harness) newService() *app.Service {
	svc, err := app.NewService(h.fake, app.WithEmitter(h.emitter), app.WithClock(h.clock.Now))
	if err != nil {
		panic(err)
	}
	return svc
}

func (h *harness) restart() *app.Service {
	h.emitter = newRecordingEmitter()
	h.service = h.newService()
	return h.service
}

func (h *harness) sessionPath(id string) string {
	return filepath.Join(h.root, "sessions", id+".json")
}

func (h *harness) readFile(t *testing.T, path string) string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return string(raw)
}

func (h *harness) loadRecord(t *testing.T, id string) *domain.ChatRecord {
	t.Helper()
	record, err := store.NewSessionStore(h.root).Load(id)
	if err != nil {
		t.Fatalf("load session %s: %v", id, err)
	}
	return record
}

func (h *harness) saveRecord(t *testing.T, record *domain.ChatRecord) {
	t.Helper()
	if err := store.NewSessionStore(h.root).Save(record); err != nil {
		t.Fatalf("save session %s: %v", record.ID, err)
	}
}

func configureOpenAI(t *testing.T, h *harness, key, model string) {
	t.Helper()
	if _, err := h.service.SaveProviderConfig(domain.ProviderConfigInput{
		Provider: domain.ProviderOpenAICompatible,
		BaseURL:  h.provider.openAIBaseURL(),
	}); err != nil {
		t.Fatalf("SaveProviderConfig(openai): %v", err)
	}
	if _, err := h.service.SaveAPIKey(domain.ProviderOpenAICompatible, key); err != nil {
		t.Fatalf("SaveAPIKey(openai): %v", err)
	}
	if _, err := h.service.SetDefaultModel(domain.ModelRef{
		Provider: domain.ProviderOpenAICompatible,
		ModelID:  model,
	}); err != nil {
		t.Fatalf("SetDefaultModel(openai): %v", err)
	}
}

func configureAnthropic(t *testing.T, h *harness, key, model string) {
	t.Helper()
	if _, err := h.service.SaveProviderConfig(domain.ProviderConfigInput{
		Provider: domain.ProviderAnthropic,
		BaseURL:  h.provider.anthropicBaseURL(),
	}); err != nil {
		t.Fatalf("SaveProviderConfig(anthropic): %v", err)
	}
	if _, err := h.service.SaveAPIKey(domain.ProviderAnthropic, key); err != nil {
		t.Fatalf("SaveAPIKey(anthropic): %v", err)
	}
	if _, err := h.service.SetDefaultModel(domain.ModelRef{
		Provider: domain.ProviderAnthropic,
		ModelID:  model,
	}); err != nil {
		t.Fatalf("SetDefaultModel(anthropic): %v", err)
	}
}

func assertAppError(t *testing.T, err error, code string) *domain.AppError {
	t.Helper()
	if err == nil {
		t.Fatalf("expected AppError %q, got nil", code)
	}
	appErr, ok := err.(*domain.AppError)
	if !ok {
		t.Fatalf("error %v (%T) is not *domain.AppError", err, err)
	}
	if appErr.Code != code {
		t.Fatalf("error code = %q, want %q (message: %s)", appErr.Code, code, appErr.Message)
	}
	if strings.TrimSpace(appErr.Message) == "" {
		t.Fatalf("AppError %q has empty message", code)
	}
	return appErr
}

func mustJSON(t *testing.T, value any) string {
	t.Helper()
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatalf("marshal %T: %v", value, err)
	}
	return string(raw)
}

func rawJSON(t *testing.T, value any) json.RawMessage {
	t.Helper()
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatalf("marshal %T: %v", value, err)
	}
	return raw
}

func waitIdle(t *testing.T, h *harness, sessionID string) domain.SessionSnapshot {
	t.Helper()
	deadline := time.Now().Add(8 * time.Second)
	for {
		snapshot, err := h.service.GetSessionSnapshot(sessionID)
		if err != nil {
			t.Fatalf("GetSessionSnapshot(%s) while waiting idle: %v", sessionID, err)
		}
		if !snapshot.Session.Busy && snapshot.ActiveTurn == nil && !snapshot.Session.Compacting {
			return snapshot
		}
		if time.Now().After(deadline) {
			t.Fatalf("session %s did not become idle: %+v", sessionID, snapshot)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func waitUntil(t *testing.T, predicate func() bool, format string, args ...any) {
	t.Helper()
	deadline := time.Now().Add(8 * time.Second)
	for {
		if predicate() {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("condition not met: "+format, args...)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// assertContiguousRevisions checks per-session revision contiguity and returns
// the last revision observed for each session.
func assertContiguousRevisions(t *testing.T, events []domain.SessionEvent) map[string]int64 {
	t.Helper()
	last := map[string]int64{}
	for i, event := range events {
		if event.SessionID == "" {
			t.Fatalf("event %d (%s) has empty sessionId", i, event.Type)
		}
		if event.Revision != last[event.SessionID]+1 {
			t.Fatalf("event %d (%s, session=%s) revision = %d, want %d; events=%+v",
				i, event.Type, event.SessionID, event.Revision, last[event.SessionID]+1, events)
		}
		last[event.SessionID] = event.Revision
	}
	return last
}

func assertSnapshotRevision(t *testing.T, h *harness, sessionID string) domain.SessionSnapshot {
	t.Helper()
	snapshot, err := h.service.GetSessionSnapshot(sessionID)
	if err != nil {
		t.Fatalf("GetSessionSnapshot(%s): %v", sessionID, err)
	}
	last := assertContiguousRevisions(t, h.emitter.snapshot())
	if snapshot.Revision != last[sessionID] {
		t.Fatalf("snapshot revision = %d, want last event revision %d", snapshot.Revision, last[sessionID])
	}
	return snapshot
}

func stateChangedEvent(t *testing.T, h *harness, sessionID string) domain.SessionEvent {
	t.Helper()
	return h.emitter.waitForEvent(t, func(event domain.SessionEvent) bool {
		return event.SessionID == sessionID && event.Type == domain.EventStateChanged
	})
}

func findTranscriptKind(snapshot domain.SessionSnapshot, kind string) []domain.TranscriptEntry {
	var out []domain.TranscriptEntry
	for _, entry := range snapshot.Transcript {
		if entry.Kind == kind {
			out = append(out, entry)
		}
	}
	return out
}

func contentText(t *testing.T, message domain.LhMessage) string {
	t.Helper()
	var blocks []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if err := json.Unmarshal(message.Content, &blocks); err == nil {
		var parts []string
		for _, block := range blocks {
			if block.Type == "text" {
				parts = append(parts, block.Text)
			}
		}
		return strings.Join(parts, "\n")
	}
	var text string
	if err := json.Unmarshal(message.Content, &text); err == nil {
		return text
	}
	return ""
}

func toolResultFor(record *domain.ChatRecord, callID string) *domain.LhMessage {
	for i := range record.Messages {
		m := record.Messages[i]
		if m.Role == domain.RoleToolResult && m.ToolCallID == callID {
			return &record.Messages[i]
		}
	}
	return nil
}

func toolResultsFor(record *domain.ChatRecord, callID string) []*domain.LhMessage {
	var out []*domain.LhMessage
	for i := range record.Messages {
		if record.Messages[i].Role == domain.RoleToolResult && record.Messages[i].ToolCallID == callID {
			out = append(out, &record.Messages[i])
		}
	}
	return out
}

func detailsMap(t *testing.T, message domain.LhMessage) map[string]any {
	t.Helper()
	var out map[string]any
	if err := json.Unmarshal(message.Details, &out); err != nil {
		t.Fatalf("details %s: %v", string(message.Details), err)
	}
	return out
}

func findCustom(record *domain.ChatRecord, customType string) []domain.LhMessage {
	var out []domain.LhMessage
	for _, m := range record.Messages {
		if m.Role == domain.RoleCustom && m.CustomType == customType {
			out = append(out, m)
		}
	}
	return out
}

func assistantMessages(record *domain.ChatRecord) []domain.LhMessage {
	var out []domain.LhMessage
	for _, m := range record.Messages {
		if m.Role == domain.RoleAssistant {
			out = append(out, m)
		}
	}
	return out
}

type scriptedCall struct {
	ID        string
	Name      string
	Arguments string
}

type scriptedResponse struct {
	Status int
	Body   string

	Text      string
	Chunks    []string
	Calls     []scriptedCall
	Finish    string
	Malformed bool

	PromptTokens     int
	CompletionTokens int
	CacheReadTokens  int
	CacheWriteTokens int
	ReasoningTokens  int

	PreChunks  []string
	PostChunks []string
	Hold       <-chan struct{}
	Delay      time.Duration
}

type capturedRequest struct {
	Method string
	Path   string
	Header http.Header
	Raw    []byte
	Parsed map[string]any
}

func (c capturedRequest) header(name string) string {
	return c.Header.Get(name)
}

func (c capturedRequest) system() string {
	if raw, ok := c.Parsed["system"]; ok {
		switch value := raw.(type) {
		case string:
			return value
		case []any:
			var parts []string
			for _, item := range value {
				if block, ok := item.(map[string]any); ok {
					if text, ok := block["text"].(string); ok {
						parts = append(parts, text)
					}
				}
			}
			return strings.Join(parts, "\n")
		}
	}
	msgs, _ := c.Parsed["messages"].([]any)
	for _, item := range msgs {
		m, _ := item.(map[string]any)
		if m["role"] == "system" {
			if text, ok := m["content"].(string); ok {
				return text
			}
		}
	}
	return ""
}

func (c capturedRequest) messages() []map[string]any {
	raw, _ := c.Parsed["messages"].([]any)
	out := make([]map[string]any, 0, len(raw))
	for _, item := range raw {
		if m, ok := item.(map[string]any); ok {
			out = append(out, m)
		}
	}
	return out
}

func (c capturedRequest) toolNames() []string {
	raw, _ := c.Parsed["tools"].([]any)
	out := make([]string, 0, len(raw))
	for _, item := range raw {
		m, _ := item.(map[string]any)
		if fn, ok := m["function"].(map[string]any); ok {
			if name, ok := fn["name"].(string); ok {
				out = append(out, name)
				continue
			}
		}
		if name, ok := m["name"].(string); ok {
			out = append(out, name)
		}
	}
	return out
}

func (c capturedRequest) messageText() string {
	var parts []string
	for _, m := range c.messages() {
		switch content := m["content"].(type) {
		case string:
			parts = append(parts, content)
		case []any:
			for _, item := range content {
				if block, ok := item.(map[string]any); ok {
					if text, ok := block["text"].(string); ok {
						parts = append(parts, text)
					}
					if text, ok := block["content"].(string); ok {
						parts = append(parts, text)
					}
				}
			}
		}
	}
	return strings.Join(parts, "\n")
}

type fakeProvider struct {
	server *httptest.Server

	mu           sync.Mutex
	queue        []scriptedResponse
	requests     []capturedRequest
	modelsStatus int
	modelsBody   string
}

func newFakeProvider(t *testing.T) *fakeProvider {
	t.Helper()
	p := &fakeProvider{}
	p.server = httptest.NewServer(http.HandlerFunc(p.handle))
	t.Cleanup(p.server.Close)
	return p
}

func (p *fakeProvider) openAIBaseURL() string {
	return p.server.URL + "/v1"
}

func (p *fakeProvider) anthropicBaseURL() string {
	return p.server.URL
}

func (p *fakeProvider) push(responses ...scriptedResponse) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.queue = append(p.queue, responses...)
}

func (p *fakeProvider) setModels(status int, body string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.modelsStatus = status
	p.modelsBody = body
}

func (p *fakeProvider) requestsSnapshot() []capturedRequest {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Clone(p.requests)
}

func (p *fakeProvider) requestCount() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.requests)
}

func (p *fakeProvider) handle(w http.ResponseWriter, r *http.Request) {
	raw, _ := io.ReadAll(r.Body)
	parsed := map[string]any{}
	if len(strings.TrimSpace(string(raw))) > 0 {
		_ = json.Unmarshal(raw, &parsed)
	}
	captured := capturedRequest{
		Method: r.Method,
		Path:   r.URL.Path,
		Header: r.Header.Clone(),
		Raw:    raw,
		Parsed: parsed,
	}

	p.mu.Lock()
	p.requests = append(p.requests, captured)
	if r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/models") {
		status := p.modelsStatus
		body := p.modelsBody
		p.mu.Unlock()
		if status == 0 {
			status = http.StatusOK
		}
		if body == "" && status == http.StatusOK {
			body = `{"data":[{"id":"gpt-4o-mini","name":"GPT-4o mini"},{"id":"gpt-4o","name":"GPT-4o"}]}`
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
		return
	}
	hasResponse := len(p.queue) > 0
	var resp scriptedResponse
	if hasResponse {
		resp = p.queue[0]
		p.queue = p.queue[1:]
	}
	p.mu.Unlock()

	if !hasResponse {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = io.WriteString(w, `{"error":{"message":"fake provider: no scripted response"}}`)
		return
	}
	if resp.Delay > 0 {
		select {
		case <-time.After(resp.Delay):
		case <-r.Context().Done():
			return
		}
	}
	if resp.Status != 0 {
		w.WriteHeader(resp.Status)
		_, _ = io.WriteString(w, resp.Body)
		return
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.WriteHeader(http.StatusOK)
	flusher, _ := w.(http.Flusher)
	if strings.HasSuffix(r.URL.Path, "/messages") {
		streamAnthropic(w, flusher, r, resp)
		return
	}
	streamOpenAI(w, flusher, r, resp)
}

func responseChunks(resp scriptedResponse) []string {
	if len(resp.Chunks) > 0 {
		return resp.Chunks
	}
	if resp.Text != "" {
		return []string{resp.Text}
	}
	return nil
}

func splitArgs(args string) (string, string) {
	if args == "" {
		args = "{}"
	}
	if len(args) < 2 {
		return args, ""
	}
	mid := len(args) / 2
	return args[:mid], args[mid:]
}

func openAIMessageChunk(delta map[string]any) map[string]any {
	return map[string]any{"choices": []any{map[string]any{"delta": delta}}}
}

func streamOpenAI(w http.ResponseWriter, flusher http.Flusher, r *http.Request, resp scriptedResponse) {
	writeRaw := func(s string) {
		if s == "" {
			return
		}
		_, _ = io.WriteString(w, s)
		if flusher != nil {
			flusher.Flush()
		}
	}
	writeJSON := func(value any) {
		encoded, err := json.Marshal(value)
		if err != nil {
			return
		}
		writeRaw("data: " + string(encoded) + "\n\n")
	}
	writeText := func(chunk string) {
		if chunk == "" {
			return
		}
		writeJSON(openAIMessageChunk(map[string]any{"content": chunk}))
	}

	if resp.Hold != nil {
		for _, chunk := range resp.PreChunks {
			writeText(chunk)
		}
		select {
		case <-resp.Hold:
		case <-r.Context().Done():
			return
		}
		for _, chunk := range resp.PostChunks {
			writeText(chunk)
		}
	} else {
		for _, chunk := range responseChunks(resp) {
			writeText(chunk)
		}
	}
	if resp.Malformed {
		writeRaw("data: {not valid json\n\n")
		return
	}

	for i, call := range resp.Calls {
		args := call.Arguments
		if args == "" {
			args = "{}"
		}
		first, second := splitArgs(args)
		delta := map[string]any{
			"index":    i,
			"type":     "function",
			"function": map[string]any{"name": call.Name, "arguments": first},
		}
		if call.ID != "" {
			delta["id"] = call.ID
		}
		writeJSON(openAIMessageChunk(map[string]any{"tool_calls": []any{delta}}))
		if second != "" {
			writeJSON(openAIMessageChunk(map[string]any{
				"tool_calls": []any{map[string]any{
					"index":    i,
					"function": map[string]any{"arguments": second},
				}},
			}))
		}
	}

	finish := resp.Finish
	if finish == "" {
		if len(resp.Calls) > 0 {
			finish = "tool_calls"
		} else {
			finish = "stop"
		}
	}
	writeJSON(map[string]any{"choices": []any{map[string]any{
		"delta":         map[string]any{},
		"finish_reason": finish,
	}}})
	if resp.PromptTokens > 0 || resp.CompletionTokens > 0 {
		writeJSON(map[string]any{
			"choices": []any{},
			"usage": map[string]any{
				"prompt_tokens":     resp.PromptTokens,
				"completion_tokens": resp.CompletionTokens,
			},
		})
	}
	writeRaw("data: [DONE]\n\n")
}

type sseWriter struct {
	w       http.ResponseWriter
	flusher http.Flusher
}

func (s sseWriter) raw(text string) {
	if text == "" {
		return
	}
	_, _ = io.WriteString(s.w, text)
	if s.flusher != nil {
		s.flusher.Flush()
	}
}

func (s sseWriter) event(name string, value any) {
	encoded, err := json.Marshal(value)
	if err != nil {
		return
	}
	s.raw("event: " + name + "\ndata: " + string(encoded) + "\n\n")
}

func streamAnthropic(w http.ResponseWriter, flusher http.Flusher, r *http.Request, resp scriptedResponse) {
	sse := sseWriter{w: w, flusher: flusher}
	inputTokens := resp.PromptTokens
	if inputTokens == 0 {
		inputTokens = 10
	}
	usage := map[string]any{"input_tokens": inputTokens, "output_tokens": 0}
	if resp.CacheReadTokens > 0 {
		usage["cache_read_input_tokens"] = resp.CacheReadTokens
	}
	if resp.CacheWriteTokens > 0 {
		usage["cache_creation_input_tokens"] = resp.CacheWriteTokens
	}
	sse.event("message_start", map[string]any{
		"type":    "message_start",
		"message": map[string]any{"id": "msg_fake", "model": "test-model", "usage": usage},
	})

	nextIndex := 0
	pre := responseChunks(resp)
	post := []string(nil)
	if resp.Hold != nil {
		pre = resp.PreChunks
		post = resp.PostChunks
	}
	writeTextChunk := func(chunk string) {
		if chunk == "" {
			return
		}
		sse.event("content_block_delta", map[string]any{
			"type":  "content_block_delta",
			"index": 0,
			"delta": map[string]any{"type": "text_delta", "text": chunk},
		})
	}
	hasText := len(pre) > 0 || len(post) > 0
	if hasText {
		sse.event("content_block_start", map[string]any{
			"type":          "content_block_start",
			"index":         0,
			"content_block": map[string]any{"type": "text", "text": ""},
		})
		for _, chunk := range pre {
			writeTextChunk(chunk)
		}
		if resp.Hold != nil {
			select {
			case <-resp.Hold:
			case <-r.Context().Done():
				return
			}
			for _, chunk := range post {
				writeTextChunk(chunk)
			}
		}
		sse.event("content_block_stop", map[string]any{
			"type":  "content_block_stop",
			"index": 0,
		})
		nextIndex = 1
	} else if resp.Hold != nil {
		select {
		case <-resp.Hold:
		case <-r.Context().Done():
			return
		}
	}

	for i, call := range resp.Calls {
		index := nextIndex + i
		args := call.Arguments
		if args == "" {
			args = "{}"
		}
		id := call.ID
		if id == "" {
			id = fmt.Sprintf("toolu_%d", i+1)
		}
		sse.event("content_block_start", map[string]any{
			"type":  "content_block_start",
			"index": index,
			"content_block": map[string]any{
				"type":  "tool_use",
				"id":    id,
				"name":  call.Name,
				"input": map[string]any{},
			},
		})
		first, second := splitArgs(args)
		sse.event("content_block_delta", map[string]any{
			"type":  "content_block_delta",
			"index": index,
			"delta": map[string]any{"type": "input_json_delta", "partial_json": first},
		})
		if second != "" {
			sse.event("content_block_delta", map[string]any{
				"type":  "content_block_delta",
				"index": index,
				"delta": map[string]any{"type": "input_json_delta", "partial_json": second},
			})
		}
		sse.event("content_block_stop", map[string]any{
			"type":  "content_block_stop",
			"index": index,
		})
	}

	stopReason := resp.Finish
	switch {
	case stopReason == "" && len(resp.Calls) > 0:
		stopReason = "tool_use"
	case stopReason == "":
		stopReason = "end_turn"
	case stopReason == "stop":
		stopReason = "end_turn"
	case stopReason == "length":
		stopReason = "max_tokens"
	case stopReason == "tool_calls" || stopReason == "tool_use" || stopReason == "function_call":
		stopReason = "tool_use"
	}
	outputTokens := resp.CompletionTokens
	if outputTokens == 0 {
		outputTokens = 5
	}
	deltaUsage := map[string]any{"output_tokens": outputTokens}
	if resp.ReasoningTokens > 0 {
		deltaUsage["output_tokens_details"] = map[string]any{"thinking_tokens": resp.ReasoningTokens}
	}
	sse.event("message_delta", map[string]any{
		"type":  "message_delta",
		"delta": map[string]any{"stop_reason": stopReason},
		"usage": deltaUsage,
	})
	sse.event("message_stop", map[string]any{"type": "message_stop"})
}
