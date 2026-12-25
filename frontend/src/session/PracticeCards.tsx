import { useId, useRef, useState } from "react";
import { normalizeError } from "../bridge/errors";
import type {
  ConcludePracticeRequest,
  PracticeCard,
  PracticeThinkingRequest,
} from "../bridge/types";
import { Markdown } from "./Markdown";
import { PRACTICE_OUTCOMES, practiceOutcomeLabel } from "./sessionModel";

function OutcomeBadge({ outcome }: { outcome: string | undefined }) {
  const tone =
    outcome === "solved"
      ? "border-success/60 text-success"
      : outcome === "solvedWithHints"
        ? "border-warning/60 text-warning"
        : outcome === "surrendered"
          ? "border-error/60 text-error"
          : "border-border text-muted";
  return (
    <span
      className={`inline-flex items-center rounded-full border px-2 py-0.5 text-xs font-semibold uppercase tracking-wide ${tone}`}
    >
      {practiceOutcomeLabel(outcome)}
    </span>
  );
}

export interface PracticeProblemCardProps {
  sessionId: string;
  card: PracticeCard;
  /** True only for the one currently active, unconcluded problem. */
  isActive: boolean;
  disabled?: boolean;
  onSubmitThinking: (request: PracticeThinkingRequest) => Promise<void>;
  onConclude: (request: ConcludePracticeRequest) => Promise<void>;
}

/**
 * Practice problem card. While active, the learner can submit Thinking (which
 * never ends the problem) and Conclude with an outcome; the reference Model
 * solution is only rendered after conclusion (including model-called
 * concludes already present in the snapshot).
 */
