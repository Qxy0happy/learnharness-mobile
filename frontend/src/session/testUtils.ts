import type { AppBridge, SessionEvent, SessionSnapshot, SessionSummary } from "../bridge/types";
import { createFakeBridge, type FakeBridge } from "../test/fakeBridge";
import { renderApp } from "../test/render";

export function makeSession(overrides: Partial<SessionSummary> = {}): SessionSummary {
  const now = new Date().toISOString();
  return {
    id: "s1",
    title: "Calculus Session",
    kind: "teach",
    createdAt: now,
    updatedAt: now,
    messageCount: 0,
    phase: "teach",
    pendingQuestion: false,
    pendingProblem: false,
    busy: false,
    compacting: false,
    ...overrides,
  };
}

export function makeSnapshot(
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

export interface SessionTestBridge {
  bridge: FakeBridge;
  session: SessionSummary;
  snapshot: () => SessionSnapshot;
  replace: (
    patch: Partial<SessionSnapshot> | ((current: SessionSnapshot) => SessionSnapshot),
  ) => void;
  handle: (method: keyof AppBridge, handler: (...args: any[]) => any) => void;
  emit: (event: Omit<SessionEvent, "sessionId"> & { sessionId?: string }) => void;
  emitStop: () => void;
}

export interface SessionBridgeOptions {
  session?: Partial<SessionSummary>;
  snapshot?: Partial<SessionSnapshot>;
}

export function createSessionBridge(options: SessionBridgeOptions = {}): SessionTestBridge {
  const session = makeSession(options.session);
  let state = makeSnapshot(session, options.snapshot);
  const base = createFakeBridge({ sessions: [session] });
  const handlers = new Map<keyof AppBridge, (...args: unknown[]) => unknown>();

  function invoke<T>(
    method: keyof AppBridge,
    args: unknown[],
    fallback: () => T | Promise<T>,
  ): Promise<T> {
    base.calls.push({ method, args });
    const handler = handlers.get(method);
    try {
      const result = handler ? handler(...args) : fallback();
      return Promise.resolve(result as T | Promise<T>);
    } catch (error) {
      return Promise.reject(error);
    }
  }

  const bridge: FakeBridge = {
    ...base,
    getSessionSnapshot: (sessionId) =>
      invoke("getSessionSnapshot", [sessionId], () => structuredClone(state)),
    startTurn: (req) => invoke("startTurn", [req], () => structuredClone(state)),
    stopActiveTurn: () => invoke("stopActiveTurn", [], () => false),
    retryTurn: (sessionId) => invoke("retryTurn", [sessionId], () => structuredClone(state)),
    submitQuestionAnswer: (req) =>
      invoke("submitQuestionAnswer", [req], () => structuredClone(state)),
    submitPracticeThinking: (req) =>
      invoke("submitPracticeThinking", [req], () => structuredClone(state)),
    concludePracticeProblem: (req) =>
      invoke("concludePracticeProblem", [req], () => structuredClone(state)),
    requestNextPracticeProblem: (sessionId) =>
      invoke("requestNextPracticeProblem", [sessionId], () => structuredClone(state)),
    pickAttachments: (sessionId) => invoke("pickAttachments", [sessionId], () => ({ groups: [] })),
    listAttachments: (sessionId) =>
      invoke("listAttachments", [sessionId], () => structuredClone(state.attachments ?? [])),
    onSessionEvent: (handler) => base.onSessionEvent(handler),
    onForegroundStop: (handler) => base.onForegroundStop(handler),
    changeSessionModel: (sessionId, model) =>
      invoke("changeSessionModel", [sessionId, model], () => structuredClone(state)),
  };

  return {
    bridge,
    session,
    snapshot: () => structuredClone(state),
    replace(patch) {
      state =
        typeof patch === "function"
          ? patch(structuredClone(state))
          : { ...structuredClone(state), ...patch };
    },
    handle(method, handler) {
      handlers.set(method, handler as unknown as (...args: unknown[]) => unknown);
    },
    emit(event) {
      base.emitSessionEvent({
        sessionId: event.sessionId ?? session.id,
        revision: event.revision,
        type: event.type,
        ...(event.turnId !== undefined ? { turnId: event.turnId } : {}),
        ...(event.text !== undefined ? { text: event.text } : {}),
        ...(event.status !== undefined ? { status: event.status } : {}),
        ...(event.error !== undefined ? { error: event.error } : {}),
      });
    },
    emitStop() {
      base.emitForegroundStop();
    },
  };
}

export function renderSession(session: SessionTestBridge, sessionId: string = session.session.id) {
  return renderApp(session.bridge, { path: `/session/${encodeURIComponent(sessionId)}` });
}
