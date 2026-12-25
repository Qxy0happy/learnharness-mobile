import type {
  AnsweredOption,
  Attachment,
  QuestionAnswerView,
  QuestionCard,
  QuestionOption,
  TranscriptEntry,
} from "../bridge/types";

/** The six Confidence stops (percent). 50 is the deliberate default. */
export const CONFIDENCE_STOPS: readonly number[] = [0, 30, 50, 70, 90, 100];
export const DEFAULT_CONFIDENCE_INDEX = 2;
export const DEFAULT_CONFIDENCE = CONFIDENCE_STOPS[DEFAULT_CONFIDENCE_INDEX]!;

export const OPTION_LETTERS = "ABCDEFGHIJKLMNOPQRSTUVWXYZ";

export type QuestionKind = "quiz" | "explain" | "ask";
export type QuestionMode = "single-select" | "multi-select" | "text";

export interface PendingDisplayOption {
  option: QuestionOption;
  /** 1-based position in the authored options array. */
  authoredIndex: number;
}

export interface QuestionDisplay {
  options: PendingDisplayOption[];
  optionOrder?: Record<string, number>;
  mode: QuestionMode;
  multiSelect: boolean;
  textMode: boolean;
  shuffled: boolean;
}

/** Tool/kind label vocabulary shared with the desktop question cards. */
export function questionCardLabel(
  card: Pick<QuestionCard, "tool" | "kind" | "questionType">,
): string {
  if (card.tool === "probe") return "Probe";
  if (card.tool === "recall") return "Recall";
  if (card.kind === "quiz") return card.questionType === "predict" ? "Prediction" : "Check";
  if (card.kind === "explain") return "Explain";
  return "Question";
}

export function questionKind(card: Pick<QuestionCard, "tool" | "kind">): QuestionKind {
  if (card.kind === "quiz" || card.kind === "explain" || card.kind === "ask") {
    return card.kind;
  }
  if (card.tool === "quiz" || card.tool === "probe") return "quiz";
  if (card.tool === "explain" || card.tool === "recall") return "explain";
  return "ask";
}

export function questionMode(card: QuestionCard): QuestionMode {
  const options = card.options ?? [];
  const kind = questionKind(card);
  if (card.mode === "single-select" || card.mode === "multi-select" || card.mode === "text") {
    return card.mode;
  }
  if (kind === "explain") return "text";
  if (kind === "ask" && options.length === 0) return "text";
  return card.multiSelect ? "multi-select" : "single-select";
}

/** Teach check questions wait behind a reveal; predictions arrive open. */
export function questionNeedsReveal(card: QuestionCard): boolean {
  return card.revealRequired && card.questionType !== "predict";
}

/** FNV-1a + mulberry32 seeded RNG (the desktop deterministic shuffle seed). */
export function seededRandom(seed: string): () => number {
  let h = 2166136261;
  for (let i = 0; i < seed.length; i++) {
    h ^= seed.charCodeAt(i);
    h = Math.imul(h, 16777619);
  }
  let a = h >>> 0;
  return () => {
    a |= 0;
    a = (a + 0x6d2b79f5) | 0;
    let t = Math.imul(a ^ (a >>> 15), 1 | a);
    t = (t + Math.imul(t ^ (t >>> 7), 61 | t)) ^ t;
    return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
  };
}

/** Fisher–Yates with an injectable RNG. */
export function shuffleOptions<T>(options: T[], rand: () => number = Math.random): T[] {
  const out = [...options];
  for (let i = out.length - 1; i > 0; i--) {
    const j = Math.floor(rand() * (i + 1));
    const temp = out[i]!;
    out[i] = out[j]!;
    out[j] = temp;
  }
  return out;
}

export function optionLetterAt(displayIndex: number): string | undefined {
  return OPTION_LETTERS[displayIndex - 1];
}

/**
 * Deterministic display order for a pending Question. Quiz/probe options are
 * shuffled by `occurrenceKey`; asks/explains keep authored order. Single-select
 * choice questions with 2–26 options also expose a letter → authored-position
 * map snapshot (and show those letters).
 */
