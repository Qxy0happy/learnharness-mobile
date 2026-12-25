import { useState } from "react";
import type { QuestionCard } from "../bridge/types";
import { Markdown } from "./Markdown";
import {
  answeredDisplayOptions,
  answeredOptionLetter,
  questionCardLabel,
  questionKind,
  questionMode,
} from "./sessionModel";

function exactSetMatch(a: string[], b: string[]): boolean {
  const left = new Set(a);
  const right = new Set(b);
  if (left.size !== right.size) return false;
  for (const value of left) {
    if (!right.has(value)) return false;
  }
  return true;
}

function Disclosure({ label, text }: { label: string; text: string }) {
  const [open, setOpen] = useState(false);
  return (
    <div className="mt-3">
      <button
        type="button"
        aria-expanded={open}
        onClick={() => setOpen((value) => !value)}
        className="session-focus inline-flex min-h-11 items-center gap-1.5 rounded-lg px-2 text-sm font-semibold text-foreground hover:bg-elevated"
      >
        {label}
        <span aria-hidden="true" className="text-xs text-muted">
          {open ? "▴" : "▾"}
        </span>
      </button>
      {open ? (
        <div className="mt-1 rounded-xl border border-border bg-background/50 p-3">
          <Markdown text={text} className="lh-prose-compact" />
        </div>
      ) : null}
    </div>
  );
}

function VerdictBadge({ text, tone }: { text: string; tone: "success" | "error" | "muted" }) {
  const toneClass =
    tone === "success"
      ? "border-success/60 text-success"
      : tone === "error"
        ? "border-error/60 text-error"
        : "border-border text-muted";
  return (
    <span
      className={`inline-flex items-center rounded-full border px-2 py-0.5 text-xs font-semibold uppercase tracking-wide ${toneClass}`}
    >
      {text}
    </span>
  );
}

export interface AnsweredQuestionCardProps {
  card: QuestionCard;
}

/**
 * Static answered Question card rendered from the transcript projection. Quiz
 * answers show a verdict and Why explanation; explain/recall reveal the
 * committed reference as Answer after submission; ask never grades.
 */
