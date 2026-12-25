package agent

import (
	"encoding/json"
	"strings"
)

const optionLetterDescription = "When single-select options are lettered, the result’s `optionOrder` maps each displayed letter to its one-based position in your original `options` array, and each selected answer includes its displayed `letter`."

const questionDetailsDescription = "Optional extra context or instructions shown under the question."

const predictCheckTypeDescription = "REQUIRED — the question's role in the teaching cycle, as a bare word (no quotes): predict = posed BEFORE you teach the step (arrives open, never collapsed); check = posed AFTER the step's teaching is complete (arrives collapsed behind the Check your understanding reveal)."

const nodeIDDescription = "REQUIRED plan-tree node id this question is about — must EXACTLY match one of this session's plan_init node slugs (validated at call time; a mismatched id is rejected back to you). " +
	"The lesson's position on the map derives from these tags (the node the latest tagged question is about is where the map stands; earlier ones count as visited). " +
	"A node takes as many questions as it deserves: stay on one node for as many turns as the understanding needs — one reasoning step at a time, never rush forward. " +
	"For off-map checks use ask_user_question."

func quizOptionSchema(withDescription bool) *Schema {
	props := []Prop{
		PropOf("label", String("Display label for the answer option — a bare claim, no reasoning")),
		PropOf("value", String("Optional machine-readable value returned for the option. Defaults to the label.")),
	}
	if withDescription {
		props = append(props, PropOf("description", String("Optional extra detail shown below the option")))
	}
	return Object(props, []string{"label"}, "")
}

func quizInputBaseSchema() *Schema {
	return Object([]Prop{
		PropOf("question", String("The single quiz question to ask.")),
		PropOf("options", Array(quizOptionSchema(false), 2,
			"REQUIRED. The answer options (2 or more) as a JSON ARRAY of option objects — never a JSON-encoded string. "+
				"Options only — there is no free-text mode. Give each option a stable `value`; you reference the correct one by that value in correctAnswer. "+
				"Never add your own 'I don't know' option — that choice is added for you.")),
		PropOf("multiSelect", Bool("Set to true when more than one option is correct and the learner must select all of them.")),
		PropOf("explanation", String("REQUIRED. Explanation revealed AFTER the learner answers (shown whether they got it right or wrong). "+
			"Use it to reinforce why the correct answer is correct. It is written BEFORE correctAnswer by design: "+
			"reason it out first, then commit the answer the reasoning supports.")),
		PropOf("correctAnswer", &Schema{AnyOf: []*Schema{
			String(""),
			Array(String(""), 0, ""),
		}, Description: "REQUIRED. The correct answer as the option value(s) — the `value` field of the option you intend. " +
			`Single-select: a single string (e.g. "mercury"). Multi-select: an array of strings (e.g. ["belize", "niue"]); ` +
			"the learner is only correct if their selection matches this set exactly. " +
			"Always pass the value, not a position number — this is self-checking and prevents miscounting. " +
			"A value that matches no option fails validation and the call is returned to you to fix."}),
		PropOf("details", String(questionDetailsDescription)),
	}, []string{"question", "options", "explanation", "correctAnswer"}, "")
}

func quizInputObjectSchema() *Schema {
	base := quizInputBaseSchema()
	props := []Prop{
		PropOf("type", Literals([]string{"predict", "check"}, predictCheckTypeDescription)),
		PropOf("nodeId", String(nodeIDDescription)),
	}
	props = append(props, base.Properties...)
	return Object(props, []string{"type", "nodeId", "question", "options", "explanation", "correctAnswer"}, "")
}

func probeQuizInputSchema() *Schema { return quizInputBaseSchema() }

func explainInputBaseSchema() *Schema {
	return Object([]Prop{
		PropOf("question", String("The single question to ask.")),
		PropOf("correctAnswer", String("REQUIRED. The full correct answer in your own words, reasoning included — COMMITTED before the learner ever sees the question. "+
			"The commitment is immutable: when his answer returns, grade it strictly against this text — never revise the commitment after seeing his words, "+
			"and never mark a wrong answer right to be kind. It is shown to him on submit; your next reply grades the nuance of what he wrote.")),
		PropOf("details", String(questionDetailsDescription)),
	}, []string{"question", "correctAnswer"}, "")
}