export function questionDisplay(card: QuestionCard): QuestionDisplay {
  const authored = (card.options ?? []).map((option, index) => ({
    option,
    authoredIndex: index + 1,
  }));
  const kind = questionKind(card);
  const mode = questionMode(card);
  const multiSelect = mode === "multi-select";
  const textMode = mode === "text";
  const shuffled = kind === "quiz";
  const seed = card.occurrenceKey || card.toolCallId;
  const options = shuffled ? shuffleOptions(authored, seededRandom(seed)) : authored;
  let optionOrder: Record<string, number> | undefined;
  if (
    kind !== "explain" &&
    !multiSelect &&
    !textMode &&
    options.length >= 2 &&
    options.length <= OPTION_LETTERS.length
  ) {
    optionOrder = {};
    options.forEach((item, index) => {
      optionOrder![OPTION_LETTERS[index]!] = item.authoredIndex;
    });
  }
  return { options, optionOrder, mode, multiSelect, textMode, shuffled };
}

export function nearestConfidenceStop(value: number): number {
  let best = 0;
  for (let i = 1; i < CONFIDENCE_STOPS.length; i++) {
    if (Math.abs(CONFIDENCE_STOPS[i]! - value) < Math.abs(CONFIDENCE_STOPS[best]! - value)) {
      best = i;
    }
  }
  return CONFIDENCE_STOPS[best]!;
}

export interface AnsweredDisplayOption {
  label: string;
  value?: string;
  description?: string;
  /** 1-based display position. */
  displayIndex: number;
  selected: boolean;
  correct: boolean | undefined;
}

function selectedValueSet(answer: QuestionAnswerView): Set<string> {
  const set = new Set<string>();
  for (const value of answer.selectedValues ?? []) set.add(value);
  if (set.size === 0) {
    for (const item of answer.selected ?? []) {
      if (item.value !== undefined) set.add(item.value);
      set.add(`label:${item.label}`);
    }
  }
  return set;
}

function matchesAnsweredSelection(
  answer: QuestionAnswerView,
  option: AnsweredOption,
  fallbackValue: string | undefined,
  displayIndex: number,
): boolean {
  const values = selectedValueSet(answer);
  if (option.value !== undefined && values.has(option.value)) return true;
  if (fallbackValue !== undefined && values.has(fallbackValue)) return true;
  if (values.has(`label:${option.label}`)) return true;
  const selected = answer.selected ?? [];
  if (selected.length > 0) {
    return selected.some(
      (item) =>
        item.index === option.index ||
        item.index === displayIndex ||
        (item.value !== undefined &&
          (item.value === option.value || item.value === fallbackValue)) ||
        item.label === option.label,
    );
  }
  return false;
}

/**
 * The answered card's display-order option snapshot. Persisted `answer.options`
 * is already in display order and is never reshuffled; when an older snapshot
 * lacks it, the card's authored options are ordered with the same stable
 * shuffle (and persisted optionOrder, if present, is respected).
 */
export function answeredDisplayOptions(card: QuestionCard): AnsweredDisplayOption[] {
  const answer = card.answer;
  if (!answer) return [];
  const authored = card.options ?? [];
  const kind = questionKind(card);

  let ordered: Array<{ label: string; value?: string; index: number }>;
  if (answer.options && answer.options.length > 0) {
    ordered = answer.options.map((item, i) => ({
      label: item.label,
      value: item.value,
      index: item.index || i + 1,
    }));
  } else if (authored.length > 0) {
    const display = questionDisplay(card);
    ordered = display.options.map(({ option }, i) => ({
      label: option.label,
      value: option.value,
      index: i + 1,
    }));
  } else if (answer.selected && answer.selected.length > 0) {
    ordered = answer.selected.map((item, i) => ({
      label: item.label,
      value: item.value,
      index: item.index || i + 1,
    }));
  } else {
    ordered = [];
  }

  const correctValues = new Set(card.correctValues ?? []);
  const correctByLabel = new Set<string>();
  // Some projections only carry correctValues (authoritative); map them to
  // labels through the authored options so even a partial snapshot highlights
  // the right rows.
  for (const option of authored) {
    if (correctValues.has(option.value)) correctByLabel.add(option.label);
  }

  return ordered.map((item, i) => {
    const displayIndex = i + 1;
    const authoredMatch = authored.find(
      (option) =>
        (item.value !== undefined && option.value === item.value) || option.label === item.label,
    );
    const value = item.value ?? authoredMatch?.value;
    const label = authoredMatch?.label ?? item.label;
    const selected = matchesAnsweredSelection(
      answer,
      { label: item.label, value: item.value, index: item.index },
      authoredMatch?.value,
      displayIndex,
    );
    let correct: boolean | undefined;
    if (kind === "quiz") {
      if (card.correctValues && card.correctValues.length > 0) {
        correct =
          (value !== undefined && correctValues.has(value)) ||
          correctByLabel.has(label) ||
          correctValues.has(item.label);
      } else if (!answer.dontKnow && answer.correct === true && selected) {
        // Older projections without correctValues: the selected rows carry
        // the verdict when the record says the answer was correct.
        correct = selected;
      } else if (!answer.dontKnow && answer.correct === false) {
        correct = false;
      }
    }
    return {
      label,
      value,
      description: authoredMatch?.description,
      displayIndex,
      selected,
      correct,
    };
  });
}

