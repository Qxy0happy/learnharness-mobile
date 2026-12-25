import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { beforeEach, describe, expect, it } from "vitest";
import { page } from "vitest/browser";
import type { Attachment, QuestionCard, TranscriptEntry } from "../bridge/types";
import { createSessionBridge, makeSession, renderSession } from "./testUtils";

declare global {
  interface PromiseConstructor {
    withResolvers<T>(): {
      promise: Promise<T>;
      resolve: (value: T | PromiseLike<T>) => void;
      reject: (reason?: unknown) => void;
    };
  }
}

function attachment(overrides: Partial<Attachment> = {}): Attachment {
  return {
    id: "att-1",
    displayName: "notes.txt",
    relPath: "notes.txt",
    kind: "text",
    readable: true,
    bytes: 128,
    ...overrides,
  };
}

function pendingQuiz(overrides: Partial<QuestionCard> = {}): QuestionCard {
  return {
    toolCallId: "call-q1",
    messageId: "msg-q1",
    occurrenceKey: "occ-q1",
    tool: "quiz",
    kind: "quiz",
    questionType: "predict",
    question: "What is $2 + 2$?",
    context: "Pick the correct result.",
    mode: "single-select",
    multiSelect: false,
    options: [
      { label: "Three", value: "3" },
      { label: "Four", value: "4" },
      { label: "Five", value: "5" },
      { label: "Six", value: "6" },
    ],
    pending: true,
    revealRequired: false,
    ...overrides,
  };
}

beforeEach(() => {
  window.sessionStorage.clear();
});

