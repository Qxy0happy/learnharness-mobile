// Package transcript projects a persisted ChatRecord into the learner-visible
// SessionSnapshot. It is pure and deterministic: no I/O, no clocks, and the
// same record always yields the same snapshot.
package transcript

import (
	"bytes"
	"encoding/json"
	"slices"
	"strconv"
	"strings"

	"github.com/Qxy0happy/learnharness-mobile/internal/agent"
	"github.com/Qxy0happy/learnharness-mobile/internal/context"
	"github.com/Qxy0happy/learnharness-mobile/internal/domain"
)

// Options are the runtime-only inputs the projection cannot derive from the
// persisted record.
type Options struct {
	Busy       bool
	Compacting bool
	Revision   int64
	Readiness  domain.Readiness
	// ActiveTurn overrides the journal-derived active turn view when set.
	ActiveTurn *domain.ActiveTurnView
}

// Project returns the learner-visible snapshot for record.
func Project(record *domain.ChatRecord, opts Options) domain.SessionSnapshot {
	if record == nil {
		return domain.SessionSnapshot{
			Transcript:       []domain.TranscriptEntry{},
			PendingQuestions: []domain.QuestionCard{},
			Attachments:      []domain.Attachment{},
			Readiness:        opts.Readiness,
			Revision:         opts.Revision,
		}
	}

	messages := record.Messages
	kind := record.EffectiveKind()
	activeTurn := activeTurnView(record, opts)
	busy := opts.Busy || activeTurn != nil

	counters := newOccurrenceCounters(messages)
	pairs := pairToolResults(messages)
	noticesAt := buildCompactionNotices(messages)
	planTree := snapshotPlan(record.Tree)
	planTarget, hasPlanTarget := findPlanTarget(messages, pairs)

	pendingCalls, newestAssistant := newestPendingCalls(messages)
	pending := make([]domain.QuestionCard, 0, len(pendingCalls))
	if newestAssistant >= 0 {
		phase := phaseAtMessage(kind, messages, newestAssistant)
		for _, call := range pendingCalls {
			occurrenceKey := counters.key(newestAssistant, call.ContentIndex, call.ToolCallID)
			card, ok := buildQuestionCard(call.Tool, call.ToolCallID, call.MessageID, occurrenceKey, call.Input, phase, true, nil)
			if ok {
				pending = append(pending, card)
			}
		}
	}

	attachmentByID := attachmentIndex(record.Attachments)
	entries := make([]domain.TranscriptEntry, 0)
	practice := newPracticeTracker()

	for mi := range messages {
		for _, notice := range noticesAt[mi] {
			entries = append(entries, notice)
		}
		m := &messages[mi]
		switch m.Role {
		case domain.RoleUser:
			entries = append(entries, domain.TranscriptEntry{
				ID:          learnerEntryID(m.ID, mi),
				Kind:        "learner_message",
				Text:        userText(m.Content),
				Attachments: resolveAttachments(m.AttachmentIDs, attachmentByID),
			})
		case domain.RoleAssistant:
			entries = appendAssistantEntries(entries, messages, mi, kind, pairs, counters, planTree, planTarget, hasPlanTarget, practice)
		case domain.RoleCustom:
			switch m.CustomType {
			case domain.MarkerPracticeThinking:
				entries = append(entries, domain.TranscriptEntry{
					ID:   markerEntryID("thinking", m.ID, mi),
					Kind: "practice_thinking",
					Text: practiceThinkingText(*m),
				})
			case domain.MarkerProblemDismissed:
				practice.dismiss(markerStringDetail(*m, "problemCallId"))
			}
			// probe-handoff, plan-block, practice-next, problem-dismissed and
			// other internal markers never become raw learner rows.
		}
	}

	if planTree != nil && !hasPlanTarget {
		entries = append(entries, domain.TranscriptEntry{
			ID:   "plan_tree",
			Kind: "plan",
			Plan: clonePlanTree(planTree),
		})
	}

	var practiceView *domain.PracticeView
	practicePaused := false
	pendingProblem := false
	if kind == domain.KindPractice {
		activeProblem := agent.ActiveProblemOf(messages)
		practicePaused = agent.PracticePaused(messages)
		practiceView = &domain.PracticeView{Paused: practicePaused}
		if activeProblem != nil {
			practiceView.ActiveProblemCallID = activeProblem.ToolCallID
			pendingProblem = true
		}
	}

	attachments := slices.Clone(record.Attachments)
	if attachments == nil {
		attachments = []domain.Attachment{}
	}

	nextPracticeAvailable := kind == domain.KindPractice &&
		practicePaused &&
		practiceView != nil &&
		practiceView.ActiveProblemCallID == "" &&
		activeTurn == nil &&
		!opts.Busy &&
		len(pending) == 0

	return domain.SessionSnapshot{
		Session: domain.SessionSummary{
			ID:              record.ID,
			Title:           record.Title,
			Kind:            kind,
			CreatedAt:       record.CreatedAt,
			UpdatedAt:       record.UpdatedAt,
			MessageCount:    len(messages),
			Phase:           sessionPhase(kind, messages),
			PendingQuestion: len(pending) > 0,
			PendingProblem:  pendingProblem,
			Busy:            busy,
			Compacting:      opts.Compacting,
		},
		Revision:              opts.Revision,
		Transcript:            entries,
		Plan:                  planTree,
		PendingQuestions:      pending,
		Practice:              practiceView,
		Attachments:           attachments,
		ActiveTurn:            activeTurn,
		Readiness:             opts.Readiness,
		CanRetry:              !busy && canRetryTail(messages),
		NextPracticeAvailable: nextPracticeAvailable,
	}
}