export function PracticeProblemCard({
  sessionId,
  card,
  isActive,
  disabled = false,
  onSubmitThinking,
  onConclude,
}: PracticeProblemCardProps) {
  const thinkingId = useId();
  const [thinking, setThinking] = useState("");
  const [thinkingError, setThinkingError] = useState<string | null>(null);
  const [submittingThinking, setSubmittingThinking] = useState(false);
  const [concludeOpen, setConcludeOpen] = useState(false);
  const [concludeError, setConcludeError] = useState<string | null>(null);
  const [concluding, setConcluding] = useState<string | null>(null);
  const thinkingLockRef = useRef(false);
  const concludeLockRef = useRef(false);

  const active = isActive && !card.concluded;
  const concluded = card.concluded === true;
  const solution = concluded ? card.modelSolution?.trim() : undefined;

  async function submitThinking() {
    const text = thinking.trim();
    if (
      text.length === 0 ||
      thinkingLockRef.current ||
      concluding !== null ||
      !active ||
      disabled
    ) {
      return;
    }
    thinkingLockRef.current = true;
    setSubmittingThinking(true);
    setThinkingError(null);
    try {
      await onSubmitThinking({
        sessionId,
        text,
        problemCallId: card.problemCallId,
      });
      setThinking("");
    } catch (caught) {
      setThinkingError(normalizeError(caught).message);
    } finally {
      thinkingLockRef.current = false;
      setSubmittingThinking(false);
    }
  }

  async function conclude(outcome: string) {
    if (concludeLockRef.current || !active || disabled) return;
    concludeLockRef.current = true;
    setConcluding(outcome);
    setConcludeError(null);
    try {
      await onConclude({ sessionId, outcome });
    } catch (caught) {
      setConcludeError(normalizeError(caught).message);
    } finally {
      concludeLockRef.current = false;
      setConcluding(null);
    }
  }

  return (
    <section
      data-testid="practice-problem"
      data-problem-call-id={card.problemCallId}
      data-concluded={concluded ? "true" : "false"}
      aria-label={concluded ? "Concluded problem" : "Problem"}
      className="rounded-2xl border border-border bg-surface p-4"
    >
      <div className="mb-2 flex flex-wrap items-center gap-2 text-xs font-semibold uppercase tracking-wide text-muted">
        <span>{concluded ? "Concluded" : "Problem"}</span>
        {concluded ? <OutcomeBadge outcome={card.outcome} /> : null}
      </div>

      <div className="mb-1">
        <Markdown text={card.statement} />
      </div>

      {concluded ? (
        solution ? (
          <div className="mt-3 border-t border-border pt-3">
            <div className="mb-1 text-xs font-semibold uppercase tracking-wide text-muted">
              Model solution
            </div>
            <div data-testid="model-solution">
              <Markdown text={solution} />
            </div>
          </div>
        ) : null
      ) : null}

      {active ? (
        <>
          <div className="mt-4 rounded-xl border border-border/80 bg-background/50 p-3">
            <label
              htmlFor={thinkingId}
              className="mb-1 block text-xs font-semibold uppercase tracking-wide text-muted"
            >
              Your thinking
            </label>
            <textarea
              id={thinkingId}
              value={thinking}
              disabled={disabled || submittingThinking || concluding !== null}
              onChange={(event) => setThinking(event.target.value)}
              onKeyDown={(event) => {
                if (event.key === "Enter" && !event.shiftKey && !event.nativeEvent.isComposing) {
                  event.preventDefault();
                  void submitThinking();
                }
              }}
              placeholder="Work through the problem here…"
              rows={3}
              className="min-h-11 w-full resize-y bg-transparent text-base outline-none placeholder:text-muted/70 disabled:opacity-60"
            />
            {thinkingError ? (
              <p
                role="alert"
                className="mt-2 rounded-lg border border-error/60 bg-background/60 px-3 py-2 text-sm text-error"
              >
                {thinkingError}
              </p>
            ) : null}
            <div className="mt-3">
              <button
                type="button"
                disabled={
                  disabled ||
                  thinking.trim().length === 0 ||
                  submittingThinking ||
                  concluding !== null
                }
                aria-busy={submittingThinking || undefined}
                onClick={() => void submitThinking()}
                className="session-focus inline-flex min-h-11 w-full items-center justify-center rounded-xl border border-border bg-surface px-4 text-base font-semibold text-foreground hover:bg-elevated disabled:opacity-50"
              >
                {submittingThinking ? "Submitting…" : "Submit thinking"}
              </button>
            </div>
          </div>

          <div className="mt-3">
            {!concludeOpen ? (
              <button
                type="button"
                onClick={() => setConcludeOpen(true)}
                disabled={disabled || concluding !== null}
                className="session-focus inline-flex min-h-11 w-full items-center justify-center rounded-xl border border-border px-4 text-base font-medium text-foreground hover:bg-elevated disabled:opacity-50"
              >
                Conclude
              </button>
            ) : (
              <div
                role="group"
                aria-label="Choose an outcome"
                className="rounded-xl border border-border bg-background/40 p-3"
              >
                <div className="mb-2 text-sm font-medium text-foreground">
                  How did the problem go?
                </div>
                <div className="grid grid-cols-2 gap-2">
                  {PRACTICE_OUTCOMES.map((outcome) => (
                    <button
                      key={outcome.value}
                      type="button"
                      disabled={disabled || concluding !== null}
                      aria-busy={concluding === outcome.value || undefined}
                      onClick={() => void conclude(outcome.value)}
                      className="session-focus inline-flex min-h-11 items-center justify-center rounded-lg border border-border bg-surface px-3 text-sm font-medium text-foreground hover:bg-elevated disabled:opacity-50"
                    >
                      {concluding === outcome.value ? "Concluding…" : outcome.label}
                    </button>
                  ))}
                </div>
                <button
                  type="button"
                  disabled={disabled || concluding !== null}
                  onClick={() => setConcludeOpen(false)}
                  className="session-focus mt-2 inline-flex min-h-11 w-full items-center justify-center rounded-lg px-3 text-sm text-muted hover:bg-elevated"
                >
                  Cancel
                </button>
              </div>
            )}
            {concludeError ? (
              <p
                role="alert"
                className="mt-2 rounded-lg border border-error/60 bg-background/60 px-3 py-2 text-sm text-error"
              >
                {concludeError}
              </p>
            ) : null}
          </div>
        </>
      ) : null}
    </section>
  );
}

/** A recorded Practice Thinking entry (learner-side card). */
export function PracticeThinkingCard({ text }: { text: string }) {
  return (
    <div
      data-testid="practice-thinking-entry"
      className="rounded-r-2xl border-l-4 border-muted/40 bg-surface px-3 py-2"
    >
      <div className="mb-1 text-xs font-semibold uppercase tracking-wide text-muted">
        Your thinking
      </div>
      <p className="whitespace-pre-wrap text-base text-foreground">{text}</p>
    </div>
  );
}
