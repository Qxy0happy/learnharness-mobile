package app

import (
	"cmp"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"os"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Qxy0happy/learnharness-mobile/internal/attachments"
	"github.com/Qxy0happy/learnharness-mobile/internal/domain"
	"github.com/Qxy0happy/learnharness-mobile/internal/store"
	"github.com/Qxy0happy/learnharness-mobile/internal/transcript"
)

// ListSessions returns all readable Sessions, most recently updated first,
// plus one error-carrying summary per corrupt or unsupported record so a bad
// file never hides the rest of the list.
func (s *Service) ListSessions() ([]domain.SessionSummary, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	entries, err := os.ReadDir(s.sessions.Dir())
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return []domain.SessionSummary{}, nil
		}
		return nil, domain.NewError(domain.CodeStorageError, "Could not list sessions.")
	}
	readable := make([]domain.SessionSummary, 0, len(entries))
	unreadable := make([]domain.SessionSummary, 0)
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || strings.HasPrefix(name, ".") || !strings.HasSuffix(name, ".json") {
			continue
		}
		id := strings.TrimSuffix(name, ".json")
		if !store.ValidSessionID(id) {
			continue
		}
		record, loadErr := s.sessions.Load(id)
		if loadErr != nil {
			unreadable = append(unreadable, domain.SessionSummary{
				ID:    id,
				Title: "Unreadable session",
				Error: toAppError(loadErr, "Could not read this session."),
			})
			continue
		}
		readable = append(readable, s.summaryLocked(record))
	}
	slices.SortFunc(readable, func(a, b domain.SessionSummary) int {
		ta, tb := domain.ParseTimestamp(a.UpdatedAt), domain.ParseTimestamp(b.UpdatedAt)
		if c := tb.Compare(ta); c != 0 {
			return c
		}
		return cmp.Compare(a.ID, b.ID)
	})
	slices.SortFunc(unreadable, func(a, b domain.SessionSummary) int {
		return cmp.Compare(a.ID, b.ID)
	})
	return append(readable, unreadable...), nil
}

// GetSessionSnapshot returns the full projected snapshot for a Session,
// combining the persisted transcript projection with live engine runtime and
// the Session's model readiness.
func (s *Service) GetSessionSnapshot(sessionID string) (domain.SessionSnapshot, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	record, err := s.sessions.Load(sessionID)
	if err != nil {
		return domain.SessionSnapshot{}, err
	}
	return s.snapshotLocked(record)
}

// CreateSession creates a new Teaching or Practice Session with its default
// title and persists it immediately.
func (s *Service) CreateSession(kind string) (domain.SessionSnapshot, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	normalizedKind := strings.TrimSpace(kind)
	var title string
	switch normalizedKind {
	case domain.KindTeach:
		title = "New Teaching Session"
	case domain.KindPractice:
		title = "New Practice Session"
	default:
		return domain.SessionSnapshot{}, domain.NewError(domain.CodeInvalidInput, `Choose a session kind: "teach" or "practice".`)
	}
	now := s.now().UTC()
	id, err := newSessionID(now)
	if err != nil {
		return domain.SessionSnapshot{}, err
	}
	timestamp := domain.FormatTimestamp(now)
	record := &domain.ChatRecord{
		ID:        id,
		Title:     title,
		CreatedAt: timestamp,
		UpdatedAt: timestamp,
		Messages:  []domain.LhMessage{},
		Kind:      normalizedKind,
	}
	if err := s.sessions.Save(record); err != nil {
		return domain.SessionSnapshot{}, err
	}
	return s.snapshotLocked(record)
}

// RenameSession updates a Session title and emits state_changed.
func (s *Service) RenameSession(sessionID, title string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	trimmed := strings.TrimSpace(title)
	if trimmed == "" {
		return domain.NewError(domain.CodeInvalidInput, "Enter a session title.")
	}
	now := s.now()
	err := s.sessions.Update(sessionID, func(record *domain.ChatRecord) error {
		record.Title = trimmed
		record.UpdatedAt = domain.FormatTimestamp(now)
		return nil
	})
	if err != nil {
		return err
	}
	s.emitLocked(domain.SessionEvent{SessionID: sessionID, Type: domain.EventStateChanged})
	return nil
}

// DeleteSession removes one Session record and cleans up attachment files
// that are no longer referenced by any remaining readable Session.
func (s *Service) DeleteSession(sessionID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	record, loadErr := s.sessions.Load(sessionID)
	if loadErr != nil {
		appErr := toAppError(loadErr, "Could not read this session.")
		switch appErr.Code {
		case domain.CodeCorruptRecord, domain.CodeUnsupportedVersion:
			// Unreadable records can still be deleted to clear broken rows.
		default:
			return loadErr
		}
	}
	if err := s.sessions.Delete(sessionID); err != nil {
		return err
	}
	delete(s.revisions, sessionID)
	if record != nil {
		s.cleanupAttachmentsLocked(record)
	}
	return nil
}

