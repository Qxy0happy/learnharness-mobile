package domain

// ModelRef is the provider-qualified model reference used by the API.
type ModelRef struct {
	Provider string `json:"provider"`
	ModelID  string `json:"modelId"`
}

// Readiness reports whether a Session (or the default model) can start a Turn.
type Readiness struct {
	Ready    bool   `json:"ready"`
	Code     string `json:"code,omitempty"`
	Message  string `json:"message,omitempty"`
	Provider string `json:"provider,omitempty"`
	ModelID  string `json:"modelId,omitempty"`
}

// QuestionOption is one authored option of a Question.
type QuestionOption struct {
	Label       string `json:"label"`
	Value       string `json:"value"`
	Description string `json:"description,omitempty"`
}

// AnsweredOption is a display-order option snapshot persisted with an answer.
type AnsweredOption struct {
	Label string `json:"label"`
	Value string `json:"value,omitempty"`
	Index int    `json:"index"`
}

// QuestionAnswerView is the learner-visible answer snapshot of a Question.
type QuestionAnswerView struct {
	SelectedValues  []string         `json:"selectedValues"`
	Selected        []AnsweredOption `json:"selected"`
	Options         []AnsweredOption `json:"options"`
	OptionOrder     map[string]int   `json:"optionOrder,omitempty"`
	DontKnow        bool             `json:"dontKnow"`
	Other           string           `json:"other,omitempty"`
	Text            string           `json:"text,omitempty"`
	Thinking        string           `json:"thinking,omitempty"`
	ReadingThinking string           `json:"readingThinking,omitempty"`
	Confidence      *int             `json:"confidence,omitempty"`
	Correct         *bool            `json:"correct,omitempty"`
	Dismissed       bool             `json:"dismissed,omitzero"`
	AnsweredAt      string           `json:"answeredAt"`
}

// QuestionCard is a pending or answered Question in the transcript projection.
type QuestionCard struct {
	ToolCallID     string              `json:"toolCallId"`
	MessageID      string              `json:"messageId"`
	OccurrenceKey  string              `json:"occurrenceKey"`
	Tool           string              `json:"tool"`
	Kind           string              `json:"kind"`
	QuestionType   string              `json:"questionType,omitempty"`
	Question       string              `json:"question"`
	Context        string              `json:"context,omitempty"`
	Mode           string              `json:"mode"`
	MultiSelect    bool                `json:"multiSelect"`
	Options        []QuestionOption    `json:"options"`
	NodeID         string              `json:"nodeId,omitempty"`
	Phase          string              `json:"phase,omitempty"`
	RevealRequired bool                `json:"revealRequired"`
	Pending        bool                `json:"pending"`
	Answer         *QuestionAnswerView `json:"answer,omitempty"`

	// Populated only after submission; pending projection strips these.
	Explanation     string   `json:"explanation,omitempty"`
	CommittedAnswer string   `json:"committedAnswer,omitempty"`
	CorrectValues   []string `json:"correctValues,omitempty"`
}

// TranscriptEntry is one learner-visible transcript row.
type TranscriptEntry struct {
	ID          string            `json:"id"`
	Kind        string            `json:"kind"`
	Text        string            `json:"text,omitempty"`
	Attachments []Attachment      `json:"attachments,omitempty"`
	Question    *QuestionCard     `json:"question,omitempty"`
	Plan        *PlanTree         `json:"plan,omitempty"`
	Practice    *PracticeCard     `json:"practice,omitempty"`
	Compaction  *CompactionNotice `json:"compaction,omitempty"`
	Status      string            `json:"status,omitempty"`
	Error       *AppError         `json:"error,omitempty"`
	TurnID      string            `json:"turnId,omitempty"`
}

// PracticeCard is the learner-visible practice problem card.
type PracticeCard struct {
	ProblemCallID string `json:"problemCallId"`
	Statement     string `json:"statement"`
	Concluded     bool   `json:"concluded"`
	Outcome       string `json:"outcome,omitempty"`
	ModelSolution string `json:"modelSolution,omitempty"`
}

// CompactionNotice marks where older history was compacted.
type CompactionNotice struct {
	Summary      string `json:"summary"`
	TokensBefore int    `json:"tokensBefore"`
	At           string `json:"at"`
}

// PracticeView is the current practice gate state.
type PracticeView struct {
	ActiveProblemCallID string `json:"activeProblemCallId,omitempty"`
	Paused              bool   `json:"paused"`
}

// ActiveTurnView describes an in-flight Turn so a reload mid-turn can restore
// its partial streamed text.
type ActiveTurnView struct {
	TurnID        string `json:"turnId"`
	SessionID     string `json:"sessionId"`
	Status        string `json:"status"`
	StreamingText string `json:"streamingText"`
	StartedAt     string `json:"startedAt"`
}

