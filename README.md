# focus-helper

Boeing-style cockpit alerts when you stay focused too long. Voice by the
[goboeing](https://github.com/brutalzinn/goboeing) plugin, YouTube clips by the
[goyoutube](https://github.com/brutalzinn/goyoutube) plugin.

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
winget install GoLang.Go Git.Git yt-dlp.yt-dlp Gyan.FFmpeg ChrisBagwell.SoX
winget install BrechtSanders.WinLibs.POSIX.UCRT   # gcc for cgo

git clone --recurse-submodules https://github.com/brutalzinn/focus-helper.git
cd focus-helper
go build -o focushelper.exe ./src/cmd/focus-helper
cd goboeing;  go build -o bin/goboeing.exe ./cmd/goboeing;   cd ..
cd goyoutube; go build -o bin/goyoutube.exe ./cmd/goyoutube; cd ..
mkdir "$env:APPDATA\focushelper\assets"
copy profiles.json "$env:APPDATA\focushelper\"
```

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

Alerts and activities are configured in `profiles.json` (see `profiles.schema.json`).

For testing, `./focushelper -debug` loads `profiles.debug.json` instead: the same alerts at 20 s, 40 s, 1 min and 1 min 20 s, with debug log and database files.

## Claude Code activity

Work in terminals or WSL is invisible to the mouse/window watcher. A Claude Code hook can report it with the `ping` method:

```sh
curl -s -m 2 localhost:8089/mcp -d '{"jsonrpc":"2.0","id":1,"method":"ping","params":{"subject":"Claude: my-project"}}'
```

Run it from `UserPromptSubmit` and `PostToolUse` hooks in `~/.claude/settings.json`. Each ping counts as activity and names the session.
