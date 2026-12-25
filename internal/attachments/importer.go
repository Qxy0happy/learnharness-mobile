// Package attachments imports learner files into the app-private attachments
// area and extracts text from PDFs. It has no Wails or Android dependencies so
// it can be tested on the host.
package attachments

import (
	"archive/zip"
	"bytes"
	"cmp"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	MaxArchiveBytes  = 100 << 20
	MaxEntryBytes    = 64 << 20
	MaxExpandedBytes = 300 << 20
	MaxEntries       = 500

	KindText     = "text"
	KindMarkdown = "markdown"
	KindPDF      = "pdf"
	KindOther    = "other"

	maxPreviewRunes  = 160
	previewReadBytes = 4096
)

var zipMagic = []byte{'P', 'K', 0x03, 0x04}

// Attachment describes one imported file. RelPath is relative to the
// attachments root and always slash-separated.
type Attachment struct {
	ID          string `json:"id"`
	DisplayName string `json:"displayName"`
	RelPath     string `json:"relPath"`
	Kind        string `json:"kind"`
	Readable    bool   `json:"readable"`
	Bytes       int64  `json:"bytes"`
	Preview     string `json:"preview,omitempty"`
}

// Outcome is the result for one imported source (a plain file or a ZIP).
// Dir is the unique source directory relative to the attachments root.
type Outcome struct {
	Dir   string       `json:"dir"`
	Files []Attachment `json:"files"`
}

// SourceOutcome pairs one selected source path with its independent import
// result. A failure for one source never discards another source's outcome.
type SourceOutcome struct {
	Source  string
	Outcome Outcome
	Err     error
}

var nestedArchiveExts = map[string]bool{
	".zip": true, ".rar": true, ".7z": true, ".tar": true, ".gz": true,
	".tgz": true, ".bz2": true, ".xz": true,
}

// ImportFile imports one picked file into attachmentsRoot. ZIP archives are
// extracted into their own directory after validation; other files are copied
// into their own directory. Nothing is left behind when import fails.
func ImportFile(srcPath, attachmentsRoot string, now time.Time) (Outcome, error) {
	if attachmentsRoot == "" {
		return Outcome{}, errors.New("attachments root is required")
	}
	if err := os.MkdirAll(attachmentsRoot, 0o755); err != nil {
		return Outcome{}, err
	}
	info, err := os.Stat(srcPath)
	if err != nil {
		return Outcome{}, err
	}
	if !info.Mode().IsRegular() {
		return Outcome{}, errors.New("only regular files can be imported")
	}

	isZip := strings.EqualFold(filepath.Ext(srcPath), ".zip")
	if !isZip {
		if matched, _ := hasZipMagic(srcPath); matched {
			isZip = true
		}
	}
	var finalDir string
	displayName := ""
	if isZip {
		finalDir, err = importZip(srcPath, attachmentsRoot, now)
	} else {
		displayName = filepath.Base(srcPath)
		finalDir, err = importPlain(srcPath, attachmentsRoot, now)
	}
	if err != nil {
		return Outcome{}, err
	}

	files, err := classifyFiles(finalDir, attachmentsRoot, displayName)
	if err != nil {
		_ = os.RemoveAll(finalDir)
		return Outcome{}, err
	}
	rel, err := filepath.Rel(attachmentsRoot, finalDir)
	if err != nil {
		_ = os.RemoveAll(finalDir)
		return Outcome{}, err
	}
	return Outcome{Dir: filepath.ToSlash(rel), Files: files}, nil
}

// ImportSelected imports each picked source independently and returns one
// outcome per source in input order.
func ImportSelected(paths []string, attachmentsRoot string, now time.Time) []SourceOutcome {
	results := make([]SourceOutcome, 0, len(paths))
	for _, srcPath := range paths {
		outcome, err := ImportFile(srcPath, attachmentsRoot, now)
		results = append(results, SourceOutcome{
			Source:  srcPath,
			Outcome: outcome,
			Err:     err,
		})
	}
	return results
}

