# LearnHarness

An agent harness for learning: adaptive teaching, practice, and a persistent knowledge graph.

## Language

### Sessions and turns

**Session**:
A durable conversation between the learner and LearnHarness, either a **Teaching Session** or a **Practice Session**, persisted as an app-private JSON record.
_Avoid_: chat (when the durable record is meant), thread

**Teaching Session**:
A **Session** whose goal is understanding a topic: the **Prober** locates where the learner's understanding ends, the **Plan** maps the path to the goal, and the **Teacher** explains and checks each step.
_Avoid_: lesson (for the whole conversation), course

**Practice Session**:
A **Session** that poses varied problems from selected material or the **Knowledge Graph**, revealing each reference solution only after the learner concludes the problem.
_Avoid_: exercise session, problem set

**Turn**:
One execution of an agent from a learner input, or resumed work, until the agent settles; a turn may make several model calls and run tools. At most one Turn is active app-wide, and an interrupted Turn is settled as retryable on the next launch.
_Avoid_: message, request, round

### Roles and phases

**Prober**:
The agent role that measures where the learner's understanding ends by posing graded questions before teaching begins.
_Avoid_: assessor, tester

**Probe**:
The diagnostic phase run by the **Prober** to find the learner's starting point for a **Plan**.
_Avoid_: pre-test, assessment

**Plan**:
The dependency map from the learner's measured starting point to the goal; each node names a reasoning step to build.
_Avoid_: syllabus, outline, curriculum

**Teacher**:
The agent role that teaches each **Plan** node through explanations and checks.
_Avoid_: tutor, instructor

**Teaching**:
The phase in which the **Teacher** explains a **Plan** node and checks that the learner's understanding holds.
_Avoid_: lecture, explanation phase

**Practitioner**:
The agent role that poses and concludes problems in a **Practice Session**.
_Avoid_: trainer, examiner

**Practice**:
The phase in which the **Practitioner** poses a problem, the learner works it out, and the reference solution is revealed after the learner concludes.
_Avoid_: quiz (for the practice cycle), drill

### Learner interaction

**Question**:
A prompt posed by an agent and answered by the learner; graded questions have a committed correct answer, while an ungraded question collects a preference or open response.
_Avoid_: item, prompt

**Confidence**:
The learner's stated probability that a chosen answer is correct, captured with a graded choice question.
_Avoid_: score, rating

**Thinking**:
The learner's own reasoning attached to an answer or a piece of teaching prose.
_Avoid_: note, scratchpad

**Attachment**:
A local file or ZIP archive the learner brings into a **Session** for the agent to read; imported into app-private storage and exposed to the agent through read-only file tools over the Session's referenced files.
_Avoid_: upload, path

### Context and memory

**Compaction**:
The reduction of a long **Session**'s model context by replacing older history with a summary while keeping the full record.
_Avoid_: truncation, pruning

**Knowledge Graph**:
The persistent record of propositions and reasoning chains accumulated across **Sessions**, with provenance links back to their sources.
_Avoid_: concept map, notes graph
