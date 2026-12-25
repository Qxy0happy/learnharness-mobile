package store

import (
	"cmp"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/Qxy0happy/learnharness-mobile/internal/atomicfile"
	"github.com/Qxy0happy/learnharness-mobile/internal/domain"
)

const sessionsDirName = "sessions"

// SessionStore persists one ChatRecord per Session under
// <storageRoot>/sessions/<id>.json using atomic temp-sibling writes.
// Per-session read-modify-write sequences are serialized across every caller
// (app service and Turn engine) through Update.
type SessionStore struct {
	root  string
	locks sync.Map // sessionID -> *sync.Mutex
}

// NewSessionStore creates a store rooted at storageRoot.
func NewSessionStore(storageRoot string) *SessionStore {
	return &SessionStore{root: storageRoot}
}

// Dir returns the sessions directory.
func (s *SessionStore) Dir() string {
	return filepath.Join(s.root, sessionsDirName)
}

// Path validates sessionID and returns its record file path.
func (s *SessionStore) Path(sessionID string) (string, error) {
	if !ValidSessionID(sessionID) {
		return "", domain.NewError(domain.CodeInvalidInput, "Invalid session id.")
	}
	return filepath.Join(s.Dir(), sessionID+".json"), nil
}

func (s *SessionStore) lockFor(sessionID string) *sync.Mutex {
	value, _ := s.locks.LoadOrStore(sessionID, &sync.Mutex{})
	return value.(*sync.Mutex)
}

// Load reads and validates one Session record. Corrupt or unsupported records
// return an error for this Session only.
func (s *SessionStore) Load(sessionID string) (*domain.ChatRecord, error) {
	path, err := s.Path(sessionID)
	if err != nil {
		return nil, err
	}
	lock := s.lockFor(sessionID)
	lock.Lock()
	defer lock.Unlock()
	return s.loadPath(sessionID, path)
}

func (s *SessionStore) loadPath(sessionID, path string) (*domain.ChatRecord, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, domain.NewError(domain.CodeNotFound, "Session not found.")
		}
		return nil, domain.NewError(domain.CodeStorageError, "Could not read this session.")
	}
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed[0] != '{' {
		return nil, domain.NewError(domain.CodeCorruptRecord, "This session record is corrupt and was not changed.")
	}
	var record domain.ChatRecord
	if err := json.Unmarshal(raw, &record); err != nil {
		return nil, domain.NewError(domain.CodeCorruptRecord, "This session record is corrupt and was not changed.")
	}
	if record.Version > domain.CURRENT_CHAT_VERSION {
		return nil, domain.NewError(domain.CodeUnsupportedVersion, "This session was saved by a newer version of LearnHarness and cannot be opened.")
	}
	if record.Version < 0 {
		return nil, domain.NewError(domain.CodeCorruptRecord, "This session record is corrupt and was not changed.")
	}
	if record.Version == 0 {
		record.Version = domain.ChatVersionV1
	}
	if record.ID == "" {
		record.ID = sessionID
	} else if record.ID != sessionID {
		return nil, domain.NewError(domain.CodeCorruptRecord, "This session record is corrupt and was not changed.")
	}
	switch record.Kind {
	case "", domain.KindTeach, domain.KindPractice:
	default:
		return nil, domain.NewError(domain.CodeCorruptRecord, "This session record has an unknown kind and was not changed.")
	}
	if record.Messages == nil {
		record.Messages = []domain.LhMessage{}
	}
	return &record, nil
}

// Save stamps the current record version and atomically replaces the Session
// file.
func (s *SessionStore) Save(record *domain.ChatRecord) error {
	if record == nil {
		return domain.NewError(domain.CodeInvalidInput, "Missing session record.")
	}
	path, err := s.Path(record.ID)
	if err != nil {
		return err
	}
	lock := s.lockFor(record.ID)
	lock.Lock()
	defer lock.Unlock()
	return s.savePathLocked(record, path)
}

// Update performs one serialized load-modify-save of a Session record. The
// mutate callback must not call back into the store. Returning an error from
// mutate leaves the persisted record untouched.
func (s *SessionStore) Update(sessionID string, mutate func(record *domain.ChatRecord) error) error {
	path, err := s.Path(sessionID)
	if err != nil {
		return err
	}
	lock := s.lockFor(sessionID)
	lock.Lock()
	defer lock.Unlock()
	record, err := s.loadPath(sessionID, path)
	if err != nil {
		return err
	}
	if err := mutate(record); err != nil {
		return err
	}
	return s.savePathLocked(record, path)
}

