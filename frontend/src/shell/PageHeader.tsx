import type { ReactNode } from "react";

interface PageHeaderProps {
  title: string;
  onBack?: () => void;
  backLabel?: string;
  action?: ReactNode;
}

export function PageHeader({ title, onBack, backLabel = "Back", action }: PageHeaderProps) {
  return (
    <header className="sticky top-0 z-10 border-b border-border bg-background/95 pt-[env(safe-area-inset-top)] backdrop-blur">
      <div className="mx-auto flex min-h-14 w-full max-w-[480px] items-center gap-2 px-3">
        {onBack ? (
          <button
            type="button"
            onClick={onBack}
            aria-label={backLabel}
            className="inline-flex min-h-11 min-w-11 shrink-0 items-center justify-center gap-1 rounded-lg px-2 text-sm font-medium text-foreground hover:bg-elevated session-focus"
          >
            <span aria-hidden="true">←</span>
            <span>{backLabel}</span>
          </button>
        ) : null}
        <h1 className="min-w-0 flex-1 truncate text-lg font-semibold text-foreground">{title}</h1>
        {action ? <div className="shrink-0">{action}</div> : null}
      </div>
    </header>
  );
}
