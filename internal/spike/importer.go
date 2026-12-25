// Package spike holds the pure Go parts of the Android feasibility spike:
// ZIP/file import into an app-private attachment directory, PDF text
// extraction, and JSON state persistence. It has no Wails or Android
// dependencies so it can be tested on the host.
package spike

import (
	"archive/zip"
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	MaxArchiveBytes  = 100 << 20
	MaxEntryBytes    = 64 << 20
	MaxExpandedBytes = 300 << 20
	MaxEntries       = 500

	maxPreviewRunes  = 160
	previewReadBytes = 4096
	maxPDFTextBytes  = 1 << 20
)

var zipMagic = []byte{'P', 'K', 0x03, 0x04}

// ImportedFile describes one extracted attachment. Path is relative to the
// attachments root and always slash-separated.
type ImportedFile struct {
	Path     string
	Kind     string
	Bytes    int64
	PDFChars int
	Preview  string
	Error    string
}

// Outcome is the result for one imported source (a plain file or a ZIP).
type Outcome struct {
	Dir   string
	Files []ImportedFile
}

var nestedArchiveExts = map[string]bool{
	".zip": true, ".rar": true, ".7z": true, ".tar": true, ".gz": true,
	".tgz": true, ".bz2": true, ".xz": true,
}

// ImportFile imports one picked file into attachmentsRoot. ZIP archives are
// extracted into their own directory with the spike's limits; other files are
// copied into their own directory. The imported directory is created only
// after the source passes validation.
func ImportFile(srcPath, attachmentsRoot string, now time.Time) (Outcome, error) {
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
	if isZip {
		finalDir, err = importZip(srcPath, attachmentsRoot, now)
	} else {
		finalDir, err = importPlain(srcPath, attachmentsRoot, now)
	}
	if err != nil {
		return Outcome{}, err
	}

	files, err := classifyFiles(finalDir, attachmentsRoot)
	if err != nil {
		return Outcome{}, err
	}
	rel, err := filepath.Rel(attachmentsRoot, finalDir)
	if err != nil {
		return Outcome{}, err
	}
	return Outcome{Dir: filepath.ToSlash(rel), Files: files}, nil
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
		return "", fmt.Errorf("ZIP is %s; limit is %s", humanBytes(info.Size()), humanBytes(MaxArchiveBytes))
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
	cleanup := func() { _ = os.RemoveAll(stage) }

	var total int64
	for _, f := range zr.File {
		if f.Flags&0x1 != 0 {
			cleanup()
			return "", fmt.Errorf("entry %q is encrypted; encrypted ZIPs are not supported", f.Name)
		}
		clean, err := cleanEntryName(f.Name)
		if err != nil {
			cleanup()
			return "", fmt.Errorf("entry %q: %w", f.Name, err)
		}
		if clean == "" {
			continue
		}
		target := filepath.Join(stage, filepath.FromSlash(clean))
		if !withinDir(stage, target) {
			cleanup()
			return "", fmt.Errorf("entry %q escapes the destination", f.Name)
		}

		mode := f.Mode()
		if mode&os.ModeSymlink != 0 {
			cleanup()
			return "", fmt.Errorf("entry %q is a symlink; symlinks are not supported", f.Name)
		}
		if f.FileInfo().IsDir() || strings.HasSuffix(f.Name, "/") {
			if err := os.MkdirAll(target, 0o755); err != nil {
				cleanup()
				return "", err
			}
			continue
		}
		if mode != 0 && !mode.IsRegular() {
			cleanup()
			return "", fmt.Errorf("entry %q is not a regular file", f.Name)
		}
		if isNestedArchiveName(clean) {
			cleanup()
			return "", fmt.Errorf("entry %q is a nested archive; nested archives are not supported", f.Name)
		}
		if f.UncompressedSize64 > MaxEntryBytes {
			cleanup()
			return "", fmt.Errorf("entry %q is %s; limit is %s", f.Name, humanBytes(int64(f.UncompressedSize64)), humanBytes(MaxEntryBytes))
		}
		if total+int64(f.UncompressedSize64) > MaxExpandedBytes {
			cleanup()
			return "", fmt.Errorf("ZIP expands beyond %s", humanBytes(MaxExpandedBytes))
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			cleanup()
			return "", err
		}

		rc, err := f.Open()
		if err != nil {
			cleanup()
			return "", fmt.Errorf("open entry %q: %w", f.Name, err)
		}
		out, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
		if err != nil {
			rc.Close()
			cleanup()
			return "", err
		}
		written, copyErr := io.Copy(out, io.LimitReader(rc, MaxEntryBytes+1))
		closeErr := out.Close()
		rc.Close()
		if copyErr != nil {
			cleanup()
			return "", fmt.Errorf("extract %q: %w", f.Name, copyErr)
		}
		if closeErr != nil {
			cleanup()
			return "", closeErr
		}
		if written > MaxEntryBytes {
			cleanup()
			return "", fmt.Errorf("entry %q exceeds %s", f.Name, humanBytes(MaxEntryBytes))
		}
		total += written
		if total > MaxExpandedBytes {
			cleanup()
			return "", fmt.Errorf("ZIP expands beyond %s", humanBytes(MaxExpandedBytes))
		}
	}

	final, err := allocateDir(attachmentsRoot, slugFromPath(srcPath, "archive"), now)
	if err != nil {
		cleanup()
		return "", err
	}
	if err := os.Rename(stage, final); err != nil {
		cleanup()
		return "", err
	}
	return final, nil
}

