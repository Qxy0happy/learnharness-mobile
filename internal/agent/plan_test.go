package agent

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/Qxy0happy/learnharness-mobile/internal/domain"
)

func TestParseMermaidPlanValid(t *testing.T) {
	src := strings.Join([]string{
		"%% plan comment",
		"",
		"graph TD",
		"  primitives[Number primitives] --> operators[Arithmetic operators] --> expressions[\"Evaluating expressions\"]",
		"  bare",
		"  quoted('Single title') --> primitives",
		"  dup ==> primitives",
		"  dup -.-> operators",
		"  late[Late title]",
		"  early --> later-node",
		"  later-node --> early",
	}, "\n")
	res := ParseMermaidPlan(src)
	if !res.OK || len(res.Problems) != 0 {
		t.Fatalf("parse problems = %v", res.Problems)
	}
	if len(res.Nodes) == 0 {
		t.Fatal("no nodes")
	}
	wantOrder := []string{"primitives", "operators", "expressions", "bare", "quoted", "dup", "late", "early", "later-node"}
	if len(res.Nodes) != len(wantOrder) {
		t.Fatalf("nodes = %+v", res.Nodes)
	}
	for i, id := range wantOrder {
		if res.Nodes[i].ID != id {
			t.Fatalf("node %d = %q, want %q", i, res.Nodes[i].ID, id)
		}
	}
	titles := map[string]string{}
	for _, n := range res.Nodes {
		titles[n.ID] = n.Title
	}
	if titles["primitives"] != "Number primitives" || titles["expressions"] != "Evaluating expressions" || titles["bare"] != "bare" || titles["quoted"] != "Single title" {
		t.Fatalf("titles = %v", titles)
	}
	// First non-fallback label wins: bare then later label upgrades; dup labeled first then later label keeps first.
	src2 := "graph TD\n  a\n  a[Upgraded]\n  b[First]\n  b[Second]\n"
	res2 := ParseMermaidPlan(src2)
	got := map[string]string{}
	for _, n := range res2.Nodes {
		got[n.ID] = n.Title
	}
	if got["a"] != "Upgraded" || got["b"] != "First" {
		t.Fatalf("label precedence = %v", got)
	}
	// Duplicate edges deduked; chains expand consecutive pairs.
	src3 := "flowchart LR\n  a --> b --> c\n  a --> b\n"
	res3 := ParseMermaidPlan(src3)
	if len(res3.Edges) != 2 || res3.Edges[0] != (domain.PlanEdge{From: "a", To: "b"}) || res3.Edges[1] != (domain.PlanEdge{From: "b", To: "c"}) {
		t.Fatalf("edges = %+v", res3.Edges)
	}
}

func TestParseMermaidPlanInvalidExactProblems(t *testing.T) {
	if res := ParseMermaidPlan(" \n%% only comment\n"); res.OK || len(res.Problems) != 1 || res.Problems[0] != "The plan is empty — expected a `graph TD` block with nodes and `-->` requires-edges." {
		t.Fatalf("empty = %+v", res)
	}
	res := ParseMermaidPlan("digraph TD\n  a --> b")
	if res.OK || len(res.Problems) != 1 || res.Problems[0] != "line 1: expected the header `graph TD` (or flowchart TD/TB) first, got `digraph TD`." {
		t.Fatalf("header = %+v", res.Problems)
	}
	res = ParseMermaidPlan("graph TD\n  Bad.Id --> b\n  Bad.Id[title]")
	if res.OK || len(res.Problems) != 2 {
		t.Fatalf("bad slug problems = %+v", res.Problems)
	}
	wantBad := "line 2: node id `Bad.Id` must be a lowercase slug (a-z, 0-9, joined by hyphens or underscores — e.g. `chain-rule-intuition`); ids are permanent and checks reference them."
	if res.Problems[0] != wantBad {
		t.Fatalf("bad slug = %q", res.Problems[0])
	}
	res = ParseMermaidPlan("graph TD\n  a --> a")
	if res.OK || len(res.Problems) != 1 || res.Problems[0] != "line 2: self-loop `a --> a` — a node can't require itself." {
		t.Fatalf("self loop = %+v", res.Problems)
	}
	res = ParseMermaidPlan("graph TD\n  subgraph X")
	if res.OK || len(res.Problems) != 1 || !strings.HasPrefix(res.Problems[0], "line 2: can't parse `subgraph X` — ids are the strict part") {
		t.Fatalf("unparseable = %+v", res.Problems)
	}
	res = ParseMermaidPlan("graph TD\n  a[title] --> ")
	if res.OK || len(res.Problems) != 1 || res.Problems[0] != "line 2: can't read the edge `a[title] -->` — expected `a[title] --> b[title]` (chains like `a --> b --> c` are fine)." {
		t.Fatalf("unreadable edge = %+v", res.Problems)
	}
	res = ParseMermaidPlan("graph TD\n%% nothing")
	if res.OK || len(res.Problems) != 1 || res.Problems[0] != "No nodes found — the plan needs at least one." {
		t.Fatalf("no nodes = %+v", res.Problems)
	}
	// Collect all problems with line numbers.
	res = ParseMermaidPlan("graph TD\n  a --> a\n  b.B --> c\n  c --> ")
	if res.OK || len(res.Problems) < 3 {
		t.Fatalf("collect all = %+v", res.Problems)
	}
	if !strings.HasPrefix(res.Problems[0], "line 2:") || !strings.HasPrefix(res.Problems[1], "line 3:") {
		t.Fatalf("line prefixes = %+v", res.Problems)
	}
}