func explainInputObjectSchema() *Schema {
	base := explainInputBaseSchema()
	props := []Prop{
		PropOf("type", Literals([]string{"predict", "check"}, predictCheckTypeDescription)),
		PropOf("nodeId", String(nodeIDDescription)),
	}
	props = append(props, base.Properties...)
	return Object(props, []string{"type", "nodeId", "question", "correctAnswer"}, "")
}

func quizDisplayInputSchema() *Schema {
	base := quizInputBaseSchema()
	props := append([]Prop{}, base.Properties...)
	props = append(props, PropOf("type", String("")))
	return Object(props, base.Required, "")
}

func explainDisplayInputSchema() *Schema {
	base := explainInputBaseSchema()
	props := append([]Prop{}, base.Properties...)
	props = append(props, PropOf("type", String("")))
	return Object(props, base.Required, "")
}

func askInputSchema() *Schema {
	return Object([]Prop{
		PropOf("question", String("The single question to ask the learner.")),
		PropOf("details", String(questionDetailsDescription)),
		PropOf("options", Array(quizOptionSchema(true), 2,
			"Optional multiple-choice options. Omit for free-form text input. The learner can always choose 'Other' and type a custom answer when options are provided.")),
		PropOf("multiSelect", Bool("Set to true to allow multiple answers to the same question.")),
	}, []string{"question"}, "")
}

func probeDoneInputSchema() *Schema {
	strandSchema := Object([]Prop{
		PropOf("strand", String("The dependency strand (e.g. 'the derivative as a limit') — a name the plan can hang a node on.")),
		PropOf("assessment", String("Describe what the learner reliably reasons from (the floor) and where their reasoning runs out (the ceiling), "+
			"as supported by the evidence. Include relevant misconceptions and distinguish untested bounds from observed gaps.")),
	}, []string{"strand", "assessment"}, "")
	assessmentSchema := Object([]Prop{
		PropOf("strands", Array(strandSchema, 1, "The strands the lesson depends on, with what the evidence shows and what still needs checking.")),
		PropOf("summary", String("Optional overall synthesis: the learner's goal and where teaching should start.")),
	}, []string{"strands"}, "")
	return Object([]Prop{
		PropOf("assessment", &Schema{
			Type: "object", Description: "The learner assessment — the probe's distilled output.",
			Properties: assessmentSchema.Properties, Required: assessmentSchema.Required,
		}),
	}, []string{"assessment"}, "")
}

func planInitInputSchema() *Schema {
	mermaidDesc := "A mermaid graph block (any direction), e.g.:\ngraph TD\n  primitives[Number primitives] --> operators[Arithmetic operators] --> expressions[Evaluating expressions]\n" +
		"The only strict rule: ids are permanent lowercase slugs (a-z, 0-9, hyphens/underscores) — checks reference them via nodeId. " +
		"Titles are free single-line text; `-->` means 'from = prerequisite' (chains fine); no subgraphs, styles, or classes."
	return Object([]Prop{
		PropOf("mermaid", StringMin(1, mermaidDesc)),
	}, []string{"mermaid"}, "")
}

func problemInputSchema() *Schema {
	return Object([]Prop{
		PropOf("statement", String("REQUIRED — the problem as the learner sees it (markdown + LaTeX). Must be self-contained and "+
			"solvable from the session's material. NEVER announces the target proposition.")),
		PropOf("mode", Literals([]string{"recall", "discrimination", "composition"},
			"REQUIRED — the demand mode: recall, discrimination, or composition (bare words, no quotes).")),
		PropOf("target", Array(String(""), 1,
			"The proposition id(s) this problem exercises, from the session context's [id] list — include when "+
				"the material is in the map; OMIT entirely when it is not (a topic session poses untagged problems). "+
				"Names are normalized to ids at the seam; an unknown proposition is rejected.")),
		PropOf("modelSolution", String("REQUIRED — the full solution, moves in order, committed BEFORE the learner sees the problem. This IS the reveal — conclude shows it verbatim; never re-author it.")),
	}, []string{"statement", "mode", "modelSolution"}, "")
}