describe("Session page transcript", () => {
  it("renders learner literals, Markdown/math, inline Plan, Compaction, attachments and skips raw tools", async () => {
    const session = createSessionBridge({
      snapshot: {
        revision: 3,
        transcript: [
          {
            id: "l1",
            kind: "learner_message",
            text: "Explain **energies** literally please",
            attachments: [
              attachment({ id: "a1", displayName: "notes.txt", kind: "text", readable: true }),
              attachment({
                id: "a2",
                displayName: "paper.pdf",
                kind: "pdf",
                readable: false,
                bytes: 4096,
              }),
              attachment({
                id: "a3",
                displayName: "slides.pptx",
                kind: "other",
                readable: false,
              }),
            ],
          },
          {
            id: "comp1",
            kind: "compaction",
            compaction: {
              summary: "Earlier work covered **limits**.",
              tokensBefore: 1200,
              at: new Date().toISOString(),
            },
          },
          {
            id: "a1",
            kind: "assistant_text",
            text: [
              "Energy follows $E = mc^2$.",
              "",
              "| Step | Value |",
              "| --- | --- |",
              "| One | 1 |",
              "",
              "See [Docs](https://example.com/docs) and `inline`.",
              "",
              "- Bullet one",
              "",
              "```ts",
              "const x = 1;",
              "```",
              "",
              "**Bold** and ![remote](https://example.com/pic.png)",
            ].join("\n"),
            status: "complete",
          },
          {
            id: "plan-old",
            kind: "plan",
            plan: {
              version: 1,
              nodes: [{ id: "old", title: "Old step that was replaced" }],
              edges: [],
            },
          },
          {
            id: "plan-new",
            kind: "plan",
            plan: {
              version: 2,
              nodes: [
                { id: "a", title: "Step A", summary: "Start here" },
                { id: "b", title: "Step B" },
              ],
              edges: [{ from: "a", to: "b" }],
            },
          },
          {
            id: "tool-1",
            kind: "tool_call",
            text: "internal raw tool payload that must never render",
          },
        ],
      },
    });
    renderSession(session);

    expect(await screen.findByRole("heading", { name: "Calculus Session" })).toBeInTheDocument();

    const learner = screen.getByTestId("learner-message");
    const learnerText = learner.textContent ?? "";
    expect(learnerText).toContain("Explain **energies** literally please");
    expect(learner.querySelectorAll("strong").length).toBe(0);
    expect(learnerText).toContain("notes.txt");
    expect(learnerText).toContain("Text");
    expect(learnerText).toContain("Readable");
    expect(learnerText).toContain("paper.pdf");
    expect(learnerText).toContain("PDF");
    expect(learnerText.match(/Not readable/g) ?? []).toHaveLength(2);
    expect(learnerText).toContain("slides.pptx");
    expect(learnerText).toContain("Unsupported");

    const assistant = screen.getByTestId("assistant-entry");
    const assistantText = assistant.textContent ?? "";
    expect(assistant.querySelector(".katex") !== null).toBe(true);
    expect(assistant.querySelectorAll("table").length).toBeGreaterThan(0);
    expect(assistant.querySelector('a[href="https://example.com/docs"]') !== null).toBe(true);
    expect(assistant.querySelector("ul li")?.textContent).toContain("Bullet one");
    expect(assistantText).toContain("const x = 1;");
    expect(assistantText).toContain("Bold");
    expect(assistantText).not.toContain("**Bold**");
    expect(document.querySelector('img[src*="example.com/pic.png"]')).toBeNull();

    expect(screen.queryByText(/internal raw tool payload/)).not.toBeInTheDocument();

    const planCards = screen.getAllByTestId("plan-card");
    expect(planCards).toHaveLength(1);
    const planText = planCards[0]!.textContent ?? "";
    expect(planText).toContain("Plan");
    expect(planText).toContain("Step A");
    expect(planText).toContain("Step B");
    expect(planText).toContain("Depends on: Step A");
    expect(planText).toContain("Step A → Step B");
    expect(planText).not.toContain("Old step");

    const compaction = screen.getByTestId("compaction-notice");
    expect(compaction.textContent).toContain("Compaction");
    expect(document.body.textContent).not.toContain("Earlier work covered");
    fireEvent.click(within(compaction).getByRole("button", { name: "Show summary" }));
    await waitFor(() => expect(document.body.textContent).toContain("Earlier work covered"));
    fireEvent.click(within(compaction).getByRole("button", { name: "Hide summary" }));
    await waitFor(() => expect(document.body.textContent).not.toContain("Earlier work covered"));
  });

  it("keeps reading Thinking before its answered Question card and renders statuses for failed turns", async () => {
    const reading: TranscriptEntry = {
      id: "rt1",
      kind: "reading_thinking",
      text: "I expect energy to grow with mass.",
    };
    const answered: QuestionCard = {
      ...pendingQuiz(),
      pending: false,
      answer: {
        selectedValues: ["4"],
        selected: [{ label: "Four", value: "4", index: 2 }],
        options: [
          { label: "Three", value: "3", index: 1 },
          { label: "Four", value: "4", index: 2 },
          { label: "Five", value: "5", index: 3 },
          { label: "Six", value: "6", index: 4 },
        ],
        dontKnow: false,
        confidence: 70,
        correct: true,
        thinking: "Because two plus two is four.",
        answeredAt: new Date().toISOString(),
      },
      explanation: "Addition combines quantities.",
      correctValues: ["4"],
    };
    const session = createSessionBridge({
      snapshot: {
        transcript: [
          { id: "l1", kind: "learner_message", text: "I am ready." },
          reading,
          { id: "q1", kind: "question", question: answered },
          {
            id: "a-fail",
            kind: "assistant_text",
            text: "Partial answer before failure",
            status: "failed",
            error: { code: "provider_error", message: "The model provider refused this request." },
          },
        ],
        canRetry: true,
      },
    });
    renderSession(session);

    const readingEntry = await screen.findByTestId("reading-thinking-entry");
    expect(readingEntry).toHaveTextContent("Your thinking");
    expect(readingEntry).toHaveTextContent("I expect energy to grow with mass.");
    const answeredCard = screen.getByTestId("answered-question");
    expect(answeredCard).toHaveTextContent("Correct");
    expect(answeredCard).toHaveTextContent("Because two plus two is four.");
    expect(answeredCard).toHaveTextContent("Confidence");
    expect(answeredCard).toHaveTextContent("70%");
    expect(
      answeredCard.compareDocumentPosition(readingEntry) & Node.DOCUMENT_POSITION_PRECEDING,
    ).toBeTruthy();
    expect(screen.queryByText("Addition combines quantities.")).not.toBeInTheDocument();
    fireEvent.click(within(answeredCard).getByRole("button", { name: "Why" }));
    expect(await screen.findByText("Addition combines quantities.")).toBeInTheDocument();

    const failed = screen.getByTestId("assistant-entry");
    expect(failed).toHaveTextContent("Failed");
    expect(failed).toHaveTextContent("Partial answer before failure");
    expect(failed).toHaveTextContent("The model provider refused this request.");
    expect(screen.getByRole("button", { name: "Retry" })).toBeInTheDocument();
  });
});

