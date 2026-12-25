package app

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/Qxy0happy/learnharness-mobile/internal/domain"
	"github.com/Qxy0happy/learnharness-mobile/internal/providers"
)

// GetSettings returns provider configuration (never plaintext keys), the
// default model and current readiness.
func (s *Service) GetSettings() (domain.SettingsView, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	settings, err := s.settings.Load()
	if err != nil {
		return domain.SettingsView{}, err
	}
	return s.buildSettingsViewLocked(settings)
}

// SaveProviderConfig validates and normalizes a provider base URL (empty means
// provider default) and persists it.
func (s *Service) SaveProviderConfig(req domain.ProviderConfigInput) (domain.SettingsView, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	provider, appErr := normalizeProvider(req.Provider)
	if appErr != nil {
		return domain.SettingsView{}, appErr
	}
	baseURL, err := domain.NormalizeBaseURL(provider, req.BaseURL)
	if err != nil {
		return domain.SettingsView{}, domain.NewError(domain.CodeInvalidInput, err.Error())
	}
	settings, err := s.settings.Load()
	if err != nil {
		return domain.SettingsView{}, err
	}
	updated := mergeProviderConfig(settings, provider, baseURL)
	if err := s.settings.Save(updated); err != nil {
		return domain.SettingsView{}, err
	}
	return s.buildSettingsViewLocked(updated)
}

// SaveAPIKey stores or replaces a provider API key in secure storage only.
func (s *Service) SaveAPIKey(provider string, key string) (domain.SettingsView, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	normalized, appErr := normalizeProvider(provider)
	if appErr != nil {
		return domain.SettingsView{}, appErr
	}
	trimmedKey := strings.TrimSpace(key)
	if trimmedKey == "" {
		return domain.SettingsView{}, domain.NewError(domain.CodeInvalidInput, "Enter an API key to save.")
	}
	if err := s.ports.SecureSet(domain.ProviderAPIKeyKey(normalized), trimmedKey); err != nil {
		return domain.SettingsView{}, domain.NewError(domain.CodeStorageError, "Could not save the API key in secure storage.")
	}
	settings, err := s.settings.Load()
	if err != nil {
		return domain.SettingsView{}, err
	}
	return s.buildSettingsViewLocked(settings)
}

// DeleteAPIKey removes a provider API key from secure storage.
func (s *Service) DeleteAPIKey(provider string) (domain.SettingsView, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	normalized, appErr := normalizeProvider(provider)
	if appErr != nil {
		return domain.SettingsView{}, appErr
	}
	if err := s.ports.SecureDelete(domain.ProviderAPIKeyKey(normalized)); err != nil {
		return domain.SettingsView{}, domain.NewError(domain.CodeStorageError, "Could not delete the API key from secure storage.")
	}
	settings, err := s.settings.Load()
	if err != nil {
		return domain.SettingsView{}, err
	}
	return s.buildSettingsViewLocked(settings)
}

// SetDefaultModel stores the single default model used by new Sessions.
func (s *Service) SetDefaultModel(model domain.ModelRef) (domain.SettingsView, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	normalized, appErr := normalizeModelRef(model)
	if appErr != nil {
		return domain.SettingsView{}, appErr
	}
	settings, err := s.settings.Load()
	if err != nil {
		return domain.SettingsView{}, err
	}
	settings.DefaultModel = new(normalized)
	if err := s.settings.Save(settings); err != nil {
		return domain.SettingsView{}, err
	}
	return s.buildSettingsViewLocked(settings)
}

