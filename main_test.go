package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/Qxy0happy/learnharness-mobile/internal/domain"
)

func TestMarshalAppError(t *testing.T) {
	raw := marshalAppError(domain.NewError(domain.CodeNotFound, "Session not found."))
	var got map[string]string
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("marshalAppError output invalid JSON %q: %v", raw, err)
	}
	if got["code"] != "not_found" || got["message"] != "Session not found." {
		t.Fatalf("marshaled AppError = %v", got)
	}

	wrapped := fmt.Errorf("wrapped: %w", domain.NewError(domain.CodeBusy, "A turn is already running."))
	raw = marshalAppError(wrapped)
	got = nil
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("wrapped marshal output invalid JSON %q: %v", raw, err)
	}
	if got["code"] != "busy" || got["message"] != "A turn is already running." {
		t.Fatalf("wrapped AppError = %v", got)
	}

	raw = marshalAppError(errors.New("plain failure"))
	got = nil
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("fallback marshal output invalid JSON %q: %v", raw, err)
	}
	if got["code"] != domain.CodeError || got["message"] != "plain failure" {
		t.Fatalf("fallback error = %v", got)
	}
	if raw := marshalAppError(nil); raw != nil {
		t.Fatalf("marshalAppError(nil) = %q, want nil", raw)
	}
	if !strings.Contains(string(marshalAppError(domain.NewError(domain.CodeBusy, "x"))), `"code":"busy"`) {
		t.Fatal("marshaled AppError missing code")
	}
}
