import type {
  AppBridge,
  AppError,
  Attachment,
  AttachmentImportResult,
  ConcludePracticeRequest,
  ModelInfo,
  ModelRef,
  PracticeThinkingRequest,
  ProviderConfigInput,
  ProviderConfigView,
  QuestionAnswerRequest,
  Readiness,
  SessionEvent,
  SessionKind,
  SessionSnapshot,
  SessionSummary,
  SettingsView,
  StartTurnRequest,
} from "../bridge/types";

type BridgeMethod = keyof AppBridge;

export interface FakeCall {
  method: BridgeMethod;
  args: unknown[];
}

export interface FakeBridgeOptions {
  sessions?: SessionSummary[];
  settings?: Partial<SettingsView>;
  models?: Record<string, ModelInfo[]>;
  now?: () => Date;
}

export interface FakeBridge extends AppBridge {
  readonly calls: FakeCall[];
  failNext(method: BridgeMethod, error: AppError): void;
  setModels(provider: string, models: ModelInfo[] | AppError): void;
  emitSessionEvent(event: SessionEvent): void;
  emitForegroundStop(): void;
}

const PROVIDER_LABELS: Record<string, string> = {
  "openai-compatible": "OpenAI-compatible",
  anthropic: "Anthropic",
};

const PROVIDER_DEFAULT_BASE_URLS: Record<string, string> = {
  "openai-compatible": "https://api.openai.com/v1",
  anthropic: "https://api.anthropic.com",
};

const DEFAULT_MODELS: Record<string, ModelInfo[]> = {
  "openai-compatible": [
    { id: "gpt-4o-mini", name: "GPT-4o mini" },
    { id: "gpt-4o", name: "GPT-4o" },
  ],
  anthropic: [
    { id: "claude-sonnet-4-5", name: "Claude Sonnet 4.5" },
    { id: "claude-haiku-4-5", name: "Claude Haiku 4.5" },
  ],
};

const SUPPORTED_PROVIDERS = ["openai-compatible", "anthropic"] as const;

function clone<T>(value: T): T {
  return structuredClone(value);
}

function maskKey(key: string): string {
  const chars = Array.from(key);
  if (chars.length <= 8) return "••••••••";
  return `••••••••${chars.slice(-4).join("")}`;
}

function normalizeBaseURL(raw: string): string | null {
  const trimmed = raw.trim();
  if (trimmed === "") return "";
  if (/\s/.test(trimmed)) return null;
  let parsed: URL;
  try {
    parsed = new URL(trimmed);
  } catch {
    return null;
  }
  if (parsed.protocol !== "http:" && parsed.protocol !== "https:") return null;
  if (!parsed.host) return null;
  if (parsed.username || parsed.password) return null;
  if (parsed.search || parsed.hash || trimmed.includes("?")) return null;
  const path = parsed.pathname.replace(/\/+$/, "");
  return `${parsed.protocol}//${parsed.host.toLowerCase()}${path}`;
}

function providerLabel(provider: string): string {
  return PROVIDER_LABELS[provider] ?? provider;
}

function invalidInput(message: string): AppError {
  return { code: "invalid_input", message };
}

function notFound(): AppError {
  return { code: "not_found", message: "Session not found." };
}

