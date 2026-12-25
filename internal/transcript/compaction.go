package transcript

import (
	"bytes"
	"encoding/json"
	"strings"

	"github.com/Qxy0happy/learnharness-mobile/internal/agent"
	"github.com/Qxy0happy/learnharness-mobile/internal/compaction"
	"github.com/Qxy0happy/learnharness-mobile/internal/domain"
)

type compactionMarkerDetails struct {
	FirstKeptMessageID *string `json:"firstKeptMessageId"`
	TokensBefore       int     `json:"tokensBefore"`
	At                 string  `json:"at"`
}

// buildCompactionNotices maps each compaction marker to the record index
// before which its muted notice belongs: the first kept message when the id
// resolves, otherwise the marker's own position. Markers are processed in
// record order so notices targeting the same index keep that stable order.
func buildCompactionNotices(messages []domain.LhMessage) map[int][]domain.TranscriptEntry {
	notices := make(map[int][]domain.TranscriptEntry)
	for i := range messages {
		m := messages[i]
		if m.Role != domain.RoleCustom || m.CustomType != domain.MarkerCompaction {
			continue
		}
		var details compactionMarkerDetails
		if trimmed := bytes.TrimSpace(m.Details); len(trimmed) > 0 && !bytes.Equal(trimmed, []byte("null")) {
			_ = json.Unmarshal(trimmed, &details)
		}
		target := i
		if details.FirstKeptMessageID != nil && *details.FirstKeptMessageID != "" {
			if kept := compaction.KeptIndexFor(messages, *details.FirstKeptMessageID); kept >= 0 {
				target = kept
			}
		}
		entry := domain.TranscriptEntry{
			ID:   markerEntryID("compaction", m.ID, i),
			Kind: "compaction",
			Compaction: &domain.CompactionNotice{
				Summary:      compactionSummary(m),
				TokensBefore: details.TokensBefore,
				At:           details.At,
			},
		}
		notices[target] = append(notices[target], entry)
	}
	return notices
}

func compactionSummary(m domain.LhMessage) string {
	content := strings.TrimSpace(markerText(m))
	header := agent.COMPACTED_HISTORY_HEADER
	if strings.HasPrefix(content, header) {
		content = strings.TrimPrefix(content, header)
	}
	return strings.TrimSpace(content)
}
