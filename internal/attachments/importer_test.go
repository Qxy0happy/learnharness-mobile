package attachments

import (
	"archive/zip"
	"bytes"
	"fmt"
	"io"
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

type zeroReader struct{}

func (zeroReader) Read(p []byte) (int, error) {
	clear(p)
	return len(p), nil
}

func writeStreamingZip(t *testing.T, path string, entries []struct {
	name string
	size int64
},
) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	zw := zip.NewWriter(f)
	for _, entry := range entries {
		header := &zip.FileHeader{Name: entry.name, Method: zip.Deflate}
		w, err := zw.CreateHeader(header)
		if err != nil {
			_ = zw.Close()
			t.Fatal(err)
		}
		if _, err := io.CopyN(w, zeroReader{}, entry.size); err != nil {
			_ = zw.Close()
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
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

func TestImportZipExtractsAndClassifies(t *testing.T) {
	root := t.TempDir()
	attachments := filepath.Join(root, "attachments")
	zipPath := filepath.Join(root, "course-pack.zip")
	entries := []zipEntry{
		{name: "notes/readme.txt", data: []byte("hello\tworld\nsecond line")},
		{name: "notes/guide.md", data: []byte("# Guide\nbody")},
		{name: "paper.pdf", data: makeMinimalPDF("Extracted PDF")},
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
	if len(outcome.Files) != 4 {
		t.Fatalf("files = %#v", outcome.Files)
	}
	bySuffix := map[string]Attachment{}
	ids := map[string]bool{}
	for _, f := range outcome.Files {
		bySuffix[filepath.Base(f.RelPath)] = f
		if f.ID == "" || ids[f.ID] {
			t.Fatalf("attachment ID not unique/non-empty: %#v", outcome.Files)
		}
		ids[f.ID] = true
		if !strings.HasPrefix(f.RelPath, outcome.Dir+"/") {
			t.Fatalf("RelPath %q outside source dir %q", f.RelPath, outcome.Dir)
		}
	}
	bySuffix["data.bin"] = findAttachment(t, outcome.Files, "data.bin")

	text := bySuffix["readme.txt"]
	if text.Kind != KindText || !text.Readable || text.Preview != "hello world second line" || text.DisplayName != "readme.txt" || text.Bytes != int64(len("hello\tworld\nsecond line")) {
		t.Fatalf("text file = %#v", text)
	}
	nested := findAttachment(t, outcome.Files, "notes/readme.txt")
	if nested.RelPath != outcome.Dir+"/notes/readme.txt" {
		t.Fatalf("nested RelPath = %q", nested.RelPath)
	}
	if _, err := os.Stat(filepath.Join(attachments, outcome.Dir, "notes", "readme.txt")); err != nil {
		t.Fatalf("extracted file missing: %v", err)
	}
	md := bySuffix["guide.md"]
	if md.Kind != KindMarkdown || !md.Readable || !strings.Contains(md.Preview, "# Guide body") {
		t.Fatalf("markdown file = %#v", md)
	}
	pdfFile := bySuffix["paper.pdf"]
	if pdfFile.Kind != KindPDF || !pdfFile.Readable || !strings.Contains(pdfFile.Preview, "Extracted PDF") {
		t.Fatalf("pdf file = %#v", pdfFile)
	}
	other := bySuffix["data.bin"]
	if other.Kind != KindOther || other.Readable || other.Preview != "" {
		t.Fatalf("other file = %#v", other)
	}
}

func findAttachment(t *testing.T, files []Attachment, suffix string) Attachment {
	t.Helper()
	for _, f := range files {
		if strings.HasSuffix(f.RelPath, "/"+suffix) || f.RelPath == suffix {
			return f
		}
	}
	t.Fatalf("attachment ending %q not found in %#v", suffix, files)
	return Attachment{}
}

func TestImportZipRejectsPathTraversal(t *testing.T) {
	cases := []struct {
		name    string
		entry   string
		wantErr string
	}{
		{name: "dotdot", entry: "../escape.txt", wantErr: "traversal"},
		{name: "nested dotdot", entry: "a/../../x", wantErr: "traversal"},
		{name: "backslash traversal", entry: `..\escape.txt`, wantErr: "traversal"},
		{name: "absolute", entry: "/abs.txt", wantErr: "absolute"},
		{name: "drive colon", entry: `C:\evil.txt`, wantErr: "colon"},
		{name: "nul byte", entry: "a\x00b", wantErr: "NUL"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			attachments := filepath.Join(root, "attachments")
			zipPath := filepath.Join(root, "evil.zip")
			if err := writeZipEntries(t, zipPath, []zipEntry{
				{name: "ok.txt", data: []byte("ok")},
				{name: tc.entry, data: []byte("nope")},
			}); err != nil {
				t.Fatal(err)
			}
			if _, err := ImportFile(zipPath, attachments, time.Now()); err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("expected %q error, got %v", tc.wantErr, err)
			}
			if _, err := os.Stat(filepath.Join(root, "escape.txt")); !os.IsNotExist(err) {
				t.Fatalf("file escaped attachments root: %v", err)
			}
			leftovers, err := os.ReadDir(attachments)
			if err == nil && len(leftovers) != 0 {
				t.Fatalf("leftover staging entries: %v", leftovers)
			}
		})
	}
}

func TestImportZipRejectsNestedArchiveAndSymlink(t *testing.T) {
	root := t.TempDir()
	attachments := filepath.Join(root, "attachments")

	for _, ext := range []string{".zip", ".rar", ".7z", ".tar", ".gz", ".tgz", ".bz2", ".xz"} {
		t.Run("nested"+ext, func(t *testing.T) {
			archive := filepath.Join(root, "outer"+ext+".zip")
			if err := writeZipEntries(t, archive, []zipEntry{
				{name: "inner" + ext, data: []byte("not really an archive")},
			}); err != nil {
				t.Fatal(err)
			}
			if _, err := ImportFile(archive, attachments, time.Now()); err == nil || !strings.Contains(err.Error(), "nested archive") {
				t.Fatalf("expected nested archive error, got %v", err)
			}
		})
	}

	t.Run("symlink", func(t *testing.T) {
		symlink := filepath.Join(root, "link.zip")
		if err := writeZipEntries(t, symlink, []zipEntry{
			{name: "link", data: []byte("/etc/passwd"), mode: os.ModeSymlink | 0o777},
		}); err != nil {
			t.Fatal(err)
		}
		if _, err := ImportFile(symlink, attachments, time.Now()); err == nil || !strings.Contains(err.Error(), "symlink") {
			t.Fatalf("expected symlink error, got %v", err)
		}
	})
}

func TestImportZipRejectsEncryptedEntry(t *testing.T) {
	root := t.TempDir()
	zipPath := filepath.Join(root, "encrypted.zip")
	err := writeZipEntries(t, zipPath, []zipEntry{{name: "secret.txt", data: []byte("x"), flags: 1}})
	if err != nil {
		t.Fatalf("test ZIP could not set encryption flag: %v", err)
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
	if _, err := ImportFile(zipPath, filepath.Join(root, "attachments"), time.Now()); err == nil || !strings.Contains(err.Error(), "500") {
		t.Fatalf("expected entry-count error, got %v", err)
	}
}

func TestImportZipRejectsArchiveOverLimit(t *testing.T) {
	root := t.TempDir()
	zipPath := filepath.Join(root, "huge.zip")
	f, err := os.Create(zipPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Truncate(MaxArchiveBytes + 1); err != nil {
		_ = f.Close()
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := ImportFile(zipPath, filepath.Join(root, "attachments"), time.Now()); err == nil || !strings.Contains(err.Error(), "100 MiB") {
		t.Fatalf("expected archive size limit error, got %v", err)
	}
}

func TestImportZipRejectsEntryOverLimit(t *testing.T) {
	root := t.TempDir()
	zipPath := filepath.Join(root, "big-entry.zip")
	writeStreamingZip(t, zipPath, []struct {
		name string
		size int64
	}{{name: "big.bin", size: MaxEntryBytes + 1}})
	if _, err := ImportFile(zipPath, filepath.Join(root, "attachments"), time.Now()); err == nil || !strings.Contains(err.Error(), "64 MiB") || !strings.Contains(err.Error(), "big.bin") {
		t.Fatalf("expected entry size limit error, got %v", err)
	}
}

func TestImportZipRejectsExpandedOverLimit(t *testing.T) {
	root := t.TempDir()
	zipPath := filepath.Join(root, "expanded.zip")
	entries := make([]struct {
		name string
		size int64
	}, 0, 6)
	for i := range 5 {
		entries = append(entries, struct {
			name string
			size int64
		}{name: fmt.Sprintf("part%d.bin", i), size: 60 << 20})
	}
	entries = append(entries, struct {
		name string
		size int64
	}{name: "tiny.bin", size: 1})
	writeStreamingZip(t, zipPath, entries)
	if _, err := ImportFile(zipPath, filepath.Join(root, "attachments"), time.Now()); err == nil || !strings.Contains(err.Error(), "300 MiB") {
		t.Fatalf("expected expanded size limit error, got %v", err)
	}
}

func TestImportPlainFileAndMetadata(t *testing.T) {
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
	if f.Kind != KindMarkdown || !f.Readable || f.ID == "" {
		t.Fatalf("file = %#v", f)
	}
	if f.DisplayName != "My Notes.md" {
		t.Fatalf("DisplayName = %q", f.DisplayName)
	}
	if !strings.HasSuffix(f.RelPath, "/My_Notes.md") || !strings.HasPrefix(f.RelPath, outcome.Dir+"/") {
		t.Fatalf("RelPath = %q dir = %q", f.RelPath, outcome.Dir)
	}
	if f.Bytes != int64(len("# Title\nbody")) {
		t.Fatalf("Bytes = %d", f.Bytes)
	}
	if !strings.Contains(f.Preview, "# Title body") {
		t.Fatalf("preview = %q", f.Preview)
	}

	// The importer must copy fully, not rely on the source path after import.
	if err := os.Remove(src); err != nil {
		t.Fatal(err)
	}
	copied, err := os.ReadFile(filepath.Join(root, "attachments", filepath.FromSlash(f.RelPath)))
	if err != nil {
		t.Fatal(err)
	}
	if string(copied) != "# Title\nbody" {
		t.Fatalf("copied content = %q", copied)
	}
}

func TestImportCorruptPDFKeptUnreadable(t *testing.T) {
	root := t.TempDir()
	src := filepath.Join(root, "broken.pdf")
	if err := os.WriteFile(src, []byte("this is not a pdf"), 0o644); err != nil {
		t.Fatal(err)
	}
	outcome, err := ImportFile(src, filepath.Join(root, "attachments"), time.Now())
	if err != nil {
		t.Fatalf("ImportFile: %v", err)
	}
	if len(outcome.Files) != 1 {
		t.Fatalf("files = %#v", outcome.Files)
	}
	f := outcome.Files[0]
	if f.Kind != KindPDF || f.Readable {
		t.Fatalf("corrupt pdf metadata = %#v", f)
	}
}

func TestImportSelectedPartialFailureAndUniquePaths(t *testing.T) {
	root := t.TempDir()
	attachments := filepath.Join(root, "attachments")

	goodTxt := filepath.Join(root, "one", "notes.txt")
	goodMD := filepath.Join(root, "two", "notes.txt")
	badZip := filepath.Join(root, "bad.zip")
	for _, p := range []string{goodTxt, goodMD} {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("content of "+p), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := writeZipEntries(t, badZip, []zipEntry{{name: "../evil.txt", data: []byte("x")}}); err != nil {
		t.Fatal(err)
	}

	results := ImportSelected([]string{goodTxt, badZip, goodMD}, attachments, time.Unix(1700000000, 0))
	if len(results) != 3 {
		t.Fatalf("results = %#v", results)
	}
	if results[0].Err != nil || len(results[0].Outcome.Files) != 1 {
		t.Fatalf("first result = %#v", results[0])
	}
	if results[1].Err == nil || !strings.Contains(results[1].Err.Error(), "traversal") {
		t.Fatalf("second result = %#v", results[1])
	}
	if results[2].Err != nil || len(results[2].Outcome.Files) != 1 {
		t.Fatalf("third result = %#v", results[2])
	}
	first := results[0].Outcome.Files[0]
	third := results[2].Outcome.Files[0]
	if first.RelPath == third.RelPath || first.ID == third.ID {
		t.Fatalf("imported paths/ids not unique: %#v %#v", first, third)
	}
	for _, f := range []Attachment{first, third} {
		if _, err := os.Stat(filepath.Join(attachments, filepath.FromSlash(f.RelPath))); err != nil {
			t.Fatalf("imported file missing: %v", err)
		}
	}
}

func TestDeleteAttachment(t *testing.T) {
	root := t.TempDir()
	attachments := filepath.Join(root, "attachments")
	zipPath := filepath.Join(root, "pack.zip")
	if err := writeZipEntries(t, zipPath, []zipEntry{
		{name: "a.txt", data: []byte("a")},
		{name: "b.txt", data: []byte("b")},
	}); err != nil {
		t.Fatal(err)
	}
	outcome, err := ImportFile(zipPath, attachments, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	a := findAttachment(t, outcome.Files, "a.txt")
	if err := DeleteAttachment(attachments, a.RelPath); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(attachments, filepath.FromSlash(a.RelPath))); !os.IsNotExist(err) {
		t.Fatalf("expected file removed, stat err = %v", err)
	}
	if _, err := os.Stat(filepath.Join(attachments, outcome.Dir, "b.txt")); err != nil {
		t.Fatalf("sibling removed: %v", err)
	}
	if err := DeleteAttachment(attachments, outcome.Dir); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(attachments, outcome.Dir)); !os.IsNotExist(err) {
		t.Fatalf("expected source dir removed, stat err = %v", err)
	}
	if err := DeleteAttachment(attachments, "../outside"); err == nil {
		t.Fatal("expected escape rejection")
	}
	if err := DeleteAttachment(attachments, "."); err == nil {
		t.Fatal("expected root rejection")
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
		{name: "a/../b.txt", want: "b.txt"},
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

func TestExtractPDFText(t *testing.T) {
	root := t.TempDir()
	pdfPath := filepath.Join(root, "doc.pdf")
	full := "Full Extracted PDF Text 0123456789"
	if err := os.WriteFile(pdfPath, makeMinimalPDF(full), 0o644); err != nil {
		t.Fatal(err)
	}
	text, err := ExtractPDFText(pdfPath)
	if err != nil {
		t.Fatalf("ExtractPDFText: %v", err)
	}
	if !strings.Contains(text, full) {
		t.Fatalf("full text = %q", text)
	}
	limited, truncated, err := ExtractPDFTextLimited(pdfPath, 5)
	if err != nil {
		t.Fatalf("ExtractPDFTextLimited: %v", err)
	}
	if !truncated || len(limited) > 5 {
		t.Fatalf("limited = %q truncated=%v", limited, truncated)
	}
}

func TestImportDetectsZipByMagic(t *testing.T) {
	root := t.TempDir()
	src := filepath.Join(root, "archive.dat")
	if err := writeZipEntries(t, src, []zipEntry{{name: "inside.txt", data: []byte("magic")}}); err != nil {
		t.Fatal(err)
	}
	outcome, err := ImportFile(src, filepath.Join(root, "attachments"), time.Unix(1700000000, 0))
	if err != nil {
		t.Fatalf("ImportFile: %v", err)
	}
	if !strings.HasPrefix(outcome.Dir, "archive-") {
		t.Fatalf("Dir = %q", outcome.Dir)
	}
	if len(outcome.Files) != 1 {
		t.Fatalf("files = %#v", outcome.Files)
	}
	f := outcome.Files[0]
	if f.Kind != KindText || !f.Readable || f.Preview != "magic" || !strings.HasSuffix(f.RelPath, "/inside.txt") {
		t.Fatalf("file = %#v", f)
	}
}

func TestImportRejectsDirectorySource(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "folder")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := ImportFile(dir, filepath.Join(root, "attachments"), time.Now()); err == nil || !strings.Contains(err.Error(), "regular") {
		t.Fatalf("expected regular-file error, got %v", err)
	}
}

func TestExtractPDFTextFullBeyondPreview(t *testing.T) {
	root := t.TempDir()
	pdfPath := filepath.Join(root, "long.pdf")
	long := "start " + strings.Repeat("z", previewReadBytes+1000) + " end"
	if err := os.WriteFile(pdfPath, makeMinimalPDF(long), 0o644); err != nil {
		t.Fatal(err)
	}
	text, err := ExtractPDFText(pdfPath)
	if err != nil {
		t.Fatalf("ExtractPDFText: %v", err)
	}
	if !strings.Contains(text, " end") || len(text) < previewReadBytes+1000 {
		t.Fatalf("full text too short: %d bytes, contains end=%v", len(text), strings.Contains(text, " end"))
	}
	limited, truncated, err := ExtractPDFTextLimited(pdfPath, previewReadBytes)
	if err != nil {
		t.Fatalf("ExtractPDFTextLimited: %v", err)
	}
	if !truncated || len(limited) > previewReadBytes {
		t.Fatalf("limited len=%d truncated=%v", len(limited), truncated)
	}
}
