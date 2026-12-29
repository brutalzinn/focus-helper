# AGENTS.md

## Build and test

- Run all parent-module tests with `go test ./src/...` (same command as CI `make test`).
- Run a focused test with `go test ./src/pkg/<pkg> -run TestName -v`.
- Parent Go module is `focus-helper` (Go 1.26.5). Main binaries:
  - `./src/cmd/focus-helper` (daemon; builds as `focushelper`)
  - `./src/cmd/focushelper-mcp` (stdio MCP bridge used by Magi)
- `goboeing`, `goyoutube`, and `magi` are separate submodule modules. `go test ./src/...` does not test them; use `make plugins` to build them or run Go commands inside each submodule.
- CGO is required for the daemon/plugins (`robotgo`, `sherpa-onnx`); CI uses `CGO_ENABLED=1`.
- `make install-macos` builds, signs, installs to `~/Library/Application Support/focushelper/app`, installs Claude/OpenCode hooks, and rewrites the launchd plist. It overwrites `plugins` in installed profiles; do not copy profiles over an installed config without checking.

## Configuration quirks

- Profiles load from `~/Library/Application Support/focushelper` on macOS (or `$FOCUSHELPER_CONFIG_PATH`), not the repo. `-debug` loads `profiles.debug.json`.
- Profile values support custom `${ENV_VAR:default}` interpolation in `src/pkg/config/config.go`; booleans/numbers must become unquoted JSON, durations remain strings.
- `profiles.schema.json` has `additionalProperties: false` on profiles. Add new profile fields in `models.Config`, shipped profiles, schema, and `config.DefaultProfile()` as applicable.
- `TestDefaultAlertLevelsMatchProfilesJSON` requires `config.DefaultProfile().AlertLevels` to exactly match `profiles.json`'s first profile alert levels.
- OpenTogg credentials come from `FOCUSHELPER_OPENTOGG_URL`/`TOKEN` or `~/.config/roadmap/integrations/opentogg.env` (override env path with `FOCUSHELPER_OPENTOGG_ENV`); never commit `.env`/`*.env` secrets.
- `focus-helper` is single-instance via `127.0.0.1:50050`; two test daemons cannot run at once.

## Architecture map

- `src/pkg/activity`: activity loop, mouse/window detection, pings (`ping.go`), passive filtering, hyperfocus detection, and OpenTogg forwarding. Idle checks intentionally strip monotonic time (`wallNow`/`Round(0)`) so macOS sleep counts as idle; preserve this when changing idle behavior.
- `src/pkg/state`: `AppState`, usage/alert/repeat/subject state, event loop. Tests often construct `AppState` directly with partial `models.Config`.
- `src/pkg/actions`: FIFO action executor/queue (`actions.go`), hyperfocus alerts, `MAGI_DECIDE` handling (`magi.go`). Alert action errors are logged and must not silence subsequent actions or stop monitoring.
- `src/pkg/mcp`: HTTP JSON-RPC on `:8089` (`/mcp`, `/health`) plus MCP protocol and `ping`/`trigger_*` methods. Claude/OpenCode hooks call `ping` with `subject` and `passive` (`tier: human` vs `passive`). `capacity_routes.go` exposes the shared `capacity.Service` as both `/v1/status|mode|cooldown/ack|events` HTTP routes and `get_capacity_status`/`set_capacity_mode`/`ack_cooldown`/`record_context_event` MCP tools, calling identical `Service` methods so the two transports can't drift.
- `src/pkg/capacity`: context-switch fatigue weighting (sliding window of repo/task keys, `FatigueMultiplier`), cooldown enforcement (true quiet-window reset vs. idle-time decay), and the daily capacity mode (`normal`/`reduced`/`crisis`, persisted as JSON at `<config dir>/runtime-state.json`). No HTTP/MCP imports; `Service` is wired into `activity.Activity` (alert-tier threshold scaling), `actions` (crisis mutes `SOUND`/`SPEAK_VOICE` via `SetCrisisModeFn`), and `actions.BuildMagiScenario` (via `SetCapacityStatusLineFn`) from `main.go`.
- `src/pkg/rchat/plugin`: optional RChat agent plugin (Go port of RChat's Atlas example): OAuth connect, webhook, logout/disconnect on `127.0.0.1:9600`. Configured by `FOCUSHELPER_RCHAT_*` env vars (`DOMAIN`, `OAUTH_CLIENT_ID`, `OAUTH_CLIENT_SECRET`, `OAUTH_REDIRECT_URI`, `WEBHOOK_URL`, `PLUGIN_ADDR`); off without a client id. `RCHAT_WAKEUP` sends through its connection (`actions.SetRChatPlugin`), and `wakeup.confirmed` calls `capacity.Service.AckCooldown`. Setup: `README.md`.
- `src/pkg/panel`: local web panel on `127.0.0.1:8000` and OpenTogg entry views/export.
- `src/pkg/plugins`: generic plugin supervisor. Platform-specific process-group code lives in `process_unix.go`, `process_windows.go`, `process_other.go`; keep new hooks cross-platform via build tags. Plugin child shutdown must terminate the whole process group, not just the leader.
- `src/pkg/opentogg`: OpenTogg API client and async activity/window sync. `RegisterActivityMoment` maps one `Moment.ID` to one OpenTogg entry: first write may `POST /import`, updates must `PUT /time-entries/{external_id}`. Tests use fake HTTP servers; keep update idempotent and non-blocking for core monitoring.
- `src/pkg/focustime`: built-in plain-text time tracker (`focus-time.txt`); file is atomically rewritten so the active line updates in place instead of appending per tick.
- `src/pkg/config`, `models`, `loggin`, `speech`, `audio`, `tts`, `variables`: shared config/models/logging/TTS/audio ducking.

## Platform and integration gotchas

- macOS front-app detection uses `/usr/bin/lsappinfo` in `activity/robot.go` to avoid Accessibility/Apple Events. Do not reintroduce `osascript`/Apple Events.
- Speech uses goboeing TTS, falling back to `/usr/bin/say` + `afplay` on macOS; audio ducking has Darwin/Windows implementations and must always restore volume on shutdown/cancel.
- Magi gateway gRPC listens on `127.0.0.1:50111` (`FOCUSHELPER_MAGI_ADDR`); `magi.yaml` wires `focushelper-mcp`; `scripts/magi-plugin.sh` supervises three brains + gateway and may start Ollama. Magi unavailable must be handled as an optional dependency, not crash the daemon.
- Logs are cleared daily at 23:59 in profile timezone (`loggin.RunDailyLogClear`); `IsImportantLog` controls what also reaches `stdout.log`. Hook events are JSONL at `FOCUSHELPER_HOOK_LOG` or `~/Library/Logs/focushelper/hook.log`.
- Tests rely on package-level seams (`robot`, `titleFunc`, `wallNow`, `registerActivity`, `askMagi`, `sayText`, `RestartDelay`). If you change behavior, update/extend tests using these seams and fake servers rather than real speech/network/window calls.
- In tests, isolate filesystem/network with `t.TempDir()` and env overrides (`FOCUSHELPER_CONFIG_PATH`, `FOCUSHELPER_HOOK_LOG`, OpenTogg vars); avoid writing under the real home directory.
- CI (`.github/workflows/build.yml`) runs `go test ./src/...` on Windows and macOS, builds both binaries and plugins, packages zips, and publishes release assets on `v*` tags. Keep Windows compilation working when touching platform files.
