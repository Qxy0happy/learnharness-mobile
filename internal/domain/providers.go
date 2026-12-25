package domain

// Provider kinds supported by v1.
const (
	ProviderOpenAICompatible = "openai-compatible"
	ProviderAnthropic        = "anthropic"
)

// Event names and event types published on the Wails event bus.
const (
	SessionEventName   = "session:event"
	EventTurnStarted   = "turn_started"
	EventAssistantText = "assistant_text"
	EventStateChanged  = "state_changed"
	EventTurnSettled   = "turn_settled"
)

// Provider API key secure-storage key names.
const (
	APIKeySecurePrefix = "provider:"
	APIKeySecureSuffix = ":api-key"
)

// SupportedProviders returns the fixed provider order used by Settings.
func SupportedProviders() []string {
	return []string{ProviderOpenAICompatible, ProviderAnthropic}
}

// IsSupportedProvider reports whether provider is one of the two v1 kinds.
func IsSupportedProvider(provider string) bool {
	switch provider {
	case ProviderOpenAICompatible, ProviderAnthropic:
		return true
	default:
		return false
	}
}

// ProviderLabel returns the learner-facing provider name.
func ProviderLabel(provider string) string {
	switch provider {
	case ProviderOpenAICompatible:
		return "OpenAI-compatible"
	case ProviderAnthropic:
		return "Anthropic"
	default:
		return provider
	}
}

// DefaultBaseURL returns the standard endpoint for a provider kind.
func DefaultBaseURL(provider string) string {
	switch provider {
	case ProviderOpenAICompatible:
		return "https://api.openai.com/v1"
	case ProviderAnthropic:
		return "https://api.anthropic.com"
	default:
		return ""
	}
}

// ProviderAPIKeyKey returns the secure-storage key for a provider's API key.
func ProviderAPIKeyKey(provider string) string {
	return APIKeySecurePrefix + provider + APIKeySecureSuffix
}
