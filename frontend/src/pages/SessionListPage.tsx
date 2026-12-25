import { useCallback, useEffect, useId, useState, type FormEvent } from "react";
import { normalizeError } from "../bridge/errors";
import { useBridge } from "../bridge/context";
import type { AppError, SessionKind, SessionSummary } from "../bridge/types";
import { Dialog } from "../shell/Dialog";
import { PageHeader } from "../shell/PageHeader";
import { formatRecency, sessionHints, sessionKindLabel } from "../shell/format";
import { useNavigation } from "../shell/navigation";

type LoadState = "loading" | "ready" | "error";

export default function SessionListPage() {
  const bridge = useBridge();
  const { navigate } = useNavigation();
  const [sessions, setSessions] = useState<SessionSummary[]>([]);
  const [loadState, setLoadState] = useState<LoadState>("loading");
  const [loadError, setLoadError] = useState<AppError | null>(null);
  const [creating, setCreating] = useState<SessionKind | null>(null);
  const [createError, setCreateError] = useState<AppError | null>(null);
  const [renameTarget, setRenameTarget] = useState<SessionSummary | null>(null);
  const [deleteTarget, setDeleteTarget] = useState<SessionSummary | null>(null);

  const loadSessions = useCallback(
    async (mode: "initial" | "refresh" = "initial") => {
      if (mode === "initial") setLoadState("loading");
      setLoadError(null);
      try {
        const list = await bridge.listSessions();
        setSessions(list);
        setLoadState("ready");
      } catch (error) {
        setLoadError(normalizeError(error));
        setLoadState("error");
      }
    },
    [bridge],
  );

  useEffect(() => {
    void loadSessions("initial");
    const unsubscribe = bridge.onSessionEvent(() => {
      void loadSessions("refresh");
    });
    const handleVisibility = () => {
      if (document.visibilityState === "visible") {
        void loadSessions("refresh");
      }
    };
    const handleOnline = () => {
      void loadSessions("refresh");
    };
    document.addEventListener("visibilitychange", handleVisibility);
    window.addEventListener("online", handleOnline);
    return () => {
      unsubscribe();
      document.removeEventListener("visibilitychange", handleVisibility);
      window.removeEventListener("online", handleOnline);
    };
  }, [bridge, loadSessions]);

  async function createSession(kind: SessionKind) {
    if (creating) return;
    setCreating(kind);
    setCreateError(null);
    try {
      const snapshot = await bridge.createSession(kind);
      setCreating(null);
      navigate({ name: "session", sessionId: snapshot.session.id });
    } catch (error) {
      setCreateError(normalizeError(error));
      setCreating(null);
    }
  }

  function openSession(session: SessionSummary) {
    navigate({ name: "session", sessionId: session.id });
  }

  return (
    <>
      <PageHeader
        title="Sessions"
        action={
          <button
            type="button"
            onClick={() => navigate({ name: "settings" })}
            className="inline-flex min-h-11 items-center justify-center rounded-lg border border-border bg-surface px-3 text-sm font-medium text-foreground hover:bg-elevated session-focus"
          >
            Settings
          </button>
        }
      />
      <main className="mx-auto w-full max-w-[480px] px-4 pt-4 pb-[calc(env(safe-area-inset-bottom)+1.5rem)]">
        <div className="flex flex-col gap-2">
          <button
            type="button"
            onClick={() => void createSession("teach")}
            disabled={creating !== null}
            className="inline-flex min-h-11 w-full items-center justify-center rounded-lg bg-foreground px-4 text-base font-semibold text-background hover:opacity-90 disabled:opacity-60 session-focus"
          >
            {creating === "teach" ? "Creating…" : "Create Teaching Session"}
          </button>
          <button
            type="button"
            onClick={() => void createSession("practice")}
            disabled={creating !== null}
            className="inline-flex min-h-11 w-full items-center justify-center rounded-lg border border-border bg-surface px-4 text-base font-medium text-foreground hover:bg-elevated disabled:opacity-60 session-focus"
          >
            {creating === "practice" ? "Creating…" : "Create Practice Session"}
          </button>
        </div>

        {createError ? (
          <p
            role="alert"
            className="mt-3 rounded-lg border border-error/60 bg-surface px-3 py-2 text-sm text-error"
          >
            {createError.message}
          </p>
        ) : null}

        <div className="mt-5">
          {loadState === "loading" ? (
            <p role="status" className="text-base text-muted">
              Loading Sessions…
            </p>
          ) : null}

          {loadState === "error" && loadError ? (
            <div
              role="alert"
              className="rounded-xl border border-error/60 bg-surface p-4 text-sm text-error"
            >
              <p className="text-base">{loadError.message}</p>
              <button
                type="button"
                onClick={() => void loadSessions()}
                className="mt-3 inline-flex min-h-11 items-center justify-center rounded-lg border border-border px-4 text-sm font-medium text-foreground hover:bg-elevated session-focus"
              >
                Retry
              </button>
            </div>
          ) : null}

          {loadState === "ready" && sessions.length === 0 ? (
            <div className="rounded-xl border border-border bg-surface p-4">
              <p className="text-base font-medium text-foreground">No sessions yet</p>
              <p className="mt-1 text-sm text-muted">
                Your Teaching and Practice Sessions are stored on this device; there is no account
                to sign in to.
              </p>
            </div>
          ) : null}

          {loadState === "ready" && sessions.length > 0 ? (
            <ul aria-label="Sessions" className="space-y-3">
              {sessions.map((session) => {
                const hints = sessionHints(session);
                return (
                  <li key={session.id} className="rounded-xl border border-border bg-surface p-3">
                    <button
                      type="button"
                      onClick={() => openSession(session)}
                      className="flex min-h-11 w-full min-w-0 flex-col items-start gap-1 rounded-lg text-left session-focus"
                    >
                      <span className="w-full break-words text-base font-semibold text-foreground">
                        {session.title}
                      </span>
                      <span className="flex flex-wrap items-center gap-x-2 gap-y-1 text-sm text-muted">
                        <span>{sessionKindLabel(session.kind)}</span>
                        <span aria-hidden="true">·</span>
                        <span>
                          Updated{" "}
                          <time dateTime={session.updatedAt}>
                            {formatRecency(session.updatedAt)}
                          </time>
                        </span>
                      </span>
                      {hints.length > 0 ? (
                        <span className="flex flex-wrap gap-1.5">
                          {hints.map((hint) => (
                            <span
                              key={hint}
                              className="rounded-md border border-border bg-elevated px-2 py-0.5 text-sm text-foreground"
                            >
                              {hint}
                            </span>
                          ))}
                        </span>
                      ) : null}
                    </button>
                    {session.error ? (
                      <p className="mt-2 break-words text-sm text-error">
                        {session.error.message || "This Session could not be read."}
                      </p>
                    ) : null}
                    <div className="mt-2 flex gap-2">
                      <button
                        type="button"
                        aria-label={`Rename ${session.title}`}
                        onClick={() => setRenameTarget(session)}
                        className="inline-flex min-h-11 flex-1 items-center justify-center rounded-lg border border-border px-3 text-sm font-medium text-foreground hover:bg-elevated session-focus"
                      >
                        Rename
                      </button>
                      <button
                        type="button"
                        aria-label={`Delete ${session.title}`}
                        onClick={() => setDeleteTarget(session)}
                        className="inline-flex min-h-11 flex-1 items-center justify-center rounded-lg border border-error/60 px-3 text-sm font-medium text-error hover:bg-elevated session-focus"
                      >
                        Delete
                      </button>
                    </div>
                  </li>
                );
              })}
            </ul>
          ) : null}
        </div>
      </main>

      {renameTarget ? (
        <RenameDialog
          key={renameTarget.id}
          session={renameTarget}
          onClose={() => setRenameTarget(null)}
          onSaved={() => loadSessions("refresh")}
        />
      ) : null}

      {deleteTarget ? (
        <DeleteDialog
          key={deleteTarget.id}
          session={deleteTarget}
          onClose={() => setDeleteTarget(null)}
          onDeleted={() =>
            setSessions((prev) => prev.filter((entry) => entry.id !== deleteTarget.id))
          }
        />
      ) : null}
    </>
  );
}