// DeleteAttachment removes a file or source directory at relPath under
// attachmentsRoot. Missing paths are treated as already deleted.
func DeleteAttachment(attachmentsRoot, relPath string) error {
	if attachmentsRoot == "" {
		return errors.New("attachments root is required")
	}
	clean := path.Clean(strings.TrimSpace(relPath))
	if relPath == "" || clean == "." || clean == ".." || strings.HasPrefix(clean, "../") || path.IsAbs(clean) || strings.ContainsRune(clean, 0) || strings.ContainsRune(clean, '\\') {
		return fmt.Errorf("invalid attachment path: %q", relPath)
	}
	full := filepath.Join(attachmentsRoot, filepath.FromSlash(clean))
	if !withinDir(attachmentsRoot, full) {
		return fmt.Errorf("invalid attachment path: %q", relPath)
	}

	// Refuse to traverse through a symlinked directory below the root; the
	// final component itself may be a symlink and is unlinked, never followed.
	components := strings.Split(clean, "/")
	current := attachmentsRoot
	for _, part := range components[:len(components)-1] {
		current = filepath.Join(current, part)
		info, err := os.Lstat(current)
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("refusing to delete through symlink: %q", relPath)
		}
		if !info.IsDir() {
			return nil
		}
	}

	info, err := os.Lstat(full)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return os.Remove(full)
	}
	return os.RemoveAll(full)
}

func hasZipMagic(p string) (bool, error) {
	f, err := os.Open(p)
	if err != nil {
		return false, err
	}
	defer f.Close()
	head := make([]byte, len(zipMagic))
	n, _ := io.ReadFull(f, head)
	if n < len(head) {
		return false, nil
	}
	return bytes.Equal(head, zipMagic), nil
}

func importZip(srcPath, attachmentsRoot string, now time.Time) (string, error) {
	info, err := os.Stat(srcPath)
	if err != nil {
		return "", err
	}
	if info.Size() > MaxArchiveBytes {
		return "", fmt.Errorf("ZIP %q is larger than the 100 MiB archive limit (%d bytes)", filepath.Base(srcPath), info.Size())
	}

	zr, err := zip.OpenReader(srcPath)
	if err != nil {
		return "", fmt.Errorf("open ZIP: %w", err)
	}
	defer zr.Close()
	if len(zr.File) > MaxEntries {
		return "", fmt.Errorf("ZIP has %d entries; limit is %d", len(zr.File), MaxEntries)
	}

	stage, err := os.MkdirTemp(attachmentsRoot, ".import-*")
	if err != nil {
		return "", err
	}
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.RemoveAll(stage)
		}
	}()

	var total int64
	for _, f := range zr.File {
		if f.Flags&(0x1|0x40) != 0 {
			return "", fmt.Errorf("entry %q is encrypted; encrypted ZIPs are not supported", f.Name)
		}
		clean, err := cleanEntryName(f.Name)
		if err != nil {
			return "", fmt.Errorf("entry %q: %w", f.Name, err)
		}
		if clean == "" {
			continue
		}
		target := filepath.Join(stage, filepath.FromSlash(clean))
		if !withinDir(stage, target) {
			return "", fmt.Errorf("entry %q escapes the destination", f.Name)
		}

		mode := f.Mode()
		if mode&os.ModeSymlink != 0 {
			return "", fmt.Errorf("entry %q is a symlink; symlinks are not supported", f.Name)
		}
		if f.FileInfo().IsDir() || strings.HasSuffix(f.Name, "/") {
			if err := os.MkdirAll(target, 0o755); err != nil {
				return "", err
			}
			continue
		}
		if mode != 0 && !mode.IsRegular() {
			return "", fmt.Errorf("entry %q is not a regular file", f.Name)
		}
		if isNestedArchiveName(clean) {
			return "", fmt.Errorf("entry %q is a nested archive; nested archives are not supported", f.Name)
		}
		if f.UncompressedSize64 > MaxEntryBytes {
			return "", fmt.Errorf("entry %q exceeds the 64 MiB entry limit (%d bytes)", f.Name, f.UncompressedSize64)
		}
		if total+int64(f.UncompressedSize64) > MaxExpandedBytes {
			return "", fmt.Errorf("ZIP expanded content exceeds the 300 MiB limit")
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return "", err
		}

		rc, err := f.Open()
		if err != nil {
			return "", fmt.Errorf("open entry %q: %w", f.Name, err)
		}
		out, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
		if err != nil {
			rc.Close()
			return "", err
		}
		written, copyErr := io.Copy(out, io.LimitReader(rc, MaxEntryBytes+1))
		closeErr := out.Close()
		rc.Close()
		if copyErr != nil {
			return "", fmt.Errorf("extract %q: %w", f.Name, copyErr)
		}
		if closeErr != nil {
			return "", closeErr
		}
		if written > MaxEntryBytes {
			return "", fmt.Errorf("entry %q exceeds the 64 MiB entry limit", f.Name)
		}
		total += written
		if total > MaxExpandedBytes {
			return "", fmt.Errorf("ZIP expanded content exceeds the 300 MiB limit")
		}
	}

	final, err := allocateDir(attachmentsRoot, slugFromPath(srcPath, "archive"), now)
	if err != nil {
		return "", err
	}
	if err := os.Rename(stage, final); err != nil {
		return "", err
	}
	cleanup = false
	return final, nil
}

