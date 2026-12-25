# LearnHarness for Android

A standalone Android app for [LearnHarness](https://github.com/amosblomqvist/learnharness): adaptive teaching and practice with a Go backend and a phone-first web UI, packaged with [Wails v3](https://wails.io).

The desktop Electron/Next.js app is developed separately and is not modified by this repository.

## Status

LearnHarness for Android v1 is implemented as a standalone, local-first Android application:

- **Sessions**: Teaching Sessions (Prober → Plan → Teacher) and Practice Sessions (Practitioner), with Session list create/open/rename/delete, per-Session model override, one active Turn app-wide, and interrupted-Turn recovery.
- **Questions and Practice**: graded `quiz`/`probe` Questions with deterministic shuffled options, “I don't know”, Confidence and Why reveal; free-text `explain`/`recall` with the reference answer hidden until submission; ungraded `ask_user_question`; Thinking and Reading Thinking; inline Plan card; Practice problem, Thinking, Conclude, reference-solution reveal and Next.
- **Providers and settings**: OpenAI-compatible Chat Completions and Anthropic Messages with streamed text and streamed tool calls, optional custom base URLs, model-list fetch or manual model IDs, and a single default model. API keys are stored only in Android Keystore-backed secure storage and shown masked; Sessions and non-secret settings are app-private JSON.
- **Attachments**: Android document picker (SAF), plain files and ZIP archives with streaming-safe size limits and path-traversal/symlink/encrypted/nested-archive rejection, text/Markdown/PDF extraction, and read-only `read`/`ls`/`find`/`grep` tools scoped to the current Session's referenced attachments.
- **Compaction**: long Sessions replace older model context with a persisted summary marker while keeping the full record.
- **Foreground service**: runs only while a Turn is active, survives backgrounding and screen lock, and exposes a notification **Stop** action that cancels the active Turn. Interrupted Turns are settled as retryable on the next launch, never auto-resumed.
- **Privacy**: no account, no cloud sync, `allowBackup=false`; learning data stays in app-private storage and API keys stay in Keystore-backed storage.

Out of scope for v1: Knowledge Graph, plugins, background jobs, dictation, subscription sign-in, CLI agents, session search, side chats, export, theme editing, prompt editing, and Strong/Cheap/Vision model slots.

## Stack

- **App host**: Wails v3.2.0 (Go 1.26+, Android WebView, in-process asset serving, bindings + events)
- **Backend**: Go, with a single Wails-bound application service (`internal/app.Service`) and a `platform.Platform` port for Android Keystore, SAF picker, foreground service and storage root
- **Frontend**: React 19 + Vite + Tailwind CSS 4, Streamdown/KaTeX for Markdown and math, phone portrait first
- **Android**: minSdk 26, compileSdk/targetSdk 36, application ID `com.learnharness.mobile`; release builds are arm64-v8a only, debug builds support arm64-v8a + x86_64

See [docs/adr/0001-wails3-go-android-app.md](docs/adr/0001-wails3-go-android-app.md) and [docs/adr/0002-mobile-runtime-storage-and-events.md](docs/adr/0002-mobile-runtime-storage-and-events.md) for the architectural decisions.

## Development

Prerequisites: Wails CLI v3.2.0, Go 1.26+ (tested with 1.26.0 and 1.27.5), Node.js/npm, Android SDK platform 36 and build-tools 36.0.0, platform-tools, an Android emulator system image, an Android NDK (the newest installed NDK is used; tested with 30.0.16248370), and **JDK 21** for Gradle.

The Gradle 9.2.1 wrapper used by the Android template does not run on JDK 27 (`Unsupported class file major version 71`). Point `JAVA_HOME` at JDK 21 before any Android build:

```sh
export JAVA_HOME=/usr/lib/jvm/java-21-openjdk
export PATH="$JAVA_HOME/bin:$PATH"

# Host backend and frontend checks
go test ./...
(cd frontend && npm run typecheck && npm run build && npm test)

# Android debug
wails3 task android:run            # build, install and launch on an x86_64 emulator
wails3 task android:run:device    # same on a connected arm64 device
wails3 task android:build         # debug frontend + Go shared library for the host ABI
wails3 task android:assemble:apk  # debug APK -> bin/learnharness-mobile.apk

# Android release (arm64-v8a only)
wails3 task android:package       # release APK -> bin/learnharness-mobile.apk
wails3 task android:bundle        # release AAB -> bin/learnharness-mobile.aab

# After editing build/config.yml (regenerates template assets; re-apply the Java Stop customization)
wails3 task common:update:build-assets
```

Notes:

- **ABIs**: `build/android/app/build.gradle` sets release `abiFilters` to `arm64-v8a` and debug `abiFilters` to `arm64-v8a` + `x86_64`. Debug builds compile the Go library for both arm64 and x86_64; release builds compile arm64 only. `ANDROID_KEYSTORE_FILE`, `ANDROID_KEYSTORE_PASSWORD`, `ANDROID_KEY_ALIAS` and `ANDROID_KEY_PASSWORD` supply a release signing key; without them, release builds are signed with the debug keystore for testing only. `ANDROID_VERSION_NAME` and `ANDROID_VERSION_CODE` override the version for automated release builds (see [Releasing](#releasing)).
- **GOAMD64**: `build/android/Taskfile.yml` pins `GOAMD64=v1` for x86_64 builds. A host Go config with `GOAMD64=v4` produced an Android library that crashed immediately on emulators without AVX-512.
- **Manifest**: the manifest keeps only the required permissions — INTERNET, ACCESS_NETWORK_STATE, POST_NOTIFICATIONS, FOREGROUND_SERVICE, FOREGROUND_SERVICE_DATA_SYNC — with `allowBackup=false` and `foregroundServiceType="dataSync"`. `ACCESS_NETWORK_STATE` is required by Wails' Android host (`ConnectivityManager.getActiveNetwork()` on page finish); removing it crashes the app. Unused biometric permissions merged from the Wails template dependency are removed explicitly (AndroidX still contributes its internal self-signature `DYNAMIC_RECEIVER_NOT_EXPORTED_PERMISSION`).
- **Notification Stop action**: the **Stop** action is a small customization in `build/android/app/src/main/java/com/wails/app/WailsForegroundService.java` and `WailsBridge.java`; it emits Wails event `android:foregroundService:stop`, which the frontend turns into `StopActiveTurn`. `WailsBridge.startForegroundService` requests `POST_NOTIFICATIONS` on API 33+ when the foreground service starts; if permission is denied the Turn still runs in the foreground and the in-app Stop remains authoritative. Running `wails3 task common:update:build-assets` regenerates those Java sources; re-apply the customization if you run it.
- **Bindings**: `frontend/bindings/` is generated from the Go service. To check after changing Go service methods, run `wails3 generate bindings -f '-tags android' -clean=true -ts -i` and keep the regenerated files (use `-d` to write to a temporary directory for a read-only comparison).
- **Data clearing**: `wails3 task android:run` uninstalls the previous install first, clearing app data and runtime permissions (`POST_NOTIFICATIONS` must be granted again after reinstall). Verify persistence with force-stop and relaunch rather than reinstalling.
- **Emulator network**: in the spike environment `api.openai.com` was unreachable directly while `openrouter.ai`, `api.anthropic.com` and `api.deepseek.com` were reachable. Use a reachable provider or configure a custom base URL in Settings; provider TLS/DNS failures are surfaced as errors.
- **Release gate**: the Android emulator smoke checklist lives in [docs/release-checklist.md](docs/release-checklist.md).

## Releasing

The [Release Android workflow](.github/workflows/release.yml) builds the arm64-v8a release APK and AAB, runs the Go and frontend checks, verifies the packaged artifacts, and publishes a GitHub Release.

- **Trigger**: push a `vX.Y.Z` tag, or run **Release Android** from the Actions tab with `workflow_dispatch` (provide the tag as `version`; `dry_run` builds without publishing). Tag pushes require the workflow file to exist on `main` or on the tagged commit.
- **Version**: the workflow sets `versionName` from the tag and a deterministic `versionCode` (`major * 1000000 + minor * 1000 + patch`, so `v0.1.0` is `1000`). Local builds without `ANDROID_VERSION_NAME`/`ANDROID_VERSION_CODE` keep the defaults in `build.gradle` (`0.1.0` / `1`).
- **Release signing**: configure repository secrets `ANDROID_KEYSTORE_BASE64` (base64 of the keystore file), `ANDROID_KEYSTORE_PASSWORD`, `ANDROID_KEY_ALIAS`, and `ANDROID_KEY_PASSWORD`. If none are configured, the workflow still builds and publishes a **debug-signed prerelease** for sideload testing only; Google Play rejects debug-signed bundles. If only some of the four secrets are configured, the workflow fails rather than silently falling back.
- **Artifacts**: `LearnHarness-<version>-arm64-v8a.apk`, `LearnHarness-<version>-arm64-v8a.aab`, and `SHA256SUMS.txt`, attached to the GitHub Release and uploaded as workflow artifacts. The workflow verifies arm64-v8a-only libraries, manifest permissions/`allowBackup=false`, version metadata, and APK/AAB signatures before publishing.
- **Manual gate**: the emulator smoke checklist in [docs/release-checklist.md](docs/release-checklist.md) is still a human gate and is not run by CI.

## Documentation

- [GLOSSARY.md](GLOSSARY.md) — domain language
- [docs/adr](docs/adr) — architecture decisions
- [docs/release-checklist.md](docs/release-checklist.md) — manual Android release smoke gate
- [docs/spike-report.md](docs/spike-report.md) — historical Wails v3 feasibility spike results and environment findings

## License

AGPL-3.0-only. See [LICENSE](LICENSE).
