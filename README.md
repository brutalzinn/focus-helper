# focus-helper

Boeing-style cockpit alerts when you stay focused too long. Voice by the
[goboeing](https://github.com/brutalzinn/goboeing) plugin, YouTube clips by the
[goyoutube](https://github.com/brutalzinn/goyoutube) plugin, and decisions about
what to do when the user does not stop by the
[magi](https://github.com/brutalzinn/magi) plugin.

## Download

Every push to `main` builds zips for **Windows (amd64)** and **macOS (Apple Silicon)**
with `focushelper`, `goboeing` (plus its sherpa-onnx libraries), `goyoutube` and the
profile files: see the
[build workflow](https://github.com/brutalzinn/focus-helper/actions/workflows/build.yml)
artifacts, or the release assets of a `v*` tag. You still need `yt-dlp` and `ffmpeg`
(and the goboeing voice models).

## macOS

```sh
xcode-select --install                 # C compiler (robotgo uses cgo)
brew install go git yt-dlp ffmpeg

git clone --recurse-submodules https://github.com/brutalzinn/focus-helper.git
cd focus-helper
make plugins build
mkdir -p ~/Library/Application\ Support/focushelper/assets
cp -R goboeing/assets/boeing ~/Library/Application\ Support/focushelper/assets/
cp profiles.json ~/Library/Application\ Support/focushelper/
```

focus-helper reads the frontmost application through `/usr/bin/lsappinfo`, so
the window-title monitor no longer needs **Accessibility** and does not trigger
the macOS "control this Mac" prompt. If an older build added a `focushelper`
entry under Privacy & Security, remove it. Audio uses `/usr/bin/afplay` and
`/usr/bin/say` directly; no Apple Events.

For the launchd install, sign with a local Keychain identity so macOS keeps the
same app identity (and any TCC grant) across rebuilds:

```sh
security find-identity -v -p codesigning           # note the identity name
make install-macos                                 # builds, signs, installs, restarts
# or re-sign an install already in place:
make sign-macos
```

`scripts/sign-macos.sh` prefers `FOCUSHELPER_SIGN_IDENTITY`, then a
`focushelper*` identity, then `qa-runner dev`, then the first valid identity.
Ad-hoc signing is only a fallback with `FOCUSHELPER_ALLOW_ADHOC=1`; it makes
TCC ask again after every rebuild.

## Windows (PowerShell)

```powershell
winget install GoLang.Go Git.Git yt-dlp.yt-dlp Gyan.FFmpeg   # ffplay plays the alerts
winget install BrechtSanders.WinLibs.POSIX.UCRT   # gcc for cgo

git clone --recurse-submodules https://github.com/brutalzinn/focus-helper.git
cd focus-helper
go build -o focushelper.exe ./src/cmd/focus-helper
cd goboeing;  go build -o bin/goboeing.exe ./cmd/goboeing;   cd ..
cd goyoutube; go build -o bin/goyoutube.exe ./cmd/goyoutube; cd ..
mkdir "$env:APPDATA\focushelper\assets"
copy profiles.json "$env:APPDATA\focushelper\"
```

With WSL2 in `networkingMode=mirrored`, a Windows focushelper.exe can use goboeing
and goyoutube running inside WSL over `localhost`. To build the exe from WSL without
a Windows compiler: `GOOS=windows CGO_ENABLED=1 CC=x86_64-w64-mingw32-gcc go build -o focushelper.exe ./src/cmd/focus-helper`.

## Run

1. Put the goboeing voice models in `goboeing/models` (see `goboeing/README.md`).
2. All alert sounds live in `goboeing/assets/boeing` and are copied into the
   `assets` folder above by `make install` / `make install-macos`. Profiles
   reference them with the `boeing/` prefix, e.g.
   `"sound_file": "boeing/minimums.mp3"`.
3. Start the plugins, then focus-helper:

```sh
goboeing/bin/goboeing -models goboeing/models
goyoutube/bin/goyoutube
./scripts/magi-plugin.sh
./focushelper
```

Trigger an alert to test (level 3 = time_critical):

```sh
curl -s localhost:8089/mcp -d '{"jsonrpc":"2.0","id":1,"method":"trigger_alert","params":{"level_index":3}}'
```

Only one focus-helper runs at a time (it holds `127.0.0.1:50050`), so two copies never speak over each other.
Audio: `play` (sox) on Linux, `afplay` on macOS, `ffplay` on Windows. Shipped startup, hyperfocus warnings, and alert levels use voice speech (`SPEAK_VOICE`) only; non-voice `SOUND`/`YOUTUBE_AUDIO` actions remain supported for custom profiles, but are not used by the bundled profiles. Each spoken warning is split into sentence-sized phrases at runtime, so every phrase is synthesized/cached and played as a short separate voice clip while sharing the action array's single ducking session. Before an action array that produces audio begins, focus-helper lowers other audio and keeps its own playback at the user's volume for the whole array, then restores the previous levels after the entire action array finishes (including cancellation or errors; ducking is reference-counted across nested actions). Standalone sounds share the same session, and shutdown force-restores the previous volume so it can never stay ducked. On Windows this is per-application WASAPI session ducking (the system master volume is untouched) and focus-helper's own session is set to 100%. On macOS it uses the output device's CoreAudio volume curve to lower the system output by 6 dB, restores the exact previous volume/muted state afterwards, and renders the focus-helper clip with a compensating boost (with limiter) through `ffmpeg` + `afplay` so its alert stays at full loudness. Linux is unchanged.

Alerts and activities are configured in `profiles.json` (see `profiles.schema.json`).

### Hyperfocus entry warning

When continuous focus reaches `hyperfocus_min_duration`, focus-helper warns
once per session with voice speech only: a calm warning with the autopilot
reminder, then the current time as a separate short phrase. The warning resets
when the user leaves and later starts a new focus session.
Hyperfocus windows are also registered in OpenTogg — one entry per window,
updated as the level changes and closed when the user returns or becomes idle
(see below).

### Autism-friendly defaults

The shipped profile uses literal, low-demand wording with explicit permission
to stop, slower/calmer speech (`rate 0.9`, lower clip volumes), earlier
transition cues (45m / 1h15 / 1h35 / 2h), and voice-only gentle alerts so the
body gets time to respond. `time_critical` repeats steadily every 5 minutes until
the user steps away.

### Time-of-day and context switching

Development focus (`Claude:*`, `OpenCode:*`, terminal/IDE subjects) has
time-of-day overrides before duration thresholds:

- 18:00–23:59 → immediate `warning`
- 00:00–05:59 → immediate `time_critical`
- 06:00–17:59 → normal duration thresholds

During daytime, detecting 3 distinct development subjects within a rolling
15-minute window triggers immediate `advisory`. Activity duration accumulates
across all development subjects combined instead of resetting per repository.

### Autism-friendly escalation

`time_critical` does not replay the same warning forever. The first alert uses
`actions` (voice speech); after that a `repeat` block keeps guiding the user
with rotating, gentler voice sequences until they actually step away. The
default cadence backs off 5m → 7.5m → 11.25m → capped at 15m to avoid sensory
overload during shutdown, with no repeat cap (`max_repeats: 0`).

```json
"repeat": {
    "interval": "5m0s",
    "backoff_factor": 1.5,
    "max_interval": "15m0s",
    "max_repeats": 0,
    "sequences": [
        { "actions": [{ "type": "SPEAK_VOICE", "text": "Body check. Unclench your jaw.", "rate": 0.9, "volume": 0.75 }] },
        { "actions": [{ "type": "SPEAK_VOICE", "text": "Water check. Three slow sips.", "rate": 0.9, "volume": 0.75 }] }
    ]
}
```

`rate` (1.0 = normal) and `volume` (clip volume; other audio is ducked
automatically during playback) can be set per action, or once under `"speech"`
for the whole profile. Each repeat takes the next `sequences` entry and waits
`interval * backoff_factor^n` (capped by `max_interval`). Set `backoff_factor`
above 1 to space repeats out, or `max_repeats` above 0 to stop after a while.
With no `repeat` block the old `tolerance` behaviour is kept.

Listening is stopped for the whole audio sequence, not just between actions, so
voice or sound is never counted as user activity.

Generated TTS clips are cached in `~/Library/Application Support/focushelper/tts_cache`
(keyed by engine, voice, rate and the rendered text), so repeated identical
phrases reuse the existing clip without calling the TTS generator again. Long
warning text is split at sentence boundaries and each sentence is cached and
played as its own short voice clip. TTS texts can use custom variables
(`%username%`, `%time%`, `%date%`, `%level%`, `%activity_duration%`, `%profile%`,
`%subject%`). When a variable changes the rendered phrase, the cache misses by
design and that phrase is synthesized again.

### Passive background work

Claude Code hooks, agent runs and test runners can name their work through the
same `ping` call. Subjects matching `passive_activity.subject_patterns`
(case-insensitive substrings) still update the display and the session history,
but do not keep the human idle clock alive and count only `usage_weight` toward
alert thresholds:

```json
"passive_activity": {
    "enabled": true,
    "subject_patterns": ["qa-runner", "perf-watch", "gps-router"],
    "usage_weight": 0.0
}
```

So a long `qa-runner` run while you stand and wait cannot push the daemon to
`time_critical` on its own. A ping may also mark itself explicitly with
`"params": {"subject": "...", "passive": true}`.

### RChat personal webhook

Use `RCHAT_WEBHOOK` (or `WEBHOOK`) in `actions`. It POSTs JSON with `level`,
`duration`, `duration_seconds`, `subject`, `profile`, `username` and
`timestamp`, plus any extra `body` fields. `enabled`, `url`, headers and body
all support `${VAR:default}` interpolation:

```json
{
    "type": "RCHAT_WEBHOOK",
    "enabled": "${FOCUSHELPER_RCHAT_ENABLED:false}",
    "url": "${FOCUSHELPER_RCHAT_WEBHOOK_URL:}",
    "headers": { "Authorization": "Bearer ${FOCUSHELPER_RCHAT_TOKEN:}" },
    "timeout": "3s",
    "retries": 1,
    "retry_backoff": "1s",
    "body": { "tenant": "${FOCUSHELPER_RCHAT_TENANT:personal}" }
}
```

The request uses a short timeout and linear retry/backoff; 4xx (except 429)
is not retried. Failures are logged and never stop the monitoring loop. A
disabled action or an empty URL is skipped.

### OpenTogg plugin and web panel

Focus-helper uses the OpenTogg API as its tracking store instead of registering
hyperfocus events in its local database. It reads OpenTogg credentials from
`~/.config/roadmap/integrations/opentogg.env` (override with
`FOCUSHELPER_OPENTOGG_ENV`, `FOCUSHELPER_OPENTOGG_URL`,
`FOCUSHELPER_OPENTOGG_TOKEN`). Credentials stay outside this repository; local
`.env`/`*.env` files are gitignored and must not be committed.

Entries use the `Focus Helper` vector:

- Every activity span is registered as a time entry; development/special
  working subjects also get tag `Working`.
- Hyperfocus periods get tag `Hiperfoco`. Each hyperfocus window is a **single**
  OpenTogg entry: created on the first hyperfocus trigger (automatic threshold,
  alert, or MCP trigger), updated in place when the level or duration changes,
  and finalized with its final end time when the user returns or goes idle.
  Because OpenTogg import can assign a new external ID, the plugin locates the
  created entry once and then updates it through `PUT /api/v1/time-entries/{id}`.
- Body and sensory checklist items in the panel are registered with tag
  `Relax` and reset immediately after being checked.

The local web panel is served by focus-helper at
**http://localhost:8000** (`FOCUSHELPER_PANEL_ADDR` overrides the bind address).
It is mobile-first with light/dark system theme support and visible scrollbars.
It shows live focus state, autism-support guidance and the body-sensory
checklist, plus all OpenTogg time entries with search, vector/tag filters,
duration charts, and CSV/JSON export.

### Magi decisions when the user does not stop

The `MAGI_DECIDE` action asks the Magi gateway
(`127.0.0.1:50111`, override with `FOCUSHELPER_MAGI_ADDR`) what should happen.
Focus-helper only connects to Magi's gateway Decision gRPC; the three brain
services remain internal to Magi.
With no `scenario`, focus-helper describes the current focus state (user,
subject, duration, hyperfocus level, time) and asks Magi to decide. Magi
deliberates through its three local models and can call focus-helper tools via
MCP through the `focushelper-mcp` stdio bridge. In the default profile the first
`time_critical` repeat includes `MAGI_DECIDE` so Magi is consulted when an
alert did not make the user stop. Magi can function-call `trigger_alert` to
play a focus-helper alert, or return a short answer that focus-helper speaks.

Magi is stateless: every request is a self-contained prompt with the current
focus-helper data, and Magi keeps no conversation history or input memory
between calls. The model receives one fresh user message per request; nothing
from a previous scenario is carried into the next one.

Profiles call Magi with the `MAGI_DECIDE` action. Leave `scenario` empty to
send the full focus-helper state, or set a custom prompt; `text` is accepted as
an alias:

```json
{ "type": "MAGI_DECIDE", "scenario": "User has not stopped; decide what to do next." }
```

When an alert level increases, focus-helper fills an empty `scenario` with the
level-increase prompt. Magi's callable actions are offered through MCP function
calling (`trigger_alert`, `log_decision`), and Magi returns its decision and
any executed function call to focus-helper.

`magi.yaml` in this repo wires the bridge (`focushelper-mcp`) and exposes
`trigger_alert`; `scripts/magi-plugin.sh` runs the three brains and gateway.
Set `FOCUSHELPER_MAGI_DIR` (or pass a directory to the script) to run a Magi
checkout outside the submodule; otherwise the bundled submodule copy is used.
Magi needs Ollama running with its `melchior`, `balthasar` and `casper` models
(see `magi/README.md` for `make setup`).

### Let focus-helper run the plugins

List them under `plugins` in your profile and focus-helper starts them, restarts any that exit,
and stops them when it exits. Relative paths are relative to the `focushelper` binary's folder:

```json
"plugins": [
    { "name": "goboeing",  "command": "goboeing/bin/goboeing", "args": ["-models", "models"], "dir": "goboeing" },
    { "name": "goyoutube", "command": "goyoutube/bin/goyoutube", "dir": "goyoutube" },
    { "name": "magi",      "command": "scripts/magi-plugin.sh" }
]
```

Leave it out when the plugins run elsewhere (e.g. inside WSL).

### Start at login (macOS)

`~/Library/LaunchAgents/com.focushelper.app.plist`, with your clone's path:

```xml
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
<key>Label</key><string>com.focushelper.app</string>
<key>ProgramArguments</key><array><string>/path/to/focus-helper/focushelper</string></array>
<key>WorkingDirectory</key><string>/path/to/focus-helper</string>
<key>EnvironmentVariables</key><dict><key>PATH</key><string>/opt/homebrew/bin:/usr/bin:/bin</string></dict>
<key>RunAtLoad</key><true/>
<key>KeepAlive</key><true/>
<key>ProcessType</key><string>Interactive</string>
<key>StandardOutPath</key><string>/tmp/focushelper.log</string>
<key>StandardErrorPath</key><string>/tmp/focushelper.log</string>
</dict></plist>
```

`launchctl bootstrap gui/$(id -u) ~/Library/LaunchAgents/com.focushelper.app.plist` starts it now;
`launchctl bootout gui/$(id -u)/com.focushelper.app` stops it (and its plugins). Allow the
exact binary launchd runs under **Accessibility**, since launchd, not your terminal, runs it.

The daily-use installer keeps one stable path:

```
~/Library/Application Support/focushelper/app/focushelper
```

When updating, quit the service first so the signature is replaced while
nothing is running:

```sh
launchctl bootout gui/$(id -u)/com.focushelper.app 2>/dev/null || true
make install-macos
```

If macOS asks again, or Focus Helper disappears from the list, open
**System Settings → Privacy & Security → Accessibility**, select the old
`focushelper` entry and press `-`, then `+` and choose the exact path above.
Do the same under **Input Monitoring** if macOS asks. With a stable signing
identity this is a one-time step, not something to repeat after each rebuild.

To carry a webhook secret into launchd, export the variable before
`make install-macos`; the installer copies every `FOCUSHELPER_*` variable from
the invoking shell into the plist and sets the plist to mode 600:

```sh
export FOCUSHELPER_RCHAT_ENABLED=true
export FOCUSHELPER_RCHAT_WEBHOOK_URL='https://your-tenant.example/hook'
export FOCUSHELPER_RCHAT_TOKEN='...'
make install-macos
```

The audio path uses direct `/usr/bin/afplay` and, when goboeing is unavailable,
`/usr/bin/say`; neither uses Apple Events. The hook no longer calls `osascript`.

For testing, `./focushelper -debug` loads `profiles.debug.json` instead: the same alerts at 20 s, 40 s, 1 min and 1 min 20 s, with debug log and database files.

## Claude Code activity

Work in terminals or WSL is invisible to the mouse/window watcher. A Claude Code hook can report it with the `ping` method:

```sh
curl -s -m 2 localhost:8089/mcp -d '{"jsonrpc":"2.0","id":1,"method":"ping","params":{"subject":"Claude: my-project"}}'
```

`scripts/claude-ping.sh` does this, naming the session after its project folder. `make install-macos` wires it into Claude Code as `UserPromptSubmit` (human interaction, `passive=false`) and `PostToolUse` (automatic agent/tool work, `passive=true`) with `"async": true`. The script also infers `hook_event_name` from stdin when run without an explicit mode. Human pings keep the human session alive; automatic pings still update display/history but do not extend the human idle clock. With no human ping, mouse or window change for `idle_timeout` (10 min) the session ends. Pings whose subject matches `passive_activity.subject_patterns` (for example `qa-runner`) are also recorded as background work. The hook prints nothing, so it adds no tokens to Claude's context. It retries for about 3 seconds so a service restart does not count as a failure. Every hook firing and outcome is appended as a structured JSON line to `~/Library/Logs/focushelper/hook.log` with `timestamp`, `tier`, `decision`, `reason`, `source`, `event`, and `subject`.

For OpenCode, `make install-macos` installs `scripts/opencode-focushelper.js` to `~/.config/opencode/plugins/focushelper.js`. Its `session.prompt` hook reports human interaction (`passive=false`) and its `tool.execute.after` hook reports automatic tool execution (`passive=true`). `MAGI_DECIDE` also writes structured entries to `hook.log` whenever it evaluates, suppresses, or executes an action.

`stdout.log` is reserved for startup, shutdown, configuration reloads, and errors. Routine polling/heartbeat lines go only to `focushelper.log`.

## Verify an install

```sh
# 1. run the tests and build/sign/restart
make test && make install-macos

# 2. watch logs while a debug profile runs (short thresholds + short repeats)
launchctl bootout gui/$(id -u)/com.focushelper.app 2>/dev/null || true
FOCUSHELPER_CONFIG_PATH="$HOME/Library/Application Support/focushelper" ./focushelper -debug
make logs   # time_critical then repeat 1, repeat 2 with rotating gentle prompts

# 3. fake-OpenTogg smoke test (no production OpenTogg calls)
go test ./src/pkg/opentogg -run TestFakeOpenToggHyperfocusWindowEndToEndWithPanel -v

# 4. webhook smoke test (no editor needed)
python3 - <<'PY' &
from http.server import BaseHTTPRequestHandler, HTTPServer
class H(BaseHTTPRequestHandler):
    def do_POST(self):
        n = int(self.headers.get("content-length", 0))
        print(self.path, self.headers.get("authorization"), self.rfile.read(n).decode(), flush=True)
        self.send_response(204); self.end_headers()
HTTPServer(("127.0.0.1", 9099), H).serve_forever()
PY
FOCUSHELPER_RCHAT_ENABLED=true \
FOCUSHELPER_RCHAT_WEBHOOK_URL=http://127.0.0.1:9099/hook \
FOCUSHELPER_RCHAT_TOKEN=test ./focushelper -debug

# 5. inspect permissions and the stable signature
codesign -dv --verbose=4 "$HOME/Library/Application Support/focushelper/app/focushelper" 2>&1 | grep -E 'Identifier|Authority|Signature'
tccutil reset Accessibility com.focushelper.app   # optional, then re-add with +/- (exact path above)
```
