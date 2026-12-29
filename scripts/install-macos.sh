#!/bin/sh
# Install focus-helper on macOS for daily use, independent of this checkout.
# Re-run after pulling changes: it rebuilds, reinstalls and restarts. Config,
# assets and voice models already installed are kept.
#
#   app      ~/Library/Application Support/focushelper/app      (binaries, sherpa libs, hook)
#   config   ~/Library/Application Support/focushelper          (profiles, db, assets, models)
#   env      ~/Library/Application Support/focushelper/focushelper.env  (FOCUSHELPER_* for the service, never overwritten)
#   logs     ~/Library/Logs/focushelper
#   service  ~/Library/LaunchAgents/com.focushelper.app.plist   (starts at login, restarts on crash)
set -eu

repo=$(cd "$(dirname "$0")/.." && pwd)
cfg="$HOME/Library/Application Support/focushelper"
app="$cfg/app"
logs="$HOME/Library/Logs/focushelper"
label=com.focushelper.app
plist="$HOME/Library/LaunchAgents/$label.plist"
envfile="$cfg/focushelper.env"
uid=$(id -u)

. "$repo/scripts/launchd-env.sh"

say() { printf '==> %s\n' "$*"; }

for t in go jq afplay yt-dlp ffmpeg; do
	command -v "$t" >/dev/null || { echo "missing $t (brew install go jq yt-dlp ffmpeg)"; exit 1; }
done

say "building"
cd "$repo"
git submodule update --init --recursive
go build -ldflags="-w -s" -o focushelper ./src/cmd/focus-helper
go build -ldflags="-w -s" -o focushelper-mcp ./src/cmd/focushelper-mcp
(cd goboeing && go build -o bin/goboeing ./cmd/goboeing)
(cd goyoutube && go build -o bin/goyoutube ./cmd/goyoutube)
(cd magi && make build)
libdir=$(cd goboeing && go list -m -f '{{.Dir}}' github.com/k2-fsa/sherpa-onnx-go-macos)/lib/aarch64-apple-darwin

say "stopping the running service"
launchctl bootout "gui/$uid/$label" 2>/dev/null || true

say "installing to $app"
mkdir -p "$app" "$app/magi/bin" "$app/magi/gateway/static" "$cfg/assets" "$logs" "$(dirname "$plist")"
cp focushelper focushelper-mcp goboeing/bin/goboeing goyoutube/bin/goyoutube scripts/claude-ping.sh scripts/magi-plugin.sh magi.yaml "$app/"
cp magi/bin/melchior magi/bin/balthasar magi/bin/casper magi/bin/gateway "$app/magi/bin/"
cp -R magi/gateway/static/. "$app/magi/gateway/static/"
chmod +x "$app/magi-plugin.sh"
if [ -d "$repo/goboeing/assets/boeing" ]; then
	mkdir -p "$cfg/assets/boeing"
	cp -R "$repo/goboeing/assets/boeing/." "$cfg/assets/boeing/"
fi
if [ -d "$repo/assets/boeing" ]; then
	mkdir -p "$cfg/assets/boeing"
	cp -R "$repo/assets/boeing/." "$cfg/assets/boeing/"
