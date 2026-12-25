package domain

import (
	"encoding/json"
	"time"
)

// CURRENT_CHAT_VERSION is the record version written by this build. Records
// without a version are version 1; newer versions are refused on read.
const CURRENT_CHAT_VERSION = 2

const (
	ChatVersionV1 = 1
)

// Session kinds persisted in ChatRecord.kind. An absent kind reads as teach.
const (
	KindTeach    = "teach"
	KindPractice = "practice"
)

// Message roles used by the persisted LhMessage union.
const (
	RoleUser       = "user"
	RoleAssistant  = "assistant"
	RoleToolResult = "toolResult"
	RoleCustom     = "custom"
)

// Custom marker types from the desktop LhMarkerMessage contract.
const (
	MarkerGraphContext        = "graph-context"
	MarkerProbeHandoff        = "probe-handoff"
	MarkerSubagentSteer       = "subagent-steer"
	MarkerSubagentAbort       = "subagent-abort"
	MarkerPlanBlock           = "plan-block"
	MarkerPracticeThinking    = "practice-thinking"
	MarkerPluginProblemSubmit = "plugin-problem-submission"
	MarkerPracticeNext        = "practice-next"
	MarkerProblemDismissed    = "problem-dismissed"
	MarkerCompaction          = "compaction"
	MarkerSideQuestion        = "side-question"
	MarkerSideQuestionTold    = "side-question-told"
)

// Attachment kinds.
const (
	AttachmentKindText     = "text"
	AttachmentKindMarkdown = "markdown"
	AttachmentKindPDF      = "pdf"
	AttachmentKindOther    = "other"
)

// Attachment is the metadata persisted both on the Session record and in the
// public snapshot views. RelPath is relative to the attachments root.
type Attachment struct {
	ID          string `json:"id"`
	DisplayName string `json:"displayName"`
	RelPath     string `json:"relPath"`
	Kind        string `json:"kind"`
	Readable    bool   `json:"readable"`
	Bytes       int64  `json:"bytes"`
	Preview     string `json:"preview,omitempty"`
}

// PlanNode, PlanEdge and PlanTree mirror the desktop plan contract.
type PlanNode struct {
	ID      string `json:"id"`
	Title   string `json:"title"`
	Summary string `json:"summary,omitempty"`
}

type PlanEdge struct {
	From string `json:"from"`
	To   string `json:"to"`
}

type PlanTree struct {
	Nodes   []PlanNode `json:"nodes"`
	Edges   []PlanEdge `json:"edges"`
	Version int        `json:"version"`
}

// EmptyPlanTree returns the canonical empty tree shape.
func EmptyPlanTree() PlanTree {
	return PlanTree{Nodes: []PlanNode{}, Edges: []PlanEdge{}, Version: 0}
}

// ChatModelRef matches the desktop ChatSettings.model shape ({provider, id}).
type ChatModelRef struct {
	Provider string `json:"provider"`
	ID       string `json:"id"`
}

// ChatSettings mirrors the desktop Session settings object.
type ChatSettings struct {
	Model         *ChatModelRef `json:"model,omitempty"`
	ThinkingLevel string        `json:"thinkingLevel,omitempty"`
}

// ActiveTurnJournal is the app-only crash journal persisted while a Turn runs.
type ActiveTurnJournal struct {
	TurnID           string     `json:"turnId"`
	StartedAt        string     `json:"startedAt"`
	PartialAssistant *LhMessage `json:"partialAssistant,omitempty"`
}

// LhMessage mirrors the desktop LhMessage union (native user/assistant/
// toolResult messages plus role "custom" markers) and the v1 app-only
// attachmentIds metadata. Content, usage and details stay raw JSON so every
// desktop variant round-trips without loss.
type LhMessage struct {
	ID        string          `json:"id"`
	Role      string          `json:"role"`
	Content   json.RawMessage `json:"content,omitempty"`
	Timestamp int64           `json:"timestamp,omitempty"`

	// Assistant fields.
	API          string          `json:"api,omitempty"`
	Provider     string          `json:"provider,omitempty"`
	Model        string          `json:"model,omitempty"`
	Usage        json.RawMessage `json:"usage,omitempty"`
	StopReason   string          `json:"stopReason,omitempty"`
	ErrorMessage string          `json:"errorMessage,omitempty"`

	// Tool-result fields.
	ToolCallID string          `json:"toolCallId,omitempty"`
	ToolName   string          `json:"toolName,omitempty"`
	Details    json.RawMessage `json:"details,omitempty"`
	IsError    bool            `json:"isError,omitzero"`

	// Marker fields.
	CustomType string `json:"customType,omitempty"`
	Display    bool   `json:"display,omitzero"`

	// Desktop app-only annotations.
	CliContextWindow     *int64          `json:"cliContextWindow,omitempty"`
	CliContextUsed       *int64          `json:"cliContextUsed,omitempty"`
	LhQuestions          json.RawMessage `json:"lhQuestions,omitempty"`
	LhQuestionOccurrence json.RawMessage `json:"lhQuestionOccurrence,omitempty"`

	// v1 app-only metadata on learner user messages; stripped before provider calls.
	AttachmentIDs []string `json:"attachmentIds,omitempty"`
}

