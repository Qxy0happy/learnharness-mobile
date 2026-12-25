package engine

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/Qxy0happy/learnharness-mobile/internal/agent"
	"github.com/Qxy0happy/learnharness-mobile/internal/domain"
	"github.com/Qxy0happy/learnharness-mobile/internal/filesandbox"
	"github.com/Qxy0happy/learnharness-mobile/internal/msgs"
)

type toolTermination int

const (
	terminateNone toolTermination = iota
	terminateQuestion
	terminateProbeDone
	terminateProblem
)

type toolOutcome struct {
	termination toolTermination
	question    bool
	probeDone   bool
	aborted     bool
}

func (r *turnRun) conversation() []domain.LhMessage {
	all := make([]domain.LhMessage, 0, len(r.history)+len(r.turnMessages))
	all = append(all, r.history...)
	all = append(all, r.turnMessages...)
	return all
}

func (r *turnRun) callState() agent.CallState {
	return agent.CallState{
		Messages: r.conversation(),
		Tree:     r.tree,
		Gate:     &r.gate,
	}
}

func (r *turnRun) appendToolResult(callID, toolName string, result agent.ToolResult) domain.LhMessage {
	now := r.e.now()
	msg := domain.LhMessage{
		ID:         r.e.newMessageID(now),
		Role:       domain.RoleToolResult,
		Content:    toolResultContent(result),
		Timestamp:  now.UnixMilli(),
		ToolCallID: callID,
		ToolName:   toolName,
		Details:    detailsRaw(result.Details),
		IsError:    result.IsError,
	}
	r.turnMessages = append(r.turnMessages, msg)
	return msg
}

func (r *turnRun) appendErrorResult(callID, toolName, message string) {
	r.appendToolResult(callID, toolName, agent.ToolResult{
		Content: []agent.ResultContent{{Type: "text", Text: message}},
		IsError: true,
	})
}

func (r *turnRun) appendInvalidInput(callID, toolName string, problems []string) {
	r.appendToolResult(callID, toolName, agent.InvalidInputResult(toolName, problems))
}

// executeToolCalls executes one assistant message's tool calls sequentially in
// model order. Valid terminating calls stop the loop; valid sibling question
// calls in the same batch remain pending (no placeholder persisted) while
// invalid siblings receive error results.
func (r *turnRun) executeToolCalls(assistant *domain.LhMessage) toolOutcome {
	calls := agent.ToolCallsOfMessage(*assistant)
	truncated := assistant.StopReason == "length"
	var outcome toolOutcome
	terminated := terminateNone

	for i, call := range calls {
		if r.ctx.Err() != nil {
			for _, rest := range calls[i:] {
				r.appendErrorResult(rest.ID, rest.Name, "Operation aborted")
			}
			outcome.aborted = true
			break
		}

		questionCall := isQuestionTool(call.Name)
		if terminated != terminateNone {
			if terminated == terminateQuestion && questionCall {
				// Validate the remaining question siblings so valid ones become
				// pending and invalid ones return error results.
				r.handleQuestionCall(call, truncated, &outcome, &terminated)
				continue
			}
			break
		}

		if questionCall {
			r.handleQuestionCall(call, truncated, &outcome, &terminated)
			continue
		}

		cleaned, problems := r.validateCall(call, truncated)
		if len(problems) > 0 {
			r.appendInvalidInput(call.ID, call.Name, problems)
			continue
		}
		switch call.Name {
		case "read", "ls", "find", "grep":
			result := r.executeFileTool(call.Name, cleaned)
			if result.aborted {
				r.appendErrorResult(call.ID, call.Name, "Operation aborted")
				outcome.aborted = true
				for _, rest := range calls[i+1:] {
					r.appendErrorResult(rest.ID, rest.Name, "Operation aborted")
				}
				return outcome
			}
			r.appendToolResult(call.ID, call.Name, result.result)
		case "plan_init":
			mermaid, _ := agent.ArgumentString(cleaned, "mermaid")
			planResult := agent.ExecutePlanInit(mermaid, r.tree)
			if planResult.OK && planResult.Tree != nil {
				if err := r.persistTree(planResult.Tree); err != nil {
					r.appendToolResult(call.ID, call.Name, planFailureResult(err.Error()))
					continue
				}
				r.tree = planResult.Tree
			}
			r.appendToolResult(call.ID, call.Name, planResult.ToolResult())
		case "probe_done":
			result := agent.ExecuteProbeDone(r.conversation())
			r.appendToolResult(call.ID, call.Name, result)
			if agent.CleanProbeDoneResult(result) {
				outcome.probeDone = true
				outcome.termination = terminateProbeDone
				return outcome
			}
		case "problem":
			paused := agent.PracticePaused(r.conversation())
			if gateProblems := agent.AdmitProblem(&r.gate, paused); len(gateProblems) > 0 {
				r.appendInvalidInput(call.ID, call.Name, gateProblems)
				continue
			}
			r.appendToolResult(call.ID, call.Name, agent.ProblemResult())
			outcome.termination = terminateProblem
			return outcome
		case "conclude":
			agent.AdmitConclude(&r.gate)
			r.appendToolResult(call.ID, call.Name, agent.ConcludeResult())
		default:
			r.appendInvalidInput(call.ID, call.Name, []string{fmt.Sprintf("tool %q is not available for this agent", call.Name)})
		}
	}
	return outcome
}