func appendAssistantEntries(entries []domain.TranscriptEntry, messages []domain.LhMessage, mi int, kind string, pairs map[callOccurrence]*domain.LhMessage, counters *occurrenceCounters, planTree *domain.PlanTree, planTarget callOccurrence, hasPlanTarget bool, practice *practiceTracker) []domain.TranscriptEntry {
	m := messages[mi]
	blocks := decodeContentBlocks(m.Content)
	calls := agent.ToolCallsOfMessage(m)
	callByIndex := make(map[int]agent.ToolCallBlock, len(calls))
	for _, call := range calls {
		callByIndex[call.ContentIndex] = call
	}
	textBlocks := assistantTextBlocks(blocks)
	lastTextIndex := -1
	if len(textBlocks) > 0 {
		lastTextIndex = textBlocks[len(textBlocks)-1].index
	}
	status := assistantStatus(m)
	errObj := assistantErrorFor(m, status)
	emittedText := false

	for i, block := range blocks {
		switch block.Type {
		case "text":
			if strings.TrimSpace(block.Text) == "" {
				continue
			}
			entry := domain.TranscriptEntry{
				ID:     assistantTextEntryID(m.ID, i, mi),
				Kind:   "assistant_text",
				Text:   block.Text,
				Status: status,
			}
			if i == lastTextIndex && errObj != nil {
				entry.Error = errObj
			}
			entries = append(entries, entry)
			emittedText = true
		case "toolCall":
			call, ok := callByIndex[i]
			if !ok {
				continue
			}
			occ := callOccurrence{messageIndex: mi, contentIndex: i, toolCallID: call.ID}
			occurrenceKey := counters.key(mi, i, call.ID)
			if agent.IsQuestionTool(call.Name) {
				if result := pairs[occ]; result != nil && !result.IsError {
					if answer, ok := parseAnswerData(result.Details); ok {
						phase := phaseAtMessage(kind, messages, mi)
						card, ok := buildQuestionCard(call.Name, call.ID, m.ID, occurrenceKey, call.Arguments, phase, false, answer)
						if ok {
							if reading := strings.TrimSpace(answer.ReadingThinking); reading != "" {
								entries = append(entries, domain.TranscriptEntry{
									ID:   readingThinkingID(occurrenceKey),
									Kind: "reading_thinking",
									Text: reading,
								})
							}
							entries = append(entries, domain.TranscriptEntry{
								ID:       questionEntryID(occurrenceKey),
								Kind:     "question",
								Question: &card,
							})
						}
					}
				}
				continue
			}
			switch call.Name {
			case "plan_init":
				if hasPlanTarget && planTree != nil && occ == planTarget {
					entries = append(entries, domain.TranscriptEntry{
						ID:   planEntryID(occurrenceKey),
						Kind: "plan",
						Plan: clonePlanTree(planTree),
					})
				}
			case "problem":
				if result := pairs[occ]; result != nil && !result.IsError {
					statement := stringArgument(call.Arguments, "statement")
					solution := stringArgument(call.Arguments, "modelSolution")
					card := practice.pose(call.ID, statement, solution)
					entries = append(entries, domain.TranscriptEntry{
						ID:       problemEntryID(occurrenceKey),
						Kind:     "practice_problem",
						Practice: card,
					})
				}
			case "conclude":
				if result := pairs[occ]; result != nil && !result.IsError {
					outcome, problemCallID := outcomeForConclude(call.Arguments, result)
					practice.conclude(problemCallID, outcome)
				}
			}
		}
	}

	if !emittedText && status != assistantStatusComplete && errObj != nil {
		entries = append(entries, domain.TranscriptEntry{
			ID:     assistantErrorEntryID(m.ID, mi),
			Kind:   "assistant_text",
			Status: status,
			Error:  errObj,
		})
	}
	return entries
}

func findPlanTarget(messages []domain.LhMessage, pairs map[callOccurrence]*domain.LhMessage) (callOccurrence, bool) {
	var latestSuccess callOccurrence
	var latestAny callOccurrence
	hasSuccess := false
	hasAny := false
	for mi := range messages {
		m := messages[mi]
		if m.Role != domain.RoleAssistant {
			continue
		}
		for _, call := range agent.ToolCallsOfMessage(m) {
			if call.Name != "plan_init" {
				continue
			}
			occ := callOccurrence{messageIndex: mi, contentIndex: call.ContentIndex, toolCallID: call.ID}
			latestAny = occ
			hasAny = true
			if m.StopReason == "error" || m.StopReason == "aborted" {
				continue
			}
			if result := pairs[occ]; result != nil && !result.IsError && planResultOK(result.Details) {
				latestSuccess = occ
				hasSuccess = true
			}
		}
	}
	if hasSuccess {
		return latestSuccess, true
	}
	if hasAny {
		return latestAny, true
	}
	return callOccurrence{}, false
}

