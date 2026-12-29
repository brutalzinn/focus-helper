#!/bin/sh
# Runs and supervises Magi as a focus-helper plugin: three brains + gateway,
# configured to expose focus-helper's MCP tools through focushelper-mcp.
# If any Magi process exits, the whole stack is stopped and restarted by
# focus-helper's plugin supervisor. Brains call the OpenAI-compatible endpoint in
# magi.yaml; Ollama is started only when that endpoint is local Ollama.
# Optional secrets (e.g. OPENCODE_GO_API_KEY) are loaded from magi.env next to
# magi.yaml, or from $FOCUSHELPER_MAGI_ENV.
#
# Optional Magi checkout directory: $1 or FOCUSHELPER_MAGI_DIR. Otherwise it
# uses the magi submodule next to this script / the installed app copy.
set -eu

here=$(cd "$(dirname "$0")" && pwd)
requested=${1:-${FOCUSHELPER_MAGI_DIR:-}}

if [ -n "$requested" ]; then
	root=$(cd "$requested" && pwd)
elif [ -x "$here/magi/bin/gateway" ]; then
	root=$here
elif [ -x "$here/../magi/bin/gateway" ]; then
	root=$(cd "$here/.." && pwd)
else
	echo "magi plugin: missing magi binaries (run: make plugins; or set FOCUSHELPER_MAGI_DIR)" >&2
	exit 1
fi

if [ -x "$root/magi/bin/gateway" ]; then
	bindir="$root/magi/bin"
elif [ -x "$root/bin/gateway" ]; then
	bindir="$root/bin"
else
	echo "magi plugin: missing bin/gateway in $root (run: make build there)" >&2
	exit 1
fi

config="$root/magi.yaml"
[ -f "$config" ] || { echo "magi plugin: missing $config" >&2; exit 1; }
static="$root/magi/gateway/static"
[ -d "$static" ] || static="$root/gateway/static"
[ -d "$static" ] || { echo "magi plugin: missing gateway/static in $root" >&2; exit 1; }

# Secrets for api_key_env (never committed): KEY=value lines.
envfile="${FOCUSHELPER_MAGI_ENV:-$root/magi.env}"
if [ -f "$envfile" ]; then
	set -a
	. "$envfile"
	set +a
fi

# Ollama is only required when magi.yaml points a brain at local Ollama.
uses_ollama() { grep -Eq 'base_url:[[:space:]]*"?http://(localhost|127\.0\.0\.1):11434' "$config"; }

# Wait for an already-running Magi gateway (e.g. its own watchdog) to stop
# before taking the ports, instead of failing in a restart loop.
port=50111
listening() { lsof -iTCP:"$port" -sTCP:LISTEN -n -P >/dev/null 2>&1; }
if listening; then
	echo "magi plugin: gateway already listening on :$port; waiting"
	while listening; do sleep 5; done
fi

ollama_url="${OLLAMA_URL:-http://localhost:11434}"
ollama_ready() { curl -s -m 2 "$ollama_url/api/tags" >/dev/null 2>&1; }
ensure_ollama() {
	ollama_ready && return 0
	echo "magi plugin: Ollama unreachable at $ollama_url; starting it"
	if command -v brew >/dev/null 2>&1; then
		brew services start ollama >/dev/null 2>&1 || true
	fi
	if ! ollama_ready && command -v ollama >/dev/null 2>&1; then
		(nohup ollama serve >>/tmp/magi-ollama.log 2>&1 &) || true
	fi
	for _ in $(seq 1 30); do
		ollama_ready && return 0
		sleep 0.5
	done
	echo "magi plugin: Ollama still unreachable at $ollama_url" >&2
	return 1
}
if uses_ollama; then
	ensure_ollama || exit 1
fi

# Magi's magi.yaml launches the MCP bridge by name.
export PATH="$root:$here:$PATH"
export MAGI_CONFIG="$config"
export MAGI_STATIC="$static"
cd "$root"

pids=""
cleanup() {
	trap - INT TERM EXIT
	for p in $pids; do kill "$p" 2>/dev/null || true; done
	wait 2>/dev/null || true
}
on_signal() {
	cleanup
	exit 0
}
trap cleanup EXIT
trap on_signal INT TERM

"$bindir/melchior" & pids="$pids $!"
"$bindir/balthasar" & pids="$pids $!"
"$bindir/casper" & pids="$pids $!"
sleep 1
"$bindir/gateway" & pids="$pids $!"

# Keep the whole stack alive: if any process dies, exit so focus-helper's
# supervisor restarts the plugin after its short restart delay.
while :; do
	for p in $pids; do
		if ! kill -0 "$p" 2>/dev/null; then
			echo "magi plugin: process $p exited; restarting the Magi stack" >&2
			cleanup
			exit 1
		fi
	done
	if uses_ollama && ! ollama_ready; then
		echo "magi plugin: Ollama became unreachable; restarting the Magi stack" >&2
		cleanup
		exit 1
	fi
	sleep 2
done
