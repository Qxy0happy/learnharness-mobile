package filesandbox

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"
)

func writeFile(t *testing.T, root, rel string, data []byte) {
	t.Helper()
	full := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, data, 0o644); err != nil {
		t.Fatal(err)
	}
}

func makeMinimalPDF(text string) []byte {
	content := fmt.Sprintf("BT /F1 24 Tf 72 720 Td (%s) Tj ET", text)
	objects := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Resources << /Font << /F1 4 0 R >> >> /Contents 5 0 R >>",
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>",
		fmt.Sprintf("<< /Length %d >>\nstream\n%s\nendstream", len(content), content),
	}
	var buf bytes.Buffer
	buf.WriteString("%PDF-1.4\n")
	offsets := make([]int, len(objects))
	for i, body := range objects {
		offsets[i] = buf.Len()
		fmt.Fprintf(&buf, "%d 0 obj\n%s\nendobj\n", i+1, body)
	}
	xref := buf.Len()
	fmt.Fprintf(&buf, "xref\n0 %d\n", len(objects)+1)
	buf.WriteString("0000000000 65535 f \n")
	for _, off := range offsets {
		fmt.Fprintf(&buf, "%010d 00000 n \n", off)
	}
	fmt.Fprintf(&buf, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(objects)+1, xref)
	return buf.Bytes()
}

