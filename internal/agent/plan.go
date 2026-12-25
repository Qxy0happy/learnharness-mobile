package agent

import (
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/Qxy0happy/learnharness-mobile/internal/domain"
	"github.com/Qxy0happy/learnharness-mobile/internal/msgs"
)

// Mermaid parser subset regexes (source: desktop src/agent/tools/mermaid-plan.ts).
var (
	mermaidHeaderRE   = regexp.MustCompile(`(?i)^(graph|flowchart)\s+(td|tb|lr|rl|bt)\s*$`)
	mermaidSlugRE     = regexp.MustCompile(`^[a-z0-9]+([_-][a-z0-9]+)*$`)
	mermaidArrowRE    = regexp.MustCompile(`-->|==>|-\.->`)
	mermaidEndpointRE = regexp.MustCompile(`^([^\s()\[\]]+)\s*(?:\[([^\[\]]*)\]|\(\s*"([^"]*)"\s*\)|\(([^()]*)\))?$`)
)

// MermaidPlan is the parsed node/edge specification.
type MermaidPlan struct {
	Nodes []domain.PlanNode
	Edges []domain.PlanEdge
}

// PlanParseResult is the parser output: all problems prefixed with line
// numbers; Nodes/Edges only meaningful when OK is true.
type PlanParseResult struct {
	OK       bool
	Problems []string
	Nodes    []domain.PlanNode
	Edges    []domain.PlanEdge
}

type planEndpoint struct {
	id    string
	label string
}

func parsePlanEndpoint(text string) (planEndpoint, bool) {
	m := mermaidEndpointRE.FindStringSubmatch(strings.TrimSpace(text))
	if m == nil || m[1] == "" {
		return planEndpoint{}, false
	}
	label := ""
	switch {
	case m[2] != "":
		label = strings.TrimSpace(m[2])
	case m[3] != "":
		label = strings.TrimSpace(m[3])
	case m[4] != "":
		label = strings.TrimSpace(m[4])
	}
	if len(label) >= 2 && ((strings.HasPrefix(label, `"`) && strings.HasSuffix(label, `"`)) ||
		(strings.HasPrefix(label, "'") && strings.HasSuffix(label, "'"))) {
		label = strings.TrimSpace(label[1 : len(label)-1])
	}
	return planEndpoint{id: m[1], label: label}, true
}