// FetchModels retrieves the configured provider's model list using the saved
// base URL and secure-stored API key. Failures are actionable and never block
// entering a model ID manually.
func (s *Service) FetchModels(provider string) ([]domain.ModelInfo, error) {
	normalized, appErr := normalizeProvider(provider)
	if appErr != nil {
		return nil, appErr
	}
	s.mu.Lock()
	settings, err := s.settings.Load()
	s.mu.Unlock()
	if err != nil {
		return nil, err
	}
	baseURL := domain.DefaultBaseURL(normalized)
	if stored := providerBaseURL(settings, normalized); strings.TrimSpace(stored) != "" {
		normalizedURL, normErr := domain.NormalizeBaseURL(normalized, stored)
		if normErr != nil {
			return nil, domain.NewError(domain.CodeInvalidInput, fmt.Sprintf("The %s base URL in Settings is not valid. Use an http:// or https:// address or leave it blank.", domain.ProviderLabel(normalized)))
		}
		baseURL = domain.EffectiveBaseURL(normalized, normalizedURL)
	}
	key, found, keyErr := s.ports.SecureGet(domain.ProviderAPIKeyKey(normalized))
	if keyErr != nil {
		return nil, domain.NewError(domain.CodeStorageError, "Could not read the stored API key. Try again.")
	}
	apiKey := ""
	if found {
		apiKey = strings.TrimSpace(key)
	}
	cfg := providers.Config{
		Kind:    providers.Kind(normalized),
		BaseURL: baseURL,
		APIKey:  apiKey,
	}
	models, listErr := s.client.ListModels(context.Background(), cfg)
	if listErr != nil {
		return nil, mapProviderError("fetch the model list", apiKey, listErr)
	}
	out := make([]domain.ModelInfo, 0, len(models))
	for _, model := range models {
		if strings.TrimSpace(model.ID) == "" {
			continue
		}
		out = append(out, domain.ModelInfo{ID: model.ID, Name: model.Name})
	}
	return out, nil
}

func mapProviderError(action, secret string, err error) *domain.AppError {
	if appErr, ok := errors.AsType[*domain.AppError](err); ok && appErr != nil {
		return appErr
	}
	if providerErr, ok := errors.AsType[*providers.ProviderError](err); ok && providerErr != nil {
		message := strings.TrimSpace(providerErr.Message)
		if secret != "" {
			message = strings.ReplaceAll(message, secret, "[REDACTED]")
		}
		lower := strings.ToLower(message)
		switch {
		case providerErr.Status == http.StatusUnauthorized || providerErr.Status == http.StatusForbidden:
			return domain.NewError(domain.CodePermissionDenied, "The provider rejected the API key. Check the key in Settings and try again.")
		case strings.Contains(lower, "timed out"):
			return domain.NewError(domain.CodeProviderTimeout, "The provider took too long to respond. Try again or enter a model ID manually.")
		case strings.Contains(lower, "cancelled") || strings.Contains(lower, "canceled"):
			return domain.NewError(domain.CodeCancelled, "The provider request was cancelled.")
		case message != "":
			return domain.NewError(domain.CodeProviderError, fmt.Sprintf("Could not %s: %s", action, message))
		default:
			return domain.NewError(domain.CodeProviderError, fmt.Sprintf("Could not %s. Check the provider settings and try again.", action))
		}
	}
	return domain.NewError(domain.CodeProviderError, fmt.Sprintf("Could not %s. Check your network connection and provider settings, or enter a model ID manually.", action))
}

func (s *Service) buildSettingsViewLocked(settings domain.PersistedSettings) (domain.SettingsView, error) {
	readiness, err := s.readiness(settings, settings.DefaultModel)
	if err != nil {
		return domain.SettingsView{}, err
	}
	providers := make([]domain.ProviderConfigView, 0, len(domain.SupportedProviders()))
	for _, provider := range domain.SupportedProviders() {
		key, found, keyErr := s.ports.SecureGet(domain.ProviderAPIKeyKey(provider))
		if keyErr != nil {
			return domain.SettingsView{}, domain.NewError(domain.CodeStorageError, "Could not read stored API keys.")
		}
		hasKey := found && strings.TrimSpace(key) != ""
		view := domain.ProviderConfigView{
			Provider:       provider,
			Label:          domain.ProviderLabel(provider),
			BaseURL:        providerBaseURL(settings, provider),
			DefaultBaseURL: domain.DefaultBaseURL(provider),
			HasAPIKey:      hasKey,
		}
		if hasKey {
			view.MaskedAPIKey = maskAPIKey(key)
		}
		providers = append(providers, view)
	}
	view := domain.SettingsView{Providers: providers, Readiness: readiness}
	if settings.DefaultModel != nil {
		view.DefaultModel = new(*settings.DefaultModel)
	}
	return view, nil
}