func concludeInputSchema() *Schema {
	rung := &Schema{AnyOf: []*Schema{
		Literal("R0", ""), Literal("R1", ""), Literal("R2", ""), Literal("R3", ""), Literal("R4", ""), Literal("R5", ""), Null(),
	}, Description: "REQUIRED — the hint-ladder rung the problem needed: R0 through R5, or null = no hint was given (bare, no quotes)."}
	miss := &Schema{AnyOf: []*Schema{
		Literal("cue", ""), Literal("discrimination", ""), Literal("execution", ""), Literal("careless", ""), Literal("structural", ""), Null(),
	}, Description: "REQUIRED — the miss classification: cue, discrimination, execution, careless, or structural — or null = no miss (bare, no quotes)."}
	return Object([]Prop{
		PropOf("outcome", Literals([]string{"solved", "solvedWithHints", "movedOn", "surrendered", "dismissed"},
			"REQUIRED — the outcome: solved, solvedWithHints, movedOn, or surrendered — bare words, no quotes (dismissed is synthesized, never yours).")),
		PropOf("verdict", String("REQUIRED — the plain-language verdict: what was credited, where it broke. On a wrong answer: localize the break, do NOT give the correction.")),
		PropOf("rung", rung),
		PropOf("missClass", miss),
		PropOf("retest", Bool("REQUIRED — true marks the problem for a fresh-surface retest before the session ends.")),
	}, []string{"outcome", "verdict", "rung", "missClass", "retest"}, "")
}

// QuizExampleBody is the canonical example arguments body shared by probe and
// teach quiz descriptions.
type quizExampleOption struct {
	Label string `json:"label"`
	Value string `json:"value"`
}

type quizExampleBody struct {
	Question      string              `json:"question"`
	Options       []quizExampleOption `json:"options"`
	Explanation   string              `json:"explanation"`
	CorrectAnswer string              `json:"correctAnswer"`
}

type teachQuizExample struct {
	Type          string              `json:"type"`
	NodeID        string              `json:"nodeId"`
	Question      string              `json:"question"`
	Options       []quizExampleOption `json:"options"`
	Explanation   string              `json:"explanation"`
	CorrectAnswer string              `json:"correctAnswer"`
}

var quizExampleBodyValue = quizExampleBody{
	Question: "A signal is $y=\\sin(2x)$ and $\\frac{dx}{dt}=3$. What is $\\frac{dy}{dt}$?",
	Options: []quizExampleOption{
		{Label: "$6\\cos(2x)$", Value: "a"},
		{Label: "$2\\cos(2x)$", Value: "b"},
		{Label: "$3\\cos(2x)$", Value: "c"},
	},
	Explanation:   "The phase changes twice as fast as $x$; multiply by the sine's slope:\n$$\n\\frac{dy}{dt}=\\cos(2x)\\cdot2\\cdot3=6\\cos(2x)\n$$",
	CorrectAnswer: "a",
}

// QuizExampleJSON renders the canonical probe example arguments JSON.
func QuizExampleJSON() string {
	b, _ := json.MarshalIndent(quizExampleBodyValue, "", "  ")
	return string(b)
}

func teachQuizExampleJSON() string {
	b, _ := json.MarshalIndent(teachQuizExample{
		Type:          "check",
		NodeID:        "chain-rule",
		Question:      quizExampleBodyValue.Question,
		Options:       quizExampleBodyValue.Options,
		Explanation:   quizExampleBodyValue.Explanation,
		CorrectAnswer: quizExampleBodyValue.CorrectAnswer,
	}, "", "  ")
	return string(b)
}

