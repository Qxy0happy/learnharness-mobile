import { fireEvent, screen, waitFor } from "@testing-library/react";
import { beforeEach, describe, expect, it } from "vitest";
import type { AppBridge, Attachment, QuestionCard, SessionSnapshot } from "../bridge/types";
import { createFakeBridge } from "../test/fakeBridge";
import { renderApp } from "../test/render";
import { createSessionBridge, makeSession, renderSession } from "./testUtils";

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

function pendingQuestion(overrides: Partial<QuestionCard> = {}): QuestionCard {
  return {
    toolCallId: "call-q1",
    messageId: "msg-q1",
    occurrenceKey: "occ-q1",
    tool: "ask_user_question",
    kind: "ask",
    question: "Which direction should we take?",
    context: "",
    mode: "text",
    multiSelect: false,
    options: [],
    pending: true,
    revealRequired: false,
    ...overrides,
  };
}

function makeSummary(id: string, title: string, extra: Record<string, unknown> = {}) {
  return {
    ...makeSession({ id, title }),
    ...extra,
  };
}

beforeEach(() => {
  window.sessionStorage.clear();
});

describe("Review fixes: Session page controls", () => {
  it("switches the current Session model from the Session page", async () => {
    const session = createSessionBridge({
      snapshot: {
        readiness: {
          ready: true,
          provider: "openai-compatible",
          modelId: "gpt-4o-mini",
        },
      },
    });
    session.handle(
      "changeSessionModel",
      (sessionId: string, model: { provider: string; modelId: string }) => {
        expect(sessionId).toBe("s1");
        expect(model).toEqual({ provider: "anthropic", modelId: "claude-sonnet-4-5" });
        const current = session.snapshot();
        session.replace({
          ...current,
          readiness: {
            ready: true,
            provider: model.provider,
            modelId: model.modelId,
          },
        });
        return session.snapshot();
      },
    );

    const { user } = renderSession(session);
    expect(await screen.findByText("OpenAI-compatible · gpt-4o-mini")).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Change model" }));
    await user.selectOptions(screen.getByLabelText("Provider"), "anthropic");
    const modelInput = screen.getByLabelText("Model ID");
    await user.clear(modelInput);
    await user.type(modelInput, "claude-sonnet-4-5");
    await user.click(screen.getByRole("button", { name: "Save model" }));

    await waitFor(() =>
      expect(
        session.bridge.calls.filter((call) => call.method === "changeSessionModel"),
      ).toHaveLength(1),
    );
    expect(await screen.findByText("Anthropic · claude-sonnet-4-5")).toBeInTheDocument();
  });

  it("shows the Session readiness warning before a Turn starts", async () => {
    const session = createSessionBridge({
      snapshot: {
        readiness: {
          ready: false,
          code: "api_key_missing",
          message: "Add an API key for Anthropic in Settings before starting a Turn.",
          provider: "anthropic",
          modelId: "claude-sonnet-4-5",
        },
      },
    });
    renderSession(session);
    expect(
      await screen.findByText("Add an API key for Anthropic in Settings before starting a Turn."),
    ).toBeInTheDocument();
  });

  it("sends selected attachments without required text", async () => {
    const notes = attachment({ id: "a1", displayName: "notes.txt" });
    const session = createSessionBridge({
      snapshot: { attachments: [notes] },
    });
    session.handle(
      "startTurn",
      (request: { sessionId: string; text: string; attachmentIds?: string[] }) => {
        expect(request).toEqual({ sessionId: "s1", text: "", attachmentIds: ["a1"] });
        return session.snapshot();
      },
    );
    const { user } = renderSession(session);
    const send = await screen.findByRole("button", { name: "Send" });
    expect(send).toBeDisabled();
    await user.click(screen.getByRole("checkbox", { name: /notes\.txt/ }));
    expect(send).toBeEnabled();
    await user.click(send);
    await waitFor(() =>
      expect(session.bridge.calls.filter((call) => call.method === "startTurn")).toHaveLength(1),
    );
  });

  it("disables the composer while a pending question or active practice problem blocks sending", async () => {
    const questionSession = createSessionBridge({
      snapshot: { pendingQuestions: [pendingQuestion()] },
    });
    const rendered = renderSession(questionSession);
    expect(await screen.findByLabelText("Message")).toBeDisabled();
    expect(
      screen.getByText("Answer the pending question above before sending another message."),
    ).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Send" })).toBeDisabled();
    expect(screen.getByRole("button", { name: "Attach files" })).toBeDisabled();
    rendered.unmount();

    const practiceSession = createSessionBridge({
      session: { kind: "practice" },
      snapshot: {
        practice: { activeProblemCallId: "p1", paused: false },
        transcript: [
          {
            id: "prob1",
            kind: "practice_problem",
            practice: {
              problemCallId: "p1",
              statement: "Solve $x^2 = 4$.",
              concluded: false,
              modelSolution: "x = ±2",
            },
          },
        ],
      },
    });
    renderSession(practiceSession);
    expect(await screen.findByLabelText("Message")).toBeDisabled();
    expect(
      screen.getByText(
        "Submit your thinking or conclude the active problem above before sending another message.",
      ),
    ).toBeInTheDocument();
  });

  it("disables practice thinking and conclude controls while a Turn runs", async () => {
    const session = createSessionBridge({
      session: { kind: "practice", busy: true },
      snapshot: {
        session: makeSession({ kind: "practice", busy: true }),
        activeTurn: {
          turnId: "t1",
          sessionId: "s1",
          status: "running",
          streamingText: "Working",
          startedAt: new Date().toISOString(),
        },
        practice: { activeProblemCallId: "p1", paused: false },
        transcript: [
          {
            id: "prob1",
            kind: "practice_problem",
            practice: {
              problemCallId: "p1",
              statement: "Solve $x^2 = 4$.",
              concluded: false,
              modelSolution: "x = ±2",
            },
          },
        ],
      },
    });
    renderSession(session);
    expect(await screen.findByLabelText("Your thinking")).toBeDisabled();
    expect(screen.getByRole("button", { name: "Submit thinking" })).toBeDisabled();
    expect(screen.getByRole("button", { name: "Conclude" })).toBeDisabled();
  });
});