func importPlain(srcPath, attachmentsRoot string, now time.Time) (string, error) {
	stage, err := os.MkdirTemp(attachmentsRoot, ".import-*")
	if err != nil {
		return "", err
	}
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.RemoveAll(stage)
		}
	}()

	name := sanitizeName(filepath.Base(srcPath))
	if name == "" {
		name = "file"
	}
	dst := filepath.Join(stage, name)

	in, err := os.Open(srcPath)
	if err != nil {
		return "", err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return "", err
	}
	_, copyErr := io.Copy(out, in)
	closeErr := out.Close()
	if copyErr != nil {
		return "", copyErr
	}
	if closeErr != nil {
		return "", closeErr
	}

	final, err := allocateDir(attachmentsRoot, slugFromPath(srcPath, "file"), now)
	if err != nil {
		return "", err
	}
	if err := os.Rename(stage, final); err != nil {
		return "", err
	}
	cleanup = false
	return final, nil
}

func classifyFiles(dir, root, displayName string) ([]Attachment, error) {
	var files []Attachment
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		if d.Type()&os.ModeSymlink != 0 {
			return fmt.Errorf("imported path %q is a symlink", p)
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		info, err := d.Info()
		if err != nil {
			return err
		}
		id, err := newID()
		if err != nil {
			return err
		}
		kind := classifyPath(p)
		file := Attachment{
			ID:          id,
			DisplayName: attachmentDisplayName(rel, displayName),
			RelPath:     rel,
			Kind:        kind,
			Bytes:       info.Size(),
		}
		switch kind {
		case KindText, KindMarkdown:
			file.Readable = true
			preview, err := textPreview(p)
			if err != nil {
				return err
			}
			file.Preview = preview
		case KindPDF:
			text, _, err := ExtractPDFTextLimited(p, previewReadBytes)
			if err != nil {
				file.Readable = false
			} else {
				file.Readable = true
				file.Preview = previewFromText(text)
			}
		default:
			file.Kind = KindOther
			file.Readable = false
		}
		files = append(files, file)
		return nil
	})
	if err != nil {
		return nil, err
	}
	slices.SortFunc(files, func(a, b Attachment) int {
		return cmp.Compare(a.RelPath, b.RelPath)
	})
	return files, nil
}

