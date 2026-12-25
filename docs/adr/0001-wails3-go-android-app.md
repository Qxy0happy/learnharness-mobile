# Android app: Wails v3 + Go backend with a rewritten phone-first frontend

The Android app ships as a standalone Wails v3 application in its own repository: a Go backend replaces the desktop Electron/Next Node server and agent runtime, and a new phone-first React 19/Vite frontend replaces the desktop UI. This keeps agent logic and learning data on the device without embedding a Node runtime, which Android's app model does not support (nodejs-mobile has no `child_process`/`cluster`, and Electron has no Android target). The existing Electron desktop app and its Node server remain unchanged in their repository.

## Considered Options

- Embed the existing Next.js server in an Android app with nodejs-mobile: rejected because nodejs-mobile lacks `child_process`/`cluster`, which the server's session-query and local-speech workers rely on forked children, because community forks run Node 24 rather than the repository's Node 26, and because desktop native addons and an embedded Node runtime make the APK large and fragile.
- Rewrite the backend in Kotlin with a minimal native UI: considered, then replaced by Wails v3 + Go, which provides a supported Android WebView host in v3.2.0 and one bindings/events bridge.
- Reuse the existing Next.js frontend inside a Wails WebView: rejected because the desktop UI is not usable on a phone and Next server pages/API routes cannot run in Wails' in-process asset server (Android WebView request interception cannot deliver `fetch()` POST bodies).

## Consequences

- The Go backend must faithfully port the teaching/practice tool contracts, prompts, `ChatRecord`/message JSON shapes, and compaction for the supported loop. The knowledge graph, plugins, background jobs, dictation, subscription sign-in, CLI agents, session-search tools, side chats, and export remain out of scope for v1.
- Android platform constraints become app design constraints: a foreground service for in-flight turns, app-private JSON storage with Keystore-protected API keys, Storage Access Framework file/ZIP import, and an arm64-v8a release build.