fi
rm -f "$app"/*.dylib
cp "$libdir"/*.dylib "$app/"
chmod u+w "$app"/*.dylib # read-only in the Go module cache
# goboeing finds the sherpa libs next to itself, not in the Go module cache
install_name_tool -delete_rpath "$libdir" "$app/goboeing" 2>/dev/null || true
install_name_tool -add_rpath @executable_path "$app/goboeing" 2>/dev/null || true

say "signing with the local Keychain identity"
"$repo/scripts/sign-macos.sh" "$app"

if [ ! -d "$cfg/models/zipvoice" ]; then
	say "copying voice models"
	cp -Rc goboeing/models "$cfg/models"
fi
[ -f "$cfg/models/boeing_ref.wav" ] || echo "warning: no $cfg/models/boeing_ref.wav, goboeing cannot speak (see goboeing/README.md)"

say "configuring $cfg"
cp -n profiles.json profiles.debug.json "$cfg/" 2>/dev/null || true
for p in profiles.json profiles.debug.json; do
	f="$cfg/$p"
	jq --arg log "$logs/focushelper.log" --arg models "$cfg/models" --arg magi_dir "${FOCUSHELPER_MAGI_DIR:-}" '
		map(.log_file = $log | .plugins = [
			{name: "goboeing", command: "goboeing", args: ["-models", $models]},
			{name: "goyoutube", command: "goyoutube"},
			({name: "magi", command: "magi-plugin.sh"} + (if $magi_dir == "" then {} else {args: [$magi_dir]} end))])' "$f" > "$f.tmp" && mv "$f.tmp" "$f"
done

say "pointing Claude Code ping hooks at the installed script"
hook="$app/claude-ping.sh" # quoted in settings: the path has a space
human_cmd="\"$hook\" human >/dev/null 2>&1"
auto_cmd="\"$hook\" auto >/dev/null 2>&1"
for d in "$HOME"/.claude "$HOME"/.claude-account*; do
	s="$d/settings.json"
	[ -f "$s" ] || continue
	jq --arg human "$human_cmd" --arg auto "$auto_cmd" '
		def replace(ev; cmd): .hooks[ev] = ((.hooks[ev] // []) | map(select(any(.hooks[]?; .command | test("claude-ping.sh")) | not))
			+ [{hooks: [{type: "command", command: cmd, async: true, timeout: 5}]}]);
		replace("UserPromptSubmit"; $human) | replace("PostToolUse"; $auto)' "$s" > "$s.tmp" && mv "$s.tmp" "$s"
	echo "    $s"
done

say "installing OpenCode focus-helper plugin"
odir="$HOME/.config/opencode/plugins"
mkdir -p "$odir"
cp scripts/opencode-focushelper.js "$odir/focushelper.js"
echo "    $odir/focushelper.js"

say "installing the login service"
# The plist may contain a token, so it is private from the start. An old plist is
# removed first: writing over it would keep its mode.
old_umask=$(umask)
umask 077
rm -f "$plist"
cat > "$plist" <<EOF
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
<key>Label</key><string>$label</string>
<key>ProgramArguments</key><array><string>$app/focushelper</string></array>
<key>WorkingDirectory</key><string>$app</string>
<key>EnvironmentVariables</key><dict><key>PATH</key><string>/opt/homebrew/bin:/usr/local/bin:/usr/bin:/bin:/usr/sbin:/sbin</string></dict>
<key>RunAtLoad</key><true/>
<key>KeepAlive</key><true/>
<key>ThrottleInterval</key><integer>10</integer>
<key>ProcessType</key><string>Interactive</string>
<key>StandardOutPath</key><string>$logs/stdout.log</string>
<key>StandardErrorPath</key><string>$logs/stdout.log</string>
</dict></plist>
EOF
plutil -lint "$plist" >/dev/null

# Carry FOCUSHELPER_* variables from focushelper.env and then the invoking shell
# (shell wins) into launchd, so a webhook URL/token can stay out of
# profiles.json. The chmod is a safeguard in case plutil changed the mode.
focushelper_ensure_env_file "$envfile"
focushelper_write_launchd_env "$envfile" "$plist"
chmod 600 "$plist"
umask "$old_umask"

launchctl bootstrap "gui/$uid" "$plist"

say "checking"
for _ in 1 2 3 4 5 6 7 8 9 10; do
	curl -sf -m 2 -o /dev/null localhost:8089/health && break
	sleep 1
done
curl -sf -m 2 -o /dev/null localhost:8089/health && echo "    focus-helper is running" || { echo "    focus-helper did not start, see $logs/stdout.log"; exit 1; }

cat <<EOF

Installed with a stable signature. Keep this binary path for launchd and TCC:
    $app/focushelper

One manual step in System Settings > Privacy & Security > Accessibility:
remove the old focushelper entry (-), add this exact binary (+), and enable it.
Do the same in Input Monitoring if macOS asks. Re-adding is only needed after
the signing identity changes, not after every rebuild.

Config already in $cfg is kept. To pick up the new repeat/passive/webhook
options from this checkout (back up first), copy profiles.json over $cfg/profiles.json.
EOF
