import { useCallback, useEffect, useId, useState, type FormEvent } from "react";
import { useBridge } from "../bridge/context";
import { normalizeError } from "../bridge/errors";
import type { AppError, ModelInfo, SettingsView } from "../bridge/types";
import { PageHeader } from "../shell/PageHeader";
import { providerLabelFor } from "../shell/format";
import { useNavigation } from "../shell/navigation";

type LoadState = "loading" | "ready" | "error";

const cardClass = "rounded-xl border border-border bg-surface p-4";
const inputClass =
  "min-h-11 w-full rounded-lg border border-border bg-background px-3 text-base text-foreground placeholder:text-muted session-focus disabled:opacity-60";
const primaryButtonClass =
  "inline-flex min-h-11 items-center justify-center rounded-lg bg-foreground px-4 text-sm font-semibold text-background hover:opacity-90 disabled:opacity-60 session-focus";
const secondaryButtonClass =
  "inline-flex min-h-11 items-center justify-center rounded-lg border border-border px-4 text-sm font-medium text-foreground hover:bg-elevated disabled:opacity-60 session-focus";
const destructiveButtonClass =
  "inline-flex min-h-11 items-center justify-center rounded-lg border border-error/60 px-4 text-sm font-medium text-error hover:bg-elevated disabled:opacity-60 session-focus";
const errorClass = "text-sm text-error";
const statusClass = "text-sm text-success";

function readinessText(settings: SettingsView): string {
  const readiness = settings.readiness;
  if (readiness.ready) {
    if (readiness.message) return readiness.message;
    const provider = readiness.provider ?? settings.defaultModel?.provider ?? "";
    const modelId = readiness.modelId ?? settings.defaultModel?.modelId ?? "";
    return `Ready to start a Turn with ${providerLabelFor(settings, provider)} · ${modelId}.`;
  }
  return readiness.message || "Complete the settings below before starting a Turn.";
}