// cleanupAttachmentsLocked deletes attachment sources owned by the removed
// Session when they are not referenced by any other readable Session. If a
// remaining record cannot be read its references are unknown, so no files are
// deleted.
func (s *Service) cleanupAttachmentsLocked(deleted *domain.ChatRecord) {
	if deleted == nil || len(deleted.Attachments) == 0 || s.attRoot == "" {
		return
	}
	entries, err := os.ReadDir(s.sessions.Dir())
	if err != nil {
		return
	}
	referenced := make(map[string]bool)
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || strings.HasPrefix(name, ".") || !strings.HasSuffix(name, ".json") {
			continue
		}
		id := strings.TrimSuffix(name, ".json")
		if !store.ValidSessionID(id) {
			continue
		}
		record, loadErr := s.sessions.Load(id)
		if loadErr != nil {
			appErr := toAppError(loadErr, "Could not read this session.")
			if appErr.Code == domain.CodeCorruptRecord || appErr.Code == domain.CodeUnsupportedVersion || appErr.Code == domain.CodeStorageError {
				return
			}
			continue
		}
		for _, att := range record.Attachments {
			if att.RelPath != "" {
				referenced[att.RelPath] = true
			}
		}
	}
	deletedTop := make(map[string]bool)
	for _, att := range deleted.Attachments {
		rel := att.RelPath
		if rel == "" || referenced[rel] {
			continue
		}
		top := topLevelRel(rel)
		if top == "" {
			continue
		}
		shared := false
		for ref := range referenced {
			if ref == top || strings.HasPrefix(ref, top+"/") {
				shared = true
				break
			}
		}
		if shared {
			_ = attachments.DeleteAttachment(s.attRoot, rel)
			continue
		}
		if !deletedTop[top] {
			deletedTop[top] = true
			_ = attachments.DeleteAttachment(s.attRoot, top)
		}
	}
}

func topLevelRel(rel string) string {
	clean := path.Clean(strings.TrimSpace(rel))
	if clean == "" || clean == "." || clean == ".." || strings.HasPrefix(clean, "../") || strings.HasPrefix(clean, "/") {
		return ""
	}
	if i := strings.IndexByte(clean, '/'); i >= 0 {
		return clean[:i]
	}
	return clean
}

// ChangeSessionModel sets the Session's model override and emits state_changed.
func (s *Service) ChangeSessionModel(sessionID string, model domain.ModelRef) (domain.SessionSnapshot, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	normalized, appErr := normalizeModelRef(model)
	if appErr != nil {
		return domain.SessionSnapshot{}, appErr
	}
	var record *domain.ChatRecord
	now := s.now()
	err := s.sessions.Update(sessionID, func(current *domain.ChatRecord) error {
		if current.Settings == nil {
			current.Settings = &domain.ChatSettings{}
		}
		current.Settings.Model = &domain.ChatModelRef{Provider: normalized.Provider, ID: normalized.ModelID}
		current.UpdatedAt = domain.FormatTimestamp(now)
		record = current
		return nil
	})
	if err != nil {
		return domain.SessionSnapshot{}, err
	}
	s.emitLocked(domain.SessionEvent{SessionID: record.ID, Type: domain.EventStateChanged})
	return s.snapshotLocked(record)
}

// ListAttachments returns the Session's known attachment metadata.
func (s *Service) ListAttachments(sessionID string) ([]domain.Attachment, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	record, err := s.sessions.Load(sessionID)
	if err != nil {
		return nil, err
	}
	attachments := slices.Clone(record.Attachments)
	if attachments == nil {
		attachments = []domain.Attachment{}
	}
	return attachments, nil
}

func (s *Service) summaryLocked(record *domain.ChatRecord) domain.SessionSummary {
	active := s.eng.ActiveTurn(record.ID)
	return transcript.Project(record, transcript.Options{
		Busy:       active != nil,
		Compacting: s.eng.Compacting(record.ID),
		ActiveTurn: active,
	}).Session
}

func (s *Service) snapshotLocked(record *domain.ChatRecord) (domain.SessionSnapshot, error) {
	settings, err := s.settings.Load()
	if err != nil {
		// Corrupt settings are reported by GetSettings/SaveProviderConfig, but
		// they must not prevent opening a Session whose override is usable.
		if appErr, ok := errors.AsType[*domain.AppError](err); !ok || appErr == nil || appErr.Code != domain.CodeCorruptRecord {
			return domain.SessionSnapshot{}, err
		}
		settings = domain.PersistedSettings{Providers: []domain.ProviderConfig{}}
	}
	model := effectiveModel(record, settings)
	readiness, err := s.readiness(settings, model)
	if err != nil {
		return domain.SessionSnapshot{}, err
	}
	active := s.eng.ActiveTurn(record.ID)
	return transcript.Project(record, transcript.Options{
		Busy:       active != nil,
		Compacting: s.eng.Compacting(record.ID),
		Revision:   s.revisions[record.ID],
		Readiness:  readiness,
		ActiveTurn: active,
	}), nil
}

func effectiveModel(record *domain.ChatRecord, settings domain.PersistedSettings) *domain.ModelRef {
	if record != nil && record.Settings != nil && record.Settings.Model != nil {
		return modelRefFromChat(record.Settings.Model)
	}
	if settings.DefaultModel != nil {
		return new(*settings.DefaultModel)
	}
	return nil
}

func newSessionID(now time.Time) (string, error) {
	var buf [8]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return "", domain.NewError(domain.CodeStorageError, "Could not create a session id.")
	}
	return "sess_" + strconv.FormatInt(now.UnixMilli(), 36) + "_" + hex.EncodeToString(buf[:]), nil
}