// evaluateModel resolves a model reference against persisted provider
// settings and secure storage. The returned Config contains the API key for
// provider requests only and must never be serialized.
func (s *Service) evaluateModel(settings domain.PersistedSettings, model *domain.ModelRef) (providers.Config, domain.Readiness, error) {
	if model == nil {
		return providers.Config{}, domain.Readiness{
			Code:    domain.ReadinessModelMissing,
			Message: "Choose a model in Settings before starting a Turn.",
		}, nil
	}
	provider := strings.TrimSpace(model.Provider)
	modelID := strings.TrimSpace(model.ModelID)
	readiness := domain.Readiness{Provider: provider, ModelID: modelID}
	if !domain.IsSupportedProvider(provider) {
		readiness.Code = domain.ReadinessProviderMissing
		readiness.Message = "Choose a supported provider: openai-compatible or anthropic."
		return providers.Config{}, readiness, nil
	}
	if modelID == "" {
		readiness.Code = domain.ReadinessModelMissing
		readiness.Message = "Enter a model ID in Settings before starting a Turn."
		return providers.Config{}, readiness, nil
	}
	storedBase := providerBaseURL(settings, provider)
	baseURL := domain.DefaultBaseURL(provider)
	if strings.TrimSpace(storedBase) != "" {
		normalized, err := domain.NormalizeBaseURL(provider, storedBase)
		if err != nil {
			readiness.Code = domain.ReadinessBaseURLInvalid
			readiness.Message = fmt.Sprintf("The %s base URL in Settings is not valid. Use an http:// or https:// address or leave it blank.", domain.ProviderLabel(provider))
			return providers.Config{}, readiness, nil
		}
		baseURL = normalized
	}
	key, found, err := s.ports.SecureGet(domain.ProviderAPIKeyKey(provider))
	if err != nil {
		return providers.Config{}, domain.Readiness{}, domain.NewError(domain.CodeStorageError, "Could not check the stored API key. Try again.")
	}
	if !found || strings.TrimSpace(key) == "" {
		readiness.Code = domain.ReadinessAPIKeyMissing
		readiness.Message = fmt.Sprintf("Add an API key for %s in Settings before starting a Turn.", domain.ProviderLabel(provider))
		return providers.Config{}, readiness, nil
	}
	readiness.Ready = true
	cfg := providers.Config{
		Kind:    providers.Kind(provider),
		BaseURL: baseURL,
		APIKey:  strings.TrimSpace(key),
		ModelID: modelID,
	}
	return cfg, readiness, nil
}

func (s *Service) readiness(settings domain.PersistedSettings, model *domain.ModelRef) (domain.Readiness, error) {
	_, readiness, err := s.evaluateModel(settings, model)
	if err != nil {
		return domain.Readiness{}, err
	}
	return readiness, nil
}

func providerBaseURL(settings domain.PersistedSettings, provider string) string {
	for _, cfg := range settings.Providers {
		if cfg.Provider == provider {
			return cfg.BaseURL
		}
	}
	return ""
}

func mergeProviderConfig(settings domain.PersistedSettings, provider, baseURL string) domain.PersistedSettings {
	stored := make(map[string]string, len(settings.Providers)+1)
	for _, cfg := range settings.Providers {
		stored[cfg.Provider] = cfg.BaseURL
	}
	stored[provider] = baseURL
	updated := domain.PersistedSettings{DefaultModel: settings.DefaultModel}
	updated.Providers = make([]domain.ProviderConfig, 0, len(domain.SupportedProviders()))
	for _, kind := range domain.SupportedProviders() {
		updated.Providers = append(updated.Providers, domain.ProviderConfig{Provider: kind, BaseURL: stored[kind]})
	}
	return updated
}