func newFixture(t *testing.T) (*Sandbox, string) {
	t.Helper()
	root := t.TempDir()
	writeFile(t, root, "pack-1/notes/readme.txt", []byte("line one\nline two\nfind me\n"))
	writeFile(t, root, "pack-1/notes/guide.md", []byte("# Guide\nFind Me too\n"))
	writeFile(t, root, "pack-1/paper.pdf", makeMinimalPDF("Sandbox PDF Extraction Text"))
	writeFile(t, root, "pack-1/data.bin", []byte{0, 1, 2})
	writeFile(t, root, "pack-1/unreferenced.txt", []byte("unreferenced find me"))
	writeFile(t, root, "outside/secret.txt", []byte("outside secret find me"))
	writeFile(t, root, "outside2/file.txt", []byte("symlink dir secret"))
	if err := os.Symlink(filepath.Join(root, "outside", "secret.txt"), filepath.Join(root, "pack-1", "link.txt")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if err := os.Symlink(filepath.Join(root, "outside2"), filepath.Join(root, "pack-1", "linkdir")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	sb := New(root, []Entry{
		{RelPath: "pack-1/notes/readme.txt", Kind: "text", Readable: true},
		{RelPath: "pack-1/notes/guide.md", Kind: "markdown", Readable: true},
		{RelPath: "pack-1/paper.pdf", Kind: "pdf", Readable: true},
		{RelPath: "pack-1/data.bin", Kind: "other", Readable: false},
		{RelPath: "pack-1/link.txt", Kind: "text", Readable: true},
		{RelPath: "pack-1/linkdir/file.txt", Kind: "text", Readable: true},
	})
	return sb, root
}

func TestReadTextAndMarkdown(t *testing.T) {
	sb, _ := newFixture(t)

	got, err := sb.Read("pack-1/notes/readme.txt")
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	if got != "line one\nline two\nfind me\n" {
		t.Fatalf("Read = %q", got)
	}
	got, err = sb.Read("./pack-1/notes/./guide.md")
	if err != nil {
		t.Fatalf("Read normalized: %v", err)
	}
	if got != "# Guide\nFind Me too\n" {
		t.Fatalf("Read guide = %q", got)
	}

	errCases := []struct {
		path    string
		wantSub string
	}{
		{"missing.txt", "Path not found"},
		{"pack-1/notes", "Is a directory"},
		{"../outside/secret.txt", "Access denied"},
		{"pack-1/../../outside/secret.txt", "Access denied"},
		{"/etc/passwd", "Access denied"},
		{"outside/secret.txt", "Path not found"},
		{"pack-1/unreferenced.txt", "Path not found"},
		{"pack-1/data.bin", "other"},
		{"pack-1/data.bin", "Unsupported"},
		{"pack-1/link.txt", "symlink"},
		{"pack-1/linkdir/file.txt", "symlink"},
	}
	for _, tc := range errCases {
		t.Run(tc.path, func(t *testing.T) {
			if _, err := sb.Read(tc.path); err == nil || !strings.Contains(err.Error(), tc.wantSub) {
				t.Fatalf("Read(%q) err = %v, want %q", tc.path, err, tc.wantSub)
			}
		})
	}
}

func TestReadUnreadableAttachment(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "broken.pdf", []byte("not a pdf"))
	writeFile(t, root, "notes.md", []byte("text"))
	sb := New(root, []Entry{
		{RelPath: "broken.pdf", Kind: "pdf", Readable: false},
		{RelPath: "notes.md", Kind: "markdown", Readable: false},
		{RelPath: "later.pdf", Kind: "pdf", Readable: true},
	})
	if _, err := sb.Read("broken.pdf"); err == nil || !strings.Contains(err.Error(), "not readable") || !strings.Contains(err.Error(), "pdf") {
		t.Fatalf("broken.pdf err = %v", err)
	}
	if _, err := sb.Read("notes.md"); err == nil || !strings.Contains(err.Error(), "not readable") || !strings.Contains(err.Error(), "markdown") {
		t.Fatalf("notes.md err = %v", err)
	}
	// A readable PDF that still cannot be parsed reports a clear extraction error.
	writeFile(t, root, "later.pdf", []byte("not a pdf"))
	if _, err := sb.Read("later.pdf"); err == nil || !strings.Contains(err.Error(), "PDF") {
		t.Fatalf("later.pdf err = %v", err)
	}
}

func TestReadPDF(t *testing.T) {
	sb, _ := newFixture(t)
	got, err := sb.Read("pack-1/paper.pdf")
	if err != nil {
		t.Fatalf("Read PDF: %v", err)
	}
	if !strings.Contains(got, "Sandbox PDF Extraction Text") {
		t.Fatalf("PDF text = %q", got)
	}
}

func TestReadTruncatesAtLimitWithoutSplittingUTF8(t *testing.T) {
	root := t.TempDir()
	content := strings.Repeat("a", MaxReadBytes-1) + "é" + "tail"
	writeFile(t, root, "big.txt", []byte(content))
	sb := New(root, []Entry{{RelPath: "big.txt", Kind: "text", Readable: true}})

	got, err := sb.Read("big.txt")
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	if !strings.Contains(got, "Truncated") || !strings.Contains(got, "256 KiB") {
		t.Fatalf("missing truncation notice: %q", got[len(got)-80:])
	}
	payload, _, _ := strings.Cut(got, "\n\n[Truncated")
	if len(payload) > MaxReadBytes {
		t.Fatalf("payload = %d bytes, limit %d", len(payload), MaxReadBytes)
	}
	if !utf8.ValidString(payload) {
		t.Fatal("truncated payload is not valid UTF-8")
	}
	if len(payload) != MaxReadBytes-1 {
		t.Fatalf("payload len = %d, want %d (partial rune trimmed)", len(payload), MaxReadBytes-1)
	}
}

func TestLS(t *testing.T) {
	sb, _ := newFixture(t)

	cases := []struct {
		path string
		want string
	}{
		{".", "pack-1/"},
		{"pack-1", "data.bin (other, unreadable)\nnotes/\npaper.pdf (pdf, readable)"},
		{"pack-1/notes", "guide.md (markdown, readable)\nreadme.txt (text, readable)"},
	}
	for _, tc := range cases {
		got, err := sb.LS(tc.path)
		if err != nil {
			t.Fatalf("LS(%q): %v", tc.path, err)
		}
		if got != tc.want {
			t.Fatalf("LS(%q) = %q, want %q", tc.path, got, tc.want)
		}
		again, err := sb.LS(tc.path)
		if err != nil || again != got {
			t.Fatalf("LS(%q) not deterministic: %v", tc.path, err)
		}
	}

	if _, err := sb.LS("pack-1/data.bin"); err == nil || !strings.Contains(err.Error(), "Not a directory") {
		t.Fatalf("LS file err = %v", err)
	}
	if _, err := sb.LS("nope"); err == nil || !strings.Contains(err.Error(), "Path not found") {
		t.Fatalf("LS missing err = %v", err)
	}
	for _, p := range []string{"/", "../", "pack-1/../../outside"} {
		if _, err := sb.LS(p); err == nil || !strings.Contains(err.Error(), "Access denied") {
			t.Fatalf("LS(%q) err = %v", p, err)
		}
	}

	empty := New(t.TempDir(), nil)
	got, err := empty.LS(".")
	if err != nil {
		t.Fatalf("LS empty: %v", err)
	}
	if got != "Directory is empty" {
		t.Fatalf("LS empty = %q", got)
	}
}

func TestLSBounds(t *testing.T) {
	t.Run("entry limit", func(t *testing.T) {
		root := t.TempDir()
		entries := make([]Entry, 0, 505)
		for i := range 505 {
			name := fmt.Sprintf("f%04d.txt", i)
			writeFile(t, root, name, []byte("x"))
			entries = append(entries, Entry{RelPath: name, Kind: "text", Readable: true})
		}
		sb := New(root, entries)
		got, err := sb.LS(".")
		if err != nil {
			t.Fatal(err)
		}
		payload, _, ok := strings.Cut(got, "\n\n[Truncated")
		if !ok || !strings.Contains(got, "500 entries") {
			t.Fatalf("missing entry limit notice: %q", got[len(got)-100:])
		}
		if lines := strings.Split(payload, "\n"); len(lines) != 500 {
			t.Fatalf("lines = %d, want 500", len(lines))
		}
	})

	t.Run("byte limit", func(t *testing.T) {
		root := t.TempDir()
		entries := make([]Entry, 0, 420)
		for i := range 420 {
			name := strings.Repeat("a", 100) + fmt.Sprintf("-%03d.txt", i)
			writeFile(t, root, name, []byte("x"))
			entries = append(entries, Entry{RelPath: name, Kind: "text", Readable: true})
		}
		sb := New(root, entries)
		got, err := sb.LS(".")
		if err != nil {
			t.Fatal(err)
		}
		payload, _, ok := strings.Cut(got, "\n\n[Truncated")
		if !ok || !strings.Contains(got, "50.0KB") {
			t.Fatalf("missing byte limit notice: %q", got[len(got)-100:])
		}
		if len(payload) > maxOutputBytes {
			t.Fatalf("payload = %d bytes, limit %d", len(payload), maxOutputBytes)
		}
	})
}

func TestFind(t *testing.T) {
	sb, _ := newFixture(t)
	cases := []struct {
		pattern string
		path    string
		want    string
	}{
		{"*.txt", ".", "pack-1/notes/readme.txt"},
		{"*.md", ".", "pack-1/notes/guide.md"},
		{"*.md", "pack-1/notes", "pack-1/notes/guide.md"},
		{"notes/*.txt", ".", "pack-1/notes/readme.txt"},
		{"*.{txt,md}", "pack-1/notes", "pack-1/notes/guide.md\npack-1/notes/readme.txt"},
		{"**/paper.pdf", ".", "pack-1/paper.pdf"},
		{"*.pdf", ".", "pack-1/paper.pdf"},
		{"readme.???", ".", "pack-1/notes/readme.txt"},
		{"*.bin", ".", "pack-1/data.bin"},
		{"nothing*", ".", "No files found matching pattern"},
	}
	for _, tc := range cases {
		t.Run(tc.pattern+"@"+tc.path, func(t *testing.T) {
			got, err := sb.Find(tc.pattern, tc.path)
			if err != nil {
				t.Fatalf("Find: %v", err)
			}
			if got != tc.want {
				t.Fatalf("Find(%q, %q) = %q, want %q", tc.pattern, tc.path, got, tc.want)
			}
			again, err := sb.Find(tc.pattern, tc.path)
			if err != nil || again != got {
				t.Fatalf("Find not deterministic: %v", err)
			}
		})
	}

	if _, err := sb.Find("*.txt", "pack-1/paper.pdf"); err == nil || !strings.Contains(err.Error(), "Not a directory") {
		t.Fatalf("Find file path err = %v", err)
	}
	if _, err := sb.Find("*.txt", "missing"); err == nil || !strings.Contains(err.Error(), "Path not found") {
		t.Fatalf("Find missing path err = %v", err)
	}
	if _, err := sb.Find("*.txt", "../outside"); err == nil || !strings.Contains(err.Error(), "Access denied") {
		t.Fatalf("Find escape err = %v", err)
	}
	if _, err := sb.Find("", "."); err == nil {
		t.Fatal("Find empty pattern should fail")
	}
}

func TestFindBounds(t *testing.T) {
	root := t.TempDir()
	entries := make([]Entry, 0, 1005)
	for i := range 1005 {
		name := fmt.Sprintf("f%04d.txt", i)
		writeFile(t, root, name, []byte("x"))
		entries = append(entries, Entry{RelPath: name, Kind: "text", Readable: true})
	}
	sb := New(root, entries)
	got, err := sb.Find("*.txt", ".")
	if err != nil {
		t.Fatal(err)
	}
	payload, _, ok := strings.Cut(got, "\n\n[Truncated")
	if !ok || !strings.Contains(got, "1000 results") {
		t.Fatalf("missing results limit notice: %q", got[len(got)-120:])
	}
	if lines := strings.Split(payload, "\n"); len(lines) != 1000 {
		t.Fatalf("lines = %d, want 1000", len(lines))
	}
}

func TestGrep(t *testing.T) {
	sb, _ := newFixture(t)
	cases := []struct {
		pattern string
		path    string
		want    string
	}{
		{"find me", ".", "pack-1/notes/readme.txt:3: find me"},
		{"(?i)find me", ".", "pack-1/notes/guide.md:2: Find Me too\npack-1/notes/readme.txt:3: find me"},
		{"Sandbox PDF", ".", "pack-1/paper.pdf:1: Sandbox PDF Extraction Text"},
		{"secret|unreferenced", ".", "No matches found"},
		{"line", "pack-1/notes/readme.txt", "pack-1/notes/readme.txt:1: line one\npack-1/notes/readme.txt:2: line two"},
		{"line", "pack-1/notes", "pack-1/notes/readme.txt:1: line one\npack-1/notes/readme.txt:2: line two"},
	}
	for _, tc := range cases {
		t.Run(tc.pattern+"@"+tc.path, func(t *testing.T) {
			got, err := sb.Grep(tc.pattern, tc.path)
			if err != nil {
				t.Fatalf("Grep: %v", err)
			}
			if got != tc.want {
				t.Fatalf("Grep(%q, %q) = %q, want %q", tc.pattern, tc.path, got, tc.want)
			}
			again, err := sb.Grep(tc.pattern, tc.path)
			if err != nil || again != got {
				t.Fatalf("Grep not deterministic: %v", err)
			}
		})
	}

	if _, err := sb.Grep("[", "."); err == nil || !strings.Contains(strings.ToLower(err.Error()), "invalid") {
		t.Fatalf("Grep invalid regex err = %v", err)
	}
	if _, err := sb.Grep("", "."); err == nil {
		t.Fatal("Grep empty pattern should fail")
	}
	if _, err := sb.Grep("find", "../outside"); err == nil || !strings.Contains(err.Error(), "Access denied") {
		t.Fatalf("Grep escape err = %v", err)
	}
	if _, err := sb.Grep("x", "missing"); err == nil || !strings.Contains(err.Error(), "Path not found") {
		t.Fatalf("Grep missing err = %v", err)
	}
	if _, err := sb.Grep("find", "pack-1/data.bin"); err == nil || !strings.Contains(err.Error(), "other") {
		t.Fatalf("Grep unsupported err = %v", err)
	}
}

func TestGrepLineTruncationAndBounds(t *testing.T) {
	t.Run("line truncation", func(t *testing.T) {
		root := t.TempDir()
		line := "needle" + strings.Repeat("x", 600)
		writeFile(t, root, "long.txt", []byte(line+"\n"))
		sb := New(root, []Entry{{RelPath: "long.txt", Kind: "text", Readable: true}})
		got, err := sb.Grep("needle", "long.txt")
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(got, strings.Repeat("x", 501)) {
			t.Fatalf("line was not truncated: %q", got)
		}
		if !strings.Contains(got, "truncated") || !strings.Contains(got, "500") {
			t.Fatalf("missing line truncation notice: %q", got)
		}
	})

	t.Run("match limit", func(t *testing.T) {
		root := t.TempDir()
		var b strings.Builder
		for range 150 {
			b.WriteString("match\n")
		}
		writeFile(t, root, "many.txt", []byte(b.String()))
		sb := New(root, []Entry{{RelPath: "many.txt", Kind: "text", Readable: true}})
		got, err := sb.Grep("match", "many.txt")
		if err != nil {
			t.Fatal(err)
		}
		payload, _, ok := strings.Cut(got, "\n\n[Truncated")
		if !ok || !strings.Contains(got, "100 matches") {
			t.Fatalf("missing match limit notice: %q", got[len(got)-120:])
		}
		lines := strings.Split(payload, "\n")
		if len(lines) != 100 {
			t.Fatalf("lines = %d, want 100", len(lines))
		}
		if lines[0] != "many.txt:1: match" || lines[99] != "many.txt:100: match" {
			t.Fatalf("unexpected first/last line: %q / %q", lines[0], lines[99])
		}
	})

	t.Run("byte limit", func(t *testing.T) {
		root := t.TempDir()
		var b strings.Builder
		for range 150 {
			b.WriteString("match")
			b.WriteString(strings.Repeat("a", 600))
			b.WriteString("\n")
		}
		writeFile(t, root, "big.txt", []byte(b.String()))
		sb := New(root, []Entry{{RelPath: "big.txt", Kind: "text", Readable: true}})
		got, err := sb.Grep("match", "big.txt")
		if err != nil {
			t.Fatal(err)
		}
		payload, _, ok := strings.Cut(got, "\n\n[Truncated")
		if !ok || !strings.Contains(got, "50.0KB") {
			t.Fatalf("missing byte limit notice: %q", got[len(got)-120:])
		}
		if len(payload) > maxOutputBytes {
			t.Fatalf("payload = %d bytes, limit %d", len(payload), maxOutputBytes)
		}
		if strings.Contains(got, "100 matches") {
			t.Fatalf("expected byte limit before match limit: %q", got[len(got)-120:])
		}
	})
}

func TestNewIgnoresUnsafeEntries(t *testing.T) {
	parent := t.TempDir()
	root := filepath.Join(parent, "attachments")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, parent, "secret.txt", []byte("secret"))
	sb := New(root, []Entry{
		{RelPath: "../secret.txt", Kind: "text", Readable: true},
		{RelPath: "/etc/passwd", Kind: "text", Readable: true},
		{RelPath: "a/../../secret.txt", Kind: "text", Readable: true},
		{RelPath: ".", Kind: "text", Readable: true},
		{RelPath: `C:\secret.txt`, Kind: "text", Readable: true},
	})
	got, err := sb.LS(".")
	if err != nil {
		t.Fatal(err)
	}
	if got != "Directory is empty" {
		t.Fatalf("unsafe entries exposed: %q", got)
	}
	if _, err := sb.Read("../secret.txt"); err == nil || !strings.Contains(err.Error(), "Access denied") {
		t.Fatalf("Read escape err = %v", err)
	}
	if _, err := sb.Read("secret.txt"); err == nil || !strings.Contains(err.Error(), "Path not found") {
		t.Fatalf("Read secret err = %v", err)
	}
}