// ParseMermaidPlan parses the accepted mermaid subset, collecting every
// problem rather than stopping at the first.
func ParseMermaidPlan(mermaid string) PlanParseResult {
	var problems []string
	normalized := strings.ReplaceAll(mermaid, "\r\n", "\n")
	lines := strings.Split(normalized, "\n")

	first := -1
	for i, l := range lines {
		t := strings.TrimSpace(l)
		if t != "" && !strings.HasPrefix(t, "%%") {
			first = i
			break
		}
	}
	if first == -1 {
		return PlanParseResult{Problems: []string{"The plan is empty — expected a `graph TD` block with nodes and `-->` requires-edges."}}
	}
	header := strings.TrimSpace(lines[first])
	if !mermaidHeaderRE.MatchString(header) {
		problems = append(problems, fmt.Sprintf("line %d: expected the header `graph TD` (or flowchart TD/TB) first, got `%s`.", first+1, header))
	}

	var nodes []domain.PlanNode
	nodeIdx := map[string]int{}
	register := func(ep planEndpoint, lineNo int) {
		if !mermaidSlugRE.MatchString(ep.id) {
			problems = append(problems, fmt.Sprintf("line %d: node id `%s` must be a lowercase slug (a-z, 0-9, joined by hyphens or underscores — e.g. `chain-rule-intuition`); ids are permanent and checks reference them.", lineNo, ep.id))
			return
		}
		if idx, ok := nodeIdx[ep.id]; !ok {
			title := ep.id
			if ep.label != "" {
				title = ep.label
			}
			nodeIdx[ep.id] = len(nodes)
			nodes = append(nodes, domain.PlanNode{ID: ep.id, Title: title})
		} else if ep.label != "" && nodes[idx].Title == ep.id {
			nodes[idx].Title = ep.label
		}
	}

	var edges []domain.PlanEdge
	seenEdges := map[string]bool{}

	for i := first + 1; i < len(lines); i++ {
		line := strings.TrimSpace(lines[i])
		lineNo := i + 1
		if line == "" || strings.HasPrefix(line, "%%") {
			continue
		}
		segments := mermaidArrowRE.Split(line, -1)
		if len(segments) >= 2 {
			var endpoints []planEndpoint
			unreadable := false
			for _, seg := range segments {
				ep, ok := parsePlanEndpoint(seg)
				if !ok {
					problems = append(problems, fmt.Sprintf("line %d: can't read the edge `%s` — expected `a[title] --> b[title]` (chains like `a --> b --> c` are fine).", lineNo, line))
					unreadable = true
					break
				}
				endpoints = append(endpoints, ep)
			}
			if unreadable {
				continue
			}
			for _, ep := range endpoints {
				register(ep, lineNo)
			}
			for k := 0; k+1 < len(endpoints); k++ {
				from := endpoints[k].id
				to := endpoints[k+1].id
				if from == to {
					problems = append(problems, fmt.Sprintf("line %d: self-loop `%s --> %s` — a node can't require itself.", lineNo, from, to))
					continue
				}
				key := from + "->" + to
				if !seenEdges[key] {
					seenEdges[key] = true
					edges = append(edges, domain.PlanEdge{From: from, To: to})
				}
			}
			continue
		}
		ep, ok := parsePlanEndpoint(line)
		if !ok {
			problems = append(problems, fmt.Sprintf("line %d: can't parse `%s` — ids are the strict part (lowercase slugs: a-z, 0-9, hyphens, underscores); node lines (`slug[title]`) and requires-edges (`a --> b`) are the accepted forms; subgraphs, styles, and classes are not part of the subset.", lineNo, line))
			continue
		}
		register(ep, lineNo)
	}

	if len(problems) > 0 {
		return PlanParseResult{Problems: problems}
	}
	if len(nodes) == 0 {
		return PlanParseResult{Problems: []string{"No nodes found — the plan needs at least one."}}
	}
	return PlanParseResult{OK: true, Nodes: nodes, Edges: edges}
}

// PlanTreeError is an agent-readable plan-tree validation error.
type PlanTreeError struct {
	Message string
}

func (e *PlanTreeError) Error() string { return e.Message }

func planTreeErrorf(format string, args ...any) *PlanTreeError {
	return &PlanTreeError{Message: fmt.Sprintf(format, args...)}
}

func validatePlanNode(node domain.PlanNode) error {
	if strings.TrimSpace(node.ID) == "" {
		return planTreeErrorf("Every node needs a non-empty `id` (a stable slug like 'chain-rule-intuition').")
	}
	if strings.TrimSpace(node.Title) == "" {
		return planTreeErrorf("Node %q needs a non-empty `title`.", node.ID)
	}
	return nil
}

func planNodeMap(nodes []domain.PlanNode) (map[string]domain.PlanNode, error) {
	out := make(map[string]domain.PlanNode, len(nodes))
	for _, n := range nodes {
		if err := validatePlanNode(n); err != nil {
			return nil, err
		}
		if _, exists := out[n.ID]; exists {
			return nil, planTreeErrorf("Duplicate node id %q — node ids must be unique.", n.ID)
		}
		out[n.ID] = n
	}
	return out, nil
}

func requirePlanNode(m map[string]domain.PlanNode, id, what string) error {
	if _, ok := m[id]; !ok {
		return planTreeErrorf("%s references unknown node id %q — it is not in the tree.", what, id)
	}
	return nil
}

func planCreatesCycle(edges []domain.PlanEdge, from, to string) bool {
	adjacency := map[string][]string{}
	for _, e := range edges {
		adjacency[e.From] = append(adjacency[e.From], e.To)
	}
	stack := []string{to}
	seen := map[string]bool{}
	for len(stack) > 0 {
		current := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if current == from {
			return true
		}
		if seen[current] {
			continue
		}
		seen[current] = true
		stack = append(stack, adjacency[current]...)
	}
	return false
}

