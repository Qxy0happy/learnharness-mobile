import { useMemo, useRef, useState } from "react";
import { normalizeError } from "../bridge/errors";
import { useBridge } from "../bridge/context";
import type { Attachment, AttachmentImportResult } from "../bridge/types";

import { attachmentKindLabel, attachmentReadableLabel } from "./sessionModel";

type AttachmentImportGroup = NonNullable<AttachmentImportResult["groups"]>[number];

export interface ComposerProps {
  sessionId: string;
  running: boolean;
  disabled?: boolean;
  disabledHint?: string;
  onSend: (text: string, attachmentIds: string[]) => Promise<void>;
  onStop: () => Promise<void>;
  attachments: Attachment[];
  onAttachmentsChange: (attachments: Attachment[]) => void;
}

interface StoredDraft {
  text: string;
  attachmentIds: string[];
}

function loadDraft(sessionId: string): StoredDraft {
  try {
    const raw = window.sessionStorage.getItem(`lh:session-draft:${sessionId}`);
    if (!raw) return { text: "", attachmentIds: [] };
    const parsed = JSON.parse(raw) as Partial<StoredDraft> | null;
    return {
      text: typeof parsed?.text === "string" ? parsed.text : "",
      attachmentIds: Array.isArray(parsed?.attachmentIds)
        ? parsed.attachmentIds.filter((id): id is string => typeof id === "string")
        : [],
    };
  } catch {
    return { text: "", attachmentIds: [] };
  }
}

function saveDraft(sessionId: string, draft: StoredDraft): void {
  try {
    if (draft.text === "" && draft.attachmentIds.length === 0) {
      window.sessionStorage.removeItem(`lh:session-draft:${sessionId}`);
      return;
    }
    window.sessionStorage.setItem(`lh:session-draft:${sessionId}`, JSON.stringify(draft));
  } catch {
    // Storage may be unavailable; the in-memory draft still works.
  }
}

function formatSize(bytes: number): string {
  if (!Number.isFinite(bytes) || bytes <= 0) return "";
  if (bytes < 1024) return `${bytes} B`;
  if (bytes < 1024 * 1024) return `${Math.round(bytes / 102.4) / 10} KB`;
  return `${Math.round((bytes / (1024 * 1024)) * 10) / 10} MB`;
}

/**
 * The bottom composer: multiline draft (Enter sends, Shift+Enter newline),
 * Stop while a Turn runs, attachment picker/import outcomes, attachment list
 * with kinds/readable states and next-message selection, and per-Session draft
 * persistence across in-app navigation.
 */
