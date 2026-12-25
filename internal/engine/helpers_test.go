package engine_test

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Qxy0happy/learnharness-mobile/internal/domain"
	"github.com/Qxy0happy/learnharness-mobile/internal/engine"
	"github.com/Qxy0happy/learnharness-mobile/internal/platform/platformtest"
	"github.com/Qxy0happy/learnharness-mobile/internal/providers"
	"github.com/Qxy0happy/learnharness-mobile/internal/store"
)

const testAPIKey = "sk-test-secret-key-12345"

type fakeClock struct {
	mu sync.Mutex
	t  time.Time
}

func newFakeClock() *fakeClock {
	return &fakeClock{t: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)}
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

type seqRand struct {
	mu   sync.Mutex
	next byte
}

func (r *seqRand) Read(p []byte) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for i := range p {
		r.next++
		p[i] = r.next
	}
	return len(p), nil
}

type eventLog struct {
	mu     sync.Mutex
	events []domain.SessionEvent
	notify chan struct{}
}

func newEventLog() *eventLog {
	return &eventLog{notify: make(chan struct{}, 1)}
}

func (l *eventLog) emit(ev domain.SessionEvent) {
	l.mu.Lock()
	l.events = append(l.events, ev)
	l.mu.Unlock()
	select {
	case l.notify <- struct{}{}:
	default:
	}
}

func (l *eventLog) snapshot() []domain.SessionEvent {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := make([]domain.SessionEvent, len(l.events))
	copy(out, l.events)
	return out
}

func (l *eventLog) waitFor(t *testing.T, pred func(domain.SessionEvent) bool) domain.SessionEvent {
	t.Helper()
	deadline := time.After(3 * time.Second)
	for {
		for _, ev := range l.snapshot() {
			if pred(ev) {
				return ev
			}
		}
		select {
		case <-l.notify:
		case <-deadline:
			t.Fatalf("timed out waiting for event; events=%+v", l.snapshot())
		}
	}
}

type scriptedCall struct {
	ID        string
	Name      string
	Arguments string // JSON object text
}

type scriptedResponse struct {
	Status int
	Body   string

	Text  string
	Calls []scriptedCall
	// Finish defaults to stop / tool_calls when empty.
	Finish string

	// Optional usage chunk (OpenAI chat completions stream usage).
	PromptTokens     int
	CompletionTokens int

	// Optional raw SSE pieces for tests that hold a stream open or split text.
	PreSSE  string
	PostSSE string
	Hold    <-chan struct{}
	Arrived chan struct{}

	Delay time.Duration
}

type capturedRequest struct {
	Path   string
	Raw    []byte
	Parsed map[string]any
}

