#!/bin/sh
# Tests scripts/launchd-env.sh with a fake plutil, so it runs without macOS.
# Usage: sh scripts/test-install-env.sh
set -u

repo=$(cd "$(dirname "$0")/.." && pwd)
lib="$repo/scripts/launchd-env.sh"
[ -f "$lib" ] || { echo "FAIL $lib is missing"; exit 1; }
. "$lib"

tmp=$(mktemp -d) || exit 1
trap 'rm -rf "$tmp"' EXIT
trap 'exit 1' HUP INT TERM

# The caller's own settings must not leak into the cases.
for name in $(env | sed -n 's/^\(FOCUSHELPER_[A-Za-z0-9_]*\)=.*/\1/p'); do
	unset "$name"
done

envfile="$tmp/focushelper.env"
plist="$tmp/test.plist"
written="$plist.written"
failed=0

# Records every write as KEY=VALUE. Like a strict plutil, -replace fails for a
# key that is not there yet, so the -insert fallback is covered too.
plutil() {
	key=${2#EnvironmentVariables.}
	if [ "$#" -ne 5 ] || [ "$key" = "$2" ] || [ "$3" != -string ]; then
		echo "unexpected plutil call: $*" >&2
		return 1
	fi
	case $1 in
	-replace) grep -q "^$key=" "$5.written" || return 1 ;;
	-insert) ! grep -q "^$key=" "$5.written" || return 1 ;;
	*) return 1 ;;
	esac
	printf '%s=%s\n' "$key" "$4" >> "$5.written"
}

# check <description> <command...>
check() {
	desc=$1
	shift
	if "$@"; then
		echo "PASS $desc"
	else
		echo "FAIL $desc"
		failed=1
	fi
}

reset() {
	rm -f "$envfile"
	: > "$written"
}

# last <KEY>: the value the plist ends up with
last() { sed -n "s/^$1=//p" "$written" | tail -n 1; }
last_is() { [ "$(last "$1")" = "$2" ]; }
not_written() { ! grep -q "^$1=" "$written"; }
mode_is_600() { [ "$(ls -l "$1" | cut -c1-10)" = "-rw-------" ]; }
comments_only() { ! grep -Eqv '^(#.*)?$' "$1"; }

# a) a missing env file is created from the commented template
reset
(umask 022 && focushelper_ensure_env_file "$envfile")
check "a: template is created" test -s "$envfile"
check "a: template mode is 600" mode_is_600 "$envfile"
for key in DOMAIN OAUTH_CLIENT_ID OAUTH_CLIENT_SECRET OAUTH_REDIRECT_URI WEBHOOK_URL PLUGIN_ADDR; do
	check "a: template lists FOCUSHELPER_RCHAT_$key" grep -q "^# *FOCUSHELPER_RCHAT_$key=" "$envfile"
done
check "a: template has no live line" comments_only "$envfile"

# b) an existing env file is never overwritten
reset
printf 'FOCUSHELPER_RCHAT_DOMAIN=mine\n\n# note\nno trailing newline' > "$envfile"
cp "$envfile" "$tmp/before"
focushelper_ensure_env_file "$envfile"
check "b: existing file is unchanged" cmp -s "$tmp/before" "$envfile"

# c) file keys reach the plist, and only FOCUSHELPER_* ones
reset
cat > "$envfile" <<'ENV'
# a comment
FOCUSHELPER_RCHAT_DOMAIN=chatme.rchat.tech

PATH=/usr/bin
FOCUSHELPER_RCHAT_PLUGIN_ADDR=0.0.0.0:9600
FOCUSHELPER_RCHAT_OAUTH_CLIENT_SECRET="s3cr3t"
ENV
focushelper_write_launchd_env "$envfile" "$plist"
check "c: domain is written" last_is FOCUSHELPER_RCHAT_DOMAIN chatme.rchat.tech
check "c: plugin addr is written" last_is FOCUSHELPER_RCHAT_PLUGIN_ADDR 0.0.0.0:9600
check "c: quotes are stripped" last_is FOCUSHELPER_RCHAT_OAUTH_CLIENT_SECRET s3cr3t
check "c: PATH is not written" not_written PATH
check "c: nothing else is written" test "$(grep -c '' "$written")" -eq 3

# d) the shell overrides the file, and shell-only keys are kept
reset
echo 'FOCUSHELPER_RCHAT_DOMAIN=from-file' > "$envfile"
(
	export FOCUSHELPER_RCHAT_DOMAIN=from-shell FOCUSHELPER_SHELL_ONLY='a b=c\d'
	focushelper_write_launchd_env "$envfile" "$plist"
)
check "d: shell wins over the file" last_is FOCUSHELPER_RCHAT_DOMAIN from-shell
check "d: shell-only key is written as is" last_is FOCUSHELPER_SHELL_ONLY 'a b=c\d'

# e) the last duplicate in the file wins
reset
printf 'FOCUSHELPER_RCHAT_DOMAIN=first\nFOCUSHELPER_RCHAT_DOMAIN=second' > "$envfile"
focushelper_write_launchd_env "$envfile" "$plist"
check "e: last duplicate wins" last_is FOCUSHELPER_RCHAT_DOMAIN second

exit "$failed"