func (s *SessionStore) savePathLocked(record *domain.ChatRecord, path string) error {
	record.Version = domain.CURRENT_CHAT_VERSION
	if record.Messages == nil {
		record.Messages = []domain.LhMessage{}
	}
	data, err := json.Marshal(record)
	if err != nil {
		return domain.NewError(domain.CodeStorageError, "Could not encode this session.")
	}
	if err := atomicfile.Write(path, data, 0o600); err != nil {
		return domain.NewError(domain.CodeStorageError, "Could not save this session.")
	}
	return nil
}

// Delete removes one Session record.
func (s *SessionStore) Delete(sessionID string) error {
	path, err := s.Path(sessionID)
	if err != nil {
		return err
	}
	lock := s.lockFor(sessionID)
	lock.Lock()
	defer lock.Unlock()
	if err := os.Remove(path); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return domain.NewError(domain.CodeNotFound, "Session not found.")
		}
		return domain.NewError(domain.CodeStorageError, "Could not delete this session.")
	}
	return nil
}

// List returns every readable Session ordered by UpdatedAt descending.
// Corrupt or unsupported records are skipped for the list without affecting
// other Sessions; snapshot loads still report their specific error.
func (s *SessionStore) List() ([]*domain.ChatRecord, error) {
	records := []*domain.ChatRecord{}
	entries, err := os.ReadDir(s.Dir())
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return records, nil
		}
		return nil, domain.NewError(domain.CodeStorageError, "Could not list sessions.")
	}
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || strings.HasPrefix(name, ".") || !strings.HasSuffix(name, ".json") {
			continue
		}
		id := strings.TrimSuffix(name, ".json")
		if !ValidSessionID(id) {
			continue
		}
		record, loadErr := s.Load(id)
		if loadErr != nil {
			continue
		}
		records = append(records, record)
	}
	slices.SortFunc(records, func(a, b *domain.ChatRecord) int {
		ta, tb := domain.ParseTimestamp(a.UpdatedAt), domain.ParseTimestamp(b.UpdatedAt)
		if c := tb.Compare(ta); c != 0 {
			return c
		}
		return cmp.Compare(a.ID, b.ID)
	})
	return records, nil
}

// SettingsStore persists the non-secret settings.json document.
type SettingsStore struct {
	root string
	mu   sync.Mutex
}

// NewSettingsStore creates a settings store rooted at storageRoot.
func NewSettingsStore(storageRoot string) *SettingsStore {
	return &SettingsStore{root: storageRoot}
}

// Path returns the settings.json path.
func (s *SettingsStore) Path() string {
	return filepath.Join(s.root, "settings.json")
}

// Load reads settings.json; an absent file returns empty settings.
func (s *SettingsStore) Load() (domain.PersistedSettings, error) {
	settings := domain.PersistedSettings{Providers: []domain.ProviderConfig{}}
	s.mu.Lock()
	defer s.mu.Unlock()
	raw, err := os.ReadFile(s.Path())
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return settings, nil
		}
		return settings, domain.NewError(domain.CodeStorageError, "Could not read settings.")
	}
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed[0] != '{' {
		return settings, domain.NewError(domain.CodeCorruptRecord, "Settings are unreadable and were not changed.")
	}
	if err := json.Unmarshal(raw, &settings); err != nil {
		return settings, domain.NewError(domain.CodeCorruptRecord, "Settings are unreadable and were not changed.")
	}
	if settings.Providers == nil {
		settings.Providers = []domain.ProviderConfig{}
	}
	return settings, nil
}

// Save atomically writes settings.json.
func (s *SettingsStore) Save(settings domain.PersistedSettings) error {
	if settings.Providers == nil {
		settings.Providers = []domain.ProviderConfig{}
	}
	data, err := json.Marshal(settings)
	if err != nil {
		return domain.NewError(domain.CodeStorageError, "Could not encode settings.")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := atomicfile.Write(s.Path(), data, 0o600); err != nil {
		return domain.NewError(domain.CodeStorageError, "Could not save settings.")
	}
	return nil
}

// ValidSessionID reports whether id is a safe Session file identifier.
func ValidSessionID(id string) bool {
	if id == "" || len(id) > 128 {
		return false
	}
	for i := range len(id) {
		c := id[i]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9', c == '_', c == '-':
		default:
			return false
		}
	}
	return true
}