func TestCreateAndNextPlanTreeValidation(t *testing.T) {
	nodes := []domain.PlanNode{{ID: "a", Title: "A"}, {ID: "b", Title: "B"}}
	tree, err := CreateTree(nodes, []domain.PlanEdge{{From: "a", To: "b"}})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if tree.Version != 1 || len(tree.Nodes) != 2 || len(tree.Edges) != 1 {
		t.Fatalf("tree = %+v", tree)
	}
	next, err := NextTree(nodes, []domain.PlanEdge{{From: "a", To: "b"}}, &tree)
	if err != nil || next.Version != 2 {
		t.Fatalf("next version = %d err=%v", next.Version, err)
	}

	cases := []struct {
		name  string
		nodes []domain.PlanNode
		edges []domain.PlanEdge
		want  string
	}{
		{"dup id", []domain.PlanNode{{ID: "a", Title: "A"}, {ID: "a", Title: "A2"}}, nil, `Duplicate node id "a" — node ids must be unique.`},
		{"empty id", []domain.PlanNode{{ID: " ", Title: "A"}}, nil, "Every node needs a non-empty `id` (a stable slug like 'chain-rule-intuition')."},
		{"empty title", []domain.PlanNode{{ID: "a", Title: " "}}, nil, "Node \"a\" needs a non-empty `title`."},
		{"unknown from", []domain.PlanNode{{ID: "a", Title: "A"}}, []domain.PlanEdge{{From: "x", To: "a"}}, "Edge `from` references unknown node id \"x\" — it is not in the tree."},
		{"unknown to", []domain.PlanNode{{ID: "a", Title: "A"}}, []domain.PlanEdge{{From: "a", To: "x"}}, "Edge `to` references unknown node id \"x\" — it is not in the tree."},
		{"self loop", nodes, []domain.PlanEdge{{From: "a", To: "a"}}, `Edge "a" → "a" is a self-loop — a node can't require itself.`},
		{"duplicate edge", nodes, []domain.PlanEdge{{From: "a", To: "b"}, {From: "a", To: "b"}}, `Edge "a" → "b" already exists — duplicate edges are not allowed.`},
		{"cycle", nodes, []domain.PlanEdge{{From: "a", To: "b"}, {From: "b", To: "a"}}, `Edge "b" → "a" would create a cycle: "a" already leads (directly or transitively) back to "b". "from" must be understood before "to" — the tree is a DAG.`},
	}
	for _, tc := range cases {
		_, err := CreateTree(tc.nodes, tc.edges)
		if err == nil {
			t.Fatalf("%s: expected error", tc.name)
		}
		if _, ok := err.(*PlanTreeError); !ok {
			t.Fatalf("%s: error type %T", tc.name, err)
		}
		if err.Error() != tc.want {
			t.Fatalf("%s: error = %q, want %q", tc.name, err.Error(), tc.want)
		}
	}
}

func TestPlanInitResultAndRewrite(t *testing.T) {
	now := time.UnixMilli(1700000000000).UTC()
	_ = now
	mermaid := "graph TD\n  a[First] --> b[Second]\n  a --> c[Third]"
	res := ExecutePlanInit(mermaid, nil)
	if !res.OK || res.Tree == nil || res.Tree.Version != 1 {
		t.Fatalf("plan init = %+v", res)
	}
	tr := res.ToolResult()
	if tr.IsError || tr.Content[0].Text != `{"ok":true,"nodeIds":["a","b","c"],"reminder":"These are the plan's node ids — the only valid nodeId values for every quiz and explain call from here on. Reference them exactly."}` {
		t.Fatalf("tool content = %q", tr.Content[0].Text)
	}
	details, ok := tr.Details.(map[string]any)
	if !ok || details["ok"] != true {
		t.Fatalf("details = %#v", tr.Details)
	}
	rawDetails, _ := json.Marshal(tr.Details)
	if !strings.Contains(string(rawDetails), `"tree"`) || !strings.Contains(string(rawDetails), `"version":1`) {
		t.Fatalf("details tree missing: %s", rawDetails)
	}

	// Rewrite increments version.
	res2 := ExecutePlanInit("graph LR\n  a --> b", res.Tree)
	if !res2.OK || res2.Tree.Version != 2 {
		t.Fatalf("rewrite = %+v", res2)
	}
	// Failure: mermaid problems joined, no tree echo; tree failure error.
	bad := ExecutePlanInit("graph TD\n a --> a", res.Tree)
	if bad.OK || bad.Tree != nil || bad.Error != "line 2: self-loop `a --> a` — a node can't require itself." {
		t.Fatalf("bad = %+v", bad)
	}
	btr := bad.ToolResult()
	if btr.Content[0].Text != `{"ok":false,"error":"line 2: self-loop `+"`a --> a`"+` — a node can't require itself."}` {
		t.Fatalf("bad tool content = %q", btr.Content[0].Text)
	}
	if strings.Contains(btr.Content[0].Text, `"tree"`) {
		t.Fatal("failure leaked tree")
	}
	cyclic := ExecutePlanInit("graph TD\n a --> b\n b --> a", nil)
	if cyclic.OK || cyclic.Error == "" || !strings.Contains(cyclic.Error, "would create a cycle") {
		t.Fatalf("cyclic = %+v", cyclic)
	}
}