func validatePlanEdge(from, to string, existing []domain.PlanEdge) error {
	if from == to {
		return planTreeErrorf("Edge %q → %q is a self-loop — a node can't require itself.", from, to)
	}
	for _, e := range existing {
		if e.From == from && e.To == to {
			return planTreeErrorf("Edge %q → %q already exists — duplicate edges are not allowed.", from, to)
		}
	}
	if planCreatesCycle(existing, from, to) {
		return planTreeErrorf("Edge %q → %q would create a cycle: %q already leads (directly or transitively) back to %q. \"from\" must be understood before \"to\" — the tree is a DAG.", from, to, to, from)
	}
	return nil
}

func buildPlanTree(nodes []domain.PlanNode, edges []domain.PlanEdge, version int) (domain.PlanTree, error) {
	byID, err := planNodeMap(nodes)
	if err != nil {
		return domain.PlanTree{}, err
	}
	for _, e := range edges {
		if err := requirePlanNode(byID, e.From, "Edge `from`"); err != nil {
			return domain.PlanTree{}, err
		}
		if err := requirePlanNode(byID, e.To, "Edge `to`"); err != nil {
			return domain.PlanTree{}, err
		}
	}
	accepted := make([]domain.PlanEdge, 0, len(edges))
	for _, e := range edges {
		if err := validatePlanEdge(e.From, e.To, accepted); err != nil {
			return domain.PlanTree{}, err
		}
		accepted = append(accepted, domain.PlanEdge{From: e.From, To: e.To})
	}
	outNodes := slices.Clone(nodes)
	return domain.PlanTree{Nodes: outNodes, Edges: accepted, Version: version}, nil
}

// CreateTree builds a fresh tree (version 1) from nodes and edges, validating
// every invariant.
func CreateTree(nodes []domain.PlanNode, edges []domain.PlanEdge) (domain.PlanTree, error) {
	return buildPlanTree(nodes, edges, 1)
}

// NextTree builds a validated tree and increments the version on rewrite.
func NextTree(nodes []domain.PlanNode, edges []domain.PlanEdge, previous *domain.PlanTree) (domain.PlanTree, error) {
	version := 1
	if previous != nil && previous.Version > 0 {
		version = previous.Version + 1
	}
	return buildPlanTree(nodes, edges, version)
}

// PlanInitResult is the tool output of plan_init.
type PlanInitResult struct {
	OK    bool
	Error string
	Tree  *domain.PlanTree
}

type planInitSuccessContent struct {
	OK       bool     `json:"ok"`
	NodeIDs  []string `json:"nodeIds"`
	Reminder string   `json:"reminder"`
}

type planInitFailureContent struct {
	OK    bool   `json:"ok"`
	Error string `json:"error,omitempty"`
}

// ExecutePlanInit parses mermaid, validates/builds the tree (incrementing
// version on rewrite), and returns the result. Persisting the tree is the
// engine's job.
func ExecutePlanInit(mermaid string, previous *domain.PlanTree) PlanInitResult {
	parsed := ParseMermaidPlan(mermaid)
	if !parsed.OK {
		return PlanInitResult{OK: false, Error: strings.Join(parsed.Problems, "\n")}
	}
	tree, err := NextTree(parsed.Nodes, parsed.Edges, previous)
	if err != nil {
		return PlanInitResult{OK: false, Error: err.Error()}
	}
	return PlanInitResult{OK: true, Tree: &tree}
}