func planResultOK(raw json.RawMessage) bool {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return true
	}
	var probe struct {
		OK *bool `json:"ok"`
	}
	if json.Unmarshal(trimmed, &probe) != nil {
		return true
	}
	return probe.OK == nil || *probe.OK
}

func snapshotPlan(tree *domain.PlanTree) *domain.PlanTree {
	if tree == nil || len(tree.Nodes) == 0 {
		return nil
	}
	return clonePlanTree(tree)
}

func clonePlanTree(tree *domain.PlanTree) *domain.PlanTree {
	if tree == nil {
		return nil
	}
	nodes := slices.Clone(tree.Nodes)
	edges := slices.Clone(tree.Edges)
	if edges == nil {
		edges = []domain.PlanEdge{}
	}
	return &domain.PlanTree{Nodes: nodes, Edges: edges, Version: tree.Version}
}

func canRetryTail(messages []domain.LhMessage) bool {
	if context.CanRetry(messages) {
		return true
	}
	// context.RetryOmissions treats error/aborted as failures; also honor an
	// explicit "interrupted" stopReason tail.
	failures := 0
	i := len(messages) - 1
	for ; i >= 0; i-- {
		m := messages[i]
		if m.Role == domain.RoleAssistant && m.StopReason == "interrupted" {
			failures++
			continue
		}
		if m.Role == domain.RoleCustom && (m.CustomType == domain.MarkerPlanBlock || m.CustomType == domain.MarkerSideQuestion || m.CustomType == domain.MarkerSideQuestionTold) {
			continue
		}
		break
	}
	return failures > 0 && i >= 0 && messages[i].Role != domain.RoleAssistant
}

func sessionPhase(kind string, messages []domain.LhMessage) string {
	if kind == domain.KindPractice {
		return "practice"
	}
	return agent.Phase(messages)
}

func phaseAtMessage(kind string, messages []domain.LhMessage, messageIndex int) string {
	if kind == domain.KindPractice {
		return "practice"
	}
	return agent.PhaseAt(messages, messageIndex)
}

func activeTurnView(record *domain.ChatRecord, opts Options) *domain.ActiveTurnView {
	if opts.ActiveTurn != nil {
		view := *opts.ActiveTurn
		if view.SessionID == "" {
			view.SessionID = record.ID
		}
		return &view
	}
	if record.ActiveTurn == nil {
		return nil
	}
	journal := record.ActiveTurn
	streaming := ""
	if journal.PartialAssistant != nil {
		streaming = assistantStreamingText(*journal.PartialAssistant)
	}
	return &domain.ActiveTurnView{
		TurnID:        journal.TurnID,
		SessionID:     record.ID,
		Status:        "running",
		StreamingText: streaming,
		StartedAt:     journal.StartedAt,
	}
}

func attachmentIndex(all []domain.Attachment) map[string]domain.Attachment {
	if len(all) == 0 {
		return nil
	}
	index := make(map[string]domain.Attachment, len(all))
	for _, attachment := range all {
		index[attachment.ID] = attachment
	}
	return index
}

func resolveAttachments(ids []string, index map[string]domain.Attachment) []domain.Attachment {
	if len(ids) == 0 || len(index) == 0 {
		return nil
	}
	var out []domain.Attachment
	for _, id := range ids {
		if attachment, ok := index[id]; ok {
			out = append(out, attachment)
		}
	}
	return out
}

func learnerEntryID(messageID string, messageIndex int) string {
	if messageID != "" {
		return messageID
	}
	return "user_" + strconv.Itoa(messageIndex)
}

func assistantTextEntryID(messageID string, blockIndex, messageIndex int) string {
	suffix := "t" + strconv.Itoa(blockIndex)
	if messageID != "" {
		return messageID + "-" + suffix
	}
	return "assistant_" + strconv.Itoa(messageIndex) + "_" + suffix
}

func assistantErrorEntryID(messageID string, messageIndex int) string {
	if messageID != "" {
		return messageID + "-error"
	}
	return "assistant_" + strconv.Itoa(messageIndex) + "_error"
}

func markerEntryID(prefix, messageID string, messageIndex int) string {
	if messageID != "" {
		return prefix + "_" + messageID
	}
	return prefix + "_" + strconv.Itoa(messageIndex)
}

func questionEntryID(occurrenceKey string) string   { return "q_" + occurrenceKey }
func readingThinkingID(occurrenceKey string) string { return "rt_" + occurrenceKey }
func planEntryID(occurrenceKey string) string       { return "plan_" + occurrenceKey }
func problemEntryID(occurrenceKey string) string    { return "problem_" + occurrenceKey }
