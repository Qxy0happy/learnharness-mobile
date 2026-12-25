package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/Qxy0happy/learnharness-mobile/internal/spike"
	"github.com/wailsapp/wails/v3/pkg/application"
)

// RuntimeInfo mirrors the build/runtime facts shown in the spike screen.
type RuntimeInfo struct {
	OS             string `json:"os"`
	Arch           string `json:"arch"`
	GoVersion      string `json:"goVersion"`
	StorageDir     string `json:"storageDir"`
	AttachmentsDir string `json:"attachmentsDir"`
	Android        bool   `json:"android"`
}

// SpikeToken is emitted for every simulated model token during the streaming test.
type SpikeToken struct {
	StreamID string `json:"streamId"`
	Index    int    `json:"index"`
	Text     string `json:"text"`
	AtMs     int64  `json:"atMs"`
}

// SpikeDone terminates a streaming test.
type SpikeDone struct {
	StreamID  string `json:"streamId"`
	Reason    string `json:"reason"`
	Emitted   int    `json:"emitted"`
	ElapsedMs int64  `json:"elapsedMs"`
}

// ImportedFileView is one extracted attachment reported to the UI.
type ImportedFileView struct {
	Path     string `json:"path"`
	Kind     string `json:"kind"`
	Bytes    int64  `json:"bytes"`
	PDFChars int    `json:"pdfChars"`
	Preview  string `json:"preview"`
	Error    string `json:"error"`
}

// ImportGroup is the outcome for one picked file or ZIP.
type ImportGroup struct {
	Source string             `json:"source"`
	Dir    string             `json:"dir"`
	Files  []ImportedFileView `json:"files"`
}

// ImportResult summarizes a SAF selection pass.
type ImportResult struct {
	AttachmentsRoot string        `json:"attachmentsRoot"`
	Groups          []ImportGroup `json:"groups"`
	Errors          []string      `json:"errors"`
}

// SpikeState is the persisted JSON state plus its file location.
type SpikeState struct {
	Counter   int    `json:"counter"`
	Note      string `json:"note"`
	UpdatedAt string `json:"updatedAt"`
	File      string `json:"file"`
}

// ProviderProbeResult reports the outcome of a keyless HTTPS request.
type ProviderProbeResult struct {
	URL       string `json:"url"`
	Status    int    `json:"status"`
	ElapsedMs int64  `json:"elapsedMs"`
	Reachable bool   `json:"reachable"`
	Detail    string `json:"detail"`
	Error     string `json:"error"`
}

// SecureProbeResult reports the Android Keystore round-trip.
type SecureProbeResult struct {
	Ok     bool   `json:"ok"`
	Detail string `json:"detail"`
}

// SpikeService exposes all Go bindings used by the feasibility spike UI.
type SpikeService struct {
	app *application.App

	mu      sync.Mutex
	running bool
	cancel  context.CancelFunc
}

func (s *SpikeService) attachmentsRoot() string {
	return filepath.Join(platformStorageRoot(), "attachments")
}

func (s *SpikeService) statePath() string {
	return filepath.Join(platformStorageRoot(), "spike-state.json")
}

// Ping is the simplest JS -> Go binding check.
func (s *SpikeService) Ping(message string) string {
	return fmt.Sprintf("pong %q from Go %s (%s/%s) at %s", message, runtime.Version(), runtime.GOOS, runtime.GOARCH, time.Now().Format(time.RFC3339))
}

// RuntimeInfo returns the runtime and storage facts for the spike screen.
func (s *SpikeService) RuntimeInfo() RuntimeInfo {
	root := platformStorageRoot()
	return RuntimeInfo{
		OS:             runtime.GOOS,
		Arch:           runtime.GOARCH,
		GoVersion:      runtime.Version(),
		StorageDir:     root,
		AttachmentsDir: s.attachmentsRoot(),
		Android:        runtime.GOOS == "android",
	}
}

// StartStream emits count token events and optionally runs an Android
// foreground service for the duration of the stream.
func (s *SpikeService) StartStream(streamID string, count int) error {
	if streamID == "" {
		streamID = fmt.Sprintf("stream-%d", time.Now().Unix())
	}
	if count <= 0 {
		count = 200
	}
	if count > 2000 {
		count = 2000
	}

	s.mu.Lock()
	if s.running {
		s.mu.Unlock()
		return errors.New("a stream is already running")
	}
	ctx, cancel := context.WithCancel(context.Background())
	s.running = true
	s.cancel = cancel
	s.mu.Unlock()

	log.Printf("[spike] StartStream %s count=%d", streamID, count)
	startForeground("LearnHarness", "Generating a response…")

	go func() {
		defer cancel()
		defer func() {
			s.mu.Lock()
			s.running = false
			s.cancel = nil
			s.mu.Unlock()
			stopForeground()
		}()

		started := time.Now()
		emitted := 0
		reason := "completed"
		ticker := time.NewTicker(25 * time.Millisecond)
		defer ticker.Stop()

	streamLoop:
		for i := range count {
			select {
			case <-ctx.Done():
				reason = "cancelled"
				break streamLoop
			case <-ticker.C:
			}
			emitted++
			s.app.Event.Emit("spike:token", SpikeToken{
				StreamID: streamID,
				Index:    i,
				Text:     fmt.Sprintf("tok%03d ", i),
				AtMs:     time.Since(started).Milliseconds(),
			})
		}

		done := SpikeDone{
			StreamID:  streamID,
			Reason:    reason,
			Emitted:   emitted,
			ElapsedMs: time.Since(started).Milliseconds(),
		}
		s.app.Event.Emit("spike:done", done)
		log.Printf("[spike] Done %+v", done)
	}()
	return nil
}

