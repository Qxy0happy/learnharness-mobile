// Package filesandbox exposes the read-only read/ls/find/grep tools over a
// session's referenced attachments. It never exposes files outside the
// attachments root or attachments not referenced by the session.
package filesandbox

import (
	"bufio"
	"cmp"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/Qxy0happy/learnharness-mobile/internal/attachments"
)

const (
	// MaxReadBytes bounds Read output for text, Markdown and PDF-extracted text.
	MaxReadBytes = 256 << 10

	maxOutputBytes  = 50 << 10
	maxLSEntries    = 500
	maxFindResults  = 1000
	maxGrepMatches  = 100
	maxGrepLineRune = 500

	readTruncationNotice = "\n\n[Truncated: content exceeds the 256 KiB read limit.]"
)

// Entry is one referenced attachment exposed by the sandbox. It is
// intentionally independent of internal/domain.
type Entry struct {
	RelPath  string
	Kind     string
	Readable bool
}

// Sandbox is a read-only virtual root over a session's referenced attachments.
type Sandbox struct {
	root  string
	files map[string]Entry
	dirs  map[string]struct{}
}

// New builds a sandbox rooted at attachmentsRoot exposing only entries. Invalid
// or escaping entry paths are ignored. Ancestor directories are derived from
// the referenced files.
func New(attachmentsRoot string, entries []Entry) *Sandbox {
	s := &Sandbox{
		root:  filepath.Clean(attachmentsRoot),
		files: make(map[string]Entry),
		dirs:  map[string]struct{}{".": {}},
	}
	for _, entry := range entries {
		rel, ok := normalizeRel(entry.RelPath)
		if !ok {
			continue
		}
		entry.RelPath = rel
		if entry.Kind == "" {
			entry.Kind = "other"
		}
		s.files[rel] = entry
		for dir := path.Dir(rel); ; dir = path.Dir(dir) {
			s.dirs[dir] = struct{}{}
			if dir == "." {
				break
			}
		}
	}
	return s
}

// Read returns the contents of a referenced text, Markdown or PDF attachment.
// Output is bounded to MaxReadBytes with a clear truncation notice.
func (s *Sandbox) Read(p string) (string, error) {
	display := displayPath(p)
	rel, err := normalizeQuery(p)
	if err != nil {
		return "", err
	}
	entry, ok := s.files[rel]
	if !ok {
		if _, isDir := s.dirs[rel]; isDir {
			return "", fmt.Errorf("Is a directory: %s", display)
		}
		return "", fmt.Errorf("Path not found: %s", display)
	}
	if !isReadableKind(entry.Kind) {
		return "", fmt.Errorf("Unsupported attachment type for read: %s. This session exposes text, Markdown, and PDF-extracted text only.", kindName(entry.Kind))
	}
	if !entry.Readable {
		return "", fmt.Errorf("Attachment %q is not readable (kind: %s).", display, kindName(entry.Kind))
	}

	full, err := s.diskPath(rel, display)
	if err != nil {
		return "", err
	}
	info, err := os.Lstat(full)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", fmt.Errorf("Path not found: %s", display)
		}
		return "", err
	}
	if info.IsDir() {
		return "", fmt.Errorf("Is a directory: %s", display)
	}
	if !info.Mode().IsRegular() {
		return "", fmt.Errorf("Attachment %q is not a regular file.", display)
	}

	switch entry.Kind {
	case "text", "markdown":
		return readBoundedFile(full)
	case "pdf":
		text, truncated, err := attachments.ExtractPDFTextLimited(full, MaxReadBytes)
		if err != nil {
			return "", fmt.Errorf("PDF text extraction failed for %q: %w", display, err)
		}
		if truncated {
			text += readTruncationNotice
		}
		return text, nil
	default:
		return "", fmt.Errorf("Unsupported attachment type for read: %s. This session exposes text, Markdown, and PDF-extracted text only.", kindName(entry.Kind))
	}
}

func readBoundedFile(full string) (string, error) {
	f, err := os.Open(full)
	if err != nil {
		return "", err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, MaxReadBytes+1))
	if err != nil {
		return "", err
	}
	if len(data) > MaxReadBytes {
		return attachments.TruncateUTF8Bytes(string(data), MaxReadBytes) + readTruncationNotice, nil
	}
	return string(data), nil
}