// MarshalJSON keeps role-specific desktop keys present even when their boolean
// value is false: toolResult always carries isError and custom markers always
// carry display.
func (m LhMessage) MarshalJSON() ([]byte, error) {
	type wireMessage struct {
		ID                   string          `json:"id"`
		Role                 string          `json:"role"`
		Content              json.RawMessage `json:"content,omitempty"`
		Timestamp            int64           `json:"timestamp,omitempty"`
		API                  string          `json:"api,omitempty"`
		Provider             string          `json:"provider,omitempty"`
		Model                string          `json:"model,omitempty"`
		Usage                json.RawMessage `json:"usage,omitempty"`
		StopReason           string          `json:"stopReason,omitempty"`
		ErrorMessage         string          `json:"errorMessage,omitempty"`
		ToolCallID           string          `json:"toolCallId,omitempty"`
		ToolName             string          `json:"toolName,omitempty"`
		Details              json.RawMessage `json:"details,omitempty"`
		IsError              *bool           `json:"isError,omitempty"`
		CustomType           string          `json:"customType,omitempty"`
		Display              *bool           `json:"display,omitempty"`
		CliContextWindow     *int64          `json:"cliContextWindow,omitempty"`
		CliContextUsed       *int64          `json:"cliContextUsed,omitempty"`
		LhQuestions          json.RawMessage `json:"lhQuestions,omitempty"`
		LhQuestionOccurrence json.RawMessage `json:"lhQuestionOccurrence,omitempty"`
		AttachmentIDs        []string        `json:"attachmentIds,omitempty"`
	}

	wire := wireMessage{
		ID:                   m.ID,
		Role:                 m.Role,
		Content:              m.Content,
		Timestamp:            m.Timestamp,
		API:                  m.API,
		Provider:             m.Provider,
		Model:                m.Model,
		Usage:                m.Usage,
		StopReason:           m.StopReason,
		ErrorMessage:         m.ErrorMessage,
		ToolCallID:           m.ToolCallID,
		ToolName:             m.ToolName,
		Details:              m.Details,
		CustomType:           m.CustomType,
		CliContextWindow:     m.CliContextWindow,
		CliContextUsed:       m.CliContextUsed,
		LhQuestions:          m.LhQuestions,
		LhQuestionOccurrence: m.LhQuestionOccurrence,
		AttachmentIDs:        m.AttachmentIDs,
	}
	if m.Role == RoleToolResult {
		wire.IsError = new(m.IsError)
	}
	if m.Role == RoleCustom {
		wire.Display = new(m.Display)
		if len(wire.Content) == 0 {
			wire.Content = json.RawMessage(`""`)
		}
	}
	return json.Marshal(wire)
}

// ChatRecord mirrors the desktop on-disk ChatRecord plus the v1 app-only
// optional metadata (attachments, activeTurn).
type ChatRecord struct {
	ID             string                     `json:"id"`
	Title          string                     `json:"title"`
	CreatedAt      string                     `json:"createdAt"`
	UpdatedAt      string                     `json:"updatedAt"`
	Messages       []LhMessage                `json:"messages"`
	ImageSnapshots map[string]json.RawMessage `json:"imageSnapshots,omitempty"`
	Kind           string                     `json:"kind,omitempty"`
	Tree           *PlanTree                  `json:"tree,omitempty"`
	Turns          []json.RawMessage          `json:"turns,omitempty"`
	Extractions    []json.RawMessage          `json:"extractions,omitempty"`
	Settings       *ChatSettings              `json:"settings,omitempty"`
	SideChats      []json.RawMessage          `json:"sideChats,omitempty"`
	Version        int                        `json:"version,omitempty"`

	Attachments []Attachment       `json:"attachments,omitempty"`
	ActiveTurn  *ActiveTurnJournal `json:"activeTurn,omitempty"`
}

// EffectiveKind normalizes the absent kind to teach.
func (r *ChatRecord) EffectiveKind() string {
	if r == nil || r.Kind == "" {
		return KindTeach
	}
	return r.Kind
}

// ProviderConfig is one non-secret provider configuration entry persisted in
// settings.json. An empty BaseURL means use the provider default.
type ProviderConfig struct {
	Provider string `json:"provider"`
	BaseURL  string `json:"baseUrl"`
}

// PersistedSettings is the non-secret settings.json document. API keys never
// appear here.
type PersistedSettings struct {
	Providers    []ProviderConfig `json:"providers"`
	DefaultModel *ModelRef        `json:"defaultModel,omitempty"`
}

// FormatTimestamp renders a UTC ISO-8601 timestamp with millisecond precision,
// matching JavaScript Date.toISOString().
func FormatTimestamp(t time.Time) string {
	return t.UTC().Format("2006-01-02T15:04:05.000Z")
}

// ParseTimestamp parses an ISO-8601 record timestamp, returning the zero time
// when it is not valid.
func ParseTimestamp(value string) time.Time {
	t, err := time.Parse(time.RFC3339Nano, value)
	if err != nil {
		return time.Time{}
	}
	return t
}
