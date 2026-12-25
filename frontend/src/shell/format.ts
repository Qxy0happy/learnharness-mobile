import type { SessionSummary, SettingsView } from "../bridge/types";

export function sessionKindLabel(kind: string): string {
  return kind === "practice" ? "Practice Session" : "Teaching Session";
}

export function formatRecency(iso: string, now: number = Date.now()): string {
  const time = Date.parse(iso);
  if (Number.isNaN(time)) return "Unknown time";
  const diff = Math.max(0, now - time);
  const minute = 60_000;
  const hour = 60 * minute;
  const day = 24 * hour;
  if (diff < minute) return "Just now";
  if (diff < hour) return `${Math.floor(diff / minute)} min ago`;
  if (diff < day) return `${Math.floor(diff / hour)} hr ago`;
  if (diff < 7 * day) return `${Math.floor(diff / day)} d ago`;
  return new Intl.DateTimeFormat(undefined, {
    year: "numeric",
    month: "short",
    day: "numeric",
  }).format(new Date(time));
}

export function sessionHints(session: SessionSummary): string[] {
  const hints: string[] = [];
  if (session.busy) hints.push("Turn running");
  if (session.pendingQuestion) hints.push("Question waiting");
  if (session.pendingProblem) hints.push("Problem waiting");
  if (session.compacting) hints.push("Organizing history");
  return hints;
}

export function providerLabelFor(settings: SettingsView | null, provider: string): string {
  const found = settings?.providers?.find((entry) => entry.provider === provider);
  if (found) return found.label;
  if (provider === "openai-compatible") return "OpenAI-compatible";
  if (provider === "anthropic") return "Anthropic";
  return provider;
}