// LS lists the immediate children of an allowed directory ("." is the virtual
// root), sorted case-insensitively with kind/readable markers and bounded
// output. An optional limit overrides the default 500-entry cap.
func (s *Sandbox) LS(p string, limit ...int) (string, error) {
	display := displayPath(p)
	rel, err := normalizeQuery(p)
	if err != nil {
		return "", err
	}
	if _, err := s.resolveDir(rel, display); err != nil {
		return "", err
	}
	effectiveLimit := maxLSEntries
	if len(limit) > 0 && limit[0] > 0 {
		effectiveLimit = limit[0]
	}

	type child struct {
		name string
		line string
	}
	seen := make(map[string]bool)
	var children []child

	for fileRel, entry := range s.files {
		if path.Dir(fileRel) != rel {
			continue
		}
		name := path.Base(fileRel)
		if seen[name] {
			continue
		}
		fileFull, err := s.diskPath(fileRel, fileRel)
		if err != nil {
			continue
		}
		fi, err := os.Lstat(fileFull)
		if err != nil || !fi.Mode().IsRegular() {
			continue
		}
		seen[name] = true
		state := "unreadable"
		if entry.Readable {
			state = "readable"
		}
		children = append(children, child{
			name: name,
			line: fmt.Sprintf("%s (%s, %s)", name, kindName(entry.Kind), state),
		})
	}
	for dirRel := range s.dirs {
		if dirRel == "." || path.Dir(dirRel) != rel {
			continue
		}
		name := path.Base(dirRel)
		if seen[name] {
			continue
		}
		dirFull, err := s.diskPath(dirRel, dirRel)
		if err != nil {
			continue
		}
		fi, err := os.Lstat(dirFull)
		if err != nil || !fi.IsDir() {
			continue
		}
		seen[name] = true
		children = append(children, child{name: name, line: name + "/"})
	}

	slices.SortFunc(children, func(a, b child) int {
		return compareNames(a.name, b.name)
	})
	if len(children) == 0 {
		return "Directory is empty", nil
	}

	var out []string
	used := 0
	var notices []string
	for _, c := range children {
		if len(out) >= effectiveLimit {
			notices = append(notices, fmt.Sprintf("%d entries limit", effectiveLimit))
			break
		}
		sep := 0
		if len(out) > 0 {
			sep = 1
		}
		if used+sep+len(c.line) > maxOutputBytes {
			notices = append(notices, "50.0KB limit")
			break
		}
		used += sep + len(c.line)
		out = append(out, c.line)
	}
	result := strings.Join(out, "\n")
	if len(notices) > 0 {
		result += "\n\n[Truncated: " + strings.Join(notices, ", ") + "]"
	}
	return result, nil
}

// Find searches allowed files under path using a glob pattern. Results are
// root-relative paths, sorted and bounded.
func (s *Sandbox) Find(pattern, p string, limit ...int) (string, error) {
	if pattern == "" {
		return "", errors.New("pattern is required")
	}
	display := displayPath(p)
	rel, err := normalizeQuery(p)
	if err != nil {
		return "", err
	}
	if _, err := s.resolveDir(rel, display); err != nil {
		return "", err
	}
	effectiveLimit := maxFindResults
	if len(limit) > 0 && limit[0] > 0 {
		effectiveLimit = limit[0]
	}

	var out []string
	used := 0
	var notices []string
	for _, fileRel := range s.sortedFiles() {
		if !underDir(fileRel, rel) {
			continue
		}
		relToSearch := fileRel
		if rel != "." {
			relToSearch = strings.TrimPrefix(fileRel, rel+"/")
		}
		if !matchGlob(pattern, relToSearch) {
			continue
		}
		fileFull, err := s.diskPath(fileRel, fileRel)
		if err != nil {
			continue
		}
		fi, err := os.Lstat(fileFull)
		if err != nil || !fi.Mode().IsRegular() {
			continue
		}
		if len(out) >= effectiveLimit {
			notices = append(notices, fmt.Sprintf("%d results limit reached", effectiveLimit))
			break
		}
		sep := 0
		if len(out) > 0 {
			sep = 1
		}
		if used+sep+len(fileRel) > maxOutputBytes {
			notices = append(notices, "50.0KB limit reached")
			break
		}
		used += sep + len(fileRel)
		out = append(out, fileRel)
	}

	if len(out) == 0 && len(notices) == 0 {
		return "No files found matching pattern", nil
	}
	result := strings.Join(out, "\n")
	if len(notices) > 0 {
		result += "\n\n[Truncated: " + strings.Join(notices, ", ") + "]"
	}
	return result, nil
}

