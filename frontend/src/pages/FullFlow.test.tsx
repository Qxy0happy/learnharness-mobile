import { screen, waitFor, within } from "@testing-library/react";
import { beforeEach, describe, expect, it } from "vitest";
import type {
  AppBridge,
  QuestionAnswerRequest,
  SessionSummary,
  QuestionCard,
  SessionSnapshot,
  StartTurnRequest,
  TranscriptEntry,
} from "../bridge/types";
import { createFakeBridge, type FakeBridge } from "../test/fakeBridge";
import { renderApp } from "../test/render";

function makeSummary(overrides: Partial<SessionSummary> = {}): SessionSummary {
  const now = new Date().toISOString();
  return {
    id: "s-flow",
    title: "New Teaching Session",
    kind: "teach",
    createdAt: now,
    updatedAt: now,
    messageCount: 0,
    phase: "probe",
    pendingQuestion: false,
    pendingProblem: false,
    busy: false,
    compacting: false,
    ...overrides,
  };
}

function makeSnapshot(
  session: SessionSummary,
  overrides: Partial<SessionSnapshot> = {},
): SessionSnapshot {
  return {
    session,
    revision: 0,
    transcript: [],
    plan: null,
    pendingQuestions: [],
    practice: null,
    attachments: [],
    activeTurn: null,
    readiness: { ready: true },
    canRetry: false,
    nextPracticeAvailable: false,
    ...overrides,
  };
}

function sleep(ms: number): Promise<void> {
  const { promise, resolve } = Promise.withResolvers<void>();
  setTimeout(resolve, ms);
  return promise;
}

function snapshotCallCount(raw: FakeBridge): number {
  return raw.calls.filter((call) => call.method === "getSessionSnapshot").length;
}

function flowQuestionFields(): QuestionCard {
  return {
    toolCallId: "call_quiz",
    messageId: "msg_assistant",
    occurrenceKey: "occ-quiz",
    tool: "quiz",
    kind: "quiz",
    questionType: "check",
    question: "What is the derivative of $x^2$?",
    context: "Choose the correct derivative.",
    mode: "single-select",
    multiSelect: false,
    options: [
      { label: "2x", value: "2x" },
      { label: "x", value: "x" },
    ],
    nodeId: "derivatives",
    phase: "teach",
    revealRequired: true,
    pending: true,
    explanation: "Power rule: bring down the exponent.",
    correctValues: ["2x"],
  };
}

function answeredQuestionCard(): QuestionCard {
  const answeredAt = new Date().toISOString();
  return {
    ...flowQuestionFields(),
    pending: false,
    answer: {
      selectedValues: ["2x"],
      selected: [{ label: "2x", value: "2x", index: 1 }],
      options: [
        { label: "2x", value: "2x", index: 1 },
        { label: "x", value: "x", index: 2 },
      ],
      dontKnow: false,
      confidence: 50,
      correct: true,
      thinking: "Because the power rule.",
      answeredAt,
    },
  };
}

beforeEach(() => {
  window.sessionStorage.clear();
});