describe("Review fixes: Session list and global Stop", () => {
  it("handles the notification Stop event globally from the Session list", async () => {
    const bridge = createFakeBridge({
      sessions: [makeSummary("s-list", "List Session")],
    });
    renderApp(bridge);
    expect(await screen.findByText("List Session")).toBeInTheDocument();
    bridge.emitForegroundStop();
    await waitFor(() =>
      expect(bridge.calls.filter((call) => call.method === "stopActiveTurn")).toHaveLength(1),
    );
  });

  it("refreshes Session rows on Session events and foreground return", async () => {
    const base = createFakeBridge({
      sessions: [makeSummary("s-refresh", "Initial title")],
    });
    let listCalls = 0;
    const bridge: AppBridge = {
      ...base,
      async listSessions() {
        listCalls += 1;
        return [
          makeSummary("s-refresh", listCalls > 1 ? "Refreshed title" : "Initial title", {
            busy: listCalls > 2,
          }),
        ];
      },
    };
    renderApp(bridge);
    expect(await screen.findByText("Initial title")).toBeInTheDocument();

    base.emitSessionEvent({ sessionId: "s-refresh", revision: 1, type: "state_changed" });
    expect(await screen.findByText("Refreshed title")).toBeInTheDocument();
    expect(listCalls).toBeGreaterThanOrEqual(2);

    const originalVisibility = Object.getOwnPropertyDescriptor(document, "visibilityState");
    Object.defineProperty(document, "visibilityState", {
      configurable: true,
      get: () => "visible",
    });
    try {
      const before = listCalls;
      fireEvent(document, new Event("visibilitychange"));
      await waitFor(() => expect(listCalls).toBeGreaterThan(before));
    } finally {
      if (originalVisibility) {
        Object.defineProperty(document, "visibilityState", originalVisibility);
      }
    }
  });
});

// Keep the imported type referenced for snapshot helpers in tests.
export type _Snapshot = SessionSnapshot;