describe("Session live runtime", () => {
  it("streams assistant_text as replacement text and stops via the in-app Stop control", async () => {
    const session = createSessionBridge({
      snapshot: {
        revision: 1,
        transcript: [{ id: "l1", kind: "learner_message", text: "Teach me energy." }],
      },
    });
    const { user } = renderSession(session);
    await screen.findByText("Teach me energy.");

    session.emit({ revision: 2, type: "turn_started", turnId: "t1" });
    expect(await screen.findByRole("button", { name: "Stop" })).toBeInTheDocument();

    session.emit({ revision: 3, type: "assistant_text", turnId: "t1", text: "First draft" });
    const streaming = await screen.findByTestId("streaming-assistant");
    expect(within(streaming).getByText("First draft")).toBeInTheDocument();

    session.emit({
      revision: 4,
      type: "assistant_text",
      turnId: "t1",
      text: "Second **draft**",
    });
    await waitFor(() =>
      expect(
        within(screen.getByTestId("streaming-assistant")).queryByText("First draft"),
      ).toBeNull(),
    );
    expect(
      within(screen.getByTestId("streaming-assistant")).getByText("draft"),
    ).toBeInTheDocument();
    expect(screen.queryByText(/First draftSecond/)).not.toBeInTheDocument();

    session.handle("stopActiveTurn", () => {
      const current = session.snapshot();
      session.replace({
        ...current,
        revision: 5,
        activeTurn: null,
        session: { ...current.session, busy: false },
        transcript: [
          ...(current.transcript ?? []),
          {
            id: "a2",
            kind: "assistant_text",
            text: "Second **draft**",
            status: "cancelled",
          },
        ],
      });
      return true;
    });

    await user.click(screen.getByRole("button", { name: "Stop" }));
    expect(session.bridge.calls.filter((call) => call.method === "stopActiveTurn")).toHaveLength(1);
    await waitFor(() =>
      expect(screen.getByTestId("assistant-entry")).toHaveTextContent("Cancelled"),
    );
    expect(screen.getByTestId("assistant-entry")).toHaveTextContent("Second");
    expect(screen.queryByTestId("streaming-assistant")).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Stop" })).not.toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Send" })).toBeInTheDocument();
  });

  it("stops the displayed Turn when the notification Stop event fires", async () => {
    const session = createSessionBridge({
      snapshot: {
        revision: 7,
        session: makeSession({ busy: true }),
        activeTurn: {
          turnId: "t9",
          sessionId: "s1",
          status: "running",
          streamingText: "Partial notification output",
          startedAt: new Date().toISOString(),
        },
        transcript: [{ id: "l1", kind: "learner_message", text: "Start" }],
      },
    });
    renderSession(session);
    expect(await screen.findByText("Partial notification output")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Stop" })).toBeInTheDocument();

    session.handle("stopActiveTurn", () => {
      const current = session.snapshot();
      session.replace({
        ...current,
        revision: 8,
        activeTurn: null,
        session: { ...current.session, busy: false },
        transcript: [
          ...(current.transcript ?? []),
          {
            id: "a9",
            kind: "assistant_text",
            text: "Partial notification output",
            status: "cancelled",
          },
        ],
      });
      return true;
    });

    session.emitStop();
    await waitFor(() =>
      expect(session.bridge.calls.filter((call) => call.method === "stopActiveTurn")).toHaveLength(
        1,
      ),
    );
    await waitFor(() =>
      expect(screen.getByTestId("assistant-entry")).toHaveTextContent("Cancelled"),
    );
    expect(screen.getByTestId("assistant-entry")).toHaveTextContent("Partial notification output");
  });

  it("shows failed partial output with Retry and retries the Turn", async () => {
    const session = createSessionBridge({
      snapshot: {
        revision: 2,
        transcript: [
          { id: "l1", kind: "learner_message", text: "Explain it." },
          {
            id: "a1",
            kind: "assistant_text",
            text: "Partial failed **answer**",
            status: "failed",
            error: { code: "provider_error", message: "The provider returned an error." },
          },
        ],
        canRetry: true,
      },
    });
    const { user } = renderSession(session);
    expect(await screen.findByTestId("assistant-entry")).toHaveTextContent("Failed");
    expect(screen.getByTestId("assistant-error")).toHaveTextContent(
      "The provider returned an error.",
    );

    session.handle("retryTurn", (id: string) => {
      expect(id).toBe("s1");
      const current = session.snapshot();
      session.replace({
        ...current,
        revision: 3,
        canRetry: false,
        session: { ...current.session, busy: true },
        activeTurn: {
          turnId: "t2",
          sessionId: "s1",
          status: "running",
          streamingText: "Retrying the answer",
          startedAt: new Date().toISOString(),
        },
      });
      return session.snapshot();
    });

    await user.click(screen.getByRole("button", { name: "Retry" }));
    await waitFor(() =>
      expect(session.bridge.calls.filter((call) => call.method === "retryTurn")).toHaveLength(1),
    );
    expect(await screen.findByText("Retrying the answer")).toBeInTheDocument();
    expect(screen.getByTestId("assistant-entry")).toHaveTextContent("Partial failed");
    expect(screen.queryByRole("button", { name: "Retry" })).not.toBeInTheDocument();
  });

  it("reloads the snapshot on revision gaps and ignores stale or foreign-session events", async () => {
    const session = createSessionBridge({
      snapshot: {
        revision: 2,
        transcript: [{ id: "l1", kind: "learner_message", text: "Hello" }],
      },
    });
    renderSession(session);
    await screen.findByText("Hello");
    expect(
      session.bridge.calls.filter((call) => call.method === "getSessionSnapshot"),
    ).toHaveLength(1);

    session.replace((current) => ({
      ...current,
      revision: 4,
      transcript: [
        ...(current.transcript ?? []),
        { id: "a4", kind: "assistant_text", text: "Resynced **answer**", status: "complete" },
      ],
    }));
    session.emit({ revision: 4, type: "assistant_text", turnId: "t1", text: "missed delta" });
    expect(await screen.findByText(/Resynced/)).toBeInTheDocument();
    expect(screen.queryByText("missed delta")).not.toBeInTheDocument();
    await waitFor(() =>
      expect(
        session.bridge.calls.filter((call) => call.method === "getSessionSnapshot"),
      ).toHaveLength(2),
    );

    session.emit({
      revision: 5,
      type: "assistant_text",
      text: "foreign session text",
      sessionId: "other-session",
    });
    expect(screen.queryByText("foreign session text")).not.toBeInTheDocument();

    session.emit({ revision: 4, type: "assistant_text", text: "duplicate old" });
    expect(screen.queryByText("duplicate old")).not.toBeInTheDocument();

    session.emit({ revision: 5, type: "turn_started", turnId: "t2" });
    expect(await screen.findByRole("button", { name: "Stop" })).toBeInTheDocument();
  });

  it("reloads on state_changed, turn_settled, visibilitychange and reconnect", async () => {
    const session = createSessionBridge({
      snapshot: { revision: 1, transcript: [{ id: "l1", kind: "learner_message", text: "Start" }] },
    });
    renderSession(session);
    await screen.findByText("Start");

    session.replace((current) => ({
      ...current,
      revision: 2,
      transcript: [
        ...(current.transcript ?? []),
        { id: "a2", kind: "assistant_text", text: "State change result" },
      ],
    }));
    session.emit({ revision: 2, type: "state_changed" });
    expect(await screen.findByText("State change result")).toBeInTheDocument();

    session.replace((current) => ({
      ...current,
      revision: 3,
      transcript: [
        ...(current.transcript ?? []),
        { id: "a3", kind: "assistant_text", text: "Settled result" },
      ],
    }));
    session.emit({ revision: 3, type: "turn_settled", status: "completed" });
    expect(await screen.findByText("Settled result")).toBeInTheDocument();

    Object.defineProperty(document, "visibilityState", {
      configurable: true,
      get: () => "visible",
    });
    session.replace((current) => ({
      ...current,
      revision: 4,
      transcript: [
        ...(current.transcript ?? []),
        { id: "a4", kind: "assistant_text", text: "Foreground result" },
      ],
    }));
    document.dispatchEvent(new Event("visibilitychange"));
    expect(await screen.findByText("Foreground result")).toBeInTheDocument();

    session.replace((current) => ({
      ...current,
      revision: 5,
      transcript: [
        ...(current.transcript ?? []),
        { id: "a5", kind: "assistant_text", text: "Reconnect result" },
      ],
    }));
    window.dispatchEvent(new Event("online"));
    expect(await screen.findByText("Reconnect result")).toBeInTheDocument();
    expect(
      session.bridge.calls.filter((call) => call.method === "getSessionSnapshot").length,
    ).toBeGreaterThanOrEqual(5);
  });

  it("repairs incomplete Markdown only while streaming and labels interrupted turns", async () => {
    const session = createSessionBridge({ snapshot: { revision: 1, transcript: [] } });
    renderSession(session);
    await screen.findByRole("heading", { name: "Calculus Session" });
    session.emit({ revision: 2, type: "turn_started", turnId: "t1" });
    session.emit({ revision: 3, type: "assistant_text", turnId: "t1", text: "Unclosed **bol" });
    const streaming = await screen.findByTestId("streaming-assistant");
    await waitFor(() =>
      expect(streaming.querySelector('[data-streamdown="strong"]')?.textContent).toBe("bol"),
    );

    session.replace((current) => ({
      ...current,
      revision: 4,
      activeTurn: null,
      session: { ...current.session, busy: false },
      transcript: [
        ...(current.transcript ?? []),
        { id: "a1", kind: "assistant_text", text: "Unclosed **bol", status: "interrupted" },
      ],
    }));
    session.emit({ revision: 4, type: "turn_settled", status: "interrupted" });
    const settled = await screen.findByTestId("assistant-entry");
    expect(settled.textContent).toContain("Interrupted");
    expect(settled.querySelector('[data-streamdown="strong"]')).toBeNull();
    expect(settled.textContent).toContain("**bol");
  });
});

