# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

This repo also has an `AGENTS.md` with detailed build/config/architecture notes — read it alongside this file; this file does not repeat what's there.

## What this is

focus-helper is a Go daemon that watches focus/hyperfocus duration and fires Boeing-cockpit-style
escalating alerts (voice, sound, webhooks, Magi decisions). It tracks time with a built-in
plain-text tracker and works with zero plugins; goboeing (TTS), goyoutube (audio), and magi
(decision-making) are optional submodules that extend it.

## Commands

```sh
go test ./src/...                              # all parent-module tests (= make test = CI)
go test ./src/pkg/<pkg> -run TestName -v       # one test
make build                                      # focushelper + focushelper-mcp binaries
make build-debug                                # debug binary (no optimizations/inlining stripped)
make run                                        # go run ./src/cmd/focus-helper -debug
make plugins                                    # builds goboeing, goyoutube, magi submodules
make install-macos                              # build, sign, install, launchd restart (daily-use)
make logs                                       # tail installed app/launchd/hook logs
make stop / make start                          # stop/start the installed launchd service
```

`goboeing`, `goyoutube`, and `magi` are separate Go modules (git submodules); `go test ./src/...`
does not reach them. Build/test those from inside their own directories, or via `make plugins`.

CGO is required for the daemon and plugins (`robotgo`, `sherpa-onnx`); set `CGO_ENABLED=1` when
building outside `make`.

Trigger a live alert against a running daemon (level 3 = time_critical):

```sh
curl -s localhost:8089/mcp -d '{"jsonrpc":"2.0","id":1,"method":"trigger_alert","params":{"level_index":3}}'
```

## Architecture: one alert pipeline, three control surfaces

The core loop lives in `src/pkg/activity` (ticks on `ActivityCheckRate`, detects the active
subject/window, records usage into `src/pkg/state.AppState`) and `src/pkg/activity/hyperfocus.go`
(decides which `models.AlertLevel` is active and whether to fire/repeat it). Firing an alert
hands an action array to `src/pkg/actions`' FIFO executor, which runs `SPEAK_VOICE`/`SOUND`/
`WEBHOOK`/`MAGI_DECIDE` actions one sequence at a time.

Three things can read or change this state, and all three must stay in sync because they share
the same underlying service objects rather than duplicating logic per-adapter:

1. **Ticks** — `activity.Activity.handleActivityCheck` drives everything automatically.
2. **MCP/HTTP** (`src/pkg/mcp`) — JSON-RPC `trigger_*`/`get_*`/`ping` methods on `:8089/mcp`, mirrored
   as MCP tools (`protocol.go`'s `tools/list` + `tools/call`), used by Claude/OpenCode hooks and by
   Magi through the `focushelper-mcp` stdio bridge (`src/cmd/focushelper-mcp`).
3. **`src/pkg/capacity`** — a transport-agnostic `Service` (context-switch fatigue weighting,
   cooldown/quiet-window reset, daily capacity mode normal/reduced/crisis) exposed identically as
   `/v1/*` HTTP routes and as MCP tools in `capacity_routes.go`, so adding a new control surface
   for a feature means adding one more thin adapter over the same `Service`, not new logic.

When extending the alert/control pipeline, prefer this shape: put the decision logic in a plain
package with no HTTP/MCP imports, then wire it into `activity`/`actions` via a setter/seam (see
`Activity.SetCapacityService`, `actions.SetCrisisModeFn`) and expose it through both the HTTP and
MCP surfaces from the same method calls, the way `capacity.Service` does.

## Context-sensitive behavior worth knowing before changing it

- **Idle detection strips monotonic time** (`wallNow`/`.Round(0)` in `activity`) so macOS sleep
  counts as idle instead of being invisible to the monotonic clock. Don't lose this when touching
  idle/usage code.
- **Passive vs. human pings**: background work (test runners, CI, agent tool calls) pings with
  `passive: true` and only counts `passive_activity.usage_weight` toward thresholds; it must never
  single-handedly drive the daemon to `time_critical`.
- **Time-of-day and context-switch overrides** in `activity/timepolicy.go` sit *alongside*
  duration-threshold checks, not inside them — curfew hours force a minimum alert level, and 3+
  distinct development subjects in 15 minutes force an immediate `advisory`, independent of how
  long any single session has run.
- **`time_critical` repeats, it doesn't replay** — first firing uses `actions`, later firings
  rotate through `repeat.sequences` with exponential backoff, so a stuck user gets varied gentle
  prompts instead of the same message forever.
- **Plugins are always optional** — goboeing, goyoutube, and magi being absent/unreachable must
  degrade gracefully (TTS falls back to `/usr/bin/say`, Magi-dependent actions skip cleanly), never
  crash the daemon or block monitoring.
- **OpenTogg is an optional sink, never a dependency** — it mirrors local tracking state when
  reachable; local plain-text tracking must keep working when it's down.
