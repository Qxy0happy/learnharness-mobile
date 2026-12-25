// Package prompts embeds the desktop prompt markdown verbatim and composes the
// per-role system prompt in the exact desktop segment order.
package prompts

import (
	"embed"
	"io/fs"
	"strings"

	"github.com/Qxy0happy/learnharness-mobile/internal/domain"
)

// Agent identifies one of the three v1 agent roles.
type Agent string

const (
	AgentProber   Agent = "prober"
	AgentTeacher  Agent = "teacher"
	AgentPractice Agent = "practice"
)

//go:embed assets
var assets embed.FS

// SegmentSeparator joins composed prompt segments exactly like desktop.
const SegmentSeparator = "\n\n---\n\n"

// SegmentPaths returns the segment paths composed for an agent in order.
// Out-of-scope desktop fragments (17-learning-evidence, 18-saved-session-evidence,
// 35-side-conversations, 40-jobs, 50-demos, 55-images, side-chat) are omitted.
func SegmentPaths(agent Agent) []string {
	switch agent {
	case AgentProber:
		return []string{
			"system-prompt.md",
			"prober/10-probe-doctrine.md",
			"shared/10-voice.md",
			"shared/15-accuracy.md",
			"shared/16-mental-model.md",
			"shared/20-question-tools.md",
			"shared/25-confidence.md",
			"shared/30-learner-files.md",
			"shared/40-formatting.md",
		}
	case AgentTeacher:
		return []string{
			"system-prompt.md",
			"teacher/05-method.md",
			"teacher/10-planning.md",
			"teacher/20-teaching.md",
			"teacher/28-predictions.md",
			"teacher/30-question-principles.md",
			"shared/10-voice.md",
			"shared/15-accuracy.md",
			"shared/16-mental-model.md",
			"shared/20-question-tools.md",
			"shared/25-confidence.md",
			"shared/30-learner-files.md",
			"shared/40-formatting.md",
		}
	case AgentPractice:
		return []string{
			"practice/00-base.md",
			"practice/10-doctrine.md",
			"shared/10-voice.md",
			"shared/15-accuracy.md",
			"shared/16-mental-model.md",
			"shared/40-formatting.md",
		}
	default:
		return nil
	}
}

// SegmentText returns one embedded source segment verbatim.
func SegmentText(segmentPath string) (string, error) {
	b, err := fs.ReadFile(assets, "assets/"+segmentPath)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

// Compose builds the source-only system prompt for an agent: each segment
// trimmed, empty segments dropped, joined with "\n\n---\n\n".
func Compose(agent Agent) string {
	var parts []string
	for _, p := range SegmentPaths(agent) {
		b, err := fs.ReadFile(assets, "assets/"+p)
		if err != nil {
			continue
		}
		if s := strings.TrimSpace(string(b)); s != "" {
			parts = append(parts, s)
		}
	}
	return strings.Join(parts, SegmentSeparator)
}

// AttachmentManifestHeader is the heading of the session attachment manifest.
const AttachmentManifestHeader = "## Session attachments"

// AppendAttachmentManifest appends the model-facing manifest of the Session's
// referenced attachments (display name + sandbox-relative path) to a composed
// prompt. Empty attachments leave the prompt unchanged.
func AppendAttachmentManifest(prompt string, attachments []domain.Attachment) string {
	if len(attachments) == 0 {
		return prompt
	}
	var b strings.Builder
	b.WriteString(strings.TrimSpace(prompt))
	b.WriteString(SegmentSeparator)
	b.WriteString(AttachmentManifestHeader)
	b.WriteString("\n\nThese attachments are referenced in this Session. Paths are relative to the Session's attachment root — use `ls` without a path to list it, and `read`, `find`, or `grep` to inspect them.\n")
	for _, a := range attachments {
		name := strings.TrimSpace(a.DisplayName)
		if name == "" {
			name = a.RelPath
		}
		b.WriteString("\n- ")
		b.WriteString(name)
		b.WriteString(" — `")
		b.WriteString(a.RelPath)
		b.WriteString("`")
	}
	return b.String()
}
