import { useCallback, useEffect, useRef, useState } from "react";
import { useBridge } from "../bridge/context";
import { normalizeError } from "../bridge/errors";
import type {
  AppError,
  Attachment,
  ConcludePracticeRequest,
  PracticeThinkingRequest,
  QuestionAnswerRequest,
  SessionSnapshot,
  StartTurnRequest,
} from "../bridge/types";
import { PageHeader } from "../shell/PageHeader";
import { useNavigation } from "../shell/navigation";
import { Composer } from "./Composer";
import { PendingQuestionCard } from "./PendingQuestionCard";
import { Transcript, type StreamingTurnView } from "./Transcript";
import { classifySessionEvent } from "./sessionModel";
import { FOREGROUND_STOP_EVENT } from "../shell/foregroundStop";

type SessionPageState =
  | { status: "loading" }
  | { status: "ready"; snapshot: SessionSnapshot }
  | { status: "error"; error: AppError };

/**
 * The Session page: loads the authoritative snapshot on open, applies
 * contiguous live Session events (replace-not-append assistant text), reloads
 * on revision gaps/state changes/settlement/foreground return/reconnect, and
 * renders the transcript, pending and answered Question cards, inline Plan,
 * Practice cards, Compaction notices and the safe-area composer.
 */
export default function SessionPage({ sessionId }: { sessionId: string }) {
  const bridge = useBridge();
  const { back } = useNavigation();
  const [state, setState] = useState<SessionPageState>({ status: "loading" });
  const [streaming, setStreaming] = useState<StreamingTurnView | null>(null);
  const [attachments, setAttachments] = useState<Attachment[]>([]);
  const [pageError, setPageError] = useState<string | null>(null);
  const [retrying, setRetrying] = useState(false);
  const [nextPending, setNextPending] = useState(false);
  const [modelEditing, setModelEditing] = useState(false);
  const [modelProvider, setModelProvider] = useState("openai-compatible");
  const [modelId, setModelId] = useState("");
  const [modelSaving, setModelSaving] = useState(false);
  const [modelError, setModelError] = useState<string | null>(null);

  const mountedRef = useRef(true);
  const revisionRef = useRef(0);
  const reloadSeqRef = useRef(0);
  const retryingRef = useRef(false);
  const nextPendingRef = useRef(false);
  const stoppingRef = useRef(false);

  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
    };
  }, []);

  const applySnapshot = useCallback((next: SessionSnapshot) => {
    if (!mountedRef.current) return;
    // A user-action snapshot is authoritative; invalidate any older reload.
    reloadSeqRef.current += 1;
    revisionRef.current = next.revision;
    setPageError(null);
    setState({ status: "ready", snapshot: next });
    setAttachments(next.attachments ?? []);
    setStreaming(
      next.activeTurn
        ? { turnId: next.activeTurn.turnId, text: next.activeTurn.streamingText }
        : null,
    );
  }, []);

  const reloadSnapshot = useCallback(async () => {
    const seq = ++reloadSeqRef.current;
    try {
      const next = await bridge.getSessionSnapshot(sessionId);
      if (!mountedRef.current || seq !== reloadSeqRef.current) return;
      applySnapshot(next);
    } catch (caught) {
      if (!mountedRef.current || seq !== reloadSeqRef.current) return;
      setPageError(normalizeError(caught).message);
    }
  }, [bridge, sessionId, applySnapshot]);

  const initialLoad = useCallback(async () => {
    const seq = ++reloadSeqRef.current;
    revisionRef.current = 0;
    setState({ status: "loading" });
    setStreaming(null);
    setAttachments([]);
    setPageError(null);
    try {
      const snapshot = await bridge.getSessionSnapshot(sessionId);
      if (!mountedRef.current || seq !== reloadSeqRef.current) return;
      applySnapshot(snapshot);
    } catch (caught) {
      if (!mountedRef.current || seq !== reloadSeqRef.current) return;
      setState({ status: "error", error: normalizeError(caught) });
    }
  }, [bridge, sessionId, applySnapshot]);

  useEffect(() => {
    void initialLoad();
  }, [initialLoad]);

  const stopTurn = useCallback(async () => {
    if (stoppingRef.current) return;
    stoppingRef.current = true;
    try {
      await bridge.stopActiveTurn();
      await reloadSnapshot();
    } finally {
      stoppingRef.current = false;
    }
  }, [bridge, reloadSnapshot]);

  useEffect(() => {
    const unsubscribeEvent = bridge.onSessionEvent((event) => {
      const classification = classifySessionEvent(event, sessionId, revisionRef.current);
      if (classification === "stale") return;
      if (classification === "gap") {
        void reloadSnapshot();
        return;
      }
      // Contiguous next revision (revision === last + 1).
      revisionRef.current = event.revision;
      switch (event.type) {
        case "turn_started":
          setStreaming({ turnId: event.turnId ?? "", text: "" });
          setPageError(null);
          break;
        case "assistant_text":
          setStreaming((prev) => ({
            turnId: event.turnId ?? prev?.turnId ?? "",
            text: event.text ?? "",
          }));
          break;
        case "state_changed":
        case "turn_settled":
          void reloadSnapshot();
          break;
        default:
          break;
      }
    });

    const handleForegroundStop = (event: Event) => {
      const detail = (event as CustomEvent<{ error?: unknown }>).detail;
      if (detail?.error && mountedRef.current) {
        setPageError(normalizeError(detail.error).message);
      }
      void reloadSnapshot();
    };
    const handleVisibility = () => {
      if (document.visibilityState === "visible") {
        void reloadSnapshot();
      }
    };
    const handleOnline = () => {
      void reloadSnapshot();
    };

    document.addEventListener("visibilitychange", handleVisibility);
    window.addEventListener("online", handleOnline);
    window.addEventListener(FOREGROUND_STOP_EVENT, handleForegroundStop);
    return () => {
      unsubscribeEvent();
      document.removeEventListener("visibilitychange", handleVisibility);
      window.removeEventListener("online", handleOnline);
      window.removeEventListener(FOREGROUND_STOP_EVENT, handleForegroundStop);
    };
  }, [bridge, sessionId, reloadSnapshot]);

  const submitAnswer = useCallback(
    async (request: QuestionAnswerRequest) => {
      const next = await bridge.submitQuestionAnswer(request);
      applySnapshot(next);
    },
    [bridge, applySnapshot],
  );

  const submitPracticeThinking = useCallback(
    async (request: PracticeThinkingRequest) => {
      const next = await bridge.submitPracticeThinking(request);
      applySnapshot(next);
    },
    [bridge, applySnapshot],
  );

  const concludePractice = useCallback(
    async (request: ConcludePracticeRequest) => {
      const next = await bridge.concludePracticeProblem(request);
      applySnapshot(next);
    },
    [bridge, applySnapshot],
  );

  const startTurn = useCallback(
    async (text: string, attachmentIds: string[]) => {
      const request: StartTurnRequest = {
        sessionId,
        text,
        ...(attachmentIds.length > 0 ? { attachmentIds } : {}),
      };
      const next = await bridge.startTurn(request);
      applySnapshot(next);
    },
    [bridge, sessionId, applySnapshot],
  );

  const changeModel = useCallback(
    async (provider: string, modelIdValue: string) => {
      if (modelSaving) return;
      setModelSaving(true);
      setModelError(null);
      try {
        const next = await bridge.changeSessionModel(sessionId, {
          provider,
          modelId: modelIdValue.trim(),
        });
        applySnapshot(next);
        setModelEditing(false);
      } catch (caught) {
        if (mountedRef.current) setModelError(normalizeError(caught).message);
      } finally {
        if (mountedRef.current) setModelSaving(false);
      }
    },
    [bridge, sessionId, applySnapshot, modelSaving],
  );

  const retryTurn = useCallback(async () => {
    if (retryingRef.current) return;
    retryingRef.current = true;
    setRetrying(true);
    setPageError(null);
    try {
      const next = await bridge.retryTurn(sessionId);
      applySnapshot(next);
    } catch (caught) {
      if (mountedRef.current) setPageError(normalizeError(caught).message);
    } finally {
      retryingRef.current = false;
      if (mountedRef.current) setRetrying(false);
    }
  }, [bridge, sessionId, applySnapshot]);

  const requestNextProblem = useCallback(async () => {
    if (nextPendingRef.current) return;
    nextPendingRef.current = true;
    setNextPending(true);
    setPageError(null);
    try {
      const next = await bridge.requestNextPracticeProblem(sessionId);
      applySnapshot(next);
    } catch (caught) {
      if (mountedRef.current) setPageError(normalizeError(caught).message);
    } finally {
      nextPendingRef.current = false;
      if (mountedRef.current) setNextPending(false);
    }
  }, [bridge, sessionId, applySnapshot]);

  const title = state.status === "ready" ? state.snapshot.session.title : "Session";

  if (state.status === "loading") {
    return (
      <>
        <PageHeader title={title} onBack={back} />
        <main className="mx-auto w-full max-w-[480px] px-4 pt-4 pb-[calc(env(safe-area-inset-bottom)+1.5rem)]">
          <p role="status" className="text-base text-muted">
            Loading session…
          </p>
        </main>
      </>
    );
  }

  if (state.status === "error") {
    return (
      <>
        <PageHeader title={title} onBack={back} />
        <main className="mx-auto w-full max-w-[480px] px-4 pt-4 pb-[calc(env(safe-area-inset-bottom)+1.5rem)]">
          <div
            role="alert"
            className="rounded-xl border border-error/60 bg-surface p-4 text-sm text-error"
          >
            <p className="break-words text-base">{state.error.message}</p>
            <div className="mt-3 flex flex-wrap gap-2">
              <button
                type="button"
                onClick={() => void initialLoad()}
                className="session-focus inline-flex min-h-11 items-center justify-center rounded-lg border border-border px-4 text-sm font-medium text-foreground hover:bg-elevated"
              >
                Retry
              </button>
              <button
                type="button"
                onClick={back}
                className="session-focus inline-flex min-h-11 items-center justify-center rounded-lg border border-border px-4 text-sm font-medium text-foreground hover:bg-elevated"
              >
                Back to Sessions
              </button>
            </div>
          </div>
        </main>
      </>
    );
  }

  const { snapshot } = state;
  const running = streaming !== null || snapshot.activeTurn != null || snapshot.session.busy;
  const pendingQuestions = snapshot.pendingQuestions ?? [];
  const activeProblem = Boolean(snapshot.practice?.activeProblemCallId);
  const composerBlocked = pendingQuestions.length > 0 || activeProblem;
  const composerBlockedHint =
    pendingQuestions.length > 0
      ? "Answer the pending question above before sending another message."
      : activeProblem
        ? "Submit your thinking or conclude the active problem above before sending another message."
        : undefined;
  const hasTranscript = (snapshot.transcript?.length ?? 0) > 0;
  return (
    <div className="flex h-dvh max-h-dvh flex-col">
      <PageHeader title={snapshot.session.title} onBack={back} />

      <div className="mx-auto flex min-h-0 w-full max-w-[480px] flex-1 flex-col">
        <main
          aria-label="Session transcript"
          className="min-h-0 flex-1 overflow-y-auto overscroll-contain px-4 pt-4"
        >
          {!snapshot.readiness.ready ? (
            <div
              role="alert"
              className="mb-3 rounded-xl border border-warning/60 bg-surface px-3 py-2 text-sm text-foreground"
            >
              {snapshot.readiness.message || "Complete Settings before starting a Turn."}
            </div>
          ) : null}

          <section
            aria-label="Session model"
            className="mb-3 rounded-xl border border-border bg-surface px-3 py-2"
          >
            <div className="flex flex-wrap items-center justify-between gap-2">
              <div className="min-w-0">
                <div className="text-xs font-semibold uppercase tracking-wide text-muted">
                  Session model
                </div>
                <div className="break-words text-sm font-medium text-foreground">
                  {snapshot.readiness.modelId
                    ? `${providerDisplayName(snapshot.readiness.provider)} · ${snapshot.readiness.modelId}`
                    : "No model selected"}
                </div>
              </div>
              <button
                type="button"
                onClick={() => {
                  setModelProvider(snapshot.readiness.provider || "openai-compatible");
                  setModelId(snapshot.readiness.modelId ?? "");
                  setModelError(null);
                  setModelEditing(true);
                }}
                className="session-focus inline-flex min-h-11 items-center justify-center rounded-lg border border-border px-3 text-sm font-medium text-foreground hover:bg-elevated"
              >
                Change model
              </button>
            </div>
            {modelEditing ? (
              <form
                className="mt-3 flex flex-col gap-2"
                onSubmit={(event) => {
                  event.preventDefault();
                  void changeModel(modelProvider, modelId);
                }}
              >
                <label className="flex flex-col gap-1 text-sm text-foreground">
                  Provider
                  <select
                    value={modelProvider}
                    disabled={modelSaving}
                    onChange={(event) => setModelProvider(event.target.value)}
                    className="session-focus min-h-11 w-full rounded-lg border border-border bg-background px-3 text-base text-foreground disabled:opacity-60"
                  >
                    <option value="openai-compatible">OpenAI-compatible</option>
                    <option value="anthropic">Anthropic</option>
                  </select>
                </label>
                <label className="flex flex-col gap-1 text-sm text-foreground">
                  Model ID
                  <input
                    type="text"
                    autoCapitalize="none"
                    autoCorrect="off"
                    spellCheck={false}
                    value={modelId}
                    disabled={modelSaving}
                    onChange={(event) => setModelId(event.target.value)}
                    className="session-focus min-h-11 w-full rounded-lg border border-border bg-background px-3 text-base text-foreground disabled:opacity-60"
                  />
                </label>
                {modelError ? (
                  <p role="alert" className="text-sm text-error">
                    {modelError}
                  </p>
                ) : null}
                <div className="flex flex-wrap gap-2">
                  <button
                    type="submit"
                    disabled={modelSaving || modelId.trim() === ""}
                    className="session-focus inline-flex min-h-11 items-center justify-center rounded-lg bg-foreground px-4 text-sm font-semibold text-background hover:opacity-90 disabled:opacity-60"
                  >
                    {modelSaving ? "Saving…" : "Save model"}
                  </button>
                  <button
                    type="button"
                    disabled={modelSaving}
                    onClick={() => setModelEditing(false)}
                    className="session-focus inline-flex min-h-11 items-center justify-center rounded-lg border border-border px-4 text-sm font-medium text-foreground hover:bg-elevated disabled:opacity-60"
                  >
                    Cancel
                  </button>
                </div>
              </form>
            ) : null}
          </section>
          {pageError ? (
            <div
              role="alert"
              className="mb-3 flex items-start gap-2 rounded-xl border border-error/60 bg-surface px-3 py-2 text-sm text-error"
            >
              <p className="min-w-0 flex-1 break-words">{pageError}</p>
              <button
                type="button"
                onClick={() => setPageError(null)}
                className="session-focus inline-flex min-h-9 shrink-0 items-center rounded-lg px-2 text-xs font-medium text-foreground hover:bg-elevated"
              >
                Dismiss
              </button>
            </div>
          ) : null}

          {hasTranscript || streaming ? (
            <Transcript
              sessionId={sessionId}
              snapshot={snapshot}
              streaming={streaming}
              busy={running}
              onSubmitAnswer={submitAnswer}
              onSubmitPracticeThinking={submitPracticeThinking}
              onConcludePractice={concludePractice}
            />
          ) : (
            <p className="text-base text-muted">Start the conversation with a message below.</p>
          )}

          {pendingQuestions.length > 0 ? (
            <section aria-label="Pending questions" className="mt-3 flex flex-col gap-3">
              {pendingQuestions.map((question) => (
                <PendingQuestionCard
                  key={question.occurrenceKey || question.toolCallId}
                  sessionId={sessionId}
                  card={question}
                  onSubmit={submitAnswer}
                />
              ))}
            </section>
          ) : null}

          {snapshot.nextPracticeAvailable ? (
            <div className="mt-4" data-testid="next-practice">
              {snapshot.practice?.paused ? (
                <p className="mb-2 text-sm text-muted">
                  Problem concluded. Take your time reviewing, then request the next problem.
                </p>
              ) : null}
              <button
                type="button"
                disabled={nextPending}
                aria-busy={nextPending || undefined}
                onClick={() => void requestNextProblem()}
                className="session-focus inline-flex min-h-11 w-full items-center justify-center rounded-xl bg-success px-4 text-base font-semibold text-background hover:opacity-90 disabled:opacity-60"
              >
                {nextPending ? "Starting next problem…" : "Next problem"}
              </button>
            </div>
          ) : null}

          {snapshot.canRetry ? (
            <div className="mt-4" data-testid="turn-tail">
              <button
                type="button"
                disabled={retrying}
                aria-busy={retrying || undefined}
                onClick={() => void retryTurn()}
                className="session-focus inline-flex min-h-11 w-full items-center justify-center rounded-xl border border-border bg-surface px-4 text-base font-medium text-foreground hover:bg-elevated disabled:opacity-60"
              >
                {retrying ? "Retrying…" : "Retry"}
              </button>
            </div>
          ) : null}

          <div className="h-4" />
        </main>

        <div className="shrink-0 border-t border-border bg-background px-4 pt-2 pb-[calc(env(safe-area-inset-bottom)+0.5rem)]">
          <Composer
            key={sessionId}
            sessionId={sessionId}
            running={running}
            disabled={composerBlocked}
            disabledHint={composerBlockedHint}
            onSend={startTurn}
            onStop={stopTurn}
            attachments={attachments}
            onAttachmentsChange={setAttachments}
          />
        </div>
      </div>
    </div>
  );
}

function providerDisplayName(provider: string | undefined): string {
  if (provider === "openai-compatible") return "OpenAI-compatible";
  if (provider === "anthropic") return "Anthropic";
  return provider || "Not configured";
}
