import { useEffect, useRef, useState, type ReactNode } from "react";
import { Events } from "@wailsio/runtime";
import { SpikeService } from "../bindings/github.com/Qxy0happy/learnharness-mobile";
import type {
  ImportResult,
  ProviderProbeResult,
  RuntimeInfo,
  SecureProbeResult,
  SpikeDone,
  SpikeState,
  SpikeToken,
} from "../bindings/github.com/Qxy0happy/learnharness-mobile";

const STREAM_COUNT = 800;

type StreamView = {
  running: boolean;
  streamId: string;
  expected: number;
  received: number;
  renderedTokens: string;
  elapsedMs: number;
  rate: number;
  maxGapMs: number;
  done: SpikeDone | null;
};

const initialStream: StreamView = {
  running: false,
  streamId: "",
  expected: STREAM_COUNT,
  received: 0,
  renderedTokens: "",
  elapsedMs: 0,
  rate: 0,
  maxGapMs: 0,
  done: null,
};

const buttonPrimary =
  "inline-flex min-h-11 flex-1 items-center justify-center rounded-xl bg-sky-400 px-4 py-2 text-sm font-semibold text-slate-950 transition active:scale-[0.99] disabled:opacity-40";
const buttonSecondary =
  "inline-flex min-h-11 flex-1 items-center justify-center rounded-xl border border-white/15 bg-white/[0.06] px-4 py-2 text-sm font-semibold text-slate-100 transition active:scale-[0.99] disabled:opacity-40";
const labelClass = "text-[10px] font-semibold uppercase tracking-[0.14em] text-slate-500";
const monoValue = "break-all font-mono text-[11px] leading-relaxed text-slate-300";

function errorMessage(error: unknown): string {
  if (error instanceof Error) return error.message;
  if (typeof error === "string") return error;
  try {
    return JSON.stringify(error);
  } catch {
    return String(error);
  }
}

function Card({ title, hint, children }: { title: string; hint?: string; children: ReactNode }) {
  return (
    <section className="rounded-2xl border border-white/10 bg-white/[0.035] p-4 shadow-lg shadow-black/20">
      <h2 className="text-sm font-semibold text-white">{title}</h2>
      {hint && <p className="mt-1 text-[12px] leading-snug text-slate-400">{hint}</p>}
      <div className="mt-3">{children}</div>
    </section>
  );
}

function Metric({ label, value }: { label: string; value: string }) {
  return (
    <div className="rounded-xl border border-white/10 bg-black/20 px-3 py-2">
      <p className={labelClass}>{label}</p>
      <p className="mt-0.5 font-mono text-sm text-slate-200">{value}</p>
    </div>
  );
}

