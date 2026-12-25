package engine_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Qxy0happy/learnharness-mobile/internal/domain"
	"github.com/Qxy0happy/learnharness-mobile/internal/prompts"
)

func writeSandboxFile(t *testing.T, root, rel, content string) {
	t.Helper()
	full := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestFileToolsSandboxOverReferencedAttachments(t *testing.T) {
	t.Parallel()
	h := newHarness(t, harnessOpts{})
	h.createSession("sess_files", domain.KindTeach)
	attRoot := filepath.Join(h.root, "attachments")
	writeSandboxFile(t, attRoot, "pack/notes/readme.txt", "line one\nfind me\nline three\n")
	writeSandboxFile(t, attRoot, "pack/notes/guide.md", "# Guide\nFind Me too\n")
	writeSandboxFile(t, attRoot, "pack/data.bin", "binary")
	writeSandboxFile(t, attRoot, "pack/unreferenced.txt", "secret unreferenced")
	writeSandboxFile(t, attRoot, "outside/secret.txt", "outside secret")

	rec := h.load("sess_files")
	rec.Attachments = []domain.Attachment{
		{ID: "att_readme", DisplayName: "Readme", RelPath: "pack/notes/readme.txt", Kind: domain.AttachmentKindText, Readable: true, Bytes: 28},
		{ID: "att_guide", DisplayName: "Guide", RelPath: "pack/notes/guide.md", Kind: domain.AttachmentKindMarkdown, Readable: true, Bytes: 19},
		{ID: "att_bin", DisplayName: "Binary", RelPath: "pack/data.bin", Kind: domain.AttachmentKindOther, Readable: false, Bytes: 6},
		{ID: "att_unreferenced", DisplayName: "Unreferenced", RelPath: "pack/unreferenced.txt", Kind: domain.AttachmentKindText, Readable: true, Bytes: 21},
	}
	h.save(rec)

	h.provider.push(
		scriptedResponse{Calls: []scriptedCall{
			{ID: "call_read", Name: "read", Arguments: `{"path":"pack/notes/readme.txt"}`},
			{ID: "call_read_window", Name: "read", Arguments: `{"path":"pack/notes/readme.txt","offset":2,"limit":1}`},
			{ID: "call_ls", Name: "ls", Arguments: `{"path":"pack/notes"}`},
			{ID: "call_find", Name: "find", Arguments: `{"pattern":"*.md","path":"pack"}`},
			{ID: "call_grep", Name: "grep", Arguments: `{"pattern":"FIND ME","path":"pack","ignoreCase":true}`},
		}},
		scriptedResponse{Text: "Files inspected."},
		scriptedResponse{Calls: []scriptedCall{
			{ID: "call_escape", Name: "read", Arguments: `{"path":"../outside/secret.txt"}`},
			{ID: "call_absolute", Name: "ls", Arguments: `{"path":"/"}`},
			{ID: "call_unreadable", Name: "read", Arguments: `{"path":"pack/data.bin"}`},
			{ID: "call_unreferenced", Name: "read", Arguments: `{"path":"pack/unreferenced.txt"}`},
			{ID: "call_missing", Name: "read", Arguments: `{"path":"outside/secret.txt"}`},
			{ID: "call_grep_none", Name: "grep", Arguments: `{"pattern":"secret","path":"pack"}`},
		}},
		scriptedResponse{Text: "Done."},
	)

	if err := h.eng.StartTurn("sess_files", "Inspect my files.", []string{"att_readme", "att_guide", "att_bin"}); err != nil {
		t.Fatalf("StartTurn: %v", err)
	}
	h.eng.Wait("sess_files")
	rec = h.load("sess_files")

	read := toolResultFor(rec, "call_read")
	if read == nil || read.IsError || !strings.Contains(contentText(*read), "find me") {
		t.Fatalf("read = %+v", read)
	}
	var readDetails string
	if err := jsonUnmarshal(read.Details, &readDetails); err != nil || !strings.Contains(readDetails, "line one") {
		t.Fatalf("read details = %s err=%v", string(read.Details), err)
	}
	window := toolResultFor(rec, "call_read_window")
	if window == nil || window.IsError || strings.TrimSpace(contentText(*window)) != "find me" {
		t.Fatalf("window read = %+v content=%q", window, contentText(*window))
	}
	ls := toolResultFor(rec, "call_ls")
	if ls == nil || ls.IsError || !strings.Contains(contentText(*ls), "readme.txt (text, readable)") || !strings.Contains(contentText(*ls), "guide.md (markdown, readable)") {
		t.Fatalf("ls = %+v content=%q", ls, contentText(*ls))
	}
	find := toolResultFor(rec, "call_find")
	if find == nil || find.IsError || !strings.Contains(contentText(*find), "notes/guide.md") {
		t.Fatalf("find = %+v content=%q", find, contentText(*find))
	}
	grep := toolResultFor(rec, "call_grep")
	if grep == nil || grep.IsError || !strings.Contains(contentText(*grep), "readme.txt:2: find me") || !strings.Contains(contentText(*grep), "guide.md:2: Find Me too") {
		t.Fatalf("grep = %+v content=%q", grep, contentText(*grep))
	}

	// Prompt manifest lists only referenced attachments (display name + relPath).
	system := h.provider.requests()[0].system()
	for _, want := range []string{"Readme", "`pack/notes/readme.txt`", "Guide", "`pack/notes/guide.md`", "Binary", "`pack/data.bin`"} {
		if !strings.Contains(system, want) {
			t.Fatalf("system prompt missing manifest entry %q", want)
		}
	}
	if strings.Contains(system, "Unreferenced") || strings.Contains(system, "unreferenced.txt") || strings.Contains(system, "outside/secret") {
		t.Fatalf("system prompt leaked unreferenced attachment")
	}
	if !strings.Contains(system, prompts.AttachmentManifestHeader) {
		t.Fatalf("system prompt missing manifest header")
	}

	// Second turn: errors never touch non-session files or unreferenced attachments.
	if err := h.eng.StartTurn("sess_files", "Try escaping.", nil); err != nil {
		t.Fatalf("StartTurn 2: %v", err)
	}
	h.eng.Wait("sess_files")
	rec = h.load("sess_files")
	escape := toolResultFor(rec, "call_escape")
	if escape == nil || !escape.IsError || !strings.Contains(contentText(*escape), "Access denied") {
		t.Fatalf("escape = %+v content=%q", escape, contentText(*escape))
	}
	absolute := toolResultFor(rec, "call_absolute")
	if absolute == nil || !absolute.IsError || !strings.Contains(contentText(*absolute), "Access denied") {
		t.Fatalf("absolute = %+v content=%q", absolute, contentText(*absolute))
	}
	unreadable := toolResultFor(rec, "call_unreadable")
	if unreadable == nil || !unreadable.IsError || !strings.Contains(contentText(*unreadable), "Unsupported attachment type") {
		t.Fatalf("unreadable = %+v content=%q", unreadable, contentText(*unreadable))
	}
	unreferenced := toolResultFor(rec, "call_unreferenced")
	if unreferenced == nil || !unreferenced.IsError || !strings.Contains(contentText(*unreferenced), "Path not found") {
		t.Fatalf("unreferenced = %+v content=%q", unreferenced, contentText(*unreferenced))
	}
	missing := toolResultFor(rec, "call_missing")
	if missing == nil || !missing.IsError || !strings.Contains(contentText(*missing), "Path not found") {
		t.Fatalf("missing = %+v content=%q", missing, contentText(*missing))
	}
	grepNone := toolResultFor(rec, "call_grep_none")
	if grepNone == nil || grepNone.IsError || !strings.Contains(contentText(*grepNone), "No matches found") {
		t.Fatalf("grep none = %+v content=%q", grepNone, contentText(*grepNone))
	}
	if strings.Contains(contentText(*missing), "outside secret") {
		t.Fatalf("sandbox leaked outside file contents")
	}
	assertContiguousRevisions(t, h.events.snapshot())
}

func jsonUnmarshal(raw []byte, target any) error {
	return json.Unmarshal(raw, target)
}
