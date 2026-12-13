# focus-helper

Boeing-style cockpit alerts when you stay focused too long. Voice by the
[goboeing](https://github.com/brutalzinn/goboeing) plugin, YouTube clips by the
[goyoutube](https://github.com/brutalzinn/goyoutube) plugin.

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
cp profiles.json ~/Library/Application\ Support/focushelper/
```

Allow your terminal in **System Settings → Privacy & Security → Accessibility**
(needed to read the active window).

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
2. Put alert sounds (e.g. `stall.mp3`) in the `assets` folder above.
3. Start the plugins, then focus-helper:

```sh
goboeing/bin/goboeing -models goboeing/models
goyoutube/bin/goyoutube
./focushelper
```

Trigger an alert to test (level 3 = time_critical):

```sh
curl -s localhost:8089/mcp -d '{"jsonrpc":"2.0","id":1,"method":"trigger_alert","params":{"level_index":3}}'
```

Only one focus-helper runs at a time (it holds `127.0.0.1:50050`), so two copies never speak over each other.
Audio: `play` (sox) on Linux, `afplay` on macOS, `ffplay` on Windows. The system volume is never changed.

Alerts and activities are configured in `profiles.json` (see `profiles.schema.json`).

For testing, `./focushelper -debug` loads `profiles.debug.json` instead: the same alerts at 20 s, 40 s, 1 min and 1 min 20 s, with debug log and database files.

## Claude Code activity

Work in terminals or WSL is invisible to the mouse/window watcher. A Claude Code hook can report it with the `ping` method:

```sh
curl -s -m 2 localhost:8089/mcp -d '{"jsonrpc":"2.0","id":1,"method":"ping","params":{"subject":"Claude: my-project"}}'
```

Run it from `UserPromptSubmit` and `PostToolUse` hooks in `~/.claude/settings.json`. Each ping counts as activity and names the session; with no ping, mouse or window change for `idle_timeout` (10 min) the session ends. The hook prints nothing, so it adds no tokens to Claude's context.