export default function App() {
  const [runtime, setRuntime] = useState<RuntimeInfo | null>(null);
  const [pingResult, setPingResult] = useState("");
  const [stream, setStream] = useState<StreamView>(initialStream);
  const [importing, setImporting] = useState(false);
  const [importResult, setImportResult] = useState<ImportResult | null>(null);
  const [importError, setImportError] = useState("");
  const [state, setState] = useState<SpikeState | null>(null);
  const [stateError, setStateError] = useState("");
  const [provider, setProvider] = useState<ProviderProbeResult | null>(null);
  const [providerBusy, setProviderBusy] = useState(false);
  const [secure, setSecure] = useState<SecureProbeResult | null>(null);
  const [log, setLog] = useState<string[]>([]);

  const activeStreamId = useRef("");
  const streamRef = useRef({
    received: 0,
    text: "",
    firstTs: 0,
    prevTs: 0,
    lastTs: 0,
    maxGapMs: 0,
    startedAt: 0,
  });
  const rafRef = useRef<number | null>(null);

  const addLog = (line: string) => {
    const stamp = new Date().toLocaleTimeString(undefined, { hour12: false });
    setLog((prev) => [`${stamp} ${line}`, ...prev].slice(0, 10));
  };

  const flushStream = () => {
    rafRef.current = null;
    const r = streamRef.current;
    const end = r.lastTs || performance.now();
    const elapsed = r.startedAt ? Math.max(0, end - r.startedAt) : 0;
    setStream((prev) => ({
      ...prev,
      received: r.received,
      renderedTokens: r.text.slice(-180),
      elapsedMs: Math.round(elapsed),
      rate: elapsed > 0 ? Math.round((r.received / (elapsed / 1000)) * 10) / 10 : 0,
      maxGapMs: Math.round(r.maxGapMs),
    }));
  };

  useEffect(() => {
    void SpikeService.RuntimeInfo()
      .then(setRuntime)
      .catch((error) => addLog("RuntimeInfo failed: " + errorMessage(error)));
    void SpikeService.GetState()
      .then((next) => {
        setState(next);
        setStateError("");
      })
      .catch((error) => setStateError(errorMessage(error)));

    const offToken = Events.On("spike:token", (event) => {
      const token = event.data as SpikeToken;
      if (token.streamId !== activeStreamId.current) return;
      const now = performance.now();
      const r = streamRef.current;
      if (r.firstTs === 0) r.firstTs = now;
      if (r.prevTs > 0) {
        const gap = now - r.prevTs;
        if (gap > r.maxGapMs) r.maxGapMs = gap;
      }
      r.prevTs = now;
      r.lastTs = now;
      r.received = Math.max(r.received, token.index + 1);
      r.text += token.text;
      if (r.text.length > 2000) r.text = r.text.slice(-2000);
      if (rafRef.current === null) rafRef.current = requestAnimationFrame(flushStream);
    });

    const offDone = Events.On("spike:done", (event) => {
      const done = event.data as SpikeDone;
      if (done.streamId !== activeStreamId.current) return;
      const r = streamRef.current;
      r.lastTs = performance.now();
      activeStreamId.current = "";
      setStream((prev) => ({
        ...prev,
        running: false,
        received: done.emitted,
        renderedTokens: r.text.slice(-180),
        elapsedMs: done.elapsedMs,
        done,
      }));
      addLog(`stream ${done.reason}: ${done.emitted} tokens in ${done.elapsedMs} ms`);
    });

    const offStopAction = Events.On("android:foregroundService:stop", () => {
      addLog("notification Stop action received");
      void SpikeService.StopStream()
        .then((did) =>
          addLog(
            did ? "StopStream requested from notification" : "notification Stop: no active stream",
          ),
        )
        .catch((error) => addLog("notification Stop failed: " + errorMessage(error)));
    });

    return () => {
      offToken();
      offDone();
      offStopAction();
      if (rafRef.current !== null) cancelAnimationFrame(rafRef.current);
    };
    // Mount-only: bindings and events stay registered for the app's lifetime.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  const runPing = async () => {
    try {
      setPingResult(await SpikeService.Ping("Android"));
    } catch (error) {
      setPingResult("error: " + errorMessage(error));
    }
  };

  const startStream = async () => {
    const streamId = `stream-${Date.now()}`;
    activeStreamId.current = streamId;
    streamRef.current = {
      received: 0,
      text: "",
      firstTs: 0,
      prevTs: 0,
      lastTs: 0,
      maxGapMs: 0,
      startedAt: performance.now(),
    };
    setStream({ ...initialStream, running: true, streamId });
    try {
      await SpikeService.StartStream(streamId, STREAM_COUNT);
      addLog(`StartStream ${streamId}`);
    } catch (error) {
      activeStreamId.current = "";
      setStream((prev) => ({ ...prev, running: false }));
      addLog("StartStream failed: " + errorMessage(error));
    }
  };

  const stopStream = async () => {
    try {
      const stopped = await SpikeService.StopStream();
      addLog(stopped ? "StopStream requested" : "StopStream: nothing running");
    } catch (error) {
      addLog("StopStream failed: " + errorMessage(error));
    }
  };

  const pickFiles = async () => {
    setImporting(true);
    setImportError("");
    try {
      const result = await SpikeService.PickAttachments();
      setImportResult(result);
      addLog(
        `Import: ${result.groups?.length ?? 0} group(s), ${result.errors?.length ?? 0} error(s)`,
      );
    } catch (error) {
      const message = errorMessage(error);
      setImportError(message);
      addLog("PickAttachments failed: " + message);
    } finally {
      setImporting(false);
    }
  };

  const saveState = async () => {
    try {
      const next = await SpikeService.SaveState(`spike @ ${new Date().toISOString()}`);
      setState(next);
      setStateError("");
      addLog(`State saved: counter=${next.counter}`);
    } catch (error) {
      setStateError(errorMessage(error));
      addLog("SaveState failed: " + errorMessage(error));
    }
  };

  const probeProvider = async () => {
    setProviderBusy(true);
    try {
      const result = await SpikeService.ProviderProbe();
      setProvider(result);
      addLog(
        result.error ? "Provider probe error: " + result.error : "Provider probe: " + result.detail,
      );
    } catch (error) {
      addLog("ProviderProbe failed: " + errorMessage(error));
    } finally {
      setProviderBusy(false);
    }
  };

  const probeSecureStorage = async () => {
    try {
      const result = await SpikeService.SecureStorageProbe();
      setSecure(result);
      addLog("Secure storage: " + result.detail);
    } catch (error) {
      const detail = errorMessage(error);
      setSecure({ ok: false, detail });
      addLog("SecureStorageProbe failed: " + detail);
    }
  };

  const stateErrorText = stateError;

  return (
    <main className="mx-auto flex min-h-dvh w-full max-w-[480px] flex-col gap-3 px-4 pb-12 pt-[max(1rem,env(safe-area-inset-top))]">
      <header className="pb-1">
        <div className="flex items-center justify-between gap-3">
          <h1 className="text-[22px] font-semibold tracking-tight text-white">LearnHarness</h1>
          <span className="rounded-full border border-amber-300/30 bg-amber-300/10 px-2.5 py-1 text-[11px] font-medium text-amber-200">
            Wails v3 spike
          </span>
        </div>
        <p className="mt-1 text-[13px] leading-snug text-slate-400">
          Android feasibility gates: bindings, token streaming, foreground service, SAF/ZIP/PDF,
          persistence, HTTPS and Keystore.
        </p>
      </header>

      <Card title="Runtime">
        {runtime ? (
          <dl className="grid grid-cols-2 gap-x-3 gap-y-2">
            <div>
              <dt className={labelClass}>Platform</dt>
              <dd className={monoValue}>
                {runtime.os}/{runtime.arch}
              </dd>
            </div>
            <div>
              <dt className={labelClass}>Go</dt>
              <dd className={monoValue}>{runtime.goVersion}</dd>
            </div>
            <div className="col-span-2">
              <dt className={labelClass}>Storage dir</dt>
              <dd className={monoValue}>{runtime.storageDir}</dd>
            </div>
            <div className="col-span-2">
              <dt className={labelClass}>Attachments dir</dt>
              <dd className={monoValue}>{runtime.attachmentsDir}</dd>
            </div>
          </dl>
        ) : (
          <p className="text-xs text-slate-400">Loading runtime…</p>
        )}
      </Card>

      <Card title="Go binding · Ping">
        <button type="button" className={buttonPrimary} onClick={() => void runPing()}>
          Call Ping
        </button>
        {pingResult && (
          <p className="selectable mt-2 break-all font-mono text-[12px] text-emerald-300">
            {pingResult}
          </p>
        )}
      </Card>

      <Card
        title="Stream events"
        hint="Starts an Android foreground service while running. Lock or background the app mid-stream, then return; use the notification Stop action to cancel."
      >
        <div className="flex gap-2">
          <button
            type="button"
            className={buttonPrimary}
            disabled={stream.running}
            onClick={() => void startStream()}
          >
            Start {STREAM_COUNT} tokens
          </button>
          <button
            type="button"
            className={buttonSecondary}
            disabled={!stream.running}
            onClick={() => void stopStream()}
          >
            Stop
          </button>
        </div>
        <div className="mt-3 grid grid-cols-2 gap-2">
          <Metric label="received" value={`${stream.received}/${stream.expected}`} />
          <Metric label="rate" value={`${stream.rate} tok/s`} />
          <Metric label="elapsed (JS)" value={`${stream.elapsedMs} ms`} />
          <Metric label="max event gap" value={`${stream.maxGapMs} ms`} />
        </div>
        {stream.renderedTokens && (
          <p className="selectable mt-3 max-h-20 overflow-hidden break-words rounded-xl border border-white/10 bg-black/25 p-2.5 font-mono text-[11px] leading-relaxed text-slate-300">
            {stream.renderedTokens}
          </p>
        )}
        {stream.running && (
          <p className="mt-2 text-[12px] text-sky-300">Streaming {stream.streamId}…</p>
        )}
        {stream.done && (
          <p
            className={
              "mt-2 rounded-xl px-3 py-2 text-[12px] " +
              (stream.done.reason === "cancelled"
                ? "bg-amber-400/10 text-amber-200"
                : "bg-emerald-400/10 text-emerald-200")
            }
          >
            {stream.done.reason} · emitted {stream.done.emitted} · Go elapsed{" "}
            {stream.done.elapsedMs} ms
          </p>
        )}
      </Card>

      <Card
        title="Attachments · SAF"
        hint="Pick text/Markdown/PDF files or one ZIP. ZIP limits: 100 MiB archive, 64 MiB entry, 300 MiB expanded, 500 entries; encrypted, nested and escaped entries are rejected."
      >
        <button
          type="button"
          className={buttonPrimary}
          disabled={importing}
          onClick={() => void pickFiles()}
        >
          {importing ? "Picker open…" : "Pick files or ZIP"}
        </button>
        {importError && <p className="mt-2 text-[12px] text-rose-300">{importError}</p>}
        {importResult && (
          <div className="mt-3 space-y-2">
            <div>
              <p className={labelClass}>Attachments root</p>
              <p className={monoValue}>{importResult.attachmentsRoot}</p>
            </div>
            {(importResult.errors ?? []).map((entry, index) => (
              <p key={index} className="rounded-lg bg-rose-500/10 p-2 text-[12px] text-rose-300">
                {entry}
              </p>
            ))}
            {(importResult.groups ?? []).map((group) => (
              <div key={group.dir} className="rounded-xl border border-white/10 bg-black/20 p-2.5">
                <p className="text-xs font-semibold text-slate-200">{group.source}</p>
                <p className="break-all font-mono text-[11px] text-slate-500">{group.dir}</p>
                <ul className="mt-2 space-y-2">
                  {(group.files ?? []).map((file) => (
                    <li key={file.path} className="text-xs">
                      <div className="flex flex-wrap items-center gap-2">
                        <span className="rounded bg-sky-400/15 px-1.5 py-0.5 font-mono text-[10px] uppercase text-sky-300">
                          {file.kind}
                        </span>
                        <span className="break-all font-mono text-[11px] text-slate-300">
                          {file.path}
                        </span>
                      </div>
                      <p className="mt-0.5 text-[11px] text-slate-500">
                        {file.bytes} bytes
                        {file.kind === "pdf" ? ` · ${file.pdfChars} text chars` : ""}
                      </p>
                      {file.preview && (
                        <p className="mt-1 break-words text-[11px] text-slate-400">
                          {file.preview}
                        </p>
                      )}
                      {file.error && <p className="mt-1 text-[11px] text-rose-300">{file.error}</p>}
                    </li>
                  ))}
                </ul>
              </div>
            ))}
          </div>
        )}
      </Card>

      <Card
        title="Persistence"
        hint="Force-stop and relaunch the app: the JSON state and counter should survive."
      >
        {state ? (
          <dl className="space-y-2">
            <div className="flex items-baseline justify-between gap-3">
              <dt className={labelClass}>Counter</dt>
              <dd className="font-mono text-2xl font-semibold text-sky-300">{state.counter}</dd>
            </div>
            <div>
              <dt className={labelClass}>Updated</dt>
              <dd className={monoValue}>{state.updatedAt || "never"}</dd>
            </div>
            <div>
              <dt className={labelClass}>Note</dt>
              <dd className={monoValue}>{state.note || "—"}</dd>
            </div>
            <div>
              <dt className={labelClass}>File</dt>
              <dd className={monoValue}>{state.file}</dd>
            </div>
          </dl>
        ) : (
          <p className="text-xs text-slate-400">Loading state…</p>
        )}
        {stateErrorText && <p className="mt-2 text-[12px] text-rose-300">{stateErrorText}</p>}
        <button
          type="button"
          className={buttonPrimary + " mt-3 w-full"}
          onClick={() => void saveState()}
        >
          Increment &amp; save
        </button>
      </Card>

      <Card
        title="Provider HTTPS"
        hint="Keyless GET to https://openrouter.ai/api/v1/models — an HTTP response proves DNS/TLS works."
      >
        <button
          type="button"
          className={buttonPrimary}
          disabled={providerBusy}
          onClick={() => void probeProvider()}
        >
          {providerBusy ? "Probing…" : "Probe HTTPS provider"}
        </button>
        {provider && (
          <div className="mt-3 rounded-xl border border-white/10 bg-black/20 p-2.5">
            <p className={labelClass}>Result</p>
            {provider.error ? (
              <p className="mt-1 break-all font-mono text-[11px] text-rose-300">{provider.error}</p>
            ) : (
              <p className="mt-1 break-all font-mono text-[11px] text-slate-300">
                status {provider.status} · {provider.elapsedMs} ms
              </p>
            )}
            {provider.detail && (
              <p className="mt-1 break-all text-[11px] text-slate-400">{provider.detail}</p>
            )}
          </div>
        )}
      </Card>

      <Card
        title="Secure storage"
        hint="Writes, reads back and deletes a random value through Android Keystore-backed storage."
      >
        <button type="button" className={buttonPrimary} onClick={() => void probeSecureStorage()}>
          Probe secure storage
        </button>
        {secure && (
          <p className={"mt-2 text-[12px] " + (secure.ok ? "text-emerald-300" : "text-rose-300")}>
            {secure.detail}
          </p>
        )}
      </Card>

      {log.length > 0 && (
        <Card title="Event log">
          <ul className="space-y-1">
            {log.map((line, index) => (
              <li
                key={index}
                className="break-all font-mono text-[11px] leading-relaxed text-slate-400"
              >
                {line}
              </li>
            ))}
          </ul>
        </Card>
      )}
    </main>
  );
}