func (r *turnRun) validateCall(call agent.ToolCallBlock, truncated bool) (map[string]any, []string) {
	if _, ok := agent.ToolFor(r.role, call.Name); !ok {
		return nil, []string{fmt.Sprintf("tool %q is not available for this agent", call.Name)}
	}
	if call.ArgumentsError || !call.ArgumentsOK {
		problems := []string{"arguments must be a JSON object."}
		if call.ArgumentsError {
			problems = []string{"arguments could not be parsed as a JSON object."}
		}
		return nil, problems
	}
	if truncated && agent.IsQuestionTool(call.Name) {
		return nil, []string{"The question call was truncated by the output limit — re-issue the complete question."}
	}
	state := r.callState()
	cleaned, problems := agent.ValidateToolCall(r.role, call.Name, call.Arguments, state)
	if len(problems) > 0 {
		return cleaned, problems
	}
	return cleaned, nil
}

func (r *turnRun) handleQuestionCall(call agent.ToolCallBlock, truncated bool, outcome *toolOutcome, terminated *toolTermination) {
	cleaned, problems := r.validateCall(call, truncated)
	if len(problems) > 0 {
		r.appendInvalidInput(call.ID, call.Name, problems)
		return
	}
	if _, err := agent.ParseQuestionData(call.Name, call.ID, cleaned, r.e.now()); err != nil {
		if parseErr, ok := errors.AsType[*agent.QuestionParseError](err); ok && parseErr != nil {
			r.appendInvalidInput(call.ID, call.Name, parseErr.Problems)
		} else {
			r.appendInvalidInput(call.ID, call.Name, []string{err.Error()})
		}
		return
	}
	// Valid pose: the synthetic questionResult placeholder is terminating and
	// never persisted; the learner's answer later arrives as this call's result.
	if !outcome.question {
		outcome.question = true
		outcome.termination = terminateQuestion
	}
	if *terminated == terminateNone {
		*terminated = terminateQuestion
	}
}

func planFailureResult(message string) agent.ToolResult {
	value := map[string]any{"ok": false, "error": message}
	content := msgs.Raw(value)
	return agent.ToolResult{
		Content: []agent.ResultContent{{Type: "text", Text: string(content)}},
		Details: value,
	}
}

