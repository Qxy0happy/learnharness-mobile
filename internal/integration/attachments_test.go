package integration_test

import (
	"archive/zip"
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Qxy0happy/learnharness-mobile/internal/domain"
	"github.com/Qxy0happy/learnharness-mobile/internal/prompts"
)

func writeZip(t *testing.T, path string, entries map[string]string) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	zw := zip.NewWriter(f)
	for name, content := range entries {
		w, err := zw.Create(name)
		if err != nil {
			_ = zw.Close()
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(content)); err != nil {
			_ = zw.Close()
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
}

func minimalPDF(text string) []byte {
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
	for _, offset := range offsets {
		fmt.Fprintf(&buf, "%010d 00000 n \n", offset)
	}
	fmt.Fprintf(&buf, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(objects)+1, xref)
	return buf.Bytes()
}

func attachmentByRelSuffix(t *testing.T, attachments []domain.Attachment, suffix string) domain.Attachment {
	t.Helper()
	for _, attachment := range attachments {
		if strings.HasSuffix(attachment.RelPath, suffix) {
			return attachment
		}
	}
	t.Fatalf("attachment ending %q missing in %+v", suffix, attachments)
	return domain.Attachment{}
}

func attachmentTopDir(relPath string) string {
	top, _, _ := strings.Cut(relPath, "/")
	return top
}

func TestIntegrationAttachmentsPickZipPDFAndFileToolsSandbox(t *testing.T) {
	h := newHarness(t)
	configureOpenAI(t, h, "sk-attachments-integration-123456", "gpt-files")

	// Source files with a mix of plain text, Markdown, PDF, binary, valid ZIP,
	// and rejected ZIPs (traversal, nested archive, archive size limit).
	srcDir := t.TempDir()
	notesSrc := filepath.Join(srcDir, "notes.txt")
	writeTestFile(t, notesSrc, "alpha\nfind me\nomega\n")
	guideSrc := filepath.Join(srcDir, "guide.md")
	writeTestFile(t, guideSrc, "# Guide\nFind Me too\n")
	paperSrc := filepath.Join(srcDir, "paper.pdf")
	if err := os.WriteFile(paperSrc, minimalPDF("PDF Spike Text"), 0o600); err != nil {
		t.Fatal(err)
	}
	binarySrc := filepath.Join(srcDir, "data.bin")
	if err := os.WriteFile(binarySrc, []byte{0, 1, 2, 3}, 0o600); err != nil {
		t.Fatal(err)
	}
	packSrc := filepath.Join(srcDir, "pack.zip")
	writeZip(t, packSrc, map[string]string{
		"notes/extra.txt": "zip extra find me\n",
		"notes/guide2.md": "# Zip Guide\nFind Me in zip\n",
	})
	badZipSrc := filepath.Join(srcDir, "bad.zip")
	writeZip(t, badZipSrc, map[string]string{"../escape.txt": "evil"})
	nestedZipSrc := filepath.Join(srcDir, "nested.zip")
	writeZip(t, nestedZipSrc, map[string]string{"inner.zip": "not really an archive"})
	hugeZipSrc := filepath.Join(srcDir, "huge.zip")
	huge, err := os.Create(hugeZipSrc)
	if err != nil {
		t.Fatal(err)
	}
	if err := huge.Truncate(100<<20 + 1); err != nil {
		_ = huge.Close()
		t.Fatal(err)
	}
	if err := huge.Close(); err != nil {
		t.Fatal(err)
	}
	missingSrc := filepath.Join(srcDir, "missing.txt")

	// An outside file with the same target as an escape attempt must never be
	// readable through the sandbox.
	if err := os.MkdirAll(filepath.Join(h.root, "outside"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, filepath.Join(h.root, "outside", "secret.txt"), "outside secret token")

	sessionA, err := h.service.CreateSession(domain.KindTeach)
	if err != nil {
		t.Fatalf("CreateSession A: %v", err)
	}
	idA := sessionA.Session.ID
	h.fake.Files = []string{notesSrc, guideSrc, paperSrc, binarySrc, packSrc, badZipSrc, nestedZipSrc, hugeZipSrc, missingSrc}
	result, err := h.service.PickAttachments(idA)
	if err != nil {
		t.Fatalf("PickAttachments A: %v", err)
	}
	if len(result.Groups) != 9 {
		t.Fatalf("attachment groups = %d, want 9", len(result.Groups))
	}
	for i, source := range []string{notesSrc, guideSrc, paperSrc, binarySrc, packSrc} {
		group := result.Groups[i]
		if group.Source != filepath.Base(source) || group.Error != "" || len(group.Files) == 0 {
			t.Fatalf("success group %d = %+v", i, group)
		}
	}
	if packGroup := result.Groups[4]; len(packGroup.Files) != 2 {
		t.Fatalf("zip group files = %+v, want 2", packGroup.Files)
	}
	errorCases := []struct {
		index   int
		source  string
		needles []string
	}{
		{index: 5, source: badZipSrc, needles: []string{"traversal"}},
		{index: 6, source: nestedZipSrc, needles: []string{"nested archive"}},
		{index: 7, source: hugeZipSrc, needles: []string{"100 MiB"}},
		{index: 8, source: missingSrc, needles: []string{"missing.txt"}},
	}
	for _, tc := range errorCases {
		group := result.Groups[tc.index]
		if group.Source != filepath.Base(tc.source) || group.Error == "" || len(group.Files) != 0 {
			t.Fatalf("error group %d = %+v", tc.index, group)
		}
		for _, needle := range tc.needles {
			if !strings.Contains(group.Error, needle) {
				t.Fatalf("error group %d = %q, want %q", tc.index, group.Error, needle)
			}
		}
	}

	// Partial success persisted the six usable files and one state event.
	snapshotA, err := h.service.GetSessionSnapshot(idA)
	if err != nil {
		t.Fatal(err)
	}
	if len(snapshotA.Attachments) != 6 || snapshotA.Revision != 1 {
		t.Fatalf("snapshot A attachments=%d revision=%d", len(snapshotA.Attachments), snapshotA.Revision)
	}
	events := h.emitter.snapshot()
	if len(events) != 1 || events[0].SessionID != idA || events[0].Type != domain.EventStateChanged || events[0].Revision != 1 {
		t.Fatalf("attachment events = %+v", events)
	}
	listed, err := h.service.ListAttachments(idA)
	if err != nil || len(listed) != 6 {
		t.Fatalf("ListAttachments A = %+v, %v", listed, err)
	}
	entries, err := os.ReadDir(filepath.Join(h.root, "attachments"))
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), ".import-") {
			t.Fatalf("leftover import staging dir %q", entry.Name())
		}
	}

	notesAtt := attachmentByRelSuffix(t, snapshotA.Attachments, "/notes.txt")
	guideAtt := attachmentByRelSuffix(t, snapshotA.Attachments, "/guide.md")
	paperAtt := attachmentByRelSuffix(t, snapshotA.Attachments, "/paper.pdf")
	binaryAtt := attachmentByRelSuffix(t, snapshotA.Attachments, "/data.bin")
	packExtraAtt := attachmentByRelSuffix(t, snapshotA.Attachments, "/extra.txt")
	packGuideAtt := attachmentByRelSuffix(t, snapshotA.Attachments, "/guide2.md")
	if notesAtt.Kind != domain.AttachmentKindText || !notesAtt.Readable || notesAtt.Preview != "alpha find me omega" {
		t.Fatalf("notes attachment = %+v", notesAtt)
	}
	if guideAtt.Kind != domain.AttachmentKindMarkdown || !guideAtt.Readable || !strings.Contains(guideAtt.Preview, "# Guide") {
		t.Fatalf("guide attachment = %+v", guideAtt)
	}
	if paperAtt.Kind != domain.AttachmentKindPDF || !paperAtt.Readable || !strings.Contains(paperAtt.Preview, "PDF Spike Text") {
		t.Fatalf("pdf attachment = %+v", paperAtt)
	}
	if binaryAtt.Kind != domain.AttachmentKindOther || binaryAtt.Readable {
		t.Fatalf("binary attachment = %+v", binaryAtt)
	}
	if packExtraAtt.Kind != domain.AttachmentKindText || !packExtraAtt.Readable || !strings.Contains(packExtraAtt.Preview, "zip extra find me") {
		t.Fatalf("zip text attachment = %+v", packExtraAtt)
	}
	if packGuideAtt.Kind != domain.AttachmentKindMarkdown || !packGuideAtt.Readable {
		t.Fatalf("zip markdown attachment = %+v", packGuideAtt)
	}
	for _, attachment := range snapshotA.Attachments {
		full := filepath.Join(h.root, "attachments", filepath.FromSlash(attachment.RelPath))
		if _, err := os.Stat(full); err != nil {
			t.Fatalf("imported attachment file missing %s: %v", full, err)
		}
	}

	// Session B imports its own only file; Session A must not see it.
	sessionB, err := h.service.CreateSession(domain.KindPractice)
	if err != nil {
		t.Fatalf("CreateSession B: %v", err)
	}
	idB := sessionB.Session.ID
	otherSrc := filepath.Join(srcDir, "other.txt")
	writeTestFile(t, otherSrc, "other session secret token\n")
	h.fake.Files = []string{otherSrc}
	if _, err := h.service.PickAttachments(idB); err != nil {
		t.Fatalf("PickAttachments B: %v", err)
	}
	snapshotB, err := h.service.GetSessionSnapshot(idB)
	if err != nil || len(snapshotB.Attachments) != 1 {
		t.Fatalf("snapshot B = %+v, %v", snapshotB, err)
	}
	otherAtt := snapshotB.Attachments[0]

	// References from another Session or unknown IDs are rejected before save.
	beforeRequests := h.provider.requestCount()
	for _, badIDs := range [][]string{{otherAtt.ID}, {"missing-attachment"}} {
		if _, err := h.service.StartTurn(domain.StartTurnRequest{SessionID: idA, Text: "bad attachment", AttachmentIDs: badIDs}); err == nil {
			t.Fatalf("StartTurn with invalid attachment ids %v succeeded", badIDs)
		} else {
			assertAppError(t, err, domain.CodeInvalidInput)
		}
	}
	checkSame, err := h.service.GetSessionSnapshot(idA)
	if err != nil || checkSame.Session.MessageCount != 0 || h.provider.requestCount() != beforeRequests || h.fake.ForegroundStarts != 0 {
		t.Fatalf("rejected attachment StartTurn had side effects: messages=%d requests=%d starts=%d err=%v",
			checkSame.Session.MessageCount, h.provider.requestCount(), h.fake.ForegroundStarts, err)
	}

	// Reference notes, PDF, binary and one ZIP file, leaving the Markdown guide
	// and zip guide unreferenced inside Session A.
	referencedIDs := []string{notesAtt.ID, paperAtt.ID, binaryAtt.ID, packExtraAtt.ID}
	guideTop := attachmentTopDir(guideAtt.RelPath)
	otherTop := attachmentTopDir(otherAtt.RelPath)
	notesTop := attachmentTopDir(notesAtt.RelPath)
	paperTop := attachmentTopDir(paperAtt.RelPath)
	binaryTop := attachmentTopDir(binaryAtt.RelPath)
	packTop := attachmentTopDir(packExtraAtt.RelPath)

	fileToolArgs := func(entries map[string]any) string {
		return string(rawJSON(t, entries))
	}
	h.provider.push(
		scriptedResponse{Calls: []scriptedCall{
			{ID: "call_read_notes", Name: "read", Arguments: fileToolArgs(map[string]any{"path": notesAtt.RelPath})},
			{ID: "call_read_pdf", Name: "read", Arguments: fileToolArgs(map[string]any{"path": paperAtt.RelPath})},
			{ID: "call_read_binary", Name: "read", Arguments: fileToolArgs(map[string]any{"path": binaryAtt.RelPath})},
			{ID: "call_read_unreferenced", Name: "read", Arguments: fileToolArgs(map[string]any{"path": guideAtt.RelPath})},
			{ID: "call_read_zip_unreferenced", Name: "read", Arguments: fileToolArgs(map[string]any{"path": packGuideAtt.RelPath})},
			{ID: "call_read_other", Name: "read", Arguments: fileToolArgs(map[string]any{"path": otherAtt.RelPath})},
			{ID: "call_read_escape", Name: "read", Arguments: fileToolArgs(map[string]any{"path": "../outside/secret.txt"})},
			{ID: "call_ls_abs", Name: "ls", Arguments: fileToolArgs(map[string]any{"path": "/"})},
			{ID: "call_ls_root", Name: "ls", Arguments: fileToolArgs(map[string]any{"path": "."})},
			{ID: "call_find", Name: "find", Arguments: fileToolArgs(map[string]any{"pattern": "*.txt", "path": "."})},
			{ID: "call_grep", Name: "grep", Arguments: fileToolArgs(map[string]any{"pattern": "find me", "path": ".", "ignoreCase": true})},
			{ID: "call_grep_pdf", Name: "grep", Arguments: fileToolArgs(map[string]any{"pattern": "spike", "path": paperAtt.RelPath, "ignoreCase": true})},
		}},
		scriptedResponse{Text: "Files inspected."},
	)

	if _, err := h.service.StartTurn(domain.StartTurnRequest{
		SessionID:     idA,
		Text:          "Inspect my referenced files.",
		AttachmentIDs: referencedIDs,
	}); err != nil {
		t.Fatalf("StartTurn with attachments: %v", err)
	}
	settled := h.emitter.waitForEvent(t, func(event domain.SessionEvent) bool {
		return event.SessionID == idA && event.Type == domain.EventTurnSettled && event.Status == "completed"
	})
	after := waitIdle(t, h, idA)
	if settled.TurnID == "" || after.Session.MessageCount != 15 {
		t.Fatalf("file turn settled=%+v after=%+v", settled, after)
	}
	if h.fake.ForegroundStarts != 1 || h.fake.ForegroundStops != 1 {
		t.Fatalf("foreground after file turn = %d/%d, want 1/1", h.fake.ForegroundStarts, h.fake.ForegroundStops)
	}

	record := h.loadRecord(t, idA)
	for _, message := range record.Messages {
		if message.Role == domain.RoleUser {
			if len(message.AttachmentIDs) != len(referencedIDs) {
				t.Fatalf("user attachmentIds = %v, want %v", message.AttachmentIDs, referencedIDs)
			}
			for i, id := range referencedIDs {
				if message.AttachmentIDs[i] != id {
					t.Fatalf("user attachmentIds = %v, want %v", message.AttachmentIDs, referencedIDs)
				}
			}
		}
	}
	learnerEntries := findTranscriptKind(after, "learner_message")
	if len(learnerEntries) != 1 || len(learnerEntries[0].Attachments) != len(referencedIDs) {
		t.Fatalf("learner transcript entry = %+v", learnerEntries)
	}

	// Provider request 0 carries the manifest of referenced files only.
	reqs := h.provider.requestsSnapshot()
	if len(reqs) != 2 {
		t.Fatalf("file requests = %d, want 2", len(reqs))
	}
	system := reqs[0].system()
	if !strings.Contains(system, prompts.AttachmentManifestHeader) {
		t.Fatalf("system prompt missing attachment manifest header")
	}
	for _, attachment := range []domain.Attachment{notesAtt, paperAtt, binaryAtt, packExtraAtt} {
		if !strings.Contains(system, attachment.DisplayName) || !strings.Contains(system, attachment.RelPath) {
			t.Fatalf("manifest missing %q / %q", attachment.DisplayName, attachment.RelPath)
		}
	}
	for _, attachment := range []domain.Attachment{guideAtt, packGuideAtt, otherAtt} {
		if strings.Contains(system, attachment.DisplayName) || strings.Contains(system, attachment.RelPath) {
			t.Fatalf("manifest leaked unreferenced attachment %q / %q", attachment.DisplayName, attachment.RelPath)
		}
	}
	if strings.Contains(system, "bad.zip") || strings.Contains(system, "huge.zip") || strings.Contains(system, "outside/secret") {
		t.Fatalf("manifest leaked rejected/outside paths")
	}

	// Tool results: referenced files readable, PDF extracted, binary unsupported,
	// unreferenced/other-session/escape attempts rejected without leaking content.
	readNotes := toolResultFor(record, "call_read_notes")
	if readNotes == nil || readNotes.IsError || !strings.Contains(contentText(t, *readNotes), "find me") {
		t.Fatalf("read notes = %+v", readNotes)
	}
	readPDF := toolResultFor(record, "call_read_pdf")
	if readPDF == nil || readPDF.IsError || !strings.Contains(contentText(t, *readPDF), "PDF Spike Text") {
		t.Fatalf("read pdf = %+v content=%q", readPDF, contentText(t, *readPDF))
	}
	readBinary := toolResultFor(record, "call_read_binary")
	if readBinary == nil || !readBinary.IsError || !strings.Contains(contentText(t, *readBinary), "Unsupported attachment type") {
		t.Fatalf("read binary = %+v", readBinary)
	}
	readUnreferenced := toolResultFor(record, "call_read_unreferenced")
	if readUnreferenced == nil || !readUnreferenced.IsError || strings.Contains(contentText(t, *readUnreferenced), "Find Me too") {
		t.Fatalf("read unreferenced = %+v", readUnreferenced)
	}
	readZipUnreferenced := toolResultFor(record, "call_read_zip_unreferenced")
	if readZipUnreferenced == nil || !readZipUnreferenced.IsError || strings.Contains(contentText(t, *readZipUnreferenced), "Find Me in zip") {
		t.Fatalf("read zip unreferenced = %+v", readZipUnreferenced)
	}
	readOther := toolResultFor(record, "call_read_other")
	if readOther == nil || !readOther.IsError || strings.Contains(contentText(t, *readOther), "other session secret token") {
		t.Fatalf("read other session = %+v", readOther)
	}
	readEscape := toolResultFor(record, "call_read_escape")
	if readEscape == nil || !readEscape.IsError || !strings.Contains(contentText(t, *readEscape), "Access denied") || strings.Contains(contentText(t, *readEscape), "outside secret token") {
		t.Fatalf("read escape = %+v", readEscape)
	}
	lsAbs := toolResultFor(record, "call_ls_abs")
	if lsAbs == nil || !lsAbs.IsError || !strings.Contains(contentText(t, *lsAbs), "Access denied") {
		t.Fatalf("ls absolute = %+v", lsAbs)
	}
	lsRootResult := toolResultFor(record, "call_ls_root")
	if lsRootResult == nil || lsRootResult.IsError {
		t.Fatalf("ls root = %+v", lsRootResult)
	}
	lsRootText := contentText(t, *lsRootResult)
	for _, top := range []string{notesTop, paperTop, binaryTop, packTop} {
		if !strings.Contains(lsRootText, top) {
			t.Fatalf("ls root %q missing referenced dir %q", lsRootText, top)
		}
	}
	for _, top := range []string{guideTop, otherTop} {
		if strings.Contains(lsRootText, top) {
			t.Fatalf("ls root %q leaked unreferenced/other dir %q", lsRootText, top)
		}
	}
	findResult := toolResultFor(record, "call_find")
	if findResult == nil || findResult.IsError {
		t.Fatalf("find = %+v", findResult)
	}
	findText := contentText(t, *findResult)
	for _, want := range []string{notesAtt.RelPath, packExtraAtt.RelPath} {
		if !strings.Contains(findText, want) {
			t.Fatalf("find %q missing %q", findText, want)
		}
	}
	if strings.Contains(findText, guideAtt.RelPath) || strings.Contains(findText, otherAtt.RelPath) {
		t.Fatalf("find leaked unreferenced/other path: %q", findText)
	}
	grepResult := toolResultFor(record, "call_grep")
	if grepResult == nil || grepResult.IsError {
		t.Fatalf("grep = %+v", grepResult)
	}
	grepText := contentText(t, *grepResult)
	if !strings.Contains(grepText, notesAtt.RelPath+":2: find me") || !strings.Contains(grepText, packExtraAtt.RelPath+":1: zip extra find me") {
		t.Fatalf("grep text = %q", grepText)
	}
	if strings.Contains(grepText, "Find Me too") || strings.Contains(grepText, "Find Me in zip") {
		t.Fatalf("grep leaked unreferenced content: %q", grepText)
	}
	grepPDF := toolResultFor(record, "call_grep_pdf")
	if grepPDF == nil || grepPDF.IsError || !strings.Contains(contentText(t, *grepPDF), paperAtt.RelPath) || !strings.Contains(contentText(t, *grepPDF), "PDF Spike Text") {
		t.Fatalf("grep pdf = %+v content=%q", grepPDF, contentText(t, *grepPDF))
	}

	// Neither provider request leaks unreferenced/other-session/outside content.
	for i, req := range reqs {
		raw := string(req.Raw)
		for _, forbidden := range []string{"Find Me too", "Find Me in zip", "other session secret token", "outside secret token"} {
			if strings.Contains(raw, forbidden) {
				t.Fatalf("provider request %d leaked %q", i, forbidden)
			}
		}
	}

	last := assertContiguousRevisions(t, h.emitter.snapshot())
	if after.Revision != last[idA] {
		t.Fatalf("snapshot revision = %d, want %d", after.Revision, last[idA])
	}
}