/** Letter shown for an answered option (single-select quiz/ask with letters). */
export function answeredOptionLetter(
  card: QuestionCard,
  answer: QuestionAnswerView,
  displayCount: number,
  displayIndex: number,
): string | undefined {
  const letter = optionLetterAt(displayIndex);
  if (!letter) return undefined;
  const kind = questionKind(card);
  const mode = questionMode(card);
  if (kind === "explain" || mode !== "single-select") return undefined;
  if (answer.optionOrder) {
    return Object.prototype.hasOwnProperty.call(answer.optionOrder, letter) ? letter : undefined;
  }
  if (displayCount >= 2 && displayCount <= OPTION_LETTERS.length) return letter;
  return undefined;
}

export function assistantStatusLabel(status: string | undefined): string | null {
  switch (status) {
    case "failed":
      return "Failed";
    case "cancelled":
      return "Cancelled";
    case "interrupted":
      return "Interrupted";
    default:
      return null;
  }
}

export function assistantStatusMessage(entry: TranscriptEntry): string | null {
  const label = assistantStatusLabel(entry.status);
  if (!label) return null;
  if (entry.error?.message) return entry.error.message;
  switch (entry.status) {
    case "failed":
      return "The model call failed before it could finish. You can retry this Turn.";
    case "cancelled":
      return "This Turn was stopped before it finished.";
    case "interrupted":
      return "This Turn was interrupted before it finished. You can retry it.";
    default:
      return label;
  }
}

export function attachmentKindLabel(kind: string): string {
  if (kind === "pdf") return "PDF";
  if (kind === "text" || kind === "markdown") return "Text";
  return "Unsupported";
}

export function attachmentReadableLabel(attachment: Pick<Attachment, "readable">): string {
  return attachment.readable ? "Readable" : "Not readable";
}

export function practiceOutcomeLabel(outcome: string | undefined): string {
  switch (outcome) {
    case "solved":
      return "Solved";
    case "solvedWithHints":
      return "Solved with hints";
    case "movedOn":
      return "Moved on";
    case "surrendered":
      return "Surrendered";
    case "dismissed":
      return "Dismissed";
    default:
      return outcome ?? "Concluded";
  }
}

export const PRACTICE_OUTCOMES: ReadonlyArray<{ value: string; label: string }> = [
  { value: "solved", label: "Solved" },
  { value: "solvedWithHints", label: "Solved with hints" },
  { value: "movedOn", label: "Moved on" },
  { value: "surrendered", label: "Surrendered" },
];

/**
 * Drops payloads from the wrong Session and accepts only the next contiguous
 * revision. Returns "gap" when the stream skipped ahead (caller reloads the
 * snapshot), "stale" for duplicates/older revisions, and "apply" otherwise.
 */
export function classifySessionEvent(
  event: { sessionId: string; revision: number },
  sessionId: string,
  lastRevision: number,
): "apply" | "stale" | "gap" {
  if (event.sessionId !== sessionId) return "stale";
  if (event.revision <= lastRevision) return "stale";
  if (event.revision === lastRevision + 1) return "apply";
  return "gap";
}
