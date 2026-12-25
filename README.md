# LearnHarness for Android

A standalone Android app for [LearnHarness](https://github.com/amosblomqvist/learnharness): adaptive teaching and practice with a Go backend and a phone-first web UI, packaged with [Wails v3](https://wails.io).

The desktop Electron/Next.js app is developed separately and is not modified by this repository.

## Status

The Wails v3.2.0 feasibility spike passed on an Android API 36 x86_64 emulator. This repository currently holds the verified spike shell — JS↔Go bindings, token streaming with cancellation, a foreground service with a notification **Stop** action, SAF ZIP/text/PDF import, JSON persistence, a keyless HTTPS provider probe, and a Keystore probe. No learning features are implemented yet.

See [docs/spike-report.md](docs/spike-report.md) for the verification record and build findings.

## Stack

- **App host**: Wails v3.2.0 (Go 1.26+, Android WebView, in-process asset serving, bindings + events)
- **Backend**: Go
- **Frontend**: React 19 + Vite + Tailwind CSS 4 (phone portrait first)

## Development

Prerequisites: Wails CLI v3.2.0, Go 1.26+ (tested 1.26.0 and 1.27.5), Node.js/npm, Android SDK platform 36, an Android NDK, and JDK 21 for Gradle.

The Gradle 9.2.1 wrapper used by the Android template does not run on JDK 27 (`Unsupported class file major version 71`). Point `JAVA_HOME` at JDK 21 before building:

```sh
export JAVA_HOME=/usr/lib/jvm/java-21-openjdk
export PATH="$JAVA_HOME/bin:$PATH"
wails3 doctor
wails3 task android:run           # build, install, launch on an emulator
wails3 task android:run:device    # same on a connected arm64 device
wails3 task android:package       # release APK (arm64 by default)
wails3 task common:update:build-assets  # after editing build/config.yml
```

Notes:

- `build/android/Taskfile.yml` pins `GOAMD64=v1` for x86_64 builds. A host Go config with `GOAMD64=v4` produced an Android library that crashed immediately on emulators without AVX-512.
- `android.permission.ACCESS_NETWORK_STATE` stays in the manifest: Wails' Android host calls `ConnectivityManager.getActiveNetwork()` when a page finishes, and removing it crashes the app.
- The notification **Stop** action is a small customization in `build/android/app/src/main/java/com/wails/app/WailsForegroundService.java` and `WailsBridge.java`; it emits Wails event `android:foregroundService:stop`, which the frontend turns into a `StopStream` call. Running `wails3 task common:update:build-assets` regenerates those Java sources; re-apply the customization if you run it.
- `wails3 task android:run` uninstalls the previous install first, clearing app data and runtime permissions (`POST_NOTIFICATIONS` must be granted again after reinstall).

## Documentation

- [GLOSSARY.md](GLOSSARY.md) — domain language
- [docs/adr](docs/adr) — architecture decisions
- [docs/spike-report.md](docs/spike-report.md) — spike results and environment findings

## License

AGPL-3.0-only. See [LICENSE](LICENSE).
