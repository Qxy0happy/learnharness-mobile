package spike

import (
	"archive/zip"
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type zipEntry struct {
	name  string
	data  []byte
	mode  os.FileMode
	flags uint16
}

func writeZipEntries(t *testing.T, path string, entries []zipEntry) error {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	zw := zip.NewWriter(f)
	for _, entry := range entries {
		header := &zip.FileHeader{Name: entry.name, Method: zip.Deflate, Flags: entry.flags}
		if entry.mode != 0 {
			header.SetMode(entry.mode)
		}
		w, err := zw.CreateHeader(header)
		if err != nil {
			_ = zw.Close()
			return err
		}
		if _, err := w.Write(entry.data); err != nil {
			_ = zw.Close()
			return err
		}
	}
	return zw.Close()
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

func TestImportZipExtractsAndClassifies(t *testing.T) {
	root := t.TempDir()
	attachments := filepath.Join(root, "attachments")
	zipPath := filepath.Join(root, "course-pack.zip")
	entries := []zipEntry{
		{name: "notes/readme.txt", data: []byte("hello\tworld\nsecond line")},
		{name: "paper.pdf", data: makeMinimalPDF("Spike Extracted PDF")},
		{name: "data.bin", data: []byte{0, 1, 2, 3}},
		{name: "empty/", mode: os.ModeDir | 0o755},
	}
	if err := writeZipEntries(t, zipPath, entries); err != nil {
		t.Fatal(err)
	}

	outcome, err := ImportFile(zipPath, attachments, time.Unix(1700000000, 0))
	if err != nil {
		t.Fatalf("ImportFile: %v", err)
	}
	if !strings.HasPrefix(outcome.Dir, "course-pack-") {
		t.Fatalf("unexpected dir %q", outcome.Dir)
	}
	if len(outcome.Files) != 3 {
		t.Fatalf("files = %#v", outcome.Files)
	}
	bySuffix := map[string]ImportedFile{}
	for _, f := range outcome.Files {
		bySuffix[filepath.Base(f.Path)] = f
	}
	text := bySuffix["readme.txt"]
	if text.Kind != "text" || text.Preview != "hello world second line" {
		t.Fatalf("text file = %#v", text)
	}
	if _, err := os.Stat(filepath.Join(attachments, outcome.Dir, "notes", "readme.txt")); err != nil {
		t.Fatalf("extracted file missing: %v", err)
	}
	pdfFile := bySuffix["paper.pdf"]
	if pdfFile.Kind != "pdf" || pdfFile.PDFChars == 0 || !strings.Contains(pdfFile.Preview, "Spike Extracted PDF") {
		t.Fatalf("pdf file = %#v", pdfFile)
	}
	other := bySuffix["data.bin"]
	if other.Kind != "other" || other.Preview != "" {
		t.Fatalf("other file = %#v", other)
	}
}

func TestImportZipRejectsPathTraversal(t *testing.T) {
	root := t.TempDir()
	attachments := filepath.Join(root, "attachments")
	zipPath := filepath.Join(root, "evil.zip")
	if err := writeZipEntries(t, zipPath, []zipEntry{
		{name: "ok.txt", data: []byte("ok")},
		{name: "../escape.txt", data: []byte("nope")},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := ImportFile(zipPath, attachments, time.Now()); err == nil || !strings.Contains(err.Error(), "traversal") {
		t.Fatalf("expected traversal error, got %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "escape.txt")); !os.IsNotExist(err) {
		t.Fatalf("file escaped attachments root: %v", err)
	}
	leftovers, err := os.ReadDir(attachments)
	if err != nil {
		t.Fatal(err)
	}
	if len(leftovers) != 0 {
		t.Fatalf("leftover staging entries: %v", leftovers)
	}
}

func TestImportZipRejectsNestedArchiveAndSymlink(t *testing.T) {
	root := t.TempDir()
	attachments := filepath.Join(root, "attachments")

	nested := filepath.Join(root, "nested.zip")
	if err := writeZipEntries(t, nested, []zipEntry{
		{name: "inner.zip", data: []byte("not really a zip, but an archive name")},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := ImportFile(nested, attachments, time.Now()); err == nil || !strings.Contains(err.Error(), "nested archive") {
		t.Fatalf("expected nested archive error, got %v", err)
	}

	symlink := filepath.Join(root, "link.zip")
	if err := writeZipEntries(t, symlink, []zipEntry{
		{name: "link", data: []byte("/etc/passwd"), mode: os.ModeSymlink | 0o777},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := ImportFile(symlink, attachments, time.Now()); err == nil || !strings.Contains(err.Error(), "symlink") {
		t.Fatalf("expected symlink error, got %v", err)
	}
}

func TestImportZipRejectsEncryptedEntry(t *testing.T) {
	root := t.TempDir()
	zipPath := filepath.Join(root, "encrypted.zip")
	err := writeZipEntries(t, zipPath, []zipEntry{{name: "secret.txt", data: []byte("x"), flags: 1}})
	if err != nil {
		t.Skipf("zip writer cannot encode encrypted flag: %v", err)
	}
	if _, err := ImportFile(zipPath, filepath.Join(root, "attachments"), time.Now()); err == nil || !strings.Contains(err.Error(), "encrypted") {
		t.Fatalf("expected encrypted error, got %v", err)
	}
}

func TestImportZipRejectsTooManyEntries(t *testing.T) {
	root := t.TempDir()
	zipPath := filepath.Join(root, "many.zip")
	entries := make([]zipEntry, MaxEntries+1)
	for i := range entries {
		entries[i] = zipEntry{name: fmt.Sprintf("f%04d.txt", i), data: []byte("x")}
	}
	if err := writeZipEntries(t, zipPath, entries); err != nil {
		t.Fatal(err)
	}
	if _, err := ImportFile(zipPath, filepath.Join(root, "attachments"), time.Now()); err == nil || !strings.Contains(err.Error(), "entries; limit") {
		t.Fatalf("expected entry-count error, got %v", err)
	}
}

func TestImportPlainFile(t *testing.T) {
	root := t.TempDir()
	src := filepath.Join(root, "My Notes.md")
	if err := os.WriteFile(src, []byte("# Title\nbody"), 0o644); err != nil {
		t.Fatal(err)
	}
	outcome, err := ImportFile(src, filepath.Join(root, "attachments"), time.Unix(1700000000, 0))
	if err != nil {
		t.Fatal(err)
	}
	if len(outcome.Files) != 1 {
		t.Fatalf("files = %#v", outcome.Files)
	}
	f := outcome.Files[0]
	if f.Kind != "text" || !strings.HasSuffix(f.Path, "My_Notes.md") {
		t.Fatalf("file = %#v", f)
	}
	if !strings.Contains(f.Preview, "# Title body") {
		t.Fatalf("preview = %q", f.Preview)
	}
}

func TestCleanEntryName(t *testing.T) {
	cases := []struct {
		name    string
		want    string
		wantErr bool
	}{
		{name: "a/b.txt", want: "a/b.txt"},
		{name: "a/./b.txt", want: "a/b.txt"},
		{name: "../x", wantErr: true},
		{name: "a/../../x", wantErr: true},
		{name: "/abs.txt", wantErr: true},
		{name: `C:\evil.txt`, wantErr: true},
		{name: "a\x00b", wantErr: true},
		{name: ".", want: ""},
	}
	for _, tc := range cases {
		got, err := cleanEntryName(tc.name)
		if tc.wantErr {
			if err == nil {
				t.Errorf("cleanEntryName(%q) = %q, want error", tc.name, got)
			}
			continue
		}
		if err != nil || got != tc.want {
			t.Errorf("cleanEntryName(%q) = %q, %v; want %q", tc.name, got, err, tc.want)
		}
	}
}
