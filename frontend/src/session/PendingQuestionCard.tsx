import { useId, useMemo, useRef, useState, type ReactNode } from "react";
import { normalizeError } from "../bridge/errors";
import type { QuestionAnswerRequest, QuestionCard, QuestionOption } from "../bridge/types";
import { ConfidenceSlider } from "./ConfidenceSlider";
import { Markdown } from "./Markdown";
import {
  DEFAULT_CONFIDENCE,
  OPTION_LETTERS,
  questionCardLabel,
  questionDisplay,
  questionKind,
  questionNeedsReveal,
} from "./sessionModel";

export interface PendingQuestionCardProps {
  sessionId: string;
  card: QuestionCard;
  onSubmit: (request: QuestionAnswerRequest) => Promise<void>;
}

function OptionMark({
  multiple,
  selected,
  letter,
}: {
  multiple: boolean;
  selected: boolean;
  letter?: string;
}) {
  return (
    <span
      aria-hidden="true"
      className={[
        "flex size-5 shrink-0 items-center justify-center border text-[11px] font-semibold leading-none",
        multiple ? "rounded-sm" : "rounded-full",
        selected ? "border-foreground bg-foreground text-background" : "border-muted/60 text-muted",
      ].join(" ")}
    >
      {letter ?? (selected ? (multiple ? "✓" : "•") : "")}
    </span>
  );
}

function FieldLabel({ htmlFor, children }: { htmlFor: string; children: ReactNode }) {
  return (
    <label
      htmlFor={htmlFor}
      className="mb-1 block text-xs font-semibold uppercase tracking-wide text-muted"
    >
      {children}
    </label>
  );
}

/**
 * One pending Question card. All five tools share the prompt/context rendering,
 * Thinking field, once-only submission and plain-language error handling:
 * quiz/probe (graded), explain/recall (free text), ask (ungraded), reading
 * Thinking for teach checks behind the reveal gate, and deterministic option
 * shuffling.
 */