// GrepOptions are the optional grep filters advertised by its schema.
type GrepOptions struct {
	Glob    string
	Context int
	Limit   int
}

// Grep searches readable text, Markdown and PDF-extracted files for a regular
// expression. Matches are formatted as "relpath:line:text", context lines as
// "relpath-line-text", sorted by path and bounded by match count, output bytes
// and line length.
func (s *Sandbox) Grep(pattern, p string, opts ...GrepOptions) (string, error) {
	options := GrepOptions{}
	if len(opts) > 0 {
		options = opts[0]
	}
	if options.Context < 0 {
		options.Context = 0
	}
	effectiveLimit := maxGrepMatches
	if options.Limit > 0 {
		effectiveLimit = options.Limit
	}
	if pattern == "" {
		return "", errors.New("pattern is required")
	}
	re, err := regexp.Compile(pattern)
	if err != nil {
		return "", fmt.Errorf("Invalid regular expression: %w", err)
	}
	display := displayPath(p)
	rel, err := normalizeQuery(p)
	if err != nil {
		return "", err
	}

	explicitFile := false
	var candidates []string
	if rel != "." {
		if entry, ok := s.files[rel]; ok {
			explicitFile = true
			if !isReadableKind(entry.Kind) {
				return "", fmt.Errorf("Unsupported attachment type for grep: %s.", kindName(entry.Kind))
			}
			if !entry.Readable {
				return "", fmt.Errorf("Attachment %q is not readable (kind: %s).", display, kindName(entry.Kind))
			}
			candidates = []string{rel}
		} else {
			if _, err := s.resolveDir(rel, display); err != nil {
				return "", err
			}
			candidates = s.candidatesUnder(rel)
		}
	} else {
		if _, err := s.resolveDir(".", display); err != nil {
			return "", err
		}
		candidates = s.candidatesUnder(".")
	}

	state := &grepState{re: re, limit: effectiveLimit, context: options.Context}
	for _, fileRel := range candidates {
		relToSearch := fileRel
		if !explicitFile && rel != "." {
			relToSearch = strings.TrimPrefix(fileRel, rel+"/")
		}
		if options.Glob != "" && !matchGlob(options.Glob, relToSearch) {
			continue
		}
		entry := s.files[fileRel]
		errDisplay := fileRel
		if explicitFile {
			errDisplay = display
		}
		full, err := s.diskPath(fileRel, errDisplay)
		if err != nil {
			if explicitFile {
				return "", err
			}
			continue
		}
		info, err := os.Lstat(full)
		if err != nil || !info.Mode().IsRegular() {
			if explicitFile {
				return "", fmt.Errorf("Path not found: %s", display)
			}
			continue
		}

		switch entry.Kind {
		case "text", "markdown":
			f, err := os.Open(full)
			if err != nil {
				if explicitFile {
					return "", err
				}
				continue
			}
			scanErr := state.scan(fileRel, f)
			_ = f.Close()
			if scanErr != nil {
				if explicitFile {
					return "", scanErr
				}
				continue
			}
		case "pdf":
			text, err := attachments.ExtractPDFText(full)
			if err != nil {
				if explicitFile {
					return "", fmt.Errorf("PDF text extraction failed for %q: %w", display, err)
				}
				continue
			}
			if scanErr := state.scan(fileRel, strings.NewReader(text)); scanErr != nil {
				if explicitFile {
					return "", scanErr
				}
				continue
			}
		}
		if state.stopped() {
			break
		}
	}

	if len(state.lines) == 0 {
		return "No matches found", nil
	}
	var notices []string
	if state.matchesLimit {
		notices = append(notices, fmt.Sprintf("%d matches limit reached", state.limit))
	}
	if state.bytesLimit {
		notices = append(notices, "50.0KB limit reached")
	}
	if state.lineTruncated {
		notices = append(notices, "Some lines truncated to 500 chars. Use read tool to see full lines")
	}
	result := strings.Join(state.lines, "\n")
	if len(notices) > 0 {
		result += "\n\n[Truncated: " + strings.Join(notices, ", ") + "]"
	}
	return result, nil
}

type grepLine struct {
	no   int
	text string
}