describe("Full cross-page Session flows", () => {
  it("creates a Session, configures Settings, starts a turn, streams, answers a question and settles the transcript", async () => {
    const raw = createFakeBridge();
    const emit = raw.emitSessionEvent;
    const events = {
      sessionId: "",
    };
    let current: SessionSnapshot | null = null;
    let flowStarted = false;
    const learnerText = "Teach me limits.";
    const streamedFull = "Checking what you know about limits.";

    async function startTurn(req: StartTurnRequest): Promise<SessionSnapshot> {
      raw.calls.push({ method: "startTurn", args: [req] });
      events.sessionId = req.sessionId;
      flowStarted = true;
      const baseSnapshot =
        current ??
        (await (async () => {
          const snap = await raw.getSessionSnapshot(req.sessionId);
          current = structuredClone(snap);
          return snap;
        })());
      const session: SessionSummary = {
        ...baseSnapshot.session,
        updatedAt: new Date().toISOString(),
        messageCount: 1,
        busy: true,
        pendingQuestion: false,
      };
      const started = makeSnapshot(session, {
        revision: 1,
        transcript: [{ id: "learner-1", kind: "learner_message", text: req.text }],
        activeTurn: {
          turnId: "turn-1",
          sessionId: req.sessionId,
          status: "running",
          streamingText: "",
          startedAt: new Date().toISOString(),
        },
        readiness: baseSnapshot.readiness,
      });
      current = started;

      void (async () => {
        await sleep(15);
        emit({
          sessionId: req.sessionId,
          revision: 2,
          type: "turn_started",
          turnId: "turn-1",
        });
        await sleep(15);
        emit({
          sessionId: req.sessionId,
          revision: 3,
          type: "assistant_text",
          turnId: "turn-1",
          text: "Checking what you",
        });
        await sleep(15);
        emit({
          sessionId: req.sessionId,
          revision: 4,
          type: "assistant_text",
          turnId: "turn-1",
          text: streamedFull,
        });
        await sleep(15);
        const settledSession: SessionSummary = {
          ...session,
          messageCount: 2,
          busy: false,
          pendingQuestion: true,
        };
        current = makeSnapshot(settledSession, {
          revision: 6,
          transcript: [
            { id: "learner-1", kind: "learner_message", text: req.text },
            {
              id: "assistant-1",
              kind: "assistant_text",
              text: streamedFull,
              status: "complete",
            },
          ],
          pendingQuestions: [flowQuestionFields()],
          readiness: baseSnapshot.readiness,
        });
        // Snapshot reloads on state_changed and already sees revision 6 when
        // the matching turn_settled event arrives.
        emit({ sessionId: req.sessionId, revision: 5, type: "state_changed" });
        await sleep(10);
        emit({
          sessionId: req.sessionId,
          revision: 6,
          type: "turn_settled",
          turnId: "turn-1",
          status: "completed",
        });
      })();
      return structuredClone(started);
    }

    async function submitQuestionAnswer(req: QuestionAnswerRequest): Promise<SessionSnapshot> {
      raw.calls.push({ method: "submitQuestionAnswer", args: [req] });
      const base = current!;
      const answered = answeredQuestionCard();
      const continued: SessionSnapshot = makeSnapshot(
        { ...base.session, busy: true, pendingQuestion: false, messageCount: 3 },
        {
          revision: 7,
          transcript: [
            ...(base.transcript ?? []),
            { id: "question-1", kind: "question", question: answered },
          ],
          pendingQuestions: [],
          activeTurn: {
            turnId: "turn-2",
            sessionId: req.sessionId,
            status: "running",
            streamingText: "",
            startedAt: new Date().toISOString(),
          },
          readiness: base.readiness,
        },
      );
      current = continued;

      void (async () => {
        await sleep(15);
        emit({
          sessionId: req.sessionId,
          revision: 8,
          type: "assistant_text",
          turnId: "turn-2",
          text: "Correct! The derivative is 2x.",
        });
        await sleep(15);
        const finalEntry: TranscriptEntry = {
          id: "assistant-2",
          kind: "assistant_text",
          text: "Correct! The derivative is 2x.",
          status: "complete",
        };
        current = makeSnapshot(
          { ...continued.session, busy: false, messageCount: 4, pendingQuestion: false },
          {
            revision: 9,
            transcript: [...(continued.transcript ?? []), finalEntry],
            pendingQuestions: [],
            activeTurn: null,
            readiness: base.readiness,
          },
        );
        emit({
          sessionId: req.sessionId,
          revision: 9,
          type: "turn_settled",
          turnId: "turn-2",
          status: "completed",
        });
      })();
      return structuredClone(continued);
    }

    const bridge: AppBridge = {
      ...raw,
      async createSession(kind) {
        const snap = await raw.createSession(kind);
        events.sessionId = snap.session.id;
        current = null;
        flowStarted = false;
        return snap;
      },
      async getSessionSnapshot(sessionId) {
        if (sessionId === events.sessionId && flowStarted && current) {
          raw.calls.push({ method: "getSessionSnapshot", args: [sessionId] });
          return structuredClone(current);
        }
        const snap = await raw.getSessionSnapshot(sessionId);
        if (sessionId === events.sessionId) current = structuredClone(snap);
        return snap;
      },
      async startTurn(req) {
        return startTurn(req);
      },
      async submitQuestionAnswer(req) {
        return submitQuestionAnswer(req);
      },
    };

    const { user } = renderApp(bridge);

    // List -> create Session -> back to list.
    await user.click(await screen.findByRole("button", { name: "Create Teaching Session" }));
    expect(
      await screen.findByRole("heading", { name: "New Teaching Session" }),
    ).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Back" }));
    expect(await screen.findByRole("heading", { name: "Sessions" })).toBeInTheDocument();

    // Settings -> provider, masked key, fetched model and readiness.
    await user.click(screen.getByRole("button", { name: "Settings" }));
    expect(await screen.findByRole("heading", { name: "Settings" })).toBeInTheDocument();
    await user.type(screen.getByLabelText("Base URL"), "https://llm.example.com/v1");
    await user.click(screen.getByRole("button", { name: "Save provider" }));
    expect(await screen.findByText("Provider saved.")).toBeInTheDocument();

    const keyInput = screen.getByLabelText("API key");
    await user.type(keyInput, "sk-flow-secret-1234");
    await user.click(screen.getByRole("button", { name: "Save API key" }));
    expect(await screen.findByText("Saved key: ••••••••1234")).toBeInTheDocument();
    expect(document.body.textContent).not.toContain("sk-flow-secret-1234");

    await user.click(screen.getByRole("button", { name: "Fetch models" }));
    await user.click(await screen.findByRole("radio", { name: /GPT-4o mini/ }));
    expect(screen.getByLabelText("Model ID")).toHaveValue("gpt-4o-mini");
    await user.click(screen.getByRole("button", { name: "Save default model" }));
    expect(
      await screen.findByText("Default model: gpt-4o-mini (OpenAI-compatible)"),
    ).toBeInTheDocument();
    expect(screen.getByRole("status", { name: "Readiness" })).toHaveTextContent(
      "Ready to start a Turn with OpenAI-compatible · gpt-4o-mini.",
    );
    await user.click(screen.getByRole("button", { name: "Back" }));
    expect(await screen.findByRole("heading", { name: "Sessions" })).toBeInTheDocument();

    // Open the Session and start a Turn.
    await user.click(screen.getByRole("button", { name: /^New Teaching Session/ }));
    expect(
      await screen.findByRole("heading", { name: "New Teaching Session" }),
    ).toBeInTheDocument();
    await user.type(screen.getByLabelText("Message"), learnerText);
    await user.click(screen.getByRole("button", { name: "Send" }));

    // Streaming assistant_text replaces the streaming slot.
    const streaming = await screen.findByTestId("streaming-assistant");
    await waitFor(() => expect(streaming).toHaveTextContent("Checking what you"));
    await waitFor(() => expect(streaming).toHaveTextContent(streamedFull));
    expect(streaming.textContent).not.toContain("Checking what youChecking");

    // Settled turn shows the pending question with hidden Why/correctness.
    const pending = await screen.findByTestId("pending-question");
    expect(screen.queryByTestId("streaming-assistant")).not.toBeInTheDocument();
    expect(document.body.textContent).not.toContain("Power rule: bring down the exponent.");
    expect(screen.queryByRole("button", { name: "Why" })).not.toBeInTheDocument();
    expect(screen.queryByText("Correct")).not.toBeInTheDocument();

    // Reveal gate, answer the quiz with Thinking, and submit.
    await user.click(within(pending).getByRole("button", { name: /Check your understanding/ }));
    const radios = within(pending).getAllByRole("radio");
    const correct = radios.find((element) => element.getAttribute("data-option-value") === "2x");
    expect(correct).toBeDefined();
    await user.click(correct!);
    await user.type(within(pending).getByLabelText("Your thinking"), "Because the power rule.");
    await user.click(screen.getByRole("button", { name: "Submit answer" }));

    const submitCall = raw.calls.find((call) => call.method === "submitQuestionAnswer");
    const submitted = submitCall?.args[0] as QuestionAnswerRequest;
    expect(submitted).toMatchObject({
      sessionId: events.sessionId,
      toolCallId: "call_quiz",
      selectedValues: ["2x"],
      thinking: "Because the power rule.",
      confidence: 50,
    });

    // Answer reveal and continuation settle to the final transcript.
    const answered = await screen.findByTestId("answered-question");
    expect(answered).toHaveTextContent("Correct");
    expect(answered).toHaveTextContent("Because the power rule.");
    expect(document.body.textContent).not.toContain("Power rule: bring down the exponent.");
    await user.click(within(answered).getByRole("button", { name: "Why" }));
    expect(await screen.findByText("Power rule: bring down the exponent.")).toBeInTheDocument();

    expect(
      await screen.findByText("Correct! The derivative is 2x.", {}, { timeout: 3000 }),
    ).toBeInTheDocument();
    expect(screen.queryByTestId("streaming-assistant")).not.toBeInTheDocument();
    expect(screen.queryByTestId("pending-question")).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Stop" })).not.toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Send" })).toBeInTheDocument();
    expect(screen.getByTestId("learner-message")).toHaveTextContent(learnerText);
    expect(snapshotCallCount(raw)).toBeGreaterThanOrEqual(3);

    const callMethods = raw.calls.map((call) => call.method);
    for (const method of [
      "createSession",
      "saveProviderConfig",
      "saveAPIKey",
      "fetchModels",
      "setDefaultModel",
      "startTurn",
      "submitQuestionAnswer",
    ] as const) {
      expect(callMethods).toContain(method);
    }
  });

  it("reloads on revision gaps and visibility, cancels a displayed turn via the notification Stop, and retries to settlement", async () => {
    const raw = createFakeBridge({ sessions: [makeSummary({ id: "s-stop", title: "Stop Flow" })] });
    const sessionId = "s-stop";
    let current: SessionSnapshot | null = null;
    let flowStarted = false;
    const learnerText = "Long practice turn.";
    const emit = raw.emitSessionEvent;

    function busySnapshot(
      revision: number,
      streamingText: string,
      transcript: TranscriptEntry[],
    ): SessionSnapshot {
      return makeSnapshot(
        { ...makeSummary({ id: sessionId, title: "Stop Flow" }), busy: true, messageCount: 1 },
        {
          revision,
          transcript,
          activeTurn: {
            turnId: "t-run",
            sessionId,
            status: "running",
            streamingText,
            startedAt: new Date().toISOString(),
          },
        },
      );
    }

    async function startTurn(req: StartTurnRequest): Promise<SessionSnapshot> {
      raw.calls.push({ method: "startTurn", args: [req] });
      flowStarted = true;
      const learnerEntry: TranscriptEntry = {
        id: "learner-1",
        kind: "learner_message",
        text: req.text,
      };
      current = busySnapshot(1, "", [learnerEntry]);
      void (async () => {
        await sleep(15);
        emit({
          sessionId,
          revision: 2,
          type: "turn_started",
          turnId: "t-run",
        });
        await sleep(15);
        emit({
          sessionId,
          revision: 3,
          type: "assistant_text",
          turnId: "t-run",
          text: "Partial output",
        });
      })();
      return structuredClone(current);
    }

    async function stopActiveTurn(): Promise<boolean> {
      raw.calls.push({ method: "stopActiveTurn", args: [] });
      const cancelledEntry: TranscriptEntry = {
        id: "assistant-cancelled",
        kind: "assistant_text",
        text: "Partial after visibility",
        status: "cancelled",
      };
      current = makeSnapshot(
        { ...makeSummary({ id: sessionId, title: "Stop Flow" }), messageCount: 2 },
        {
          revision: 7,
          transcript: [
            { id: "learner-1", kind: "learner_message", text: learnerText },
            cancelledEntry,
          ],
          canRetry: true,
        },
      );
      return true;
    }

    async function retryTurn(id: string): Promise<SessionSnapshot> {
      raw.calls.push({ method: "retryTurn", args: [id] });
      const base = current!;
      current = makeSnapshot(
        { ...base.session, busy: true, messageCount: base.session.messageCount },
        {
          revision: 8,
          transcript: base.transcript,
          activeTurn: {
            turnId: "t-retry",
            sessionId,
            status: "running",
            streamingText: "",
            startedAt: new Date().toISOString(),
          },
        },
      );
      void (async () => {
        await sleep(15);
        emit({
          sessionId,
          revision: 9,
          type: "assistant_text",
          turnId: "t-retry",
          text: "Retried answer.",
        });
        await sleep(15);
        current = makeSnapshot(
          { ...base.session, busy: false, messageCount: 3 },
          {
            revision: 10,
            transcript: [
              ...(base.transcript ?? []),
              {
                id: "assistant-retried",
                kind: "assistant_text",
                text: "Retried answer.",
                status: "complete",
              },
            ],
          },
        );
        emit({
          sessionId,
          revision: 10,
          type: "turn_settled",
          turnId: "t-retry",
          status: "completed",
        });
      })();
      return structuredClone(current);
    }

    const bridge: AppBridge = {
      ...raw,
      async getSessionSnapshot(id) {
        if (id === sessionId && flowStarted && current) {
          raw.calls.push({ method: "getSessionSnapshot", args: [id] });
          return structuredClone(current);
        }
        const snap = await raw.getSessionSnapshot(id);
        if (id === sessionId) current = structuredClone(snap);
        return snap;
      },
      async startTurn(req) {
        return startTurn(req);
      },
      async stopActiveTurn() {
        return stopActiveTurn();
      },
      async retryTurn(id) {
        return retryTurn(id);
      },
    };

    const { user } = renderApp(bridge);
    await user.click(await screen.findByRole("button", { name: /^Stop Flow/ }));
    expect(await screen.findByRole("heading", { name: "Stop Flow" })).toBeInTheDocument();
    await user.type(screen.getByLabelText("Message"), learnerText);
    await user.click(screen.getByRole("button", { name: "Send" }));

    const streaming = await screen.findByTestId("streaming-assistant");
    await waitFor(() => expect(streaming).toHaveTextContent("Partial output"));

    // Revision gap: event rev 5 arrives while last revision is 3 -> reload.
    const callsBeforeGap = snapshotCallCount(raw);
    current = busySnapshot(5, "Partial after gap", [
      { id: "learner-1", kind: "learner_message", text: learnerText },
    ]);
    emit({
      sessionId,
      revision: 5,
      type: "assistant_text",
      turnId: "t-run",
      text: "ignored gap delta",
    });
    await waitFor(() =>
      expect(screen.getByTestId("streaming-assistant")).toHaveTextContent("Partial after gap"),
    );
    expect(screen.queryByText("ignored gap delta")).not.toBeInTheDocument();
    expect(snapshotCallCount(raw)).toBeGreaterThan(callsBeforeGap);

    // Visibility return reloads the snapshot from the bridge.
    const callsBeforeVisibility = snapshotCallCount(raw);
    current = busySnapshot(6, "Partial after visibility", [
      { id: "learner-1", kind: "learner_message", text: learnerText },
    ]);
    const originalVisibility = Object.getOwnPropertyDescriptor(document, "visibilityState");
    Object.defineProperty(document, "visibilityState", {
      configurable: true,
      get: () => "visible",
    });
    try {
      document.dispatchEvent(new Event("visibilitychange"));
      await waitFor(() =>
        expect(screen.getByTestId("streaming-assistant")).toHaveTextContent(
          "Partial after visibility",
        ),
      );
      expect(snapshotCallCount(raw)).toBeGreaterThan(callsBeforeVisibility);
    } finally {
      if (originalVisibility) {
        Object.defineProperty(document, "visibilityState", originalVisibility);
      }
    }

    // Notification Stop calls stopActiveTurn and displays the cancelled turn.
    raw.emitForegroundStop();
    await waitFor(() =>
      expect(raw.calls.filter((call) => call.method === "stopActiveTurn")).toHaveLength(1),
    );
    const cancelled = await screen.findByTestId("assistant-entry");
    expect(cancelled).toHaveAttribute("data-status", "cancelled");
    expect(cancelled).toHaveTextContent("Cancelled");
    expect(cancelled).toHaveTextContent("Partial after visibility");
    expect(screen.queryByTestId("streaming-assistant")).not.toBeInTheDocument();
    expect(await screen.findByRole("button", { name: "Retry" })).toBeInTheDocument();

    // Retry settles and keeps both the cancelled attempt and final answer.
    await user.click(screen.getByRole("button", { name: "Retry" }));
    await waitFor(() =>
      expect(raw.calls.filter((call) => call.method === "retryTurn")).toHaveLength(1),
    );
    expect(raw.calls.find((call) => call.method === "retryTurn")?.args).toEqual([sessionId]);
    await waitFor(() => {
      expect(screen.queryByTestId("streaming-assistant")).not.toBeInTheDocument();
      expect(screen.getAllByTestId("assistant-entry")).toHaveLength(2);
    });
    expect(screen.queryByRole("button", { name: "Retry" })).not.toBeInTheDocument();
    const entries = screen.getAllByTestId("assistant-entry");
    expect(entries[0]).toHaveTextContent("Cancelled");
    expect(entries[1]).toHaveTextContent("Retried answer.");
    expect(screen.getByRole("button", { name: "Send" })).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Stop" })).not.toBeInTheDocument();

    // Gap, visibility, and settlement all reloaded the snapshot.
    expect(snapshotCallCount(raw)).toBeGreaterThanOrEqual(5);
    expect(raw.calls.some((call) => call.method === "stopActiveTurn")).toBe(true);
  });
});