export function PendingQuestionCard({ sessionId, card, onSubmit }: PendingQuestionCardProps) {
  const kind = questionKind(card);
  const display = useMemo(() => questionDisplay(card), [card]);
  const revealGate = questionNeedsReveal(card);
  const [revealed, setRevealed] = useState(!revealGate);

  const [selected, setSelected] = useState<Set<number>>(() => new Set());
  const [dontKnow, setDontKnow] = useState(false);
  const [otherSelected, setOtherSelected] = useState(false);
  const [other, setOther] = useState("");
  const [text, setText] = useState("");
  const [thinking, setThinking] = useState("");
  const [readingThinking, setReadingThinking] = useState("");
  const [confidence, setConfidence] = useState(DEFAULT_CONFIDENCE);
  const [submitting, setSubmitting] = useState(false);
  const [submitted, setSubmitted] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const submitLockRef = useRef(false);
  const submittedRef = useRef(false);

  const baseId = useId();
  const thinkingId = `${baseId}-thinking`;
  const answerId = `${baseId}-answer`;
  const readingId = `${baseId}-reading`;
  const otherId = `${baseId}-other`;

  const locked = submitting || submitted;
  const options = display.options;
  const hasOptions = options.length > 0 && !display.textMode;
  const label = questionCardLabel(card);
  const multiSuffix = display.multiSelect ? " · select all that apply" : "";

  function toggleOption(index: number) {
    if (locked) return;
    setDontKnow(false);
    if (!display.multiSelect) setOtherSelected(false);
    setSelected((prev) => {
      const next = new Set(prev);
      if (display.multiSelect) {
        if (next.has(index)) next.delete(index);
        else next.add(index);
      } else {
        next.clear();
        next.add(index);
      }
      return next;
    });
  }

  function toggleDontKnow() {
    if (locked) return;
    setSelected(new Set());
    setOtherSelected(false);
    setDontKnow((prev) => !prev);
  }

  function toggleOther() {
    if (locked) return;
    if (!otherSelected) {
      setOtherSelected(true);
      if (!display.multiSelect) {
        setSelected(new Set());
        setDontKnow(false);
      }
    } else if (display.multiSelect) {
      setOtherSelected(false);
    }
  }

  const canSubmit = (() => {
    if (locked) return false;
    if (kind === "quiz") return dontKnow || selected.size > 0;
    if (kind === "ask") {
      if (display.textMode || !hasOptions) return text.trim().length > 0;
      return selected.size > 0 || (otherSelected && other.trim().length > 0);
    }
    return text.trim().length > 0;
  })();

  function buildRequest(): QuestionAnswerRequest {
    const trimmedThinking = thinking.trim();
    const trimmedReading = revealGate ? readingThinking.trim() : "";
    const displayOptions: QuestionOption[] = options.map((item) => item.option);
    const base: QuestionAnswerRequest = {
      sessionId,
      toolCallId: card.toolCallId,
      ...(trimmedThinking ? { thinking: trimmedThinking } : {}),
      ...(trimmedReading ? { readingThinking: trimmedReading } : {}),
    };
    if (kind === "quiz") {
      const selectedValues = dontKnow
        ? []
        : options.filter((_, index) => selected.has(index)).map((item) => item.option.value);
      return {
        ...base,
        selectedValues,
        dontKnow,
        ...(!dontKnow ? { confidence } : {}),
        ...(displayOptions.length > 0 ? { displayOptions } : {}),
        ...(display.optionOrder ? { optionOrder: display.optionOrder } : {}),
      };
    }
    if (kind === "ask") {
      if (display.textMode || !hasOptions) {
        return { ...base, text: text.trim() };
      }
      const selectedValues = options
        .filter((_, index) => selected.has(index))
        .map((item) => item.option.value);
      const trimmedOther = otherSelected ? other.trim() : "";
      return {
        ...base,
        selectedValues,
        ...(trimmedOther ? { other: trimmedOther } : {}),
        displayOptions,
        ...(display.optionOrder ? { optionOrder: display.optionOrder } : {}),
      };
    }
    return { ...base, text: text.trim() };
  }

  async function submit() {
    if (!canSubmit || submitLockRef.current || submittedRef.current) return;
    submitLockRef.current = true;
    setSubmitting(true);
    setError(null);
    try {
      await onSubmit(buildRequest());
      submittedRef.current = true;
      setSubmitted(true);
    } catch (caught) {
      setError(normalizeError(caught).message);
    } finally {
      submitLockRef.current = false;
      setSubmitting(false);
    }
  }

  function readingField() {
    if (!revealGate) return null;
    return (
      <div className="rounded-xl border border-border/80 bg-background/50 p-3">
        <FieldLabel htmlFor={readingId}>Thinking while reading</FieldLabel>
        <textarea
          id={readingId}
          value={readingThinking}
          disabled={locked}
          onChange={(event) => setReadingThinking(event.target.value)}
          placeholder="Whatever comes to mind as you read."
          rows={2}
          className="min-h-11 w-full resize-none bg-transparent text-base outline-none placeholder:text-muted/70 disabled:opacity-60"
        />
      </div>
    );
  }

  if (revealGate && !revealed) {
    return (
      <section
        aria-label="Question waiting"
        data-testid="pending-question"
        data-reveal-gate="collapsed"
        className="rounded-2xl border border-border bg-surface p-4"
      >
        <button
          type="button"
          onClick={() => setRevealed(true)}
          className="session-focus flex min-h-11 w-full items-center justify-between gap-3 rounded-xl border border-border bg-elevated px-3 text-left text-base font-medium text-foreground hover:bg-elevated/80"
        >
          <span>Check your understanding</span>
          <span aria-hidden="true" className="text-sm text-muted">
            Open →
          </span>
        </button>
        <div className="mt-3">{readingField()}</div>
      </section>
    );
  }

  const optionList =
    hasOptions && (kind === "quiz" || kind === "ask") ? (
      <div
        role={display.multiSelect ? "group" : "radiogroup"}
        aria-label={display.multiSelect ? "Options (select all that apply)" : "Options"}
        className="flex flex-col gap-2"
      >
        {options.map((item, index) => {
          const isSelected = selected.has(index);
          const letter = display.optionOrder ? OPTION_LETTERS[index] : undefined;
          return (
            <button
              key={`${item.option.value}-${index}`}
              type="button"
              role={display.multiSelect ? "checkbox" : "radio"}
              data-option-value={item.option.value}
              data-option-letter={letter}
              aria-checked={isSelected}
              disabled={locked}
              onClick={() => toggleOption(index)}
              className={[
                "session-focus flex min-h-11 w-full items-start gap-3 rounded-xl border px-3 py-2.5 text-left text-base transition-colors disabled:opacity-60",
                isSelected
                  ? "border-foreground bg-elevated"
                  : "border-border bg-background/40 hover:bg-elevated/60",
              ].join(" ")}
            >
              <span className="pt-0.5">
                <OptionMark multiple={display.multiSelect} selected={isSelected} letter={letter} />
              </span>
              <span className="min-w-0 flex-1">
                <Markdown text={item.option.label} className="lh-prose-compact" />
                {kind !== "quiz" && item.option.description ? (
                  <Markdown
                    text={item.option.description}
                    className="lh-prose-compact mt-1 text-sm text-muted"
                  />
                ) : null}
              </span>
            </button>
          );
        })}

        {kind === "quiz" ? (
          <button
            type="button"
            data-testid="idk-option"
            aria-pressed={dontKnow}
            disabled={locked}
            onClick={toggleDontKnow}
            className={[
              "session-focus flex min-h-11 w-full items-center gap-3 rounded-xl border border-dashed px-3 py-2.5 text-left text-base transition-colors disabled:opacity-60",
              dontKnow
                ? "border-foreground text-foreground"
                : "border-border text-muted hover:bg-elevated/60",
            ].join(" ")}
          >
            <OptionMark multiple={false} selected={dontKnow} />
            <span>I don't know</span>
          </button>
        ) : null}

        {kind === "ask" ? (
          <div
            className={[
              "flex min-h-11 items-center gap-3 rounded-xl border border-dashed px-3 py-2.5",
              otherSelected ? "border-foreground bg-background/40" : "border-border",
            ].join(" ")}
          >
            <button
              type="button"
              role={display.multiSelect ? "checkbox" : "radio"}
              data-testid="other-option-toggle"
              aria-checked={otherSelected}
              disabled={locked}
              onClick={toggleOther}
              className="session-focus flex min-h-11 shrink-0 items-center gap-3 rounded-lg text-left text-base"
            >
              <OptionMark multiple={display.multiSelect} selected={otherSelected} />
              <span>Other…</span>
            </button>
            <input
              id={otherId}
              type="text"
              aria-label="Other answer"
              value={other}
              disabled={locked}
              onChange={(event) => {
                setOther(event.target.value);
                if (!otherSelected) {
                  setOtherSelected(true);
                  if (!display.multiSelect) {
                    setSelected(new Set());
                    setDontKnow(false);
                  }
                }
              }}
              placeholder="Type your own answer"
              className="min-h-11 min-w-0 flex-1 bg-transparent text-base outline-none placeholder:text-muted/70 disabled:opacity-60"
            />
          </div>
        ) : null}
      </div>
    ) : null;

  const needsFreeText = kind === "explain" || (kind === "ask" && (display.textMode || !hasOptions));

  return (
    <section
      aria-label={`${label} question`}
      aria-busy={submitting || undefined}
      data-testid="pending-question"
      data-tool-call-id={card.toolCallId}
      className="rounded-2xl border border-border bg-surface p-4"
    >
      <div className="mb-2 text-xs font-semibold uppercase tracking-wide text-muted">
        {label}
        {multiSuffix}
      </div>
      <div className="mb-3">
        <Markdown text={card.question} />
      </div>
      {card.context ? (
        <div className="mb-3">
          <Markdown text={card.context} className="lh-prose-compact text-muted" />
        </div>
      ) : null}

      {optionList}

      {kind === "quiz" ? (
        <div className="mt-3">
          <ConfidenceSlider
            value={confidence}
            disabled={dontKnow || locked}
            onChange={(value) => setConfidence(value)}
          />
        </div>
      ) : null}

      {needsFreeText ? (
        <div className="mt-4 rounded-xl border border-border/80 bg-background/50 p-3">
          <FieldLabel htmlFor={answerId}>Your answer</FieldLabel>
          <textarea
            id={answerId}
            value={text}
            disabled={locked}
            onChange={(event) => setText(event.target.value)}
            placeholder="Type your answer…"
            rows={3}
            className="min-h-11 w-full resize-y bg-transparent text-base outline-none placeholder:text-muted/70 disabled:opacity-60"
          />
        </div>
      ) : null}

      {revealGate ? <div className="mt-3">{readingField()}</div> : null}

      <div className="mt-4 rounded-xl border border-border/80 bg-background/50 p-3">
        <FieldLabel htmlFor={thinkingId}>Your thinking</FieldLabel>
        <textarea
          id={thinkingId}
          value={thinking}
          disabled={locked}
          onChange={(event) => setThinking(event.target.value)}
          placeholder="Your thinking"
          rows={2}
          className="min-h-11 w-full resize-y bg-transparent text-base outline-none placeholder:text-muted/70 disabled:opacity-60"
        />
      </div>

      {error ? (
        <p
          role="alert"
          className="mt-3 rounded-lg border border-error/60 bg-background/60 px-3 py-2 text-sm text-error"
        >
          {error}
        </p>
      ) : null}

      <div className="mt-4">
        <button
          type="button"
          disabled={!canSubmit || locked}
          data-testid="submit-answer"
          aria-busy={submitting || undefined}
          onClick={() => void submit()}
          className="session-focus inline-flex min-h-11 w-full items-center justify-center rounded-xl bg-foreground px-4 text-base font-semibold text-background hover:opacity-90 disabled:opacity-50"
        >
          {submitted ? "Submitted" : submitting ? "Submitting…" : "Submit answer"}
        </button>
      </div>
    </section>
  );
}
