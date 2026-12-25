# Android release checklist

Manual release gate for LearnHarness for Android v1. Automated host checks cover the Go application service and the React frontend; the Android-specific gates run on the API 36 x86_64 emulator (`medium_phone`/portrait) and are intentionally manual.

## Environment

- Wails CLI v3.2.0, Go 1.26+ (tested 1.26.0 and 1.27.5), Node.js/npm.
- Android SDK: platform 36, build-tools 36.0.0, platform-tools, emulator; API 36 x86_64 system image and an AVD (the reference AVD is `medium_phone`).
- Android NDK (newest installed is used; tested 30.0.16248370).
- **JDK 21** for Gradle (`/usr/lib/jvm/java-21-openjdk`). Host JDK 27 fails with `Unsupported class file major version 71`.
- For a real release: `ANDROID_KEYSTORE_FILE`, `ANDROID_KEYSTORE_PASSWORD`, `ANDROID_KEY_ALIAS`, `ANDROID_KEY_PASSWORD`. Without them, release builds are signed with the debug keystore for testing only. In GitHub Actions, configure the same values as repository secrets `ANDROID_KEYSTORE_BASE64` (base64 of the keystore file), `ANDROID_KEYSTORE_PASSWORD`, `ANDROID_KEY_ALIAS`, and `ANDROID_KEY_PASSWORD`; see [README](../README.md#releasing).

```sh
export JAVA_HOME=/usr/lib/jvm/java-21-openjdk
export PATH="$JAVA_HOME/bin:$PATH"
```

## 1. Automated checks

Run from the repository root:

```sh
go test ./...
(cd frontend && npm run typecheck && npm run build && npm test)

# Bindings match the current Go service (no diff expected)
wails3 generate bindings -f '-tags android' -clean=true -ts -i
jj diff --stat frontend/bindings

# Debug APK (arm64-v8a + x86_64; both Go ABIs compiled)
wails3 task android:build
wails3 task android:assemble:apk

# Release APK (arm64-v8a only)
wails3 task android:package
```

Verify the packaged manifests/ABIs before the emulator smoke run:

```sh
# Release APK must contain only lib/arm64-v8a/libwails.so
unzip -l bin/learnharness-mobile.apk | grep 'lib/'

# Declared permissions and flags (adjust aapt2 path to your SDK)
"$ANDROID_HOME/build-tools/36.0.0/aapt2" dump badging bin/learnharness-mobile.apk \
  | grep -E 'package:|uses-permission:|sdkVersion|targetSdkVersion'
"$ANDROID_HOME/build-tools/36.0.0/aapt2" dump xmltree bin/learnharness-mobile.apk \
  --file AndroidManifest.xml | grep -E 'allowBackup|foregroundServiceType'
```

Expected:

- Application ID `com.learnharness.mobile`, label `LearnHarness`, minSdk 26, targetSdk/compileSdk 36.
- Only the required permissions are present: `INTERNET`, `ACCESS_NETWORK_STATE`, `POST_NOTIFICATIONS`, `FOREGROUND_SERVICE`, `FOREGROUND_SERVICE_DATA_SYNC` (plus the AndroidX self-signature `DYNAMIC_RECEIVER_NOT_EXPORTED_PERMISSION` if present in the merged manifest).
- `allowBackup=false`; foreground service type `dataSync`.
- Release APK contains only `lib/arm64-v8a/libwails.so`.

## 2. Emulator smoke gate (API 36 x86_64)

Start/install the debug build with the Wails flow:

```sh
wails3 task android:run
```

> `wails3 task android:run` uninstalls the previous install first, which **clears app data and runtime permissions**. After each reinstall, re-grant `POST_NOTIFICATIONS` (or accept the prompt when the first Turn starts). Never use a reinstall to check persistence — use `am force-stop` + relaunch instead.
>
> Network caveat: in the spike environment the emulator could not reach `api.openai.com` directly while `openrouter.ai`, `api.anthropic.com` and `api.deepseek.com` were reachable. Configure a provider whose endpoint is reachable from the emulator, or set a custom base URL in Settings. A failed model-list request must not block manual model-ID entry.

Record each gate:

- [ ] **WebView rendering**: app opens to the Session list without a blank page or console crash; portrait layout fits the screen, safe areas and soft keyboard behave; Markdown and KaTeX math render in a Session.
- [ ] **Real bindings/events**: create a Teaching Session and a Practice Session, rename and delete one; Settings loads/saves provider config, key (masked), default model and model list; generated bindings work (no `/api` fallback).
- [ ] **Turn streaming and Stop**: configure a provider/key/model; start a Turn; streamed assistant text updates in place; in-app Stop cancels, persists partial output, marks the Turn cancelled and stops the foreground service. Retry appears for a failed Turn.
- [ ] **Foreground service while backgrounded/locked**: start a Turn, press Home and lock the screen; the Turn continues and settles while the screen is off; the ongoing notification appears only while a Turn is active and disappears on settlement.
- [ ] **Notification Stop action**: start a long Turn, background the app, expand the notification shade and tap **Stop**; the event reaches Go as `android:foregroundService:stop`, the Turn is cancelled/persisted, the notification and service are removed. Denying `POST_NOTIFICATIONS` still lets the Turn run in the foreground with in-app Stop working.
- [ ] **SAF file/ZIP import + PDF**: pick a `.txt`/`.md` file, a `.zip` containing text and a PDF, and an unsupported file via DocumentsUI; the ZIP extracts, PDF text is readable in preview/tools, unsupported files are listed unreadable, and rejected archives (traversal/encrypted/nested) report errors without partial files. Ask the agent to read/list/search an attachment; it sees only this Session's referenced files.
- [ ] **Crash/process-kill interruption + relaunch recovery**: start a Turn and kill the process (`adb shell am force-stop com.learnharness.mobile` or death during a Turn) while it is streaming; relaunch shows the Turn settled as interrupted with partial output preserved and Retry offered (never auto-resumed); pending Questions remain answerable.
- [ ] **Keystore key persistence**: save an API key, force-stop and relaunch; the key is still present (masked in UI), provider calls work, and no key appears in `sessions/*.json` or `settings.json`. Replace and delete the key; deletion sticks after relaunch.
- [ ] **Persistence across force-stop**: create Sessions, answers, Plan, Practice conclusion and compaction marker; `adb shell am force-stop com.learnharness.mobile`; relaunch; Session list order and all records are intact, including titles and per-Session model override.
- [ ] **Background return resync**: background the app while a Turn streams and return after settlement; the transcript matches the persisted snapshot (no duplicate or stale streaming slot).
- [ ] **Release APK install check (device/arm64)**: install the arm64 release APK on an arm64 device or arm64 emulator; it launches, declares only required permissions, and the app identity/version match the release being tested (local default `0.1.0` / versionCode 1; GitHub Release builds use the tag's `versionName` and semver-derived `versionCode`). Release signing key configuration is verified separately by the maintainer.

## 3. Sign-off

- All automated checks pass after the final edit.
- Emulator gates above are checked with the emulator/AVD version and date recorded in the release notes.
- Manual-only caveats and any skipped gate are listed explicitly in the release notes; a skipped emulator gate is not reported as verified.

## 4. GitHub Release

- [ ] **Automated release run**: push a `vX.Y.Z` tag (or run **Release Android** via `workflow_dispatch`) and wait for `.github/workflows/release.yml` to succeed.
- [ ] **Signing**: confirm all four `ANDROID_KEYSTORE_BASE64` / `ANDROID_KEYSTORE_PASSWORD` / `ANDROID_KEY_ALIAS` / `ANDROID_KEY_PASSWORD` secrets are configured for production releases; without them the workflow publishes a debug-signed prerelease.
- [ ] **Release assets**: verify the GitHub Release contains the arm64-v8a APK, arm64-v8a AAB, and `SHA256SUMS.txt`, and that the release is not marked prerelease for a production release.
- [ ] **Tag accuracy**: verify the release tag points to the intended commit and the release notes match the tested version.