func (r *turnRun) persistTree(tree *domain.PlanTree) error {
	now := r.e.now()
	r.e.mu.Lock()
	err := r.e.deps.Store.Update(r.spec.sessionID, func(record *domain.ChatRecord) error {
		record.Tree = tree
		record.UpdatedAt = domain.FormatTimestamp(now)
		return nil
	})
	r.e.mu.Unlock()
	if err != nil {
		return err
	}
	r.e.emit(domain.SessionEvent{SessionID: r.spec.sessionID, Type: domain.EventStateChanged})
	return nil
}

type fileToolResult struct {
	result  agent.ToolResult
	aborted bool
}

func (r *turnRun) executeFileTool(name string, args map[string]any) fileToolResult {
	sandbox := r.e.buildSandbox(r.record)
	run := func() (string, error) {
		switch name {
		case "read":
			path, _ := agent.ArgumentString(args, "path")
			text, err := sandbox.Read(path)
			if err != nil {
				return "", err
			}
			return applyReadWindow(text, args), nil
		case "ls":
			path, _ := agent.ArgumentString(args, "path")
			if limit, ok := agent.ArgumentInt(args, "limit"); ok && limit > 0 {
				return sandbox.LS(path, limit)
			}
			return sandbox.LS(path)
		case "find":
			pattern, _ := agent.ArgumentString(args, "pattern")
			path, _ := agent.ArgumentString(args, "path")
			if limit, ok := agent.ArgumentInt(args, "limit"); ok && limit > 0 {
				return sandbox.Find(pattern, path, limit)
			}
			return sandbox.Find(pattern, path)
		case "grep":
			pattern, _ := agent.ArgumentString(args, "pattern")
			path, _ := agent.ArgumentString(args, "path")
			literal, _ := agent.ArgumentBool(args, "literal")
			ignoreCase, _ := agent.ArgumentBool(args, "ignoreCase")
			if literal {
				pattern = regexp.QuoteMeta(pattern)
			}
			if ignoreCase && !strings.HasPrefix(pattern, "(?i)") {
				pattern = "(?i)" + pattern
			}
			options := filesandbox.GrepOptions{}
			options.Glob, _ = agent.ArgumentString(args, "glob")
			options.Context, _ = agent.ArgumentInt(args, "context")
			if limit, ok := agent.ArgumentInt(args, "limit"); ok && limit > 0 {
				options.Limit = limit
			}
			return sandbox.Grep(pattern, path, options)
		default:
			return "", fmt.Errorf("unsupported file tool %q", name)
		}
	}

	ctx, cancel := context.WithTimeout(r.ctx, r.e.toolTimeout())
	defer cancel()
	type outcome struct {
		text string
		err  error
	}
	ch := make(chan outcome, 1)
	go func() {
		text, err := run()
		ch <- outcome{text: text, err: err}
	}()
	select {
	case <-ctx.Done():
		if errors.Is(r.ctx.Err(), context.Canceled) {
			return fileToolResult{aborted: true}
		}
		human := r.e.toolTimeout().String()
		message := fmt.Sprintf("Tool %q timed out after %s — the result was discarded", name, human)
		return fileToolResult{result: agent.ToolResult{
			Content: []agent.ResultContent{{Type: "text", Text: message}},
			IsError: true,
		}}
	case out := <-ch:
		if out.err != nil {
			return fileToolResult{result: agent.ToolResult{
				Content: []agent.ResultContent{{Type: "text", Text: out.err.Error()}},
				IsError: true,
			}}
		}
		return fileToolResult{result: agent.ToToolResult(out.text)}
	}
}

func applyReadWindow(text string, args map[string]any) string {
	offset, hasOffset := agent.ArgumentInt(args, "offset")
	limit, hasLimit := agent.ArgumentInt(args, "limit")
	if !hasOffset && !hasLimit {
		return text
	}
	lines := strings.Split(text, "\n")
	start := 0
	if hasOffset && offset > 1 {
		start = offset - 1
	}
	if start > len(lines) {
		start = len(lines)
	}
	end := len(lines)
	if hasLimit && limit > 0 && start+limit < end {
		end = start + limit
	}
	return strings.Join(lines[start:end], "\n")
}