func TestReadPDFFullTextBeyondPreview(t *testing.T) {
	root := t.TempDir()
	long := "begin " + strings.Repeat("x", 5000) + " tailend"
	writeFile(t, root, "long.pdf", makeMinimalPDF(long))
	sb := New(root, []Entry{{RelPath: "long.pdf", Kind: "pdf", Readable: true}})

	got, err := sb.Read("long.pdf")
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	if !strings.Contains(got, "tailend") || len(got) < 5000 {
		t.Fatalf("PDF read truncated before end: len=%d contains tailend=%v", len(got), strings.Contains(got, "tailend"))
	}
	grep, err := sb.Grep("tailend", "long.pdf")
	if err != nil {
		t.Fatalf("Grep: %v", err)
	}
	if !strings.Contains(grep, "long.pdf:") || !strings.Contains(grep, "begin") || !strings.Contains(grep, "Truncated") {
		t.Fatalf("PDF grep = %q", grep)
	}
}

func TestAdvertisedFileToolParameters(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "a.txt", []byte("alpha\nneedle\nbeta\ngamma\n"))
	writeFile(t, root, "b.md", []byte("other\nneedle here\nend\n"))
	writeFile(t, root, "c.txt", []byte("needle third\n"))
	sb := New(root, []Entry{
		{RelPath: "a.txt", Kind: "text", Readable: true},
		{RelPath: "b.md", Kind: "markdown", Readable: true},
		{RelPath: "c.txt", Kind: "text", Readable: true},
	})

	ls, err := sb.LS(".", 1)
	if err != nil || !strings.Contains(ls, "1 entries limit") || !strings.HasPrefix(ls, "a.txt") {
		t.Fatalf("LS limit = %q, %v", ls, err)
	}
	find, err := sb.Find("*.txt", ".", 1)
	if err != nil || !strings.Contains(find, "1 results limit reached") || !strings.HasPrefix(find, "a.txt") {
		t.Fatalf("Find limit = %q, %v", find, err)
	}
	globbed, err := sb.Grep("needle", ".", GrepOptions{Glob: "*.md"})
	if err != nil || globbed != "b.md:2: needle here" {
		t.Fatalf("Grep glob = %q, %v", globbed, err)
	}
	limited, err := sb.Grep("needle", ".", GrepOptions{Limit: 1})
	if err != nil || !strings.Contains(limited, "1 matches limit reached") || strings.Contains(limited, "b.md") {
		t.Fatalf("Grep limit = %q, %v", limited, err)
	}
	contextual, err := sb.Grep("needle", "a.txt", GrepOptions{Context: 1})
	wantContext := "a.txt-1- alpha\na.txt:2: needle\na.txt-3- beta"
	if err != nil || contextual != wantContext {
		t.Fatalf("Grep context = %q, %v; want %q", contextual, err, wantContext)
	}
}