type grepState struct {
	re            *regexp.Regexp
	lines         []string
	usedBytes     int
	matchCount    int
	lineTruncated bool
	matchesLimit  bool
	bytesLimit    bool
	limit         int
	context       int
	before        []grepLine
	after         int
}

func (g *grepState) stopped() bool {
	return g.matchesLimit || g.bytesLimit
}

func (g *grepState) truncate(text string) string {
	runes := []rune(text)
	if len(runes) > maxGrepLineRune {
		g.lineTruncated = true
		return string(runes[:maxGrepLineRune]) + "… [truncated]"
	}
	return text
}

func (g *grepState) appendLine(formatted string) bool {
	sep := 0
	if len(g.lines) > 0 {
		sep = 1
	}
	if g.usedBytes+sep+len(formatted) > maxOutputBytes {
		g.bytesLimit = true
		return false
	}
	g.usedBytes += sep + len(formatted)
	g.lines = append(g.lines, formatted)
	return true
}

func (g *grepState) scan(fileRel string, r io.Reader) error {
	br := bufio.NewReader(r)
	lineNo := 0
	for {
		line, err := br.ReadString('\n')
		if len(line) > 0 {
			lineNo++
			text := strings.TrimSuffix(strings.TrimSuffix(line, "\n"), "\r")
			if g.re.MatchString(text) {
				if g.matchCount >= g.limit {
					g.matchesLimit = true
					return nil
				}
				for _, prev := range g.before {
					if !g.appendLine(fmt.Sprintf("%s-%d- %s", fileRel, prev.no, g.truncate(prev.text))) {
						return nil
					}
				}
				g.matchCount++
				if !g.appendLine(fmt.Sprintf("%s:%d: %s", fileRel, lineNo, g.truncate(text))) {
					return nil
				}
				g.after = g.context
			} else if g.after > 0 {
				if !g.appendLine(fmt.Sprintf("%s-%d- %s", fileRel, lineNo, g.truncate(text))) {
					return nil
				}
				g.after--
			}
			if g.context > 0 {
				g.before = append(g.before, grepLine{no: lineNo, text: text})
				if len(g.before) > g.context {
					g.before = g.before[len(g.before)-g.context:]
				}
			}
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			return err
		}
	}
}

func (s *Sandbox) candidatesUnder(dirRel string) []string {
	var candidates []string
	for _, fileRel := range s.sortedFiles() {
		if !underDir(fileRel, dirRel) {
			continue
		}
		entry := s.files[fileRel]
		if !isReadableKind(entry.Kind) || !entry.Readable {
			continue
		}
		candidates = append(candidates, fileRel)
	}
	return candidates
}

func (s *Sandbox) sortedFiles() []string {
	return slices.SortedFunc(maps.Keys(s.files), compareNames)
}

// resolveDir resolves a virtual directory path, rejecting files, missing
// directories, and disk paths that are not directories. Shared by ls, find and
// grep directory searches so every tool reports the same errors.
func (s *Sandbox) resolveDir(rel, display string) (string, error) {
	if _, isFile := s.files[rel]; isFile {
		return "", fmt.Errorf("Not a directory: %s", display)
	}
	if rel != "." {
		if _, ok := s.dirs[rel]; !ok {
			return "", fmt.Errorf("Path not found: %s", display)
		}
	}
	full, err := s.diskPath(rel, display)
	if err != nil {
		return "", err
	}
	info, err := os.Lstat(full)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", fmt.Errorf("Path not found: %s", display)
		}
		return "", err
	}
	if !info.IsDir() {
		return "", fmt.Errorf("Not a directory: %s", display)
	}
	return full, nil
}

func (s *Sandbox) diskPath(rel, display string) (string, error) {
	if rel == "." {
		info, err := os.Stat(s.root)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return "", fmt.Errorf("Path not found: %s", display)
			}
			return "", fmt.Errorf("cannot access attachments root: %w", err)
		}
		if !info.IsDir() {
			return "", fmt.Errorf("Not a directory: %s", display)
		}
		return s.root, nil
	}

	full := filepath.Join(s.root, filepath.FromSlash(rel))
	if !withinRoot(s.root, full) {
		return "", accessDenied(display)
	}
	current := s.root
	parts := strings.Split(rel, "/")
	for i, part := range parts {
		current = filepath.Join(current, part)
		info, err := os.Lstat(current)
		if errors.Is(err, os.ErrNotExist) {
			return "", fmt.Errorf("Path not found: %s", display)
		}
		if err != nil {
			return "", fmt.Errorf("cannot access %s: %w", display, err)
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return "", fmt.Errorf("Access denied: symlink is not allowed: %s", display)
		}
		if i < len(parts)-1 && !info.IsDir() {
			return "", fmt.Errorf("Path not found: %s", display)
		}
	}
	return full, nil
}