export function Composer({
  sessionId,
  running,
  disabled = false,
  disabledHint,
  onSend,
  onStop,
  attachments,
  onAttachmentsChange,
}: ComposerProps) {
  const bridge = useBridge();
  const initial = useMemo(() => loadDraft(sessionId), [sessionId]);
  const [text, setText] = useState(initial.text);
  const [selectedIds, setSelectedIds] = useState<string[]>(initial.attachmentIds);
  const [sending, setSending] = useState(false);
  const [stopping, setStopping] = useState(false);
  const [sendError, setSendError] = useState<string | null>(null);
  const [stopError, setStopError] = useState<string | null>(null);
  const [picking, setPicking] = useState(false);
  const [pickError, setPickError] = useState<string | null>(null);
  const [importGroups, setImportGroups] = useState<AttachmentImportGroup[]>([]);
  const sendingRef = useRef(false);
  const stoppingRef = useRef(false);
  const pickingRef = useRef(false);

  const validSelectedIds = selectedIds.filter((id) => attachments.some((item) => item.id === id));
  const canSend =
    (text.trim().length > 0 || validSelectedIds.length > 0) && !sending && !running && !disabled;

  function updateDraft(nextText: string, nextIds: string[]) {
    setText(nextText);
    setSelectedIds(nextIds);
    saveDraft(sessionId, { text: nextText, attachmentIds: nextIds });
  }

  function toggleAttachment(id: string) {
    const next = selectedIds.includes(id)
      ? selectedIds.filter((value) => value !== id)
      : [...selectedIds, id];
    updateDraft(text, next);
  }

  async function send() {
    if (!canSend || sendingRef.current) return;
    sendingRef.current = true;
    const trimmed = text.trim();
    const ids = validSelectedIds;
    setSending(true);
    setSendError(null);
    try {
      await onSend(trimmed, ids);
      setText("");
      setSelectedIds([]);
      saveDraft(sessionId, { text: "", attachmentIds: [] });
    } catch (caught) {
      setSendError(normalizeError(caught).message);
    } finally {
      sendingRef.current = false;
      setSending(false);
    }
  }

  async function stop() {
    if (stoppingRef.current) return;
    stoppingRef.current = true;
    setStopping(true);
    setStopError(null);
    try {
      await onStop();
    } catch (caught) {
      setStopError(normalizeError(caught).message);
    } finally {
      stoppingRef.current = false;
      setStopping(false);
    }
  }

  async function pickAttachments() {
    if (pickingRef.current) return;
    pickingRef.current = true;
    setPicking(true);
    setPickError(null);
    setImportGroups([]);
    try {
      const result = await bridge.pickAttachments(sessionId);
      const groups = result.groups ?? [];
      setImportGroups(groups);
      try {
        const list = await bridge.listAttachments(sessionId);
        onAttachmentsChange(list ?? []);
      } catch {
        const imported = groups.flatMap((group) => group.files ?? []);
        if (imported.length > 0) {
          const byId = new Map(attachments.map((item) => [item.id, item]));
          for (const item of imported) byId.set(item.id, item);
          onAttachmentsChange([...byId.values()]);
        }
      }
    } catch (caught) {
      setPickError(normalizeError(caught).message);
    } finally {
      pickingRef.current = false;
      setPicking(false);
    }
  }

  return (
    <form
      data-testid="composer"
      className="rounded-2xl border border-border bg-surface p-2"
      onSubmit={(event) => {
        event.preventDefault();
        void send();
      }}
    >
      {attachments.length > 0 ? (
        <div className="mb-2 rounded-xl border border-border/70 bg-background/40 p-2">
          <div className="mb-1 px-1 text-xs font-semibold uppercase tracking-wide text-muted">
            Session attachments
          </div>
          <ul className="max-h-32 space-y-1 overflow-y-auto">
            {attachments.map((attachment) => {
              const checked = selectedIds.includes(attachment.id);
              const size = formatSize(attachment.bytes);
              return (
                <li key={attachment.id}>
                  <label className="session-focus flex min-h-11 cursor-pointer items-center gap-2.5 rounded-lg px-1.5 py-1 hover:bg-elevated/60">
                    <input
                      type="checkbox"
                      checked={checked}
                      onChange={() => toggleAttachment(attachment.id)}
                      className="size-5 shrink-0 accent-foreground"
                    />
                    <span className="min-w-0 flex-1">
                      <span className="block break-words text-sm font-medium text-foreground">
                        {attachment.displayName}
                      </span>
                      <span className="block break-words text-xs text-muted">
                        {attachmentKindLabel(attachment.kind)} ·{" "}
                        {attachmentReadableLabel(attachment)}
                        {size ? ` · ${size}` : ""}
                      </span>
                    </span>
                  </label>
                </li>
              );
            })}
          </ul>
          <p className="mt-1 px-1 text-xs text-muted">
            Checked files are attached to your next message.
          </p>
        </div>
      ) : null}

      {importGroups.length > 0 ? (
        <div className="mb-2 space-y-1" aria-label="Import results">
          {importGroups.map((group, index) => {
            const files = group.files ?? [];
            if (group.error) {
              return (
                <p
                  key={`${group.source}-${index}`}
                  role="alert"
                  className="rounded-lg border border-error/60 bg-background/60 px-3 py-2 break-words text-sm text-error"
                >
                  {group.source ? `${group.source}: ` : ""}
                  {group.error}
                </p>
              );
            }
            return (
              <p
                key={`${group.source}-${index}`}
                role="status"
                className="rounded-lg border border-border/70 bg-background/40 px-3 py-2 break-words text-sm text-muted"
              >
                {files.length > 0
                  ? `Imported ${files.length} ${files.length === 1 ? "file" : "files"} from ${group.source}.`
                  : `No files imported from ${group.source}.`}
              </p>
            );
          })}
        </div>
      ) : null}

      {pickError ? (
        <p
          role="alert"
          className="mb-2 rounded-lg border border-error/60 bg-background/60 px-3 py-2 break-words text-sm text-error"
        >
          {pickError}
        </p>
      ) : null}

      {disabled && disabledHint ? (
        <p
          role="status"
          className="mb-2 rounded-lg border border-border/70 bg-background/40 px-3 py-2 text-sm text-muted"
        >
          {disabledHint}
        </p>
      ) : null}

      <div className="flex items-end gap-2">
        <textarea
          aria-label="Message"
          value={text}
          onChange={(event) => updateDraft(event.target.value, selectedIds)}
          onKeyDown={(event) => {
            if (event.key === "Enter" && !event.shiftKey && !event.nativeEvent.isComposing) {
              if (!running && !disabled) {
                event.preventDefault();
                void send();
              }
            }
          }}
          disabled={disabled}
          placeholder={
            disabled
              ? (disabledHint ?? "Sending is unavailable right now.")
              : running
                ? "Turn running — type your next message…"
                : "Write a message…"
          }
          rows={1}
          className="field-sizing-content max-h-40 min-h-11 min-w-0 flex-1 resize-none rounded-xl bg-background/50 px-3 py-2.5 text-base leading-snug outline-none placeholder:text-muted/70 session-focus disabled:opacity-60"
        />

        <button
          type="button"
          aria-label="Attach files"
          disabled={picking || running || disabled}
          onClick={() => void pickAttachments()}
          className="session-focus inline-flex min-h-11 min-w-11 shrink-0 items-center justify-center rounded-xl border border-border px-3 text-sm font-medium text-foreground hover:bg-elevated disabled:opacity-50"
        >
          {picking ? "…" : "Attach"}
        </button>

        {running ? (
          <button
            type="button"
            onClick={() => void stop()}
            disabled={stopping}
            aria-busy={stopping || undefined}
            className="session-focus inline-flex min-h-11 min-w-16 shrink-0 items-center justify-center rounded-xl bg-elevated px-4 text-base font-semibold text-foreground hover:bg-accent disabled:opacity-60"
          >
            {stopping ? "Stopping…" : "Stop"}
          </button>
        ) : (
          <button
            type="submit"
            disabled={!canSend}
            aria-busy={sending || undefined}
            className="session-focus inline-flex min-h-11 min-w-16 shrink-0 items-center justify-center rounded-xl bg-foreground px-4 text-base font-semibold text-background hover:opacity-90 disabled:opacity-50"
          >
            {sending ? "Sending…" : "Send"}
          </button>
        )}
      </div>

      {sendError ? (
        <p
          role="alert"
          className="mt-2 rounded-lg border border-error/60 bg-background/60 px-3 py-2 break-words text-sm text-error"
        >
          {sendError}
        </p>
      ) : null}
      {stopError ? (
        <p
          role="alert"
          className="mt-2 rounded-lg border border-error/60 bg-background/60 px-3 py-2 break-words text-sm text-error"
        >
          {stopError}
        </p>
      ) : null}
    </form>
  );
}
