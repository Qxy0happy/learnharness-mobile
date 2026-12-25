package domain

// Stable error codes returned to the frontend. API keys and learner content
// must never appear in an AppError message.
const (
	CodeNotFound           = "not_found"
	CodeBusy               = "busy"
	CodeQuestionPending    = "question_pending"
	CodeNotReady           = "not_ready"
	CodeInvalidInput       = "invalid_input"
	CodeInvalidState       = "invalid_state"
	CodeStorageError       = "storage_error"
	CodeCorruptRecord      = "corrupt_record"
	CodeUnsupportedVersion = "unsupported_version"
	CodeProviderError      = "provider_error"
	CodeProviderTimeout    = "provider_timeout"
	CodeCancelled          = "cancelled"
	CodeAttachmentError    = "attachment_error"
	CodePermissionDenied   = "permission_denied"
	CodeNotImplemented     = "not_implemented"
	CodeError              = "error"
)

// Readiness failure codes.
const (
	ReadinessProviderMissing = "provider_missing"
	ReadinessAPIKeyMissing   = "api_key_missing"
	ReadinessModelMissing    = "model_missing"
	ReadinessBaseURLInvalid  = "base_url_invalid"
)

// AppError is the structured error shape marshaled across the Wails boundary.
type AppError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func (e *AppError) Error() string {
	if e == nil {
		return ""
	}
	if e.Message != "" {
		return e.Message
	}
	return e.Code
}

// NewError constructs a structured application error.
func NewError(code, message string) *AppError {
	return &AppError{Code: code, Message: message}
}