// StopStream cancels the running stream, if any.
func (s *SpikeService) StopStream() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.running || s.cancel == nil {
		return false
	}
	s.cancel()
	return true
}

// PickAttachments opens the platform file picker (SAF on Android) and imports
// the selected files or ZIP archives into the app-private attachments sandbox.
func (s *SpikeService) PickAttachments() (ImportResult, error) {
	paths, err := s.app.Dialog.OpenFile().
		CanChooseFiles(true).
		SetTitle("Choose files or a ZIP").
		PromptForMultipleSelection()
	if err != nil {
		return ImportResult{}, err
	}
	if len(paths) == 0 {
		return ImportResult{}, errors.New("no files selected")
	}

	root := s.attachmentsRoot()
	result := ImportResult{AttachmentsRoot: root}
	now := time.Now()
	for _, p := range paths {
		outcome, err := spike.ImportFile(p, root, now)
		if err != nil {
			result.Errors = append(result.Errors, fmt.Sprintf("%s: %v", filepath.Base(p), err))
			continue
		}
		group := ImportGroup{Source: filepath.Base(p), Dir: outcome.Dir}
		for _, f := range outcome.Files {
			group.Files = append(group.Files, ImportedFileView{
				Path:     f.Path,
				Kind:     f.Kind,
				Bytes:    f.Bytes,
				PDFChars: f.PDFChars,
				Preview:  f.Preview,
				Error:    f.Error,
			})
		}
		result.Groups = append(result.Groups, group)
	}
	return result, nil
}

// GetState loads the persisted spike state.
func (s *SpikeService) GetState() (SpikeState, error) {
	path := s.statePath()
	stored, err := spike.LoadState(path)
	if err != nil {
		return SpikeState{}, err
	}
	return SpikeState{
		Counter:   stored.Counter,
		Note:      stored.Note,
		UpdatedAt: stored.UpdatedAt,
		File:      path,
	}, nil
}

// SaveState increments the persisted counter and stores note.
func (s *SpikeService) SaveState(note string) (SpikeState, error) {
	path := s.statePath()
	stored, err := spike.LoadState(path)
	if err != nil {
		return SpikeState{}, err
	}
	stored.Counter++
	stored.Note = note
	if err := spike.SaveState(path, stored, time.Now()); err != nil {
		return SpikeState{}, err
	}
	return s.GetState()
}

// ProviderProbe performs a keyless HTTPS GET against an OpenAI-compatible
// provider endpoint to prove TLS/DNS/network reachability from the Go backend.
func (s *SpikeService) ProviderProbe() ProviderProbeResult {
	const url = "https://openrouter.ai/api/v1/models"
	result := ProviderProbeResult{URL: url}
	start := time.Now()

	client := &http.Client{Timeout: 10 * time.Second}
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		result.Error = err.Error()
		return result
	}
	req.Header.Set("User-Agent", "LearnHarnessSpike/0.1")
	resp, err := client.Do(req)
	result.ElapsedMs = time.Since(start).Milliseconds()
	if err != nil {
		result.Error = err.Error()
		return result
	}
	defer resp.Body.Close()

	result.Reachable = true
	result.Status = resp.StatusCode
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
	snippet := strings.Join(strings.Fields(string(body)), " ")
	runes := []rune(snippet)
	if len(runes) > 160 {
		snippet = string(runes[:160]) + "…"
	}
	result.Detail = fmt.Sprintf("HTTP %d — %s", resp.StatusCode, snippet)
	return result
}

// SecureStorageProbe writes, reads back and deletes a random value through the
// platform secure storage (Android Keystore-backed EncryptedSharedPreferences).
func (s *SpikeService) SecureStorageProbe() SecureProbeResult {
	raw := make([]byte, 16)
	if _, err := rand.Read(raw); err != nil {
		return SecureProbeResult{Ok: false, Detail: "random token: " + err.Error()}
	}
	ok, detail := platformSecureRoundTrip(hex.EncodeToString(raw))
	return SecureProbeResult{Ok: ok, Detail: detail}
}
