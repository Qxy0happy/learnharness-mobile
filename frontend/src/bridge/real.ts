import { Events } from "@wailsio/runtime";
import { SessionEvent as SessionEventName } from "../../bindings/events/index.js";
import * as ServiceBindings from "../../bindings/github.com/Qxy0happy/learnharness-mobile/internal/app/index.js";
import { normalizeError } from "./errors";
import type {
  AppBridge,
  Attachment,
  AttachmentImportResult,
  ModelInfo,
  SessionEvent,
  SessionKind,
  SessionSnapshot,
  SessionSummary,
  SettingsView,
} from "./types";

export type WailsService = typeof ServiceBindings.Service;

export interface WailsEventBus {
  On(name: string, callback: (event: { data: unknown }) => void): () => void;
}

export interface WailsBridgeDeps {
  service?: WailsService;
  events?: WailsEventBus;
}

/**
 * Real bridge: wraps the generated Wails service bindings and event bus.
 * This is the only module that imports @wailsio/runtime or generated bindings.
 */
export function createWailsBridge(deps: WailsBridgeDeps = {}): AppBridge {
  const service = deps.service ?? ServiceBindings.Service;
  const events = deps.events ?? (Events as unknown as WailsEventBus);

  async function call<T>(work: () => Promise<T>): Promise<T> {
    try {
      return await work();
    } catch (error) {
      throw normalizeError(error);
    }
  }

  function snapshotOf(work: () => Promise<SessionSnapshot>): Promise<SessionSnapshot> {
    return call(work);
  }

  return {
    listSessions: () =>
      call(async () => ((await service.ListSessions()) ?? []) as SessionSummary[]),

    getSessionSnapshot: (sessionId: string) =>
      snapshotOf(() => service.GetSessionSnapshot(sessionId)),

    createSession: (kind: SessionKind) => snapshotOf(() => service.CreateSession(kind)),

    renameSession: (sessionId: string, title: string) =>
      call(async () => {
        await service.RenameSession(sessionId, title);
      }),

    deleteSession: (sessionId: string) =>
      call(async () => {
        await service.DeleteSession(sessionId);
      }),

    changeSessionModel: (sessionId, model) =>
      snapshotOf(() => service.ChangeSessionModel(sessionId, model)),

    startTurn: (req) => snapshotOf(() => service.StartTurn(req)),

    stopActiveTurn: () => call(() => service.StopActiveTurn()),

    retryTurn: (sessionId) => snapshotOf(() => service.RetryTurn(sessionId)),

    submitQuestionAnswer: (req) => snapshotOf(() => service.SubmitQuestionAnswer(req)),

    submitPracticeThinking: (req) => snapshotOf(() => service.SubmitPracticeThinking(req)),

    concludePracticeProblem: (req) => snapshotOf(() => service.ConcludePracticeProblem(req)),

    requestNextPracticeProblem: (sessionId) =>
      snapshotOf(() => service.RequestNextPracticeProblem(sessionId)),

    pickAttachments: (sessionId) =>
      call<AttachmentImportResult>(() => service.PickAttachments(sessionId)),

    listAttachments: (sessionId) =>
      call(async () => ((await service.ListAttachments(sessionId)) ?? []) as Attachment[]),

    getSettings: () => call<SettingsView>(() => service.GetSettings()),

    saveProviderConfig: (req) => call<SettingsView>(() => service.SaveProviderConfig(req)),

    saveAPIKey: (provider, key) => call<SettingsView>(() => service.SaveAPIKey(provider, key)),

    deleteAPIKey: (provider) => call<SettingsView>(() => service.DeleteAPIKey(provider)),

    setDefaultModel: (model) => call<SettingsView>(() => service.SetDefaultModel(model)),

    fetchModels: (provider) =>
      call(async () => ((await service.FetchModels(provider)) ?? []) as ModelInfo[]),

    onSessionEvent: (handler) =>
      events.On(SessionEventName, (event) => handler(event.data as SessionEvent)),

    onForegroundStop: (handler) => events.On("android:foregroundService:stop", () => handler()),
  };
}