func (c capturedRequest) system() string {
	if v, ok := c.Parsed["system"]; ok {
		switch s := v.(type) {
		case string:
			return s
		case []any:
			var parts []string
			for _, item := range s {
				if m, ok := item.(map[string]any); ok {
					if text, ok := m["text"].(string); ok {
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
			if s, ok := m["content"].(string); ok {
				return s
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

type fakeProvider struct {
	t      *testing.T
	mu     sync.Mutex
	queue  []scriptedResponse
	reqs   []capturedRequest
	server *httptest.Server
}

func newFakeProvider(t *testing.T) *fakeProvider {
	t.Helper()
	p := &fakeProvider{t: t}
	p.server = httptest.NewServer(http.HandlerFunc(p.handle))
	t.Cleanup(p.server.Close)
	return p
}

func (p *fakeProvider) push(responses ...scriptedResponse) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.queue = append(p.queue, responses...)
}

func (p *fakeProvider) requests() []capturedRequest {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := make([]capturedRequest, len(p.reqs))
	copy(out, p.reqs)
	return out
}

func (p *fakeProvider) handle(w http.ResponseWriter, r *http.Request) {
	raw, _ := io.ReadAll(r.Body)
	var parsed map[string]any
	_ = json.Unmarshal(raw, &parsed)
	captured := capturedRequest{Path: r.URL.Path, Raw: raw, Parsed: parsed}

	p.mu.Lock()
	p.reqs = append(p.reqs, captured)
	var resp scriptedResponse
	ok := false
	if len(p.queue) > 0 {
		resp = p.queue[0]
		p.queue = p.queue[1:]
		ok = true
	}
	p.mu.Unlock()
	if !ok {
		http.Error(w, `{"error":{"message":"no scripted response"}}`, http.StatusInternalServerError)
		return
	}
	if resp.Arrived != nil {
		select {
		case resp.Arrived <- struct{}{}:
		default:
		}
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
	write := func(s string) {
		if s == "" {
			return
		}
		_, _ = io.WriteString(w, s)
		if flusher != nil {
			flusher.Flush()
		}
	}
	if resp.Hold != nil {
		write(resp.PreSSE)
		select {
		case <-resp.Hold:
		case <-r.Context().Done():
			return
		}
		write(resp.PostSSE)
		return
	}
	if resp.PreSSE != "" || resp.PostSSE != "" {
		write(resp.PreSSE)
		write(resp.PostSSE)
		return
	}
	write(openAISSE(resp))
}

func openAISSE(resp scriptedResponse) string {
	var b strings.Builder
	finish := resp.Finish
	if finish == "" {
		if len(resp.Calls) > 0 {
			finish = "tool_calls"
		} else {
			finish = "stop"
		}
	}
	if resp.Text != "" {
		chunk := map[string]any{
			"choices": []any{map[string]any{"delta": map[string]any{"content": resp.Text}}},
		}
		writeData(&b, chunk)
	}
	if len(resp.Calls) > 0 {
		toolCalls := make([]any, 0, len(resp.Calls))
		for i, call := range resp.Calls {
			id := call.ID
			if id == "" {
				id = fmt.Sprintf("call_%d", i+1)
			}
			toolCalls = append(toolCalls, map[string]any{
				"index": i,
				"id":    id,
				"type":  "function",
				"function": map[string]any{
					"name":      call.Name,
					"arguments": call.Arguments,
				},
			})
		}
		chunk := map[string]any{
			"choices": []any{map[string]any{"delta": map[string]any{"tool_calls": toolCalls}}},
		}
		writeData(&b, chunk)
	}
	finishChunk := map[string]any{
		"choices": []any{map[string]any{"delta": map[string]any{}, "finish_reason": finish}},
	}
	writeData(&b, finishChunk)
	if resp.PromptTokens > 0 || resp.CompletionTokens > 0 {
		usageChunk := map[string]any{
			"choices": []any{},
			"usage": map[string]any{
				"prompt_tokens":     resp.PromptTokens,
				"completion_tokens": resp.CompletionTokens,
				"total_tokens":      resp.PromptTokens + resp.CompletionTokens,
			},
		}
		writeData(&b, usageChunk)
	}
	b.WriteString("data: [DONE]\n\n")
	return b.String()
}

func writeData(b *strings.Builder, v any) {
	encoded, _ := json.Marshal(v)
	b.WriteString("data: ")
	b.Write(encoded)
	b.WriteString("\n\n")
}

func textSSE(text string) string {
	var b strings.Builder
	writeData(&b, map[string]any{"choices": []any{map[string]any{"delta": map[string]any{"content": text}}}})
	return b.String()
}

func finishSSE(finish string) string {
	var b strings.Builder
	writeData(&b, map[string]any{"choices": []any{map[string]any{"delta": map[string]any{}, "finish_reason": finish}}})
	b.WriteString("data: [DONE]\n\n")
	return b.String()
}

type harness struct {
	t        *testing.T
	root     string
	clock    *fakeClock
	rand     *seqRand
	platform *platformtest.Fake
	store    *store.SessionStore
	provider *fakeProvider
	events   *eventLog
	eng      *engine.Engine
	resolve  func(*domain.ChatRecord) (providers.Config, domain.Readiness)
}

type harnessOpts struct {
	compactionThreshold int
	toolTimeout         time.Duration
	clientTimeout       time.Duration
	resolve             func(*domain.ChatRecord) (providers.Config, domain.Readiness)
	platform            *platformtest.Fake
	root                string
}

func newHarness(t *testing.T, opts harnessOpts) *harness {
	t.Helper()
	root := opts.root
	if root == "" {
		root = t.TempDir()
	}
	if err := os.MkdirAll(filepath.Join(root, "attachments"), 0o755); err != nil {
		t.Fatal(err)
	}
	clock := newFakeClock()
	rand := &seqRand{}
	pl := opts.platform
	if pl == nil {
		pl = platformtest.New(root)
	}
	provider := newFakeProvider(t)
	events := newEventLog()
	h := &harness{
		t:        t,
		root:     root,
		clock:    clock,
		rand:     rand,
		platform: pl,
		store:    store.NewSessionStore(root),
		provider: provider,
		events:   events,
	}
	defaultResolve := func(*domain.ChatRecord) (providers.Config, domain.Readiness) {
		return providers.Config{
			Kind:    providers.KindOpenAICompatible,
			BaseURL: provider.server.URL,
			APIKey:  testAPIKey,
			ModelID: "test-model",
		}, domain.Readiness{
			Ready:    true,
			Provider: string(providers.KindOpenAICompatible),
			ModelID:  "test-model",
		}
	}
	h.resolve = defaultResolve
	if opts.resolve != nil {
		h.resolve = opts.resolve
	}
	clientTimeout := opts.clientTimeout
	if clientTimeout == 0 {
		clientTimeout = 5 * time.Second
	}
	client := providers.NewClient(providers.Options{RequestTimeout: clientTimeout})
	h.eng = engine.New(engine.Deps{
		Store:                     h.store,
		Client:                    client,
		Platform:                  pl,
		AttachmentsRoot:           filepath.Join(root, "attachments"),
		ResolveModel:              func(rec *domain.ChatRecord) (providers.Config, domain.Readiness) { return h.resolve(rec) },
		Emit:                      events.emit,
		Clock:                     clock.Now,
		Rand:                      rand,
		CompactionThresholdTokens: opts.compactionThreshold,
		ToolTimeout:               opts.toolTimeout,
	})
	return h
}

func (h *harness) createSession(id, kind string) *domain.ChatRecord {
	h.t.Helper()
	now := h.clock.Now()
	rec := &domain.ChatRecord{
		ID:        id,
		Title:     "Test Session",
		CreatedAt: domain.FormatTimestamp(now),
		UpdatedAt: domain.FormatTimestamp(now),
		Messages:  []domain.LhMessage{},
		Kind:      kind,
	}
	if err := h.store.Save(rec); err != nil {
		h.t.Fatal(err)
	}
	return rec
}

func (h *harness) load(id string) *domain.ChatRecord {
	h.t.Helper()
	rec, err := h.store.Load(id)
	if err != nil {
		h.t.Fatalf("load %s: %v", id, err)
	}
	return rec
}

func (h *harness) save(rec *domain.ChatRecord) {
	h.t.Helper()
	if err := h.store.Save(rec); err != nil {
		h.t.Fatal(err)
	}
}

func appError(t *testing.T, err error) *domain.AppError {
	t.Helper()
	if err == nil {
		t.Fatalf("expected an error, got nil")
	}
	var appErr *domain.AppError
	if !asAppError(err, &appErr) {
		t.Fatalf("error %v (%T) is not *domain.AppError", err, err)
	}
	return appErr
}

func asAppError(err error, target **domain.AppError) bool {
	if e, ok := err.(*domain.AppError); ok {
		*target = e
		return true
	}
	return false
}

func assertContiguousRevisions(t *testing.T, events []domain.SessionEvent) {
	t.Helper()
	// The app service owns the per-Session revision sequence; engine-level
	// emitters deliver raw events whose SessionID must still be present.
	for i, ev := range events {
		if ev.SessionID == "" {
			t.Fatalf("event %d (%s) has no sessionId", i, ev.Type)
		}
	}
}

func toolResultFor(rec *domain.ChatRecord, callID string) *domain.LhMessage {
	for i := range rec.Messages {
		m := rec.Messages[i]
		if m.Role == domain.RoleToolResult && m.ToolCallID == callID {
			return &rec.Messages[i]
		}
	}
	return nil
}

func assistantMessages(rec *domain.ChatRecord) []domain.LhMessage {
	var out []domain.LhMessage
	for _, m := range rec.Messages {
		if m.Role == domain.RoleAssistant {
			out = append(out, m)
		}
	}
	return out
}

func contentText(m domain.LhMessage) string {
	var blocks []map[string]any
	if err := json.Unmarshal(m.Content, &blocks); err == nil {
		var parts []string
		for _, b := range blocks {
			if b["type"] == "text" {
				if s, ok := b["text"].(string); ok {
					parts = append(parts, s)
				}
			}
		}
		return strings.Join(parts, "\n")
	}
	var s string
	if err := json.Unmarshal(m.Content, &s); err == nil {
		return s
	}
	return ""
}

func detailsMap(t *testing.T, m domain.LhMessage) map[string]any {
	t.Helper()
	var out map[string]any
	if err := json.Unmarshal(m.Details, &out); err != nil {
		t.Fatalf("details %s: %v", string(m.Details), err)
	}
	return out
}

func compactAnswerJSON(t *testing.T, m domain.LhMessage) map[string]any {
	t.Helper()
	text := contentText(m)
	var out map[string]any
	if err := json.Unmarshal([]byte(text), &out); err != nil {
		t.Fatalf("compact answer %q: %v", text, err)
	}
	return out
}

func isNullDetails(raw []byte) bool {
	trimmed := strings.TrimSpace(string(raw))
	return trimmed == "" || trimmed == "null"
}