func normalizeRel(p string) (string, bool) {
	if p == "" || strings.ContainsRune(p, 0) || strings.ContainsRune(p, '\\') {
		return "", false
	}
	if strings.HasPrefix(p, "/") || path.IsAbs(p) || (len(p) >= 2 && p[1] == ':') {
		return "", false
	}
	clean := path.Clean(p)
	if clean == "." || clean == ".." || strings.HasPrefix(clean, "../") || strings.Contains(clean, ":") {
		return "", false
	}
	return clean, true
}

func normalizeQuery(p string) (string, error) {
	display := displayPath(p)
	if p == "" {
		p = "."
	}
	if strings.ContainsRune(p, 0) || strings.ContainsRune(p, '\\') || (len(p) >= 2 && p[1] == ':') {
		return "", accessDenied(display)
	}
	if strings.HasPrefix(p, "/") || path.IsAbs(p) {
		return "", accessDenied(display)
	}
	clean := path.Clean(p)
	if clean == ".." || strings.HasPrefix(clean, "../") {
		return "", accessDenied(display)
	}
	return clean, nil
}

func displayPath(p string) string {
	if p == "" {
		return "."
	}
	return p
}

func accessDenied(display string) error {
	return fmt.Errorf("Access denied: %s is outside the session attachments.", display)
}

func withinRoot(root, target string) bool {
	rel, err := filepath.Rel(root, target)
	if err != nil {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(os.PathSeparator)) && !filepath.IsAbs(rel)
}

func underDir(fileRel, dirRel string) bool {
	return dirRel == "." || strings.HasPrefix(fileRel, dirRel+"/")
}

func isReadableKind(kind string) bool {
	switch kind {
	case "text", "markdown", "pdf":
		return true
	default:
		return false
	}
}

func kindName(kind string) string {
	if kind == "" {
		return "other"
	}
	return kind
}

func compareNames(a, b string) int {
	if c := cmp.Compare(strings.ToLower(a), strings.ToLower(b)); c != 0 {
		return c
	}
	return cmp.Compare(a, b)
}

func matchGlob(pattern, relPath string) bool {
	for _, expanded := range expandBraces(pattern) {
		if matchGlobSingle(expanded, relPath) {
			return true
		}
	}
	return false
}

func matchGlobSingle(pattern, relPath string) bool {
	if !strings.Contains(pattern, "/") {
		return matchSegment(pattern, path.Base(relPath))
	}
	patSegs := strings.Split(pattern, "/")
	if patSegs[0] != "**" {
		patSegs = append([]string{"**"}, patSegs...)
	}
	return matchSegments(patSegs, strings.Split(relPath, "/"))
}

func matchSegment(pattern, name string) bool {
	ok, err := path.Match(pattern, name)
	return err == nil && ok
}

func matchSegments(pat, name []string) bool {
	if len(pat) == 0 {
		return len(name) == 0
	}
	if pat[0] == "**" {
		for i := range len(name) + 1 {
			if matchSegments(pat[1:], name[i:]) {
				return true
			}
		}
		return false
	}
	if len(name) == 0 || !matchSegment(pat[0], name[0]) {
		return false
	}
	return matchSegments(pat[1:], name[1:])
}

func expandBraces(pattern string) []string {
	open := strings.IndexByte(pattern, '{')
	if open < 0 {
		return []string{pattern}
	}
	closeRel := strings.IndexByte(pattern[open:], '}')
	if closeRel < 0 {
		return []string{pattern}
	}
	closeIdx := open + closeRel
	parts := strings.Split(pattern[open+1:closeIdx], ",")
	if len(parts) == 1 {
		return []string{pattern}
	}
	var out []string
	for _, part := range parts {
		combined := pattern[:open] + part + pattern[closeIdx+1:]
		out = append(out, expandBraces(combined)...)
		if len(out) >= 64 {
			return out[:64]
		}
	}
	return out
}
