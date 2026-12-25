package engine

import (
	"context"
	"strings"

	"github.com/Qxy0happy/learnharness-mobile/internal/compaction"
	"github.com/Qxy0happy/learnharness-mobile/internal/domain"
	"github.com/Qxy0happy/learnharness-mobile/internal/providers"
)

// maybeCompact runs the one-shot compaction summary at the pre-Turn boundary.
// The trigger estimate uses the prospective history (saved messages plus the
// newly persisted input/marker), while the summary span and marker insertion
// point use the pre-input snapshot, mirroring desktop ensureCompacted. Any
// failure (provider error, output limit, empty summary, no-progress cut)
// leaves the record untouched and lets the Turn proceed with the full
// unresolved history fallback.
func (e *Engine) maybeCompact(ctx context.Context, spec *turnSpec, systemPrompt string, triggerMessages []domain.LhMessage) bool {
	if len(spec.compactionSnapshot) == 0 {
		return false
	}
	systemPromptTokens := compaction.SystemPromptTokens(systemPrompt)
	tokensBefore := compaction.ProjectedContextTokens(triggerMessages, systemPromptTokens)
	if tokensBefore <= e.compactionThreshold() {
		return false
	}
	// The threshold was already checked prospectively; PlanCompaction's own
	// gate is forced so it plans the cut over the pre-input snapshot.
	plan, ok := compaction.PlanCompaction(spec.compactionSnapshot, compaction.PlanOptions{
		PlanTree:           spec.tree,
		SystemPromptTokens: systemPromptTokens,
		ThresholdTokens:    1,
		ModelID:            spec.cfg.ModelID,
	})
	if !ok {
		return false
	}
	plan.TokensBefore = tokensBefore

	e.mu.Lock()
	e.compacting[spec.sessionID] = true
	e.broadcastLocked()
	e.mu.Unlock()
	defer func() {
		e.mu.Lock()
		delete(e.compacting, spec.sessionID)
		e.broadcastLocked()
		e.mu.Unlock()
	}()

	resp, err := e.deps.Client.StreamChat(ctx, spec.cfg, providers.ChatRequest{
		Model:  spec.cfg.ModelID,
		System: compaction.SummarizerSystemPrompt,
		Messages: []providers.Message{{
			Role: "user",
			Text: plan.Prompt,
		}},
	}, nil)
	if err != nil {
		return false
	}
	switch resp.StopReason {
	case "length", "error", "aborted":
		return false
	}
	summary := strings.TrimSpace(resp.Text)
	if summary == "" {
		return false
	}

	now := e.now()
	applied := false
	e.mu.Lock()
	updateErr := e.deps.Store.Update(spec.sessionID, func(fresh *domain.ChatRecord) error {
		updated := compaction.ApplyCompaction(fresh.Messages, plan, summary, now)
		if len(updated) == len(fresh.Messages) {
			return nil
		}
		fresh.Messages = updated
		fresh.UpdatedAt = domain.FormatTimestamp(now)
		applied = true
		return nil
	})
	e.mu.Unlock()
	if updateErr != nil || !applied {
		return false
	}
	e.emit(domain.SessionEvent{SessionID: spec.sessionID, Type: domain.EventStateChanged})
	return true
}
