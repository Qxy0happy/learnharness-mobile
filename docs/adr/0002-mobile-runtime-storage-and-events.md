# Mobile runtime: single service, revisioned events, app-private storage and sandbox

Status: accepted (v1).

This ADR records the runtime decisions made while building the v1 Android app on top of [ADR-0001](0001-wails3-go-android-app.md).

## Decision

### Single Wails service and generated bindings

- `internal/app.Service` is the only Wails-bound service. Its exported methods are the complete frontend API: Session CRUD and snapshots, Turn start/stop/retry, Question answers, Practice actions, Settings/API-key operations, model-list retrieval, and attachment picking/listing.
- The frontend uses only `wails3 generate bindings` output and the Wails event bus; it does not call Go internals, a local HTTP server or `/api/*` routes. Domain logic and platform dependencies live behind Wails-free packages (`internal/engine`, `internal/agent`, `internal/store`, `internal/attachments`, `internal/providers`, `internal/compaction`, `internal/filesandbox`) so `go test ./...` runs on the host.
- Errors cross the boundary as a structured `domain.AppError` (`code` + human-readable message) through a custom Wails error marshaller. API keys and private learner content are never included in error details or logs.

### Events and revision model

- Go emits `session:event` typed as `domain.SessionEvent` (registered in `main.go`): `turn_started`, `assistant_text`, `state_changed` and `turn_settled`, each carrying the Session ID and a per-Session monotonically increasing revision.
- The frontend loads a Session snapshot through bindings and applies contiguous live events. On Session open, return from background, reconnect, or a detected revision gap, it reloads the snapshot instead of trusting a stale partial stream. Streaming assistant updates replace an in-flight assistant slot; persistence on settlement is authoritative.
- The Turn engine owns admission and ordering: validate model readiness and the single active Turn gate, persist the accepted learner input before inference, then run the agent. A failed provider response is a failed Turn with partial output preserved and Retry offered; it is never shown as an empty success.

### App-private storage layout

Everything lives under the platform storage root (`application.Android.StoragePath()`, normally `/data/user/0/com.learnharness.mobile/files`; host builds use a private config directory):

| Path | Contents |
| --- | --- |
| `sessions/<id>.json` | One `ChatRecord` per Session using the desktop `ChatRecord`/`LhMessage` shapes (current record version 2), plus app-only metadata (`attachments`, `attachmentIds` on learner messages, and the `activeTurn` crash journal). |
| `settings.json` | Non-secret provider configuration (`providers`: provider kind + base URL) and the single `defaultModel`. API keys never appear here. |
| `attachments/<import-id>/...` | Imported plain files and extracted ZIP trees, referenced by Session attachment metadata as root-relative paths. |

- Writes are atomic per record (temp sibling + rename, mode `0600`) and stamp the current supported record version. Records stamped with a newer unsupported version or corrupt JSON are refused for that Session without overwriting it or affecting other Sessions.
- API keys are stored only through the platform secure-storage port (`SecureSet`/`SecureGet`/`SecureDelete`, key `provider:<kind>:api-key`), backed on Android by `EncryptedSharedPreferences`/Android Keystore and never written to JSON, events or logs.
- Android backup is disabled (`allowBackup=false`) so app-private records and Keystore references do not enter cloud backup.

### Attachment import and sandbox

- Files are picked through the Wails SAF-backed picker (`ACTION_OPEN_DOCUMENT`); Wails copies selected documents into its cache, and the app imports them immediately into the attachments area so temporary cache copies can be discarded.
- ZIP import is validated before extraction: archive ≤ 100 MiB, entry ≤ 64 MiB, expanded total ≤ 300 MiB, at most 500 entries; reject path traversal/absolute paths, symlinks, encrypted entries, nested archives and dangerous names. ZIPs extract into a staging directory and move into place only after validation; partial output is discarded on rejection. Multiple picked sources import independently with per-source outcomes.
- Files are classified as text/Markdown, PDF or other. PDF text is extracted on-device (`ledongthuc/pdf`) and exposed to file tools. The agent's read-only `read`, `ls`, `find` and `grep` tools operate through a virtual filesystem rooted at the attachments area and see only the current Session's referenced attachments; absolute paths, normalization escapes, unreferenced files and unsupported types are rejected.

### Foreground service, cancellation and recovery

- The foreground service starts only while a Turn is running, shows an ongoing notification, and stops when the Turn settles (complete, failed, cancelled or interrupted). `WailsBridge.startForegroundService` requests `POST_NOTIFICATIONS` on API 33+ when the service starts; if permission is denied the Turn still runs in the foreground and the in-app Stop remains authoritative.
- The notification **Stop** action is implemented in the Wails Java host (`WailsForegroundService`/`WailsBridge`) and emits `android:foregroundService:stop`; the frontend listens for it and calls `StopActiveTurn`, so background cancellation uses the same path as the in-app Stop button.
- While a Turn runs, the engine persists an `activeTurn` crash journal (Turn ID, start time and partial assistant content, throttled during streaming). On startup, `RecoverInterrupted` settles every remaining journal into a failed/interrupted assistant message with Retry available; it never auto-resumes a Turn, and pending Questions remain answerable. Backgrounded WebViews resynchronise by snapshot reload on return.

### Android build split

- Release APKs/AABs are **arm64-v8a only**; debug builds allow **arm64-v8a + x86_64** for emulator testing. Gradle build-type `ndk.abiFilters` enforce this; debug tasks compile both architectures, release tasks compile arm64 only, and x86_64 builds pin `GOAMD64=v1` so libraries run on emulators without AVX-512.
- Gradle requires JDK 21 (Gradle 9.2.1 fails on JDK 27). The manifest keeps exactly the required permissions (INTERNET, ACCESS_NETWORK_STATE, POST_NOTIFICATIONS, FOREGROUND_SERVICE, FOREGROUND_SERVICE_DATA_SYNC), `allowBackup=false`, and `foregroundServiceType="dataSync"`; the Wails-injected unused biometric permissions are removed at manifest merge.

## Consequences

- Host `go test ./...` exercises the full backend through the application-service seam and fakes only the platform port.
- The Wails Java host remains template-derived; customisations are limited to the notification Stop action and host wiring noted above, and must be re-applied if `wails3 task common:update:build-assets` regenerates the Java sources.
- Release signing keys and store listing remain maintainer responsibilities; the manual emulator smoke gate stays documented rather than automated (see `docs/release-checklist.md`).
