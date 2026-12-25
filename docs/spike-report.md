# Wails v3 Android feasibility spike report

> **Status: historical (spike completed 2026-12-25).**
> This document records the Wails v3.2.0 feasibility spike that proved the Android host primitives before product work started. The v1 LearnHarness Android app is now implemented; spike-only UI, probe bindings, event names, state files and Go packages were removed. The findings below still govern the Android host and build setup and are kept for reference. See [README.md](../README.md), [docs/release-checklist.md](release-checklist.md) and [docs/adr/0002-mobile-runtime-storage-and-events.md](adr/0002-mobile-runtime-storage-and-events.md) for the shipped v1 implementation.

Date: 2026-12-25. Host: Linux x86_64 (AMD Ryzen 9 7940H), CachyOS.

## Goal

Prove that Wails v3.2.0 + Go can carry the signed-off Android plan before product work starts: phone WebView UI, Go bindings, Go→JS token streaming, cancellation, Android foreground service, SAF/ZIP/PDF import, JSON persistence, HTTPS provider reachability and Keystore-backed storage.

## Environment

- Wails CLI v3.2.0, Go 1.26.0 (also checked 1.27.5), Node 26.15.1, npm 11.21.3
- JDK 21.0.13 (`/usr/lib/jvm/java-21-openjdk`); host default JDK 27 does not work with the template's Gradle 9.2.1 wrapper
- Android SDK: platform 36, build-tools 36, system image `android-36;google_apis_playstore;x86_64`; AVD `medium_phone` (1080×2400, x86_64)
- Android NDK 30.0.16248370 (the generated task picks the newest installed NDK; `wails3 doctor` reports no issues)

## Verified on the emulator

| Gate | Result |
| --- | --- |
| Debug build, install, launch | `wails3 task android:run` builds `libwails.so` (x86_64) and installs `com.learnharness.mobile` |
| Phone UI in WebView | React 19 + Vite + Tailwind 4 page renders inside the Android WebView (screenshots captured during the run) |
| JS → Go bindings | The spike's temporary stream, state, picker, provider-probe and secure-storage probe bindings all called successfully; those spike-only bindings were replaced by the product `internal/app.Service` bindings in v1 |
| Go → JS token stream | 400-token test: 400/400 events in 10,000 ms (40 tok/s), JS elapsed 10,004 ms, max inter-event gap 92–115 ms; renders coalesced through `requestAnimationFrame` |
| Cancellation | Tap Stop after ~2 s: Go `cancelled · emitted 80 · Go elapsed 2020 ms`; foreground service stopped |
| Foreground service, background + locked | 400-token stream started, Home pressed, screen powered off; Go completed 400 tokens at `elapsedMs=10000` while screen was asleep, service stopped, screen unlocked and UI showed `completed · emitted 400` |
| Notification Stop action | 800-token stream; backgrounded, notification shade expanded, `Stop` action tapped → Wails event `android:foregroundService:stop` → Go `cancelled · emitted 442 · elapsedMs=11053`; notification removed and foreground service stopped |
| SAF ZIP import + PDF | `course-pack.zip` selected via Android DocumentsUI (`ACTION_OPEN_DOCUMENT`, copied to cache then imported into `/data/user/0/com.learnharness.mobile/files/attachments/…`): `notes/readme.md` (`text`, preview matched), `paper.pdf` (`pdf`, PDF text extracted and previewed), `data.bin` (`other`, unread) |
| JSON persistence | A spike counter state file written; force-stop + relaunch showed counter 1, timestamp and note intact. The spike state file and counter were removed in v1; product Sessions and settings use the same app-private JSON persistence approach |
| HTTPS provider probe | Keyless GET `https://openrouter.ai/api/v1/models` from Go on the emulator: HTTP 200 in 575 ms (TLS/DNS/network proven) |
| Android Keystore | Random secret written/read back/deleted via the Android secure-storage bridge: round-trip ok |

Host-side unit tests during the spike covered ZIP path traversal, symlinks, encrypted entries, nested archives, entry limits, plain-file import, PDF text extraction, state round-trips and entry-name cleaning. The production equivalents live in `internal/attachments`, `internal/store` and `internal/filesandbox` and run under `go test ./...`.

## Findings that shaped the project setup

1. **GOAMD64 must be v1 for x86_64 Android builds.** The host Go config had `GOAMD64=v4`; the resulting `libwails.so` crashed immediately on the emulator (which lacks AVX-512). `build/android/Taskfile.yml` now exports `GOAMD64=v1` in the amd64 branch. This affected even the unmodified Wails React template.
2. **`ACCESS_NETWORK_STATE` cannot be trimmed.** Wails' `MainActivity.emitSystemSnapshot()` calls `ConnectivityManager.getActiveNetwork()` on page finish; without the permission the app crashes with a `SecurityException`. The manifest keeps INTERNET, ACCESS_NETWORK_STATE, POST_NOTIFICATIONS, FOREGROUND_SERVICE and FOREGROUND_SERVICE_DATA_SYNC; other permissions were removed, and `allowBackup` is false.
3. **Gradle 9.2.1 needs JDK 21.** The host default JDK 27 fails Gradle startup (`Unsupported class file major version 71`). Builds set `JAVA_HOME` to JDK 21.
4. **Foreground service Stop action is custom Java.** The stock Wails v3.2.0 `WailsForegroundService` notification has no action button. The project adds an `ACTION_STOP` handler, a `Stop` action, a static bridge reference and an `android:foregroundService:stop` event; the frontend listens for that event and calls the Turn stop path. The Java host also requests `POST_NOTIFICATIONS` on API 33+ when the foreground service starts.
5. **No localhost server / POST bodies on Android.** Wails serves assets in-process and routes bindings/events over its JS bridge (`window.wails.invokeAsync`); this is why the new frontend uses bindings/events directly instead of reusing the desktop `/api/*` HTTP/SSE shape.
6. **SAF files arrive as real paths.** Wails' file dialog uses `ACTION_OPEN_DOCUMENT` and copies selected documents into the app cache, so Go receives readable cache paths; the importer copies/extracts from there into the app-private attachments directory.
7. **Emulator network is constrained by the host proxy.** Direct HTTPS to `api.openai.com` failed in this environment; `openrouter.ai`, `api.anthropic.com` and `api.deepseek.com` were directly reachable. The provider probe used OpenRouter's keyless models endpoint. The product surfaces provider HTTP/TLS/DNS errors and supports custom base URLs; a real provider client may need user-configurable proxy support on networks where direct access is blocked.
8. **`android:run` clears app data.** The task uninstalls before installing, wiping stored state and runtime permissions. Persistence checks use `am force-stop` + relaunch; notification tests re-grant `POST_NOTIFICATIONS` after each reinstall.

## Current status

The spike was a shell only. The shipped v1 implements the full in-scope learning loop and Android surface: Teaching and Practice Sessions, Prober/Plan/Teacher/Practitioner flows, Question cards, Attachment sandbox, Compaction, providers and Keystore-backed keys, foreground service with Stop action, and interrupted-Turn recovery. Spike-only UI, bindings, fake data and state files are gone. The remaining verification work is the documented manual release gate in [docs/release-checklist.md](release-checklist.md).
