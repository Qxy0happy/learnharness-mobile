package providers_test

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Qxy0happy/learnharness-mobile/internal/providers"
)

type capturedRequest struct {
	Method string
	Path   string
	Host   string
	Header http.Header
	Body   []byte
}

func captureRequest(r *http.Request) capturedRequest {
	body, _ := io.ReadAll(r.Body)
	return capturedRequest{
		Method: r.Method,
		Path:   r.URL.Path,
		Host:   r.Host,
		Header: r.Header.Clone(),
		Body:   body,
	}
}

func errAsProviderError(err error) (*providers.ProviderError, bool) {
	return errors.AsType[*providers.ProviderError](err)
}

// sseServer starts a loopback server that hands each request to handle and
// streams the returned raw SSE body. The request is delivered to the channel
// before any response bytes so tests can assert on it after the client call
// returns.
func sseServer(t *testing.T, handle func(capturedRequest) string) (*httptest.Server, <-chan capturedRequest) {
	t.Helper()
	requests := make(chan capturedRequest, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		req := captureRequest(r)
		requests <- req
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, handle(req))
	}))
	t.Cleanup(server.Close)
	return server, requests
}

// staticServer returns a fixed HTTP response for every request.
func staticServer(t *testing.T, status int, body string) (*httptest.Server, <-chan capturedRequest) {
	t.Helper()
	requests := make(chan capturedRequest, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		req := captureRequest(r)
		requests <- req
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(server.Close)
	return server, requests
}