func quizDescription(name string, nodeID, types bool) string {
	var b strings.Builder
	b.WriteString(
		"Ask the learner a GRADED question with a known correct answer, then instantly grade and give feedback. " +
			"Unlike ask_user_question (which collects preferences/decisions with no right answer), " +
			name +
			" always has a " +
			"correct answer supplied by you, marks the learner's selection right/wrong, reveals the correct answer, and " +
			"can show an explanation. Options-only: single-select or multi-select, plus an automatic 'I don't know' " +
			"choice so the learner can signal a genuine gap instead of guessing. An always-present optional thinking " +
			"field lets the learner attach his reasoning to ANY answer; it reaches you only when non-empty. " +
			"No free-text answers — for non-graded questions use ask_user_question instead. " +
			optionLetterDescription + " ")
	if types {
		b.WriteString("Every call declares `type` — the question's role in the teaching cycle; the field's own description says when each kind fires. ")
	}
	if nodeID {
		b.WriteString("Set `nodeId` (required) to the plan node this question is about — validated at call time against the session's plan map. For off-map checks use ask_user_question. ")
	}
	b.WriteString("\nExample arguments — copy the escaping exactly: inside JSON strings a LaTeX backslash is \\\\ and a newline is \\n.\n```json\n")
	if nodeID {
		b.WriteString(teachQuizExampleJSON())
	} else {
		b.WriteString(QuizExampleJSON())
	}
	b.WriteString("\n```")
	if nodeID {
		b.WriteString(" The example's nodeId is illustrative — copy an exact id from this session's plan_init.")
	}
	return b.String()
}

func explainDescription(name string, nodeID bool) string {
	out := "Ask the learner to EXPLAIN something in his own words — a graded check with NO options: he types a free-text " +
		"answer. Unlike ask_user_question (no right answer), " +
		name +
		" always has one. THE COMMITMENT RULE: " +
		"correctAnswer is the FULL correct answer in your own words, reasoning included, COMMITTED before he ever " +
		"sees the question. When his answer returns, grade it strictly against the commitment — never revise it " +
		"after seeing his words. He sees the committed answer on submit. "
	if nodeID {
		out += "Set `nodeId` (required) to the plan node this question is about — validated at call time against the session's plan map. "
	}
	return out
}

const askUserQuestionDescription = "Ask the learner a single question. NOT graded — there is no correct answer. " +
	"Use when requirements are ambiguous, preferences are needed, a decision would materially affect the lesson, " +
	"or you need an open-ended response. " + optionLetterDescription

const probeDoneDescription = "Conclude the probing phase and hand off to the teaching phase. Call this ONCE, when the learner's " +
	"goal is clear and the evidence about their understanding is sufficient to choose a starting point and " +
	"plan a path. A topic request alone isn't that evidence. The input IS the learner assessment: for the " +
	"strands the lesson depends on, report what the learner can reason from, how they connect the ideas, " +
	"where their reasoning ran out, and what still needs checking. Report bounds supported by the evidence; " +
	"don't force a miss once the learner has demonstrated what the lesson needs. The assessment streams to the learner live and " +
	"becomes the handoff artifact the teacher plans from. Refused while a question is still open, and after " +
	"the probe is already concluded. Calling it cleanly ends your turn immediately and hands off to the teaching phase — do not send a duplicate closing summary."

const planInitDescription = "Write or REWRITE this session's plan map — the dependency graph the learner follows live in the plan window. " +
	"Call once right after the probe concludes, to present the map; re-call whenever the map is wrong (the new block replaces the old tree). " +
	"A mermaid graph block (any direction): one node per line (`slug[Short Title]` — slugs are permanent lowercase ids: a-z, 0-9, hyphens/underscores), " +
	"`-->` edges meaning 'from must be understood before to' (chains fine). 5–15 nodes: a map, not a syllabus — one reasoning step per node, compress. " +
	"Every check you fire names the node it assesses via `nodeId`; where the lesson stands derives from those tags."

const problemDescription = "Pose one practice problem. Ends the turn — the learner works in the thinking field; their thinking " +
	"traces and answer commits arrive back as labeled messages. The modelSolution rides this call's " +
	"arguments and stays hidden from the learner until you conclude (conclude shows it verbatim — the " +
	"reveal needs no new field). Only one problem may be active — conclude it before posing the next."

const concludeDescription = "Conclude the active problem: records the outcome + verdict, reveals the committed solution, and frees " +
	"the learner's composer. After the result, say your closing words about the learner's work if useful, then " +
	"END YOUR TURN — no further tool calls. The next problem is NEVER posed here: it waits for the learner's " +
	"explicit go-ahead (a *Next problem* message, or their own words asking for the next one). Between problems, " +
	"answer their questions about the concluded one. Nothing may conclude unless a problem is active."