func TestPlanBlockSnapshot(t *testing.T) {
	tree, _ := CreateTree([]domain.PlanNode{{ID: "a", Title: "A"}, {ID: "b", Title: "B"}, {ID: "c", Title: "C"}}, []domain.PlanEdge{{From: "a", To: "b"}, {From: "b", To: "c"}})
	args := quizArgs()
	args["nodeId"] = "b"
	msgs := []domain.LhMessage{testAssistant("m1", "toolUse", testToolCall("q1", "quiz", args))}
	block := PlanBlockSnapshot(&tree, msgs, time.UnixMilli(1700000000000).UTC())
	if block.Kind != "full" || block.Current == nil || *block.Current != "b" || block.At != "2023-11-14T22:13:20.000Z" {
		t.Fatalf("block = %+v", block)
	}
	statuses := map[string]string{}
	for _, n := range block.Nodes {
		statuses[n.ID] = n.Status
	}
	if statuses["a"] != "upcoming" || statuses["b"] != "current" || statuses["c"] != "upcoming" {
		t.Fatalf("statuses = %v", statuses)
	}
	// Empty tree → empty block? Function returns zero PlanBlockData; no marker.
	if empty := PlanBlockSnapshot(nil, msgs, time.Now()); empty.Kind != "" {
		t.Fatalf("nil tree block = %+v", empty)
	}
}

func TestPlanBlocksFor(t *testing.T) {
	now := time.UnixMilli(1700000000000).UTC()
	tree, _ := CreateTree([]domain.PlanNode{{ID: "a", Title: "A"}, {ID: "b", Title: "B"}}, []domain.PlanEdge{{From: "a", To: "b"}})
	record := []domain.LhMessage{}
	newMsgs := []domain.LhMessage{
		testToolResult("r1", "call_1", "plan_init", false, map[string]any{"ok": true}),
		testToolResult("r2", "call_2", "plan_init", false, map[string]any{"ok": true}),
	}
	transcript := append(append([]domain.LhMessage{}, record...), newMsgs...)
	blocks := PlanBlocksFor(record, newMsgs, &tree, transcript, now)
	if len(blocks) != 1 {
		t.Fatalf("blocks = %+v", blocks)
	}
	b := blocks[0]
	if b.Role != domain.RoleCustom || b.CustomType != domain.MarkerPlanBlock {
		t.Fatalf("block = %+v", b)
	}
	var details struct {
		PlanCallID string         `json:"planCallId"`
		Block      map[string]any `json:"block"`
	}
	if err := json.Unmarshal(b.Details, &details); err != nil || details.PlanCallID != "call_2" {
		t.Fatalf("block details = %s (%v)", b.Details, err)
	}
	if details.Block["kind"] != "full" || details.Block["current"] != nil {
		t.Fatalf("block data = %#v", details.Block)
	}
	// Already emitted call_2 → no duplicate; failed ok:false skipped; earlier un-emitted call_1 becomes last.
	record2 := append(record, NewPlanBlockMessage("call_2", details.Block, now))
	if got := PlanBlocksFor(record2, newMsgs, &tree, transcript, now); len(got) != 1 {
		t.Fatalf("after emission blocks = %+v", got)
	} else {
		var d2 struct {
			PlanCallID string `json:"planCallId"`
		}
		_ = json.Unmarshal(got[0].Details, &d2)
		if d2.PlanCallID != "call_1" {
			t.Fatalf("expected call_1 marker, got %q", d2.PlanCallID)
		}
	}
	failed := []domain.LhMessage{testToolResult("rf", "call_f", "plan_init", false, map[string]any{"ok": false, "error": "bad"})}
	if got := PlanBlocksFor(nil, failed, &tree, failed, now); len(got) != 0 {
		t.Fatalf("failed plan_init emitted block: %+v", got)
	}
	if got := PlanBlocksFor(nil, newMsgs, nil, transcript, now); len(got) != 0 {
		t.Fatalf("nil tree emitted block: %+v", got)
	}
}
