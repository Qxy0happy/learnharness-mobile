import type { AppError } from "./types";

const FALLBACK_MESSAGE = "Something went wrong. Try again.";

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === "object" && value !== null;
}

function nonEmptyString(value: unknown): string | null {
  return typeof value === "string" && value.trim() !== "" ? value.trim() : null;
}

interface StructuredFields {
  code?: string;
  message?: string;
}

/** Extracts `{code, message}` fields from an object, a JSON string, or a JSON error message. */
function structuredFields(value: unknown): StructuredFields | null {
  if (typeof value === "string") {
    const trimmed = value.trim();
    if (!trimmed.startsWith("{")) return null;
    try {
      return structuredFields(JSON.parse(trimmed));
    } catch {
      return null;
    }
  }
  if (!isRecord(value)) return null;
  const code = nonEmptyString(value.code);
  const message = nonEmptyString(value.message);
  if (!code && !message) return null;
  return { ...(code ? { code } : {}), ...(message ? { message } : {}) };
}

/**
 * Normalizes anything thrown across the Wails boundary (or by a fake bridge)
 * into a plain-language AppError. Stack traces and raw error dumps never leak.
 */
export function normalizeError(error: unknown): AppError {
  if (isRecord(error)) {
    const ownMessage = nonEmptyString(error.message);
    const ownCode = nonEmptyString(error.code);

    if (ownMessage && ownCode && !(error instanceof Error)) {
      return { code: ownCode, message: ownMessage };
    }

    if ("cause" in error) {
      const cause = structuredFields(error.cause);
      if (cause) {
        return {
          code: cause.code ?? ownCode ?? "error",
          message: cause.message ?? ownMessage ?? FALLBACK_MESSAGE,
        };
      }
    }

    if (ownMessage) {
      const parsed = structuredFields(ownMessage);
      if (parsed) {
        return {
          code: parsed.code ?? ownCode ?? "error",
          message: parsed.message ?? ownMessage,
        };
      }
      return { code: ownCode ?? "error", message: ownMessage };
    }
  }
  return { code: "error", message: FALLBACK_MESSAGE };
}
