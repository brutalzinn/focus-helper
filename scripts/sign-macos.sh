#!/bin/sh
# Sign the installed focus-helper binaries with a stable local Keychain
# identity. A stable identity keeps macOS TCC (Accessibility / Input
# Monitoring) associated with the same app across rebuilds.
#
#   scripts/sign-macos.sh [app-dir]
#
# Override the identity with FOCUSHELPER_SIGN_IDENTITY="focushelper local".
# Set FOCUSHELPER_ALLOW_ADHOC=1 only for machines without a signing identity
# (TCC will ask again after every rebuild).
set -eu

app=${1:-"$HOME/Library/Application Support/focushelper/app"}
identity=${FOCUSHELPER_SIGN_IDENTITY:-}

if [ ! -d "$app" ]; then
	echo "sign-macos: app folder not found: $app" >&2
	exit 1
fi

if [ -z "$identity" ]; then
	identities=$(security find-identity -v -p codesigning 2>/dev/null || true)
	# Prefer a project-specific identity, then the local dev identity already
	# installed on this Mac, then the first valid one.
	identity=$(printf '%s\n' "$identities" | sed -n 's/.*"\(focushelper[^"]*\)".*/\1/p' | head -1)
	[ -n "$identity" ] || identity=$(printf '%s\n' "$identities" | sed -n 's/.*"\(qa-runner dev\)".*/\1/p' | head -1)
	[ -n "$identity" ] || identity=$(printf '%s\n' "$identities" | sed -n 's/.*"\([^"]*\)".*/\1/p' | head -1)
fi

if [ -z "$identity" ]; then
	if [ "${FOCUSHELPER_ALLOW_ADHOC:-0}" = "1" ]; then
		identity="-"
		echo "sign-macos: no identity found, using ad-hoc (TCC will re-prompt)" >&2
	else
		cat >&2 <<'EOF'
sign-macos: no valid codesigning identity found.
Create one in Keychain Access (Certificate Assistant > Create a Certificate,
type "Code Signing", self-signed), or set:
    export FOCUSHELPER_SIGN_IDENTITY="your identity name"
For a throwaway ad-hoc signature only:
    FOCUSHELPER_ALLOW_ADHOC=1 scripts/sign-macos.sh
EOF
		exit 1
	fi
fi

echo "==> signing with identity: $identity"
echo "    path: $app"

sign() {
	file=$1
	identifier=$2
	[ -f "$file" ] || return 0
	chmod u+w "$file" 2>/dev/null || true
	codesign --force --sign "$identity" --identifier "$identifier" --timestamp=none "$file"
	codesign --verify --strict "$file"
}

sign "$app/focushelper" "com.focushelper.app"
sign "$app/focushelper-mcp" "com.focushelper.mcp"
sign "$app/goboeing" "com.focushelper.goboeing"
sign "$app/goyoutube" "com.focushelper.goyoutube"
for m in melchior balthasar casper gateway; do
	sign "$app/magi/bin/$m" "com.focushelper.magi.$m"
done
for lib in "$app"/*.dylib; do
	[ -f "$lib" ] || continue
	sign "$lib" "com.focushelper.lib.$(basename "$lib" .dylib | tr '.-' '__')"
done

echo "==> signature of the binary launchd runs"
codesign -dv --verbose=2 "$app/focushelper" 2>&1 | sed -n 's/^\(Identifier\|Authority\|Signature\|TeamIdentifier\)=/    \1=/p'
echo "==> signed"