function RenameDialog({
  session,
  onClose,
  onSaved,
}: {
  session: SessionSummary;
  onClose: () => void;
  onSaved: () => Promise<void>;
}) {
  const bridge = useBridge();
  const inputId = useId();
  const [title, setTitle] = useState(session.title);
  const [error, setError] = useState<AppError | null>(null);
  const [busy, setBusy] = useState(false);

  async function handleSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (busy) return;
    setBusy(true);
    setError(null);
    try {
      await bridge.renameSession(session.id, title);
      await onSaved();
      onClose();
    } catch (caught) {
      setError(normalizeError(caught));
    } finally {
      setBusy(false);
    }
  }

  return (
    <Dialog open title="Rename session" onClose={onClose}>
      <form
        onSubmit={(event) => void handleSubmit(event)}
        className="flex flex-col gap-3"
        noValidate
      >
        <div className="flex flex-col gap-1">
          <label htmlFor={inputId} className="text-sm font-medium text-foreground">
            Session title
          </label>
          <input
            id={inputId}
            type="text"
            value={title}
            autoFocus
            disabled={busy}
            onChange={(event) => setTitle(event.target.value)}
            className="min-h-11 w-full rounded-lg border border-border bg-background px-3 text-base text-foreground placeholder:text-muted session-focus"
          />
        </div>
        {error ? (
          <p role="alert" className="text-sm text-error">
            {error.message}
          </p>
        ) : null}
        <div className="mt-1 flex justify-end gap-2">
          <button
            type="button"
            onClick={onClose}
            disabled={busy}
            className="inline-flex min-h-11 items-center justify-center rounded-lg border border-border px-4 text-sm font-medium text-foreground hover:bg-elevated session-focus"
          >
            Cancel
          </button>
          <button
            type="submit"
            disabled={busy}
            className="inline-flex min-h-11 items-center justify-center rounded-lg bg-foreground px-4 text-sm font-semibold text-background hover:opacity-90 disabled:opacity-60 session-focus"
          >
            {busy ? "Saving…" : "Save"}
          </button>
        </div>
      </form>
    </Dialog>
  );
}