export function createFakeBridge(options: FakeBridgeOptions = {}): FakeBridge {
  const now = options.now ?? (() => new Date());
  const clock = () => now().toISOString();

  const sessions = new Map<string, SessionSummary>();
  for (const session of options.sessions ?? []) {
    sessions.set(session.id, clone(session));
  }

  let defaultModel: ModelRef | undefined = options.settings?.defaultModel
    ? { ...options.settings.defaultModel }
    : undefined;

  const providerViews = new Map<string, ProviderConfigView>();
  const keys = new Map<string, string>();
  const initialProviders = options.settings?.providers ?? [];
  for (const provider of SUPPORTED_PROVIDERS) {
    const existing = initialProviders.find((entry) => entry.provider === provider);
    providerViews.set(provider, {
      provider,
      label: existing?.label || providerLabel(provider),
      baseUrl: existing?.baseUrl ?? "",
      defaultBaseUrl: existing?.defaultBaseUrl || PROVIDER_DEFAULT_BASE_URLS[provider],
      hasApiKey: existing?.hasApiKey ?? false,
      maskedApiKey: existing?.maskedApiKey,
    });
  }

  function computeReadiness(): Readiness {
    if (!defaultModel) {
      return {
        ready: false,
        code: "model_missing",
        message: "Choose a model in Settings before starting a Turn.",
      };
    }
    const provider = defaultModel.provider.trim();
    const modelId = defaultModel.modelId.trim();
    const readiness: Readiness = { ready: false, provider, modelId };
    if (!SUPPORTED_PROVIDERS.includes(provider as (typeof SUPPORTED_PROVIDERS)[number])) {
      readiness.code = "provider_missing";
      readiness.message = "Choose a supported provider: openai-compatible or anthropic.";
      return readiness;
    }
    if (modelId === "") {
      readiness.code = "model_missing";
      readiness.message = "Enter a model ID in Settings before starting a Turn.";
      return readiness;
    }
    const view = providerViews.get(provider);
    if (view && view.baseUrl.trim() !== "" && normalizeBaseURL(view.baseUrl) === null) {
      readiness.code = "base_url_invalid";
      readiness.message = `The ${providerLabel(provider)} base URL in Settings is not valid. Use an http:// or https:// address or leave it blank.`;
      return readiness;
    }
    if (!view?.hasApiKey) {
      readiness.code = "api_key_missing";
      readiness.message = `Add an API key for ${providerLabel(provider)} in Settings before starting a Turn.`;
      return readiness;
    }
    readiness.ready = true;
    return readiness;
  }

  function settingsView(): SettingsView {
    const providers = SUPPORTED_PROVIDERS.map((provider) => clone(providerViews.get(provider)!));
    const view: SettingsView = { providers, readiness: computeReadiness() };
    if (defaultModel) view.defaultModel = clone(defaultModel);
    return view;
  }

  const failures = new Map<BridgeMethod, AppError[]>();
  const calls: FakeCall[] = [];
  const modelResults = new Map<string, ModelInfo[] | AppError>();
  for (const [provider, models] of Object.entries(options.models ?? {})) {
    modelResults.set(provider, models);
  }

  let sessionCounter = 0;
  const sessionEventHandlers = new Set<(event: SessionEvent) => void>();
  const foregroundStopHandlers = new Set<() => void>();

  async function invoke<T>(method: BridgeMethod, args: unknown[], work: () => T): Promise<T> {
    calls.push({ method, args });
    const queue = failures.get(method);
    if (queue && queue.length > 0) {
      throw queue.shift()!;
    }
    return clone(work());
  }

  function requireSession(sessionId: string): SessionSummary {
    const found = sessions.get(sessionId);
    if (!found) throw notFound();
    if (found.error) throw found.error;
    return found;
  }

  function snapshotFor(session: SessionSummary): SessionSnapshot {
    return {
      session: clone(session),
      revision: 0,
      transcript: [],
      plan: null,
      pendingQuestions: [],
      practice: null,
      attachments: [],
      activeTurn: null,
      readiness: computeReadiness(),
      canRetry: false,
      nextPracticeAvailable: false,
    };
  }

  const bridge: FakeBridge = {
    calls,

    failNext(method, error) {
      const queue = failures.get(method) ?? [];
      queue.push(error);
      failures.set(method, queue);
    },

    setModels(provider, result) {
      modelResults.set(provider, result);
    },

    emitSessionEvent(event) {
      for (const handler of [...sessionEventHandlers]) handler(clone(event));
    },

    emitForegroundStop() {
      for (const handler of [...foregroundStopHandlers]) handler();
    },

    async listSessions() {
      return invoke("listSessions", [], () =>
        [...sessions.values()].sort((a, b) => b.updatedAt.localeCompare(a.updatedAt)),
      );
    },

    async getSessionSnapshot(sessionId) {
      return invoke("getSessionSnapshot", [sessionId], () =>
        snapshotFor(requireSession(sessionId)),
      );
    },

    async createSession(kind: SessionKind) {
      return invoke("createSession", [kind], () => {
        if (kind !== "teach" && kind !== "practice") {
          throw invalidInput('Choose a session kind: "teach" or "practice".');
        }
        sessionCounter += 1;
        const iso = clock();
        const summary: SessionSummary = {
          id: `sess_created_${sessionCounter}`,
          title: kind === "practice" ? "New Practice Session" : "New Teaching Session",
          kind,
          createdAt: iso,
          updatedAt: iso,
          messageCount: 0,
          phase: "probe",
          pendingQuestion: false,
          pendingProblem: false,
          busy: false,
          compacting: false,
        };
        sessions.set(summary.id, summary);
        return snapshotFor(summary);
      });
    },

    async renameSession(sessionId, title) {
      return invoke("renameSession", [sessionId, title], () => {
        const trimmed = title.trim();
        if (trimmed === "") throw invalidInput("Enter a session title.");
        const session = requireSession(sessionId);
        session.title = trimmed;
        session.updatedAt = clock();
      });
    },

    async deleteSession(sessionId) {
      return invoke("deleteSession", [sessionId], () => {
        if (!sessions.has(sessionId)) throw notFound();
        sessions.delete(sessionId);
      });
    },

    async changeSessionModel(sessionId, model) {
      return invoke("changeSessionModel", [sessionId, model], () => {
        if (!SUPPORTED_PROVIDERS.includes(model.provider as (typeof SUPPORTED_PROVIDERS)[number])) {
          throw invalidInput("Choose a supported provider: openai-compatible or anthropic.");
        }
        if (model.modelId.trim() === "") {
          throw invalidInput("Choose a provider and enter a model ID.");
        }
        return snapshotFor(requireSession(sessionId));
      });
    },

    async startTurn(req: StartTurnRequest) {
      return invoke("startTurn", [req], () => snapshotFor(requireSession(req.sessionId)));
    },

    async stopActiveTurn() {
      return invoke("stopActiveTurn", [], () => false);
    },

    async retryTurn(sessionId) {
      return invoke("retryTurn", [sessionId], () => snapshotFor(requireSession(sessionId)));
    },

    async submitQuestionAnswer(req: QuestionAnswerRequest) {
      return invoke("submitQuestionAnswer", [req], () =>
        snapshotFor(requireSession(req.sessionId)),
      );
    },

    async submitPracticeThinking(req: PracticeThinkingRequest) {
      return invoke("submitPracticeThinking", [req], () =>
        snapshotFor(requireSession(req.sessionId)),
      );
    },

    async concludePracticeProblem(req: ConcludePracticeRequest) {
      return invoke("concludePracticeProblem", [req], () =>
        snapshotFor(requireSession(req.sessionId)),
      );
    },

    async requestNextPracticeProblem(sessionId) {
      return invoke("requestNextPracticeProblem", [sessionId], () =>
        snapshotFor(requireSession(sessionId)),
      );
    },

    async pickAttachments(sessionId) {
      return invoke("pickAttachments", [sessionId], (): AttachmentImportResult => {
        requireSession(sessionId);
        return { groups: [] };
      });
    },

    async listAttachments(sessionId) {
      return invoke("listAttachments", [sessionId], (): Attachment[] => {
        requireSession(sessionId);
        return [];
      });
    },

    async getSettings() {
      return invoke("getSettings", [], () => settingsView());
    },

    async saveProviderConfig(req: ProviderConfigInput) {
      return invoke("saveProviderConfig", [req], () => {
        if (!SUPPORTED_PROVIDERS.includes(req.provider as (typeof SUPPORTED_PROVIDERS)[number])) {
          throw invalidInput("Choose a supported provider: openai-compatible or anthropic.");
        }
        const normalized = normalizeBaseURL(req.baseUrl);
        if (normalized === null) {
          throw invalidInput("base URL must be a valid http:// or https:// address");
        }
        providerViews.get(req.provider)!.baseUrl = normalized;
        return settingsView();
      });
    },

    async saveAPIKey(provider, key) {
      return invoke("saveAPIKey", [provider, key], () => {
        if (!SUPPORTED_PROVIDERS.includes(provider as (typeof SUPPORTED_PROVIDERS)[number])) {
          throw invalidInput("Choose a supported provider: openai-compatible or anthropic.");
        }
        const trimmed = key.trim();
        if (trimmed === "") throw invalidInput("Enter an API key to save.");
        keys.set(provider, trimmed);
        const view = providerViews.get(provider)!;
        view.hasApiKey = true;
        view.maskedApiKey = maskKey(trimmed);
        return settingsView();
      });
    },

    async deleteAPIKey(provider) {
      return invoke("deleteAPIKey", [provider], () => {
        if (!SUPPORTED_PROVIDERS.includes(provider as (typeof SUPPORTED_PROVIDERS)[number])) {
          throw invalidInput("Choose a supported provider: openai-compatible or anthropic.");
        }
        keys.delete(provider);
        const view = providerViews.get(provider)!;
        view.hasApiKey = false;
        view.maskedApiKey = undefined;
        return settingsView();
      });
    },

    async setDefaultModel(model: ModelRef) {
      return invoke("setDefaultModel", [model], () => {
        if (
          !SUPPORTED_PROVIDERS.includes(model.provider as (typeof SUPPORTED_PROVIDERS)[number]) ||
          model.modelId.trim() === ""
        ) {
          throw invalidInput("Choose a provider and enter a model ID.");
        }
        defaultModel = { provider: model.provider, modelId: model.modelId.trim() };
        return settingsView();
      });
    },

    async fetchModels(provider) {
      return invoke("fetchModels", [provider], () => {
        const result = modelResults.get(provider) ?? DEFAULT_MODELS[provider] ?? [];
        if (!Array.isArray(result)) throw result;
        return result;
      });
    },

    onSessionEvent(handler) {
      sessionEventHandlers.add(handler);
      return () => sessionEventHandlers.delete(handler);
    },

    onForegroundStop(handler) {
      foregroundStopHandlers.add(handler);
      return () => foregroundStopHandlers.delete(handler);
    },
  };

  return bridge;
}