describe("Practice flow", () => {
  it("submits Thinking without ending the problem, concludes with an outcome, reveals the solution and requests Next explicitly", async () => {
    const problem = {
      problemCallId: "p1",
      statement: "Solve $x^2 = 4$.",
      concluded: false,
      modelSolution: "x = ±2",
    };
    const session = createSessionBridge({
      session: { kind: "practice" },
      snapshot: {
        revision: 1,
        practice: { activeProblemCallId: "p1", paused: false },
        transcript: [
          { id: "l1", kind: "learner_message", text: "Practice quadratics." },
          { id: "prob1", kind: "practice_problem", practice: problem },
        ],
      },
    });
    const { user } = renderSession(session);
    const card = await screen.findByTestId("practice-problem");
    expect(card).toHaveTextContent("Problem");
    expect(card.querySelector(".katex")).not.toBeNull();
    expect(card).not.toHaveTextContent("Model solution");
    expect(screen.queryByText("x = ±2")).not.toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Conclude" })).toBeInTheDocument();

    session.handle(
      "submitPracticeThinking",
      (request: { sessionId: string; text: string; problemCallId?: string }) => {
        expect(request).toEqual({
          sessionId: "s1",
          text: "I will take square roots.",
          problemCallId: "p1",
        });
        const current = session.snapshot();
        session.replace({
          ...current,
          revision: 2,
          transcript: [
            ...(current.transcript ?? []),
            {
              id: "pt1",
              kind: "practice_thinking",
              text: request.text,
            },
          ],
        });
        return session.snapshot();
      },
    );

    const thinking = within(card).getByLabelText("Your thinking");
    await user.type(thinking, "I will take square roots.");
    await user.click(within(card).getByRole("button", { name: "Submit thinking" }));
    await waitFor(() =>
      expect(
        session.bridge.calls.filter((c) => c.method === "submitPracticeThinking"),
      ).toHaveLength(1),
    );
    expect(session.bridge.calls.some((c) => c.method === "concludePracticeProblem")).toBe(false);
    const thinkingEntry = await screen.findByTestId("practice-thinking-entry");
    expect(thinkingEntry).toHaveTextContent("Your thinking");
    expect(thinkingEntry).toHaveTextContent("I will take square roots.");
    expect(screen.getByTestId("practice-problem")).toHaveAttribute("data-concluded", "false");
    expect(screen.queryByText("x = ±2")).not.toBeInTheDocument();

    await user.click(screen.getByRole("button", { name: "Conclude" }));
    const outcomeGroup = await screen.findByRole("group", { name: "Choose an outcome" });
    expect(
      within(outcomeGroup).getByRole("button", { name: "Solved with hints" }),
    ).toBeInTheDocument();
    expect(within(outcomeGroup).getByRole("button", { name: "Moved on" })).toBeInTheDocument();
    expect(within(outcomeGroup).getByRole("button", { name: "Surrendered" })).toBeInTheDocument();

    session.handle("concludePracticeProblem", (request: { sessionId: string; outcome: string }) => {
      expect(request).toEqual({ sessionId: "s1", outcome: "solved" });
      const current = session.snapshot();
      session.replace({
        ...current,
        revision: 3,
        practice: { activeProblemCallId: undefined, paused: true },
        nextPracticeAvailable: true,
        transcript: current.transcript!.map((entry) =>
          entry.kind === "practice_problem"
            ? {
                ...entry,
                practice: {
                  ...problem,
                  concluded: true,
                  outcome: "solved",
                  modelSolution: "x = ±2",
                },
              }
            : entry,
        ),
      });
      return session.snapshot();
    });

    await user.click(within(outcomeGroup).getByRole("button", { name: "Solved" }));
    await waitFor(() =>
      expect(
        session.bridge.calls.filter((c) => c.method === "concludePracticeProblem"),
      ).toHaveLength(1),
    );
    const concluded = await screen.findByTestId("practice-problem");
    expect(concluded).toHaveAttribute("data-concluded", "true");
    expect(concluded).toHaveTextContent("Solved");
    expect(concluded).toHaveTextContent("Model solution");
    expect(concluded).toHaveTextContent("x = ±2");
    expect(within(concluded).queryByLabelText("Your thinking")).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Conclude" })).not.toBeInTheDocument();

    const nextButton = await screen.findByRole("button", { name: "Next problem" });
    expect(session.bridge.calls.some((c) => c.method === "requestNextPracticeProblem")).toBe(false);

    session.handle("requestNextPracticeProblem", (sessionId: string) => {
      expect(sessionId).toBe("s1");
      const current = session.snapshot();
      session.replace({
        ...current,
        revision: 4,
        nextPracticeAvailable: false,
        practice: { activeProblemCallId: "p2", paused: false },
        transcript: [
          ...(current.transcript ?? []),
          {
            id: "prob2",
            kind: "practice_problem",
            practice: {
              problemCallId: "p2",
              statement: "Solve $x^2 = 9$.",
              concluded: false,
              modelSolution: "x = ±3",
            },
          },
        ],
      });
      return session.snapshot();
    });

    await user.click(nextButton);
    await waitFor(() =>
      expect(
        session.bridge.calls.filter((c) => c.method === "requestNextPracticeProblem"),
      ).toHaveLength(1),
    );
    const cards = await screen.findAllByTestId("practice-problem");
    expect(cards).toHaveLength(2);
    expect(cards[0]).toHaveTextContent("Model solution");
    expect(cards[1]).toHaveTextContent("Solve");
    expect(screen.queryByText("x = ±3")).not.toBeInTheDocument();
  });

  it("renders model-called concluded cards from the snapshot", async () => {
    const session = createSessionBridge({
      session: { kind: "practice" },
      snapshot: {
        practice: { paused: true },
        transcript: [
          {
            id: "prob-model",
            kind: "practice_problem",
            practice: {
              problemCallId: "pm",
              statement: "Integrate $x$.",
              concluded: true,
              outcome: "solvedWithHints",
              modelSolution: "$x^2 / 2 + C$",
            },
          },
        ],
      },
    });
    renderSession(session);
    const card = await screen.findByTestId("practice-problem");
    expect(card).toHaveTextContent("Solved with hints");
    expect(card).toHaveTextContent("Model solution");
    expect(card.querySelector(".katex")).not.toBeNull();
    expect(within(card).queryByRole("button", { name: "Submit thinking" })).not.toBeInTheDocument();
  });

  it("keeps practice Thinking errors inline and preserves the thinking draft", async () => {
    const active = createSessionBridge({
      session: { kind: "practice" },
      snapshot: {
        practice: { activeProblemCallId: "p1", paused: false },
        transcript: [
          {
            id: "prob1",
            kind: "practice_problem",
            practice: {
              problemCallId: "p1",
              statement: "Problem",
              concluded: false,
              modelSolution: "hidden",
            },
          },
        ],
      },
    });
    active.handle("submitPracticeThinking", () => {
      throw { code: "busy", message: "A Turn is already running." };
    });
    const { user } = renderSession(active);
    const activeCard = await screen.findByTestId("practice-problem");
    await user.type(within(activeCard).getByLabelText("Your thinking"), "my try");
    await user.click(within(activeCard).getByRole("button", { name: "Submit thinking" }));
    expect(await screen.findByRole("alert")).toHaveTextContent("A Turn is already running.");
    expect(within(activeCard).getByLabelText("Your thinking")).toHaveValue("my try");
  });
});