export function AnsweredQuestionCard({ card }: AnsweredQuestionCardProps) {
  const answer = card.answer;
  const kind = questionKind(card);
  const mode = questionMode(card);
  const label = questionCardLabel(card);
  const display = answeredDisplayOptions(card);
  const isQuiz = kind === "quiz";
  const isExplain = kind === "explain";

  if (!answer) {
    return (
      <div
        data-testid="answered-question"
        className="rounded-2xl border border-border bg-surface p-4"
      >
        <div className="mb-2 text-xs font-semibold uppercase tracking-wide text-muted">{label}</div>
        <Markdown text={card.question} />
      </div>
    );
  }

  const dontKnow = answer.dontKnow === true;
  const selectedValues =
    answer.selectedValues && answer.selectedValues.length > 0
      ? answer.selectedValues
      : display
          .filter((option) => option.selected)
          .map((option) => option.value)
          .filter((value): value is string => value !== undefined);

  let correct: boolean | null | undefined = answer.correct;
  if (
    isQuiz &&
    (correct === undefined || correct === null) &&
    !dontKnow &&
    card.correctValues &&
    card.correctValues.length > 0 &&
    selectedValues.length > 0
  ) {
    correct = exactSetMatch(selectedValues, card.correctValues);
  }

  const verdictText = isQuiz
    ? dontKnow
      ? "Didn't know"
      : correct === true
        ? "Correct"
        : correct === false
          ? "Incorrect"
          : null
    : answer.dismissed
      ? "Dismissed"
      : null;
  const verdictTone: "success" | "error" | "muted" =
    dontKnow || answer.dismissed ? "muted" : correct === true ? "success" : "error";

  const multiSuffix = mode === "multi-select" ? " · select all that apply" : "";
  const showOptions = display.length > 0;
  const showWhy = isQuiz && Boolean(card.explanation && card.explanation.trim());
  const showAnswer = isExplain && Boolean(card.committedAnswer && card.committedAnswer.trim());

  return (
    <div
      data-testid="answered-question"
      data-tool-call-id={card.toolCallId}
      className="rounded-2xl border border-border bg-surface p-4"
    >
      <div className="mb-2 flex flex-wrap items-center gap-2 text-xs font-semibold uppercase tracking-wide text-muted">
        <span>
          {label}
          {multiSuffix}
        </span>
        {verdictText ? <VerdictBadge text={verdictText} tone={verdictTone} /> : null}
      </div>

      <div className="mb-3">
        <Markdown text={card.question} />
      </div>
      {card.context ? (
        <div className="mb-3">
          <Markdown text={card.context} className="lh-prose-compact text-muted" />
        </div>
      ) : null}

      {showOptions ? (
        <div className="flex flex-col gap-2">
          {display.map((option) => {
            const letter = answeredOptionLetter(card, answer, display.length, option.displayIndex);
            const selectedCorrect = option.selected && option.correct === true;
            const selectedWrong = option.selected && option.correct === false;
            const unselectedCorrect = !option.selected && option.correct === true;
            const rowTone = isQuiz
              ? selectedCorrect
                ? "border-success/60 bg-success/10"
                : selectedWrong
                  ? "border-error/60 bg-error/10"
                  : unselectedCorrect
                    ? "border-success/40"
                    : option.selected
                      ? "border-foreground bg-elevated"
                      : "border-border"
              : option.selected
                ? "border-foreground bg-elevated"
                : "border-border";
            const mark =
              option.correct === true ? "✓" : option.selected ? (isQuiz ? "✗" : "•") : "";
            return (
              <div
                key={`${option.displayIndex}-${option.label}`}
                data-option-index={option.displayIndex}
                data-selected={option.selected || undefined}
                data-correct={option.correct === undefined ? undefined : String(option.correct)}
                className={`flex items-start gap-2 rounded-xl border px-3 py-2 ${rowTone}`}
              >
                {letter ? (
                  <span
                    data-option-letter={letter}
                    aria-hidden="true"
                    className="w-4 shrink-0 pt-0.5 text-center text-xs font-semibold text-muted"
                  >
                    {letter}
                  </span>
                ) : null}
                <span
                  aria-hidden="true"
                  className={
                    option.correct === true
                      ? "w-4 shrink-0 pt-0.5 text-sm font-bold text-success"
                      : selectedWrong
                        ? "w-4 shrink-0 pt-0.5 text-sm font-bold text-error"
                        : "w-4 shrink-0 pt-0.5 text-sm font-bold text-muted"
                  }
                >
                  {mark}
                </span>
                <span className="min-w-0 flex-1">
                  <Markdown
                    text={option.label}
                    className={`lh-prose-compact ${option.selected || option.correct === true ? "" : "text-muted"}`}
                  />
                  {!isQuiz && option.description ? (
                    <Markdown
                      text={option.description}
                      className="lh-prose-compact mt-1 text-sm text-muted"
                    />
                  ) : null}
                </span>
              </div>
            );
          })}

          {answer.other && answer.other.trim() ? (
            <div className="flex items-start gap-2 rounded-xl border border-foreground bg-elevated px-3 py-2">
              <span aria-hidden="true" className="w-4 shrink-0 pt-0.5 text-sm font-bold text-muted">
                •
              </span>
              <span className="min-w-0 flex-1 whitespace-pre-wrap">“{answer.other}”</span>
            </div>
          ) : null}
        </div>
      ) : null}

      {answer.text && answer.text.trim() ? (
        <div className="mt-3">
          <div className="mb-1 text-xs font-semibold uppercase tracking-wide text-muted">
            Your answer
          </div>
          <div className="whitespace-pre-wrap rounded-xl border border-border bg-background/50 px-3 py-2 text-base">
            “{answer.text}”
          </div>
        </div>
      ) : null}

      {dontKnow && isQuiz ? (
        <p className="mt-2 text-sm text-muted">Answered “I don't know”.</p>
      ) : null}

      {isQuiz && answer.confidence != null ? (
        <div className="mt-3 flex items-center gap-3" data-testid="answered-confidence">
          <span className="text-xs font-semibold uppercase tracking-wide text-muted">
            Confidence
          </span>
          <div
            aria-hidden="true"
            className="h-1.5 min-w-0 flex-1 overflow-hidden rounded-full border border-border bg-background"
          >
            <div
              className="h-full rounded-full bg-foreground"
              style={{ width: `${Math.max(0, Math.min(100, answer.confidence))}%` }}
            />
          </div>
          <span className="w-10 shrink-0 text-right font-mono text-sm tabular-nums text-muted">
            {answer.confidence}%
          </span>
        </div>
      ) : null}

      {answer.thinking && answer.thinking.trim() ? (
        <div className="mt-3 rounded-xl border border-border/70 bg-background/40 px-3 py-2">
          <div className="mb-1 text-xs font-semibold uppercase tracking-wide text-muted">
            Your thinking
          </div>
          <p className="whitespace-pre-wrap text-sm italic text-muted">{answer.thinking}</p>
        </div>
      ) : null}

      {showWhy ? <Disclosure label="Why" text={card.explanation!} /> : null}
      {showAnswer ? <Disclosure label="Answer" text={card.committedAnswer!} /> : null}
    </div>
  );
}
