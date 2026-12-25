import { describe, expect, it, vi } from "vitest";
import { createWailsBridge, type WailsEventBus, type WailsService } from "./real";

function fakeEventBus() {
  const handlers = new Map<string, Set<(event: { data: unknown }) => void>>();
  const unsubscribes: Array<ReturnType<typeof vi.fn>> = [];
  const bus: WailsEventBus = {
    On(name, callback) {
      const set = handlers.get(name) ?? new Set();
      set.add(callback);
      handlers.set(name, set);
      const off = vi.fn(() => set.delete(callback));
      unsubscribes.push(off);
      return off;
    },
  };
  return {
    bus,
    unsubscribes,
    fire(name: string, data: unknown) {
      for (const handler of [...(handlers.get(name) ?? [])]) handler({ data });
    },
    count(name: string) {
      return handlers.get(name)?.size ?? 0;
    },
  };
}

function serviceStub(overrides: Partial<Record<keyof WailsService, unknown>>): WailsService {
  return overrides as unknown as WailsService;
}

describe("createWailsBridge", () => {
  it("forwards calls and turns null lists into empty arrays", async () => {
    const ListSessions = vi.fn(async () => null);
    const FetchModels = vi.fn(async () => null);
    const ListAttachments = vi.fn(async () => null);
    const SaveAPIKey = vi.fn(async () => ({ providers: [], readiness: { ready: false } }));
    const service = serviceStub({ ListSessions, FetchModels, ListAttachments, SaveAPIKey });
    const bridge = createWailsBridge({ service, events: fakeEventBus().bus });

    await expect(bridge.listSessions()).resolves.toEqual([]);
    await expect(bridge.fetchModels("anthropic")).resolves.toEqual([]);
    await expect(bridge.listAttachments("s1")).resolves.toEqual([]);
    await bridge.saveAPIKey("anthropic", "sk-test");
    expect(FetchModels).toHaveBeenCalledWith("anthropic");
    expect(ListAttachments).toHaveBeenCalledWith("s1");
    expect(SaveAPIKey).toHaveBeenCalledWith("anthropic", "sk-test");
  });

  it("normalizes a Wails RuntimeError with a JSON string cause", async () => {
    const failure = Object.assign(new Error("call failed"), {
      name: "RuntimeError",
      cause: JSON.stringify({ code: "storage_error", message: "Could not read your Sessions." }),
    });
    const service = serviceStub({ ListSessions: vi.fn(async () => Promise.reject(failure)) });
    const bridge = createWailsBridge({ service, events: fakeEventBus().bus });

    await expect(bridge.listSessions()).rejects.toEqual({
      code: "storage_error",
      message: "Could not read your Sessions.",
    });
  });

  it("normalizes a plain error into a plain-language AppError", async () => {
    const service = serviceStub({
      CreateSession: vi.fn(async () => Promise.reject(new Error("IPC channel closed"))),
    });
    const bridge = createWailsBridge({ service, events: fakeEventBus().bus });

    await expect(bridge.createSession("teach")).rejects.toEqual({
      code: "error",
      message: "IPC channel closed",
    });
  });

  it("delivers session events and foreground-service stop events", () => {
    const bus = fakeEventBus();
    const bridge = createWailsBridge({ service: serviceStub({}), events: bus.bus });
    const onSession = vi.fn();
    const onStop = vi.fn();

    const offSession = bridge.onSessionEvent(onSession);
    const offStop = bridge.onForegroundStop(onStop);
    expect(bus.count("session:event")).toBe(1);
    expect(bus.count("android:foregroundService:stop")).toBe(1);

    const payload = {
      sessionId: "s1",
      revision: 2,
      type: "assistant_text",
      text: "Hello",
    };
    bus.fire("session:event", payload);
    bus.fire("android:foregroundService:stop", {});
    expect(onSession).toHaveBeenCalledWith(payload);
    expect(onStop).toHaveBeenCalledTimes(1);

    offSession();
    offStop();
    expect(bus.count("session:event")).toBe(0);
    expect(bus.count("android:foregroundService:stop")).toBe(0);
  });
});