describe("Composer, drafts and attachments", () => {
  it("sends with Enter, inserts newlines with Shift+Enter, shows sending state and clears the draft", async () => {
    const session = createSessionBridge();
    const { user } = renderSession(session);
    const message = await screen.findByLabelText("Message");
    expect(screen.getByRole("button", { name: "Send" })).toBeDisabled();

    await user.type(message, "Line one");
    await user.keyboard("{Shift>}{Enter}{/Shift}");
    await user.type(message, "Line two");
    expect(message).toHaveValue("Line one\nLine two");

    const pending = Promise.withResolvers<void>();
    session.handle(
      "startTurn",
      (request: { sessionId: string; text: string; attachmentIds?: string[] }) => {
        expect(request).toEqual({ sessionId: "s1", text: "Line one\nLine two" });
        return pending.promise.then(() => session.snapshot());
      },
    );

    fireEvent.keyDown(message, { key: "Enter" });
    expect(await screen.findByRole("button", { name: "Sending…" })).toBeDisabled();
    fireEvent.keyDown(message, { key: "Enter" });
    expect(session.bridge.calls.filter((c) => c.method === "startTurn")).toHaveLength(1);
    pending.resolve();
    await waitFor(() => expect(screen.getByRole("button", { name: "Send" })).toBeInTheDocument());
    expect(screen.getByLabelText("Message")).toHaveValue("");
  });

  it("shows inline start errors and preserves the draft", async () => {
    const session = createSessionBridge();
    session.handle("startTurn", () => {
      throw { code: "not_ready", message: "Choose a model in Settings before starting a Turn." };
    });
    const { user } = renderSession(session);
    const message = await screen.findByLabelText("Message");
    await user.type(message, "Keep this draft");
    await user.click(screen.getByRole("button", { name: "Send" }));
    expect(await screen.findByRole("alert")).toHaveTextContent(
      "Choose a model in Settings before starting a Turn.",
    );
    expect(screen.getByLabelText("Message")).toHaveValue("Keep this draft");
  });

  it("lists attachment states, lets the learner select/reference them and allows empty selection", async () => {
    const attachments = [
      attachment({ id: "a1", displayName: "notes.txt", kind: "text", readable: true }),
      attachment({ id: "a2", displayName: "paper.pdf", kind: "pdf", readable: false }),
      attachment({ id: "a3", displayName: "slides.pptx", kind: "other", readable: false }),
    ];
    const session = createSessionBridge({ snapshot: { attachments } });
    const { user } = renderSession(session);
    const notes = await screen.findByRole("checkbox", { name: /notes\.txt.*Text.*Readable/ });
    const paper = screen.getByRole("checkbox", { name: /paper\.pdf.*PDF.*Not readable/ });
    const slides = screen.getByRole("checkbox", { name: /slides\.pptx.*Unsupported/ });
    expect(notes).not.toBeChecked();
    expect(paper).not.toBeChecked();
    expect(slides).not.toBeChecked();

    await user.click(notes);
    await user.click(paper);
    expect(notes).toBeChecked();
    expect(paper).toBeChecked();

    session.handle(
      "startTurn",
      (request: { sessionId: string; text: string; attachmentIds?: string[] }) => {
        expect(request).toEqual({
          sessionId: "s1",
          text: "Use these",
          attachmentIds: ["a1", "a2"],
        });
        return session.snapshot();
      },
    );
    await user.type(screen.getByLabelText("Message"), "Use these");
    await user.click(screen.getByRole("button", { name: "Send" }));
    await waitFor(() =>
      expect(session.bridge.calls.filter((c) => c.method === "startTurn")).toHaveLength(1),
    );
    await waitFor(() => expect(screen.getByLabelText("Message")).toHaveValue(""));
    expect(screen.getByRole("checkbox", { name: /notes\.txt/ })).not.toBeChecked();

    await user.click(screen.getByRole("checkbox", { name: /notes\.txt/ }));
    expect(screen.getByRole("checkbox", { name: /notes\.txt/ })).toBeChecked();
    await user.click(screen.getByRole("checkbox", { name: /notes\.txt/ }));
    expect(screen.getByRole("checkbox", { name: /notes\.txt/ })).not.toBeChecked();

    session.handle(
      "startTurn",
      (request: { sessionId: string; text: string; attachmentIds?: string[] }) => {
        expect(request.attachmentIds).toBeUndefined();
        return session.snapshot();
      },
    );
    await user.type(screen.getByLabelText("Message"), "No files");
    await user.click(screen.getByRole("button", { name: "Send" }));
    await waitFor(() =>
      expect(session.bridge.calls.filter((c) => c.method === "startTurn")).toHaveLength(2),
    );
  });

  it("picks attachments, shows per-source outcomes and refreshes the attachment list", async () => {
    const imported = attachment({
      id: "imp1",
      displayName: "imported.md",
      kind: "markdown",
      readable: true,
    });
    const session = createSessionBridge();
    session.handle("pickAttachments", (sessionId: string) => {
      expect(sessionId).toBe("s1");
      return {
        groups: [
          { source: "notes.txt", files: [imported] },
          {
            source: "course.zip",
            error: "course.zip is larger than the 100 MiB ZIP limit.",
          },
        ],
      };
    });
    session.handle("listAttachments", (sessionId: string) => {
      expect(sessionId).toBe("s1");
      return [imported];
    });
    const { user } = renderSession(session);
    await user.click(await screen.findByRole("button", { name: "Attach files" }));
    expect(await screen.findByText(/Imported 1 file from notes\.txt/)).toBeInTheDocument();
    expect(await screen.findByRole("alert")).toHaveTextContent(
      "course.zip is larger than the 100 MiB ZIP limit.",
    );
    expect(session.bridge.calls.some((c) => c.method === "pickAttachments")).toBe(true);
    expect(session.bridge.calls.filter((c) => c.method === "listAttachments")).toHaveLength(1);
    expect(
      await screen.findByRole("checkbox", { name: /imported\.md.*Text.*Readable/ }),
    ).toBeInTheDocument();
  });

  it("shows picker errors inline", async () => {
    const session = createSessionBridge();
    session.handle("pickAttachments", () => {
      throw { code: "storage_error", message: "Could not open the document picker." };
    });
    const { user } = renderSession(session);
    await user.click(await screen.findByRole("button", { name: "Attach files" }));
    expect(await screen.findByRole("alert")).toHaveTextContent(
      "Could not open the document picker.",
    );
  });

  it("preserves the draft and attachment selection across in-app navigation", async () => {
    const attachments = [attachment({ id: "a1", displayName: "notes.txt" })];
    const session = createSessionBridge({
      snapshot: {
        transcript: [{ id: "l1", kind: "learner_message", text: "Hello" }],
        attachments,
      },
    });
    const { user } = renderSession(session);
    await screen.findByText("Hello");
    await user.type(screen.getByLabelText("Message"), "Unsent draft");
    await user.click(screen.getByRole("checkbox", { name: /notes\.txt/ }));
    await user.click(screen.getByRole("button", { name: "Back" }));

    const list = await screen.findByRole("heading", { name: "Sessions" });
    expect(list).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: /^Calculus Session/ }));
    expect(await screen.findByLabelText("Message")).toHaveValue("Unsent draft");
    expect(screen.getByRole("checkbox", { name: /notes\.txt/ })).toBeChecked();
  });

  it("stops a displayed running Turn from the composer and shows Stop errors inline", async () => {
    const session = createSessionBridge({
      snapshot: {
        session: makeSession({ busy: true }),
        activeTurn: {
          turnId: "t1",
          sessionId: "s1",
          status: "running",
          streamingText: "Working",
          startedAt: new Date().toISOString(),
        },
      },
    });
    session.handle("stopActiveTurn", () => {
      throw { code: "busy", message: "Could not stop the Turn." };
    });
    const { user } = renderSession(session);
    expect(await screen.findByRole("button", { name: "Stop" })).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Stop" }));
    expect(await screen.findByRole("alert")).toHaveTextContent("Could not stop the Turn.");
  });
});

