package app

import (
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/Qxy0happy/learnharness-mobile/internal/domain"
	"github.com/Qxy0happy/learnharness-mobile/internal/engine"
	"github.com/Qxy0happy/learnharness-mobile/internal/platform"
	"github.com/Qxy0happy/learnharness-mobile/internal/providers"
	"github.com/Qxy0happy/learnharness-mobile/internal/store"
)

// Emitter is the Wails-compatible event emitter. app.Event satisfies it and
// tests inject a collector.
type Emitter interface {
	Emit(name string, data ...any) bool
}

// Option configures a Service.
type Option func(*Service)

// WithEmitter injects the event emitter.
func WithEmitter(emitter Emitter) Option {
	return func(s *Service) { s.emitter = emitter }
}

// WithClock injects the time source (tests use a deterministic clock).
func WithClock(now func() time.Time) Option {
	return func(s *Service) {
		if now != nil {
			s.now = now
		}
	}
}

// Service is the single Wails-bound application service. Its exported methods
// are the complete frontend API surface.
type Service struct {
	ports    platform.Platform
	root     string
	attRoot  string
	sessions *store.SessionStore
	settings *store.SettingsStore
	now      func() time.Time

	emitter Emitter
	client  *providers.Client
	eng     *engine.Engine

	mu        sync.Mutex
	revisions map[string]int64
}

// NewService constructs the service backed by the platform adapter's storage
// root, wires the Turn engine and recovers interrupted Turns before serving
// any Session.
func NewService(ports platform.Platform, opts ...Option) (*Service, error) {
	root := ports.StorageRoot()
	s := &Service{
		ports:     ports,
		root:      root,
		attRoot:   filepath.Join(root, "attachments"),
		sessions:  store.NewSessionStore(root),
		settings:  store.NewSettingsStore(root),
		now:       time.Now,
		revisions: map[string]int64{},
	}
	for _, opt := range opts {
		if opt != nil {
			opt(s)
		}
	}
	s.client = providers.NewClient(providers.Options{})
	s.eng = engine.New(engine.Deps{
		Store:           s.sessions,
		Client:          s.client,
		Platform:        ports,
		AttachmentsRoot: s.attRoot,
		ResolveModel:    s.resolveModel,
		Emit:            s.onEngineEvent,
		Clock:           func() time.Time { return s.now() },
	})
	// Startup recovery settles any crash journal into an interrupted assistant
	// message; it never resumes a Turn automatically. A recovery failure is
	// reported to the caller instead of being silently discarded.
	if err := s.eng.RecoverInterrupted(); err != nil {
		return s, err
	}
	return s, nil
}

// onEngineEvent forwards engine events through the service revision sequence
// and the Wails event bus.
func (s *Service) onEngineEvent(event domain.SessionEvent) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.emitLocked(event)
}

// emitLocked appends a per-session monotonic revision and emits the event.
// Callers must hold s.mu.
func (s *Service) emitLocked(event domain.SessionEvent) int64 {
	s.revisions[event.SessionID]++
	event.Revision = s.revisions[event.SessionID]
	if s.emitter != nil {
		s.emitter.Emit(domain.SessionEventName, event)
	}
	return event.Revision
}

// resolveModel resolves the Session's model override (else the default) plus
// the provider base URL and secure-stored API key for the engine. The API key
// stays in memory for the provider client only.
func (s *Service) resolveModel(record *domain.ChatRecord) (providers.Config, domain.Readiness) {
	settings, err := s.settings.Load()
	if err != nil {
		code := domain.CodeStorageError
		message := "Settings could not be read. Open Settings and save them again."
		if appErr, ok := errors.AsType[*domain.AppError](err); ok && appErr != nil {
			code = appErr.Code
			if appErr.Message != "" {
				message = appErr.Message + " Open Settings and save them again."
			}
		}
		if code == domain.CodeCorruptRecord {
			empty := domain.PersistedSettings{Providers: []domain.ProviderConfig{}}
			if model := effectiveModel(record, empty); model != nil {
				cfg, readiness, evalErr := s.evaluateModel(empty, model)
				if evalErr == nil {
					return cfg, readiness
				}
			}
		}
		return providers.Config{}, domain.Readiness{Code: code, Message: message}
	}
	cfg, readiness, evalErr := s.evaluateModel(settings, effectiveModel(record, settings))
	if evalErr != nil {
		message := "Could not read the stored API key. Open Settings and try again."
		if appErr, ok := errors.AsType[*domain.AppError](evalErr); ok && appErr != nil && appErr.Message != "" {
			message = appErr.Message
		}
		return providers.Config{}, domain.Readiness{Code: domain.CodeStorageError, Message: message}
	}
	return cfg, readiness
}

func modelRefFromChat(model *domain.ChatModelRef) *domain.ModelRef {
	if model == nil {
		return nil
	}
	return &domain.ModelRef{Provider: model.Provider, ModelID: model.ID}
}

func normalizeModelRef(model domain.ModelRef) (domain.ModelRef, *domain.AppError) {
	provider := strings.TrimSpace(model.Provider)
	modelID := strings.TrimSpace(model.ModelID)
	if provider == "" || modelID == "" {
		return domain.ModelRef{}, domain.NewError(domain.CodeInvalidInput, "Choose a provider and enter a model ID.")
	}
	if !domain.IsSupportedProvider(provider) {
		return domain.ModelRef{}, domain.NewError(domain.CodeInvalidInput, "Choose a supported provider: openai-compatible or anthropic.")
	}
	return domain.ModelRef{Provider: provider, ModelID: modelID}, nil
}

func normalizeProvider(provider string) (string, *domain.AppError) {
	trimmed := strings.TrimSpace(provider)
	if !domain.IsSupportedProvider(trimmed) {
		return "", domain.NewError(domain.CodeInvalidInput, "Choose a supported provider: openai-compatible or anthropic.")
	}
	return trimmed, nil
}

func maskAPIKey(key string) string {
	if key == "" {
		return ""
	}
	runes := []rune(key)
	const bullets = "••••••••"
	if len(runes) <= 8 {
		return bullets
	}
	return bullets + string(runes[len(runes)-4:])
}

func toAppError(err error, fallback string) *domain.AppError {
	if err == nil {
		return nil
	}
	if appErr, ok := errors.AsType[*domain.AppError](err); ok && appErr != nil {
		copied := *appErr
		return &copied
	}
	return domain.NewError(domain.CodeError, fallback)
}