// SessionSummary is one row of the Session list.
type SessionSummary struct {
	ID              string `json:"id"`
	Title           string `json:"title"`
	Kind            string `json:"kind"`
	CreatedAt       string `json:"createdAt"`
	UpdatedAt       string `json:"updatedAt"`
	MessageCount    int    `json:"messageCount"`
	Phase           string `json:"phase"`
	PendingQuestion bool   `json:"pendingQuestion"`
	PendingProblem  bool   `json:"pendingProblem"`
	Busy            bool   `json:"busy"`
	Compacting      bool   `json:"compacting"`
	// Error is set for unreadable or corrupt Session entries returned by
	// ListSessions so the UI can show the problem without hiding other rows.
	Error *AppError `json:"error,omitempty"`
}

// SessionSnapshot is the authoritative view loaded when a Session opens.
type SessionSnapshot struct {
	Session               SessionSummary    `json:"session"`
	Revision              int64             `json:"revision"`
	Transcript            []TranscriptEntry `json:"transcript"`
	Plan                  *PlanTree         `json:"plan,omitempty"`
	PendingQuestions      []QuestionCard    `json:"pendingQuestions"`
	Practice              *PracticeView     `json:"practice,omitempty"`
	Attachments           []Attachment      `json:"attachments"`
	ActiveTurn            *ActiveTurnView   `json:"activeTurn,omitempty"`
	Readiness             Readiness         `json:"readiness"`
	CanRetry              bool              `json:"canRetry"`
	NextPracticeAvailable bool              `json:"nextPracticeAvailable"`
}

// SettingsView is the public Settings response; API keys are only masked here.
type SettingsView struct {
	Providers    []ProviderConfigView `json:"providers"`
	DefaultModel *ModelRef            `json:"defaultModel,omitempty"`
	Readiness    Readiness            `json:"readiness"`
}

// ProviderConfigView is one provider row in Settings.
type ProviderConfigView struct {
	Provider       string `json:"provider"`
	Label          string `json:"label"`
	BaseURL        string `json:"baseUrl"`
	DefaultBaseURL string `json:"defaultBaseUrl"`
	HasAPIKey      bool   `json:"hasApiKey"`
	MaskedAPIKey   string `json:"maskedApiKey,omitempty"`
}

// ModelInfo is one model returned by a provider's model-list endpoint.
type ModelInfo struct {
	ID   string `json:"id"`
	Name string `json:"name,omitempty"`
}

// Request structs accepted by the Wails-bound Service.
type StartTurnRequest struct {
	SessionID     string   `json:"sessionId"`
	Text          string   `json:"text"`
	AttachmentIDs []string `json:"attachmentIds,omitempty"`
}

type QuestionAnswerRequest struct {
	SessionID       string           `json:"sessionId"`
	ToolCallID      string           `json:"toolCallId"`
	SelectedValues  []string         `json:"selectedValues,omitempty"`
	DontKnow        bool             `json:"dontKnow,omitzero"`
	Other           string           `json:"other,omitempty"`
	Text            string           `json:"text,omitempty"`
	Thinking        string           `json:"thinking,omitempty"`
	ReadingThinking string           `json:"readingThinking,omitempty"`
	Confidence      *int             `json:"confidence,omitempty"`
	DisplayOptions  []QuestionOption `json:"displayOptions,omitempty"`
	OptionOrder     map[string]int   `json:"optionOrder,omitempty"`
}

type PracticeThinkingRequest struct {
	SessionID     string `json:"sessionId"`
	Text          string `json:"text"`
	ProblemCallID string `json:"problemCallId,omitempty"`
}

type ConcludePracticeRequest struct {
	SessionID string `json:"sessionId"`
	Outcome   string `json:"outcome"`
}

type ProviderConfigInput struct {
	Provider string `json:"provider"`
	BaseURL  string `json:"baseUrl"`
}

type AttachmentImportGroup struct {
	Source string       `json:"source"`
	Error  string       `json:"error,omitempty"`
	Files  []Attachment `json:"files,omitempty"`
}

type AttachmentImportResult struct {
	Groups []AttachmentImportGroup `json:"groups"`
}

// SessionEvent is the payload of the "session:event" Wails event.
type SessionEvent struct {
	SessionID string    `json:"sessionId"`
	Revision  int64     `json:"revision"`
	Type      string    `json:"type"`
	TurnID    string    `json:"turnId,omitempty"`
	Text      string    `json:"text,omitempty"`
	Status    string    `json:"status,omitempty"`
	Error     *AppError `json:"error,omitempty"`
}