// ToolResult maps plan_init to its desktop tool result: content is slim JSON
// (nodeIds + reminder, or failure JSON); details carries {ok, tree} on success.
func (r PlanInitResult) ToolResult() ToolResult {
	if !r.OK || r.Tree == nil {
		failure := planInitFailureContent{OK: false, Error: r.Error}
		return ToolResult{
			Content: []ResultContent{{Type: "text", Text: string(msgs.Raw(failure))}},
			Details: map[string]any{"ok": false, "error": r.Error},
		}
	}
	ids := make([]string, len(r.Tree.Nodes))
	for i, n := range r.Tree.Nodes {
		ids[i] = n.ID
	}
	success := planInitSuccessContent{OK: true, NodeIDs: ids, Reminder: PlanNodeIDsReminder}
	return ToolResult{
		Content: []ResultContent{{Type: "text", Text: string(msgs.Raw(success))}},
		Details: map[string]any{"ok": true, "tree": *r.Tree},
	}
}

// PlanBlockNode is one node with its frozen snapshot status.
type PlanBlockNode struct {
	ID     string `json:"id"`
	Title  string `json:"title"`
	Status string `json:"status"`
}

// PlanBlockData is the frozen plan presentation snapshot.
type PlanBlockData struct {
	Kind    string            `json:"kind"`
	At      string            `json:"at"`
	Current *string           `json:"current"`
	Nodes   []PlanBlockNode   `json:"nodes"`
	Edges   []domain.PlanEdge `json:"edges"`
}

// PlanBlockSnapshot freezes the derived statuses at emission time. A nil or
// empty tree yields the zero value (no plan-block marker should be emitted).
func PlanBlockSnapshot(tree *domain.PlanTree, messages []domain.LhMessage, now time.Time) PlanBlockData {
	if tree == nil || len(tree.Nodes) == 0 {
		return PlanBlockData{}
	}
	statuses := DerivedPlanStatuses(tree, messages)
	var current *string
	if statuses.Current != "" {
		current = new(statuses.Current)
	}
	nodes := make([]PlanBlockNode, len(tree.Nodes))
	for i, n := range tree.Nodes {
		nodes[i] = PlanBlockNode{ID: n.ID, Title: n.Title, Status: statuses.NodeStatus(n.ID)}
	}
	edges := slices.Clone(tree.Edges)
	if edges == nil {
		edges = []domain.PlanEdge{}
	}
	return PlanBlockData{
		Kind:    "full",
		At:      isoTime(now),
		Current: current,
		Nodes:   nodes,
		Edges:   edges,
	}
}

// EmittedPlanBlockCalls returns the plan_init call ids already presented by
// existing plan-block markers (idempotency set).
func EmittedPlanBlockCalls(messages []domain.LhMessage) map[string]bool {
	out := map[string]bool{}
	for _, m := range messages {
		if m.Role != domain.RoleCustom || m.CustomType != domain.MarkerPlanBlock || len(m.Details) == 0 {
			continue
		}
		var d struct {
			PlanCallID string `json:"planCallId"`
		}
		if err := json.Unmarshal(m.Details, &d); err == nil && d.PlanCallID != "" {
			out[d.PlanCallID] = true
		}
	}
	return out
}

// PlanBlocksFor returns at most one plan-block marker for the turn's LAST
// successful plan_init call that has not already emitted a marker.
func PlanBlocksFor(record, newMessages []domain.LhMessage, tree *domain.PlanTree, transcript []domain.LhMessage, now time.Time) []domain.LhMessage {
	if tree == nil || len(tree.Nodes) == 0 {
		return nil
	}
	emitted := EmittedPlanBlockCalls(record)
	last := ""
	for _, m := range newMessages {
		if m.Role != domain.RoleToolResult || m.ToolName != "plan_init" || m.IsError {
			continue
		}
		// Any non-error plan_init result without ok:false is a success; check ok true explicitly.
		var d struct {
			OK bool `json:"ok"`
		}
		if err := json.Unmarshal(m.Details, &d); err != nil || !d.OK {
			continue
		}
		if emitted[m.ToolCallID] {
			continue
		}
		last = m.ToolCallID
	}
	if last == "" {
		return nil
	}
	block := PlanBlockSnapshot(tree, transcript, now)
	return []domain.LhMessage{NewPlanBlockMessage(last, block, now)}
}