func importPlain(srcPath, attachmentsRoot string, now time.Time) (string, error) {
	final, err := allocateDir(attachmentsRoot, slugFromPath(srcPath, "file"), now)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(final, 0o755); err != nil {
		return "", err
	}
	name := sanitizeName(filepath.Base(srcPath))
	if name == "" {
		name = "file"
	}
	dst := filepath.Join(final, name)

	in, err := os.Open(srcPath)
	if err != nil {
		_ = os.RemoveAll(final)
		return "", err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		_ = os.RemoveAll(final)
		return "", err
	}
	_, copyErr := io.Copy(out, in)
	closeErr := out.Close()
	if copyErr != nil {
		_ = os.RemoveAll(final)
		return "", copyErr
	}
	if closeErr != nil {
		_ = os.RemoveAll(final)
		return "", closeErr
	}
	return final, nil
}

func classifyFiles(dir, root string) ([]ImportedFile, error) {
	var files []ImportedFile
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		file := ImportedFile{Path: filepath.ToSlash(rel), Kind: classifyPath(p)}
		info, err := d.Info()
		if err != nil {
			file.Error = err.Error()
			files = append(files, file)
			return nil
		}
		file.Bytes = info.Size()
		switch file.Kind {
		case "text":
			preview, err := textPreview(p)
			if err != nil {
				file.Error = err.Error()
			} else {
				file.Preview = preview
			}
		case "pdf":
			text, truncated, err := ExtractPDFText(p, maxPDFTextBytes)
			if err != nil {
				file.Error = "PDF text extraction failed: " + err.Error()
			} else {
				file.PDFChars = utf8.RuneCountInString(text)
				file.Preview = previewFromText(text)
				if truncated {
					file.Error = "PDF text extraction truncated at 1 MiB"
				}
			}
		}
		files = append(files, file)
		return nil
	})
	return files, err
}

func classifyPath(p string) string {
	switch strings.ToLower(filepath.Ext(p)) {
	case ".txt", ".md", ".markdown":
		return "text"
	case ".pdf":
		return "pdf"
	default:
		return "other"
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
		if _, err := os.Lstat(candidate); os.IsNotExist(err) {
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

func humanBytes(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	units := []string{"KiB", "MiB", "GiB"}
	value := float64(n)
	for _, name := range units {
		value /= unit
		if value < unit {
			return fmt.Sprintf("%.1f %s", value, name)
		}
	}
	return fmt.Sprintf("%.1f TiB", value/unit)
}
