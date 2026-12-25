import { useState } from "react";
import type { CompactionNotice } from "../bridge/types";
import { Markdown } from "./Markdown";

/**
 * Muted Compaction notice at the cut point. The full earlier transcript stays
 * visible; the summary is expandable in place.
 */
export function CompactionCard({ notice }: { notice: CompactionNotice }) {
  const [open, setOpen] = useState(false);
  return (
    <div
      data-testid="compaction-notice"
      className="rounded-xl border border-border/60 bg-surface/40 px-3 py-2 text-sm text-muted"
    >
      <div className="flex items-center justify-between gap-2">
        <span className="text-xs font-semibold uppercase tracking-wide">Compaction</span>
        <button
          type="button"
          aria-expanded={open}
          onClick={() => setOpen((value) => !value)}
          className="session-focus inline-flex min-h-9 items-center rounded-lg px-2 text-xs font-medium text-foreground hover:bg-elevated"
        >
          {open ? "Hide summary" : "Show summary"}
        </button>
      </div>
      <p className="mt-1">
        Earlier messages were summarized to keep this Session going. The full history remains
        visible.
        {notice.tokensBefore > 0 ? (
          <span> About {notice.tokensBefore.toLocaleString()} tokens were compacted.</span>
        ) : null}
      </p>
      {open ? (
        <div className="mt-2 rounded-lg border border-border/60 bg-background/50 p-3">
          <Markdown text={notice.summary} className="lh-prose-compact" />
        </div>
      ) : null}
    </div>
  );
}