describe("Session page phone layout", () => {
  it("fits prose, math, Plan, Question cards, attachments and composer within a 360px viewport", async () => {
    await page.viewport(360, 800);
    try {
      const session = createSessionBridge({
        snapshot: {
          transcript: [
            {
              id: "l1",
              kind: "learner_message",
              text: "Averyveryverylongunbrokenwordwithoutanyspacesatallthatmustwrap",
              attachments: [
                attachment({
                  displayName: "averyveryverylongattachmentfilenamewithoutspaces.pdf",
                  kind: "pdf",
                  readable: true,
                }),
              ],
            },
            {
              id: "a1",
              kind: "assistant_text",
              text: [
                "Long prose with inline math $\\frac{a+b}{c+d} + \\sqrt{x^2+y^2}$ and averyverylongunbrokenwordwithoutspaces.",
                "",
                "| Very long header one | Another very long header |",
                "| --- | --- |",
                "| averyverylongunbrokencellvalue | value |",
                "",
                "- Bullet with averyverylongunbrokenwordthatmustwrapinside the card",
              ].join("\n"),
            },
            {
              id: "plan-1",
              kind: "plan",
              plan: {
                version: 3,
                nodes: [
                  {
                    id: "n1",
                    title: "Averyverylongplantitlewithoutspaces",
                    summary: "Short summary",
                  },
                  { id: "n2", title: "Second step" },
                ],
                edges: [{ from: "n1", to: "n2" }],
              },
            },
          ],
          pendingQuestions: [
            pendingQuiz({
              toolCallId: "call-layout",
              occurrenceKey: "occ-layout",
              question: "Which expression equals $\\frac{a}{b}$?",
              options: [
                { label: "Averyveryverylongoptionlabelwithoutspaces", value: "a" },
                { label: "Short", value: "b" },
              ],
            }),
          ],
          attachments: [
            attachment({
              id: "att-long",
              displayName: "averyveryverylongattachmentfilenamewithoutspaces.pdf",
              kind: "pdf",
            }),
          ],
        },
      });
      renderSession(session);
      await screen.findByTestId("pending-question");
      const width = window.innerWidth;
      const elements = document.querySelectorAll(
        "button, input, h1, h2, p, li, label, time, textarea",
      );
      for (const element of elements) {
        const rect = element.getBoundingClientRect();
        if (rect.width === 0 && rect.height === 0) continue;
        expect(rect.left, element.outerHTML.slice(0, 120)).toBeGreaterThanOrEqual(-0.5);
        expect(rect.right, element.outerHTML.slice(0, 120)).toBeLessThanOrEqual(width + 0.5);
      }
      expect(document.documentElement.scrollWidth).toBeLessThanOrEqual(width);
    } finally {
      await page.viewport(390, 844);
    }
  });
});
