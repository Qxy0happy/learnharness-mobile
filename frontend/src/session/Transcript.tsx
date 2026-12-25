import type { ReactNode } from "react";
import type {
  Attachment,
  ConcludePracticeRequest,
  PracticeThinkingRequest,
  QuestionAnswerRequest,
  SessionSnapshot,
  TranscriptEntry,
} from "../bridge/types";
import { AnsweredQuestionCard } from "./AnsweredQuestionCard";
import { CompactionCard } from "./CompactionCard";
import { Markdown } from "./Markdown";
import { PlanCard } from "./PlanCard";
import { PracticeProblemCard, PracticeThinkingCard } from "./PracticeCards";
import {
  assistantStatusLabel,
  assistantStatusMessage,
  attachmentKindLabel,
  attachmentReadableLabel,
} from "./sessionModel";

export interface StreamingTurnView {
  turnId: string;
  text: string;
}

export interface TranscriptProps {
  sessionId: string;
  snapshot: SessionSnapshot;
  streaming: StreamingTurnView | null;
  busy?: boolean;
  onSubmitAnswer: (request: QuestionAnswerRequest) => Promise<void>;
  onSubmitPracticeThinking: (request: PracticeThinkingRequest) => Promise<void>;
  onConcludePractice: (request: ConcludePracticeRequest) => Promise<void>;
}

function LearnerMessageEntry({ text, attachments }: { text: string; attachments: Attachment[] }) {
  return (
    <div
      data-testid="learner-message"
      className="rounded-r-2xl border-l-4 border-muted/40 bg-surface px-3 py-2"
    >
      <div className="mb-1 text-xs font-semibold uppercase tracking-wide text-muted">You</div>
      <p className="whitespace-pre-wrap break-words text-base text-foreground">{text}</p>
      {attachments.length > 0 ? (
        <ul aria-label="Referenced attachments" className="mt-2 flex flex-wrap gap-1.5">
          {attachments.map((attachment) => (
            <li
              key={attachment.id}
              className="max-w-full min-w-0 break-words rounded-lg border border-border bg-background/40 px-2 py-1 text-xs text-muted"
            >
              <span className="break-words font-medium text-foreground">
                {attachment.displayName}
              </span>
              {" · "}
              {attachmentKindLabel(attachment.kind)}
              {" · "}
              {attachmentReadableLabel(attachment)}
            </li>
          ))}
        </ul>
      ) : null}
    </div>
  );
}

function AssistantTextEntry({ entry }: { entry: TranscriptEntry }) {
  const statusLabel = assistantStatusLabel(entry.status);
  const statusMessage = assistantStatusMessage(entry);
  const text = entry.text ?? "";
  return (
    <div data-testid="assistant-entry" data-status={entry.status ?? "complete"}>
      {statusLabel ? (
        <div className="mb-1">
          <span className="inline-flex items-center rounded-full border border-error/50 px-2 py-0.5 text-xs font-semibold uppercase tracking-wide text-error">
            {statusLabel}
          </span>
        </div>
      ) : null}
      {text.trim() ? <Markdown text={text} /> : null}
      {statusMessage ? (
        <p
          data-testid="assistant-error"
          className="mt-2 rounded-xl border border-error/50 bg-background/40 px-3 py-2 break-words text-sm text-error"
        >
          {statusMessage}
        </p>
      ) : null}
    </div>
  );
}

function ReadingThinkingEntry({ text }: { text: string }) {
  return (
    <div
      data-testid="reading-thinking-entry"
      className="rounded-r-2xl border-l-4 border-muted/40 bg-surface px-3 py-2"
    >
      <div className="mb-1 text-xs font-semibold uppercase tracking-wide text-muted">
        Your thinking
      </div>
      <p className="whitespace-pre-wrap break-words text-base italic text-foreground/70">{text}</p>
    </div>
  );
}

function entryKey(entry: TranscriptEntry, index: number): string {
  return entry.id || `${entry.kind}-${index}`;
}

/**
 * Renders the learner-visible transcript projection in order. Raw tool calls
 * and results never appear; they surface through answered Question cards,
 * inline Plan cards, Practice cards, Thinking entries and Compaction notices.
 */
export function Transcript({
  sessionId,
  snapshot,
  streaming,
  busy = false,
  onSubmitAnswer,
  onSubmitPracticeThinking,
  onConcludePractice,
}: TranscriptProps) {
  const entries = snapshot.transcript ?? [];

  let lastPlanIndex = -1;
  for (let i = entries.length - 1; i >= 0; i--) {
    const entry = entries[i]!;
    if (entry.kind === "plan" && entry.plan) {
      lastPlanIndex = i;
      break;
    }
  }

  let activePracticeId = snapshot.practice?.activeProblemCallId;
  if (!activePracticeId && !snapshot.practice?.paused) {
    for (let i = entries.length - 1; i >= 0; i--) {
      const entry = entries[i]!;
      if (entry.kind === "practice_problem" && entry.practice && !entry.practice.concluded) {
        activePracticeId = entry.practice.problemCallId;
        break;
      }
    }
  }

  const rendered: ReactNode[] = [];
  entries.forEach((entry, index) => {
    const key = entryKey(entry, index);
    switch (entry.kind) {
      case "learner_message":
        rendered.push(
          <LearnerMessageEntry
            key={key}
            text={entry.text ?? ""}
            attachments={entry.attachments ?? []}
          />,
        );
        break;
      case "assistant_text":
        rendered.push(<AssistantTextEntry key={key} entry={entry} />);
        break;
      case "reading_thinking":
        if ((entry.text ?? "").trim()) {
          rendered.push(<ReadingThinkingEntry key={key} text={entry.text ?? ""} />);
        }
        break;
      case "question":
        if (entry.question) {
          rendered.push(<AnsweredQuestionCard key={key} card={entry.question} />);
        }
        break;
      case "plan":
        if (entry.plan && index === lastPlanIndex) {
          rendered.push(<PlanCard key={key} plan={entry.plan} />);
        }
        break;
      case "practice_problem":
        if (entry.practice) {
          rendered.push(
            <PracticeProblemCard
              key={key}
              sessionId={sessionId}
              card={entry.practice}
              isActive={
                activePracticeId === entry.practice.problemCallId && !entry.practice.concluded
              }
              disabled={busy}
              onSubmitThinking={onSubmitPracticeThinking}
              onConclude={onConcludePractice}
            />,
          );
        }
        break;
      case "practice_thinking":
        if ((entry.text ?? "").trim()) {
          rendered.push(<PracticeThinkingCard key={key} text={entry.text ?? ""} />);
        }
        break;
      case "compaction":
        if (entry.compaction) {
          rendered.push(<CompactionCard key={key} notice={entry.compaction} />);
        }
        break;
      default:
        break;
    }
  });

  const hasPlanEntry = lastPlanIndex >= 0;
  const fallbackPlan =
    !hasPlanEntry && snapshot.plan && (snapshot.plan.nodes?.length ?? 0) > 0 ? snapshot.plan : null;

  return (
    <div data-testid="transcript" className="flex flex-col gap-3">
      {rendered}
      {fallbackPlan ? <PlanCard plan={fallbackPlan} /> : null}
      {streaming ? (
        <div data-testid="streaming-assistant" aria-live="polite">
          {streaming.text ? (
            <Markdown text={streaming.text} streaming />
          ) : (
            <p className="text-sm text-muted">Writing…</p>
          )}
        </div>
      ) : null}
    </div>
  );
}