export default function SettingsPage() {
  const bridge = useBridge();
  const { back } = useNavigation();

  const [settings, setSettings] = useState<SettingsView | null>(null);
  const [loadState, setLoadState] = useState<LoadState>("loading");
  const [loadError, setLoadError] = useState<AppError | null>(null);

  const [selectedProvider, setSelectedProvider] = useState("openai-compatible");
  const [baseUrlInput, setBaseUrlInput] = useState("");
  const [savingProvider, setSavingProvider] = useState(false);
  const [providerError, setProviderError] = useState<AppError | null>(null);
  const [providerStatus, setProviderStatus] = useState<string | null>(null);

  const [keyInput, setKeyInput] = useState("");
  const [savingKey, setSavingKey] = useState(false);
  const [deletingKey, setDeletingKey] = useState(false);
  const [keyError, setKeyError] = useState<AppError | null>(null);
  const [keyStatus, setKeyStatus] = useState<string | null>(null);

  const [models, setModels] = useState<ModelInfo[]>([]);
  const [fetchingModels, setFetchingModels] = useState(false);
  const [modelsError, setModelsError] = useState<AppError | null>(null);
  const [modelIdInput, setModelIdInput] = useState("");
  const [savingModel, setSavingModel] = useState(false);
  const [modelError, setModelError] = useState<AppError | null>(null);
  const [modelStatus, setModelStatus] = useState<string | null>(null);

  const baseUrlId = useId();
  const baseUrlHintId = useId();
  const keyId = useId();
  const modelIdFieldId = useId();
  const modelHintId = useId();

  const load = useCallback(async () => {
    setLoadState("loading");
    setLoadError(null);
    try {
      const view = await bridge.getSettings();
      setSettings(view);
      const providers = view.providers ?? [];
      const preferred =
        view.defaultModel &&
        providers.some((provider) => provider.provider === view.defaultModel?.provider)
          ? view.defaultModel.provider
          : (providers[0]?.provider ?? "openai-compatible");
      setSelectedProvider(preferred);
      const config = providers.find((provider) => provider.provider === preferred);
      setBaseUrlInput(config?.baseUrl ?? "");
      setModelIdInput(view.defaultModel?.provider === preferred ? view.defaultModel.modelId : "");
      setLoadState("ready");
    } catch (error) {
      setLoadError(normalizeError(error));
      setLoadState("error");
    }
  }, [bridge]);

  useEffect(() => {
    void load();
  }, [load]);

  if (loadState === "loading") {
    return (
      <>
        <PageHeader title="Settings" onBack={back} />
        <main className="mx-auto w-full max-w-[480px] px-4 pt-4 pb-[calc(env(safe-area-inset-bottom)+1.5rem)]">
          <p role="status" className="text-base text-muted">
            Loading settings…
          </p>
        </main>
      </>
    );
  }

  if (loadState === "error" || !settings) {
    return (
      <>
        <PageHeader title="Settings" onBack={back} />
        <main className="mx-auto w-full max-w-[480px] px-4 pt-4 pb-[calc(env(safe-area-inset-bottom)+1.5rem)]">
          <div
            role="alert"
            className="rounded-xl border border-error/60 bg-surface p-4 text-sm text-error"
          >
            <p className="break-words text-base">
              {loadError?.message ?? "Could not load your settings."}
            </p>
            <button
              type="button"
              onClick={() => void load()}
              className={`mt-3 ${secondaryButtonClass}`}
            >
              Retry
            </button>
          </div>
        </main>
      </>
    );
  }

  const providers = settings.providers ?? [];
  const config = providers.find((provider) => provider.provider === selectedProvider) ?? null;
  const currentDefault = settings.defaultModel
    ? `Default model: ${settings.defaultModel.modelId} (${providerLabelFor(settings, settings.defaultModel.provider)})`
    : "No default model saved.";

  function selectProvider(provider: string) {
    setSelectedProvider(provider);
    const nextConfig = settings?.providers?.find((entry) => entry.provider === provider);
    setBaseUrlInput(nextConfig?.baseUrl ?? "");
    setModelIdInput(
      settings?.defaultModel?.provider === provider ? settings.defaultModel.modelId : "",
    );
    setProviderError(null);
    setProviderStatus(null);
    setKeyInput("");
    setKeyError(null);
    setKeyStatus(null);
    setModels([]);
    setModelsError(null);
    setModelError(null);
    setModelStatus(null);
  }

  async function saveProvider(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (savingProvider) return;
    setSavingProvider(true);
    setProviderError(null);
    setProviderStatus(null);
    try {
      const updated = await bridge.saveProviderConfig({
        provider: selectedProvider,
        baseUrl: baseUrlInput,
      });
      setSettings(updated);
      const updatedConfig = updated.providers?.find(
        (provider) => provider.provider === selectedProvider,
      );
      setBaseUrlInput(updatedConfig?.baseUrl ?? "");
      setProviderStatus("Provider saved.");
    } catch (error) {
      setProviderError(normalizeError(error));
    } finally {
      setSavingProvider(false);
    }
  }

  async function saveKey(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (savingKey) return;
    setSavingKey(true);
    setKeyError(null);
    setKeyStatus(null);
    try {
      const updated = await bridge.saveAPIKey(selectedProvider, keyInput);
      setSettings(updated);
      setKeyInput("");
      setKeyStatus("API key saved.");
    } catch (error) {
      setKeyError(normalizeError(error));
    } finally {
      setSavingKey(false);
    }
  }

  async function deleteKey() {
    if (deletingKey) return;
    setDeletingKey(true);
    setKeyError(null);
    setKeyStatus(null);
    try {
      const updated = await bridge.deleteAPIKey(selectedProvider);
      setSettings(updated);
      setKeyInput("");
      setKeyStatus("API key deleted.");
    } catch (error) {
      setKeyError(normalizeError(error));
    } finally {
      setDeletingKey(false);
    }
  }

  async function fetchModels() {
    if (fetchingModels) return;
    setFetchingModels(true);
    setModelsError(null);
    setModels([]);
    try {
      const list = await bridge.fetchModels(selectedProvider);
      setModels(list);
    } catch (error) {
      const normalized = normalizeError(error);
      setModelsError({
        code: normalized.code,
        message: `Could not fetch models: ${normalized.message} You can still enter a model ID manually.`,
      });
    } finally {
      setFetchingModels(false);
    }
  }

  async function saveDefaultModel(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (savingModel) return;
    setSavingModel(true);
    setModelError(null);
    setModelStatus(null);
    try {
      const updated = await bridge.setDefaultModel({
        provider: selectedProvider,
        modelId: modelIdInput,
      });
      setSettings(updated);
      if (updated.defaultModel) {
        setModelIdInput(updated.defaultModel.modelId);
      }
      setModelStatus("Default model saved.");
    } catch (error) {
      setModelError(normalizeError(error));
    } finally {
      setSavingModel(false);
    }
  }

  const keyBusy = savingKey || deletingKey;

  return (
    <>
      <PageHeader title="Settings" onBack={back} />
      <main className="mx-auto flex w-full max-w-[480px] flex-col gap-4 px-4 pt-4 pb-[calc(env(safe-area-inset-bottom)+1.5rem)]">
        <div
          role="status"
          aria-label="Readiness"
          className={`rounded-xl border p-4 ${
            settings.readiness.ready
              ? "border-success/60 bg-surface"
              : "border-warning/60 bg-surface"
          }`}
        >
          <p
            className={`break-words text-sm ${
              settings.readiness.ready ? "text-success" : "text-foreground"
            }`}
          >
            {readinessText(settings)}
          </p>
        </div>

        <section className={cardClass}>
          <h2 id="provider-heading" className="text-lg font-semibold text-foreground">
            Provider
          </h2>
          <form
            onSubmit={(event) => void saveProvider(event)}
            className="mt-3 flex flex-col gap-3"
            noValidate
          >
            <fieldset>
              <legend className="text-sm font-medium text-foreground">Provider</legend>
              <div className="mt-2 flex flex-col gap-2">
                {providers.map((provider) => (
                  <label
                    key={provider.provider}
                    className="flex min-h-11 cursor-pointer items-center gap-3 rounded-lg border border-border bg-background px-3 text-base text-foreground"
                  >
                    <input
                      type="radio"
                      name="provider"
                      value={provider.provider}
                      checked={selectedProvider === provider.provider}
                      onChange={() => selectProvider(provider.provider)}
                      className="h-5 w-5 shrink-0 accent-foreground"
                    />
                    <span className="break-words">{provider.label}</span>
                  </label>
                ))}
              </div>
            </fieldset>

            {config ? (
              <div className="flex flex-col gap-1">
                <label htmlFor={baseUrlId} className="text-sm font-medium text-foreground">
                  Base URL
                </label>
                <input
                  id={baseUrlId}
                  type="text"
                  inputMode="url"
                  autoCapitalize="none"
                  autoCorrect="off"
                  spellCheck={false}
                  aria-describedby={baseUrlHintId}
                  value={baseUrlInput}
                  disabled={savingProvider}
                  placeholder={config.defaultBaseUrl}
                  onChange={(event) => {
                    setBaseUrlInput(event.target.value);
                    setProviderError(null);
                    setProviderStatus(null);
                  }}
                  className={inputClass}
                />
                <p id={baseUrlHintId} className="text-sm text-muted">
                  {`Leave blank to use the standard endpoint: ${config.defaultBaseUrl}.`}
                </p>
              </div>
            ) : null}

            {providerError ? (
              <p role="alert" className={errorClass}>
                {providerError.message}
              </p>
            ) : null}
            {providerStatus ? <p className={statusClass}>{providerStatus}</p> : null}

            <div>
              <button
                type="submit"
                disabled={savingProvider || !config}
                className={primaryButtonClass}
              >
                {savingProvider ? "Saving…" : "Save provider"}
              </button>
            </div>
          </form>
        </section>

        <section className={cardClass}>
          <h2 id="api-key-heading" className="text-lg font-semibold text-foreground">
            API key
          </h2>
          {config ? (
            <>
              <p className="mt-1 text-sm text-muted">
                {config.hasApiKey
                  ? `Saved key: ${config.maskedApiKey ?? "••••••••"}`
                  : "No API key saved."}
              </p>
              <form
                onSubmit={(event) => void saveKey(event)}
                className="mt-3 flex flex-col gap-3"
                noValidate
              >
                <div className="flex flex-col gap-1">
                  <label htmlFor={keyId} className="text-sm font-medium text-foreground">
                    API key
                  </label>
                  <input
                    id={keyId}
                    type="password"
                    name="api-key"
                    autoComplete="new-password"
                    autoCapitalize="none"
                    autoCorrect="off"
                    spellCheck={false}
                    value={keyInput}
                    disabled={keyBusy}
                    placeholder={
                      config.hasApiKey
                        ? "Enter a new key to replace the saved key"
                        : "Paste API key"
                    }
                    onChange={(event) => {
                      setKeyInput(event.target.value);
                      setKeyError(null);
                      setKeyStatus(null);
                    }}
                    className={inputClass}
                  />
                </div>
                {keyError ? (
                  <p role="alert" className={errorClass}>
                    {keyError.message}
                  </p>
                ) : null}
                {keyStatus ? <p className={statusClass}>{keyStatus}</p> : null}
                <div className="flex flex-wrap gap-2">
                  <button type="submit" disabled={keyBusy} className={primaryButtonClass}>
                    {savingKey ? "Saving…" : "Save API key"}
                  </button>
                  {config.hasApiKey ? (
                    <button
                      type="button"
                      onClick={() => void deleteKey()}
                      disabled={keyBusy}
                      className={destructiveButtonClass}
                    >
                      {deletingKey ? "Deleting…" : "Delete API key"}
                    </button>
                  ) : null}
                </div>
              </form>
            </>
          ) : (
            <p className="mt-1 text-sm text-muted">Choose a provider to manage its API key.</p>
          )}
        </section>

        <section className={cardClass}>
          <h2 id="model-heading" className="text-lg font-semibold text-foreground">
            Model
          </h2>
          <p className="mt-1 break-words text-sm text-muted">{currentDefault}</p>

          <form
            onSubmit={(event) => void saveDefaultModel(event)}
            className="mt-3 flex flex-col gap-3"
            noValidate
          >
            <div className="flex flex-col gap-1">
              <label htmlFor={modelIdFieldId} className="text-sm font-medium text-foreground">
                Model ID
              </label>
              <input
                id={modelIdFieldId}
                type="text"
                autoCapitalize="none"
                autoCorrect="off"
                spellCheck={false}
                aria-describedby={modelHintId}
                value={modelIdInput}
                disabled={savingModel}
                placeholder={settings.defaultModel?.modelId ?? "e.g. gpt-4o-mini"}
                onChange={(event) => {
                  setModelIdInput(event.target.value);
                  setModelError(null);
                  setModelStatus(null);
                }}
                className={inputClass}
              />
              <p id={modelHintId} className="text-sm text-muted">
                Enter a model ID manually if the list is unavailable.
              </p>
            </div>

            <div className="flex flex-wrap gap-2">
              <button
                type="button"
                onClick={() => void fetchModels()}
                disabled={fetchingModels}
                className={secondaryButtonClass}
              >
                {fetchingModels ? "Fetching…" : "Fetch models"}
              </button>
            </div>

            {modelsError ? (
              <p role="alert" className={errorClass}>
                {modelsError.message}
              </p>
            ) : null}

            {models.length > 0 ? (
              <fieldset>
                <legend className="text-sm font-medium text-foreground">Available models</legend>
                <div className="mt-2 flex flex-col gap-2">
                  {models.map((model) => {
                    const label = model.name ? `${model.name} (${model.id})` : model.id;
                    return (
                      <label
                        key={model.id}
                        className="flex min-h-11 cursor-pointer items-center gap-3 rounded-lg border border-border bg-background px-3 text-base text-foreground"
                      >
                        <input
                          type="radio"
                          name="model-choice"
                          value={model.id}
                          checked={modelIdInput === model.id}
                          onChange={() => {
                            setModelIdInput(model.id);
                            setModelError(null);
                            setModelStatus(null);
                          }}
                          className="h-5 w-5 shrink-0 accent-foreground"
                        />
                        <span className="break-words">{label}</span>
                      </label>
                    );
                  })}
                </div>
              </fieldset>
            ) : null}

            {modelError ? (
              <p role="alert" className={errorClass}>
                {modelError.message}
              </p>
            ) : null}
            {modelStatus ? <p className={statusClass}>{modelStatus}</p> : null}

            <div>
              <button type="submit" disabled={savingModel} className={primaryButtonClass}>
                {savingModel ? "Saving…" : "Save default model"}
              </button>
            </div>
          </form>
        </section>
      </main>
    </>
  );
}