func attachmentDisplayName(rel, plainSourceName string) string {
	if plainSourceName != "" {
		return plainSourceName
	}
	return path.Base(rel)
}

func classifyPath(p string) string {
	switch strings.ToLower(filepath.Ext(p)) {
	case ".txt":
		return KindText
	case ".md", ".markdown":
		return KindMarkdown
	case ".pdf":
		return KindPDF
	default:
		return KindOther
	}
}

func textPreview(p string) (string, error) {
	f, err := os.Open(p)
	if err != nil {
		return "", err
	}
	defer f.Close()
	buf := make([]byte, previewReadBytes)
	n, err := io.ReadFull(f, buf)
	if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
		return "", err
	}
	return previewFromText(string(buf[:n])), nil
}

func previewFromText(s string) string {
	s = strings.ToValidUTF8(s, "\uFFFD")
	s = strings.Join(strings.Fields(s), " ")
	runes := []rune(s)
	if len(runes) > maxPreviewRunes {
		return string(runes[:maxPreviewRunes]) + "…"
	}
	return string(runes)
}

func cleanEntryName(name string) (string, error) {
	if strings.ContainsRune(name, 0) {
		return "", errors.New("NUL byte in name")
	}
	normalized := strings.ReplaceAll(name, "\\", "/")
	if strings.HasPrefix(normalized, "/") || path.IsAbs(normalized) {
		return "", errors.New("absolute path")
	}
	clean := path.Clean(normalized)
	if clean == "." {
		return "", nil
	}
	if clean == ".." || strings.HasPrefix(clean, "../") {
		return "", errors.New("path traversal")
	}
	if strings.Contains(clean, ":") {
		return "", errors.New("unsupported drive or colon in path")
	}
	return clean, nil
}

func withinDir(root, target string) bool {
	rel, err := filepath.Rel(root, target)
	if err != nil {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(os.PathSeparator)) && !filepath.IsAbs(rel)
}

func isNestedArchiveName(name string) bool {
	return nestedArchiveExts[strings.ToLower(path.Ext(name))]
}

func allocateDir(root, slug string, now time.Time) (string, error) {
	base := filepath.Join(root, fmt.Sprintf("%s-%d", slug, now.UnixNano()))
	for i := 0; ; i++ {
		candidate := base
		if i > 0 {
			candidate = fmt.Sprintf("%s-%d", base, i)
		}
		if _, err := os.Lstat(candidate); errors.Is(err, os.ErrNotExist) {
			return candidate, nil
		} else if err != nil {
			return "", err
		}
	}
}

func slugFromPath(p, fallback string) string {
	base := filepath.Base(p)
	base = strings.TrimSuffix(base, filepath.Ext(base))
	return sanitizeSlug(base, fallback)
}

func sanitizeName(name string) string {
	name = strings.TrimSpace(name)
	if name == "" || name == "." || name == ".." {
		return ""
	}
	return strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '.', r == '_', r == '-':
			return r
		default:
			return '_'
		}
	}, name)
}

func sanitizeSlug(s, fallback string) string {
	s = sanitizeName(s)
	s = strings.Trim(s, "._-")
	if len(s) > 64 {
		s = s[:64]
	}
	if s == "" {
		return fallback
	}
	return s
}

func newID() (string, error) {
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", fmt.Errorf("generate attachment ID: %w", err)
	}
	return hex.EncodeToString(raw[:]), nil
}

// TruncateUTF8Bytes returns at most maxBytes of s without splitting a UTF-8
// code point.
func TruncateUTF8Bytes(s string, maxBytes int) string {
	if maxBytes <= 0 {
		return ""
	}
	if len(s) <= maxBytes {
		return s
	}
	cut := s[:maxBytes]
	for len(cut) > 0 && !utf8.ValidString(cut) {
		cut = cut[:len(cut)-1]
	}
	return cut
}
