import { describe, expect, it } from "vitest";
import { normalizeError } from "./errors";

describe("normalizeError", () => {
  it("keeps structured AppError objects as-is", () => {
    expect(normalizeError({ code: "not_found", message: "Session not found." })).toEqual({
      code: "not_found",
      message: "Session not found.",
    });
  });

  it("parses a Wails RuntimeError whose cause is a JSON string", () => {
    const error = Object.assign(new Error("call failed"), {
      name: "RuntimeError",
      cause: JSON.stringify({ code: "corrupt_record", message: "This session could not be read." }),
    });
    expect(normalizeError(error)).toEqual({
      code: "corrupt_record",
      message: "This session could not be read.",
    });
  });

  it("reads a structured cause object directly", () => {
    const error = Object.assign(new Error("wrapped"), {
      cause: { code: "busy", message: "A Turn is already running." },
    });
    expect(normalizeError(error)).toEqual({ code: "busy", message: "A Turn is already running." });
  });

  it("parses a JSON message body when no cause exists", () => {
    const error = new Error(JSON.stringify({ code: "invalid_input", message: "Enter a title." }));
    expect(normalizeError(error)).toEqual({ code: "invalid_input", message: "Enter a title." });
  });

  it("reduces a plain Error to a plain-language message without stack traces", () => {
    const error = new Error("Could not use this network");
    error.stack = "Error: Could not use this network\n    at secret.ts:12:4";
    const normalized = normalizeError(error);
    expect(normalized).toEqual({ code: "error", message: "Could not use this network" });
    expect(normalized.message).not.toContain("secret.ts");
  });

  it("never throws or exposes raw payloads for unknown values", () => {
    expect(normalizeError(undefined)).toEqual({
      code: "error",
      message: "Something went wrong. Try again.",
    });
    expect(normalizeError("plain string")).toEqual({
      code: "error",
      message: "Something went wrong. Try again.",
    });
    expect(normalizeError(new Error(""))).toEqual({
      code: "error",
      message: "Something went wrong. Try again.",
    });
  });

  it("ignores malformed JSON causes and falls back to the error message", () => {
    const error = Object.assign(new Error("Request failed"), { cause: "{not json" });
    expect(normalizeError(error)).toEqual({ code: "error", message: "Request failed" });
  });

  it("falls back to a plain message when structured cause has no message", () => {
    const error = Object.assign(new Error("Network unavailable"), {
      cause: JSON.stringify({ code: "provider_error" }),
    });
    expect(normalizeError(error)).toEqual({
      code: "provider_error",
      message: "Network unavailable",
    });
  });
});
