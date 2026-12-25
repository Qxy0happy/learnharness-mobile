/** Event dispatched after the global notification Stop listener runs. */
export const FOREGROUND_STOP_EVENT = "learnharness:foreground-stop";

export interface ForegroundStopDetail {
  error?: unknown;
}
