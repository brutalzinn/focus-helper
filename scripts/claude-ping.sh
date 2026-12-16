#!/bin/sh
# Claude Code hook: report human prompts and automatic agent activity to
# focus-helper. UserPromptSubmit = human interaction; PostToolUse and other
# automatic hook events = passive (does not keep the human session alive).
# Prints nothing (no tokens). Every hook and outcome is logged to hook.log.
# Detach stdout/stderr so hook output can never be injected into model context.
exec >/dev/null 2>&1
port=8089
input=$(cat 2>/dev/null || true)
dir=$(printf '%s' "$input" | jq -r '.cwd // empty' 2>/dev/null)
event=$(printf '%s' "$input" | jq -r '.hook_event_name // empty' 2>/dev/null)

mode=${1:-}
passive=false
tier=human
case "$mode" in
	human|prompt|userpromptsubmit) passive=false ;;
	auto|passive|tool|tool-use|posttooluse) passive=true ;;
	*)
		case "$event" in
			""|UserPromptSubmit) passive=false ;;
			*) passive=true ;;
		esac
		;;
esac
if [ "$passive" = true ]; then tier=passive; fi
[ -n "$event" ] || event=${mode:-hook}

subject="Claude: $(basename "${dir:-$PWD}")"
body=$(jq -nc --arg s "$subject" --argjson passive "$passive" \
	'{jsonrpc:"2.0",id:1,method:"ping",params:{subject:$s,passive:$passive}}')

logs="$HOME/Library/Logs/focushelper"
hook_log="${FOCUSHELPER_HOOK_LOG:-$logs/hook.log}"
write_event() {
	decision=$1
	reason=$2
	mkdir -p "$(dirname "$hook_log")" 2>/dev/null
	jq -nc --arg ts "$(date -u '+%Y-%m-%dT%H:%M:%SZ')" \
		--arg tier "$tier" --arg decision "$decision" --arg reason "$reason" \
		--arg source "claude" --arg event "$event" --arg subject "$subject" \
		'{timestamp:$ts,tier:$tier,decision:$decision,reason:$reason,source:$source,event:$event,subject:$subject}' \
		>> "$hook_log" 2>/dev/null || true
}

# A reinstall/restart takes a second or two; retry briefly before calling it a failure.
# Attempts at 0s, 0.5s, 1.5s and 3s stay inside the hook's 5s timeout when the
# port is merely closed (connection refused is immediate).
attempts=4
n=0
while [ "$n" -lt "$attempts" ]; do
	if curl -sf -m 1 -o /dev/null "localhost:$port/mcp" -d "$body" 2>/dev/null; then
		write_event "ping_sent" "$event"
		exit 0
	fi
	n=$((n + 1))
	[ "$n" -ge "$attempts" ] && break
	case $n in
	1) sleep 0.5 ;;
	2) sleep 1 ;;
	*) sleep 1.5 ;;
	esac
done

reason="not answering on localhost:$port"
if ! curl -sf -m 1 -o /dev/null "localhost:$port/health" 2>/dev/null; then
	reason="not answering on localhost:$port (focus-helper is not running)"
fi
write_event "ping_failed" "$reason"
exit 0