function DeleteDialog({
  session,
  onClose,
  onDeleted,
}: {
  session: SessionSummary;
  onClose: () => void;
  onDeleted: () => void;
}) {
  const bridge = useBridge();
  const [error, setError] = useState<AppError | null>(null);
  const [busy, setBusy] = useState(false);

  async function confirmDelete() {
    if (busy) return;
    setBusy(true);
    setError(null);
    try {
      await bridge.deleteSession(session.id);
      onDeleted();
      onClose();
    } catch (caught) {
      setError(normalizeError(caught));
    } finally {
      setBusy(false);
    }
  }

  return (
    <Dialog open title="Delete session?" onClose={onClose}>
      <p className="text-base text-muted">
        Delete “{session.title}”? This removes the Session from this device and cannot be undone.
      </p>
      {error ? (
        <p role="alert" className="mt-3 text-sm text-error">
          {error.message}
        </p>
      ) : null}
      <div className="mt-4 flex justify-end gap-2">
        <button
          type="button"
          onClick={onClose}
          autoFocus
          disabled={busy}
          className="inline-flex min-h-11 items-center justify-center rounded-lg border border-border px-4 text-sm font-medium text-foreground hover:bg-elevated session-focus"
        >
          Cancel
        </button>
        <button
          type="button"
          onClick={() => void confirmDelete()}
          disabled={busy}
          className="inline-flex min-h-11 items-center justify-center rounded-lg bg-error px-4 text-sm font-semibold text-background hover:opacity-90 disabled:opacity-60 session-focus"
        >
          {busy ? "Deleting…" : "Delete"}
        </button>
      </div>
    </Dialog>
  );
}
