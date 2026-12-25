package prompts

import (
	"strings"
	"testing"

	"github.com/Qxy0happy/learnharness-mobile/internal/domain"
)

func TestComposeExactSegmentOrder(t *testing.T) {
	cases := []struct {
		role Agent
		keys []string
	}{
		{AgentProber, []string{
			"# The agent", "## Grounding", "## Voice", "## Accuracy", "## The thinking fields",
			"## The question tools", "## Confidence", "## Learner files", "## Formatting",
		}},
		{AgentTeacher, []string{
			"# The agent", "# The method", "## Planning", "# Teach", "# The two questions",
			"# Question principles", "## Voice", "## Accuracy", "## The thinking fields",
			"## The question tools", "## Confidence", "## Learner files", "## Formatting",
		}},
		{AgentPractice, []string{
			"# The agent", "# The practice session", "## Voice", "## Accuracy",
			"## The thinking fields", "## Formatting",
		}},
	}
	for _, tc := range cases {
		got := Compose(tc.role)
		last := -1
		for _, marker := range tc.keys {
			idx := strings.Index(got, marker)
			if idx < 0 {
				t.Fatalf("%s: missing marker %q", tc.role, marker)
			}
			if idx <= last {
				t.Fatalf("%s: marker %q out of order", tc.role, marker)
			}
			last = idx
		}
		if strings.TrimSpace(got) != got {
			t.Fatalf("%s: composed prompt not trimmed", tc.role)
		}
	}
}

func TestComposeSegmentsAndExclusions(t *testing.T) {
	wantPractice := []string{
		"practice/00-base.md", "practice/10-doctrine.md", "shared/10-voice.md",
		"shared/15-accuracy.md", "shared/16-mental-model.md", "shared/40-formatting.md",
	}
	if got := SegmentPaths(AgentPractice); strings.Join(got, ",") != strings.Join(wantPractice, ",") {
		t.Fatalf("practice segments = %v, want %v", got, wantPractice)
	}
	for _, path := range SegmentPaths(AgentProber) {
		if path == "shared/17-learning-evidence.md" || path == "shared/18-saved-session-evidence.md" || path == "shared/35-side-conversations.md" {
			t.Fatalf("prober contains out-of-scope segment %s", path)
		}
	}
	for _, path := range SegmentPaths(AgentTeacher) {
		switch path {
		case "teacher/40-jobs.md", "teacher/50-demos.md", "teacher/55-images.md",
			"shared/17-learning-evidence.md", "shared/18-saved-session-evidence.md", "shared/35-side-conversations.md":
			t.Fatalf("teacher contains out-of-scope segment %s", path)
		}
	}
	if !strings.Contains(Compose(AgentTeacher), "predict → his prediction → teaching (resolving it) → check → his answer → your reaction → the next predict") {
		t.Fatal("teacher missing verbatim predictions fragment")
	}
}

func TestAttachmentManifest(t *testing.T) {
	base := Compose(AgentTeacher)
	if got := AppendAttachmentManifest(base, nil); got != base {
		t.Fatal("empty manifest changed prompt")
	}
	files := []domain.Attachment{
		{DisplayName: "Lecture 4.pdf", RelPath: "attachments/att1/Lecture 4.pdf"},
		{DisplayName: "notes.md", RelPath: "attachments/att2/notes.md"},
	}
	got := AppendAttachmentManifest(base, files)
	if !strings.HasPrefix(got, base) || !strings.Contains(got, "\n\n---\n\n") {
		t.Fatal("manifest not appended with separator")
	}
	for _, want := range []string{"Session attachments", "Lecture 4.pdf", "attachments/att1/Lecture 4.pdf", "notes.md", "attachments/att2/notes.md"} {
		if !strings.Contains(got, want) {
			t.Fatalf("manifest missing %q", want)
		}
	}
}

func TestComposeOmitsOutOfScopeToolInstructions(t *testing.T) {
	for _, agent := range []Agent{AgentProber, AgentTeacher, AgentPractice} {
		text := Compose(agent)
		for _, forbidden := range []string{
			"`research`", "`show_image`", "PDF job", "home directory", "picked propositions",
			"dispatch research",
		} {
			if strings.Contains(text, forbidden) {
				t.Fatalf("%s prompt still mentions out-of-scope instruction %q", agent, forbidden)
			}
		}
	}
}
