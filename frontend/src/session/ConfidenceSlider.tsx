import { useId } from "react";
import { CONFIDENCE_STOPS, DEFAULT_CONFIDENCE_INDEX, nearestConfidenceStop } from "./sessionModel";

export interface ConfidenceSliderProps {
  value: number;
  disabled?: boolean;
  onChange: (value: number) => void;
}

/**
 * The six-stop Confidence slider: 0/30/50/70/90/100 percent, default 50.
 * Disabled while "I don't know" is selected. Arrow keys step the stops.
 */
export function ConfidenceSlider({ value, disabled = false, onChange }: ConfidenceSliderProps) {
  const id = useId();
  const stopIndex = CONFIDENCE_STOPS.indexOf(value);
  const currentIndex = stopIndex >= 0 ? stopIndex : DEFAULT_CONFIDENCE_INDEX;

  function step(direction: 1 | -1) {
    if (disabled) return;
    const next = Math.max(0, Math.min(CONFIDENCE_STOPS.length - 1, currentIndex + direction));
    onChange(CONFIDENCE_STOPS[next]!);
  }

  return (
    <div className="flex items-center gap-3">
      <label
        htmlFor={id}
        className={
          disabled
            ? "shrink-0 text-xs font-semibold uppercase tracking-wide text-muted/60"
            : "shrink-0 text-xs font-semibold uppercase tracking-wide text-muted"
        }
      >
        Confidence
      </label>
      <input
        id={id}
        type="range"
        min={0}
        max={100}
        step={1}
        value={value}
        disabled={disabled}
        aria-valuetext={disabled ? "Unavailable" : `${value} percent`}
        onChange={(event) => onChange(nearestConfidenceStop(Number(event.target.value)))}
        onKeyDown={(event) => {
          if (event.key === "ArrowRight" || event.key === "ArrowUp") {
            event.preventDefault();
            step(1);
          } else if (event.key === "ArrowLeft" || event.key === "ArrowDown") {
            event.preventDefault();
            step(-1);
          }
        }}
        className="h-11 min-w-0 flex-1 cursor-pointer accent-foreground disabled:cursor-not-allowed disabled:opacity-40"
      />
      <span
        aria-hidden="true"
        className={
          disabled
            ? "w-10 shrink-0 text-right font-mono text-sm tabular-nums text-muted/60"
            : "w-10 shrink-0 text-right font-mono text-sm tabular-nums text-foreground"
        }
      >
        {disabled ? "—" : `${value}%`}
      </span>
    </div>
  );
}
