# FOCUSHELPER_* environment for the LaunchAgent. Sourced by install-macos.sh and
# test-install-env.sh; it only defines functions.

# Prints the initial env file: comments only, no live values.
focushelper_env_template() {
	cat <<'TEMPLATE'
# Loaded by scripts/install-macos.sh into the LaunchAgent on every install; FOCUSHELPER_* keys only, one KEY=VALUE per line.
#
# RChat plugin (see README.md):
# FOCUSHELPER_RCHAT_DOMAIN=chatme.rchat.tech
# FOCUSHELPER_RCHAT_OAUTH_CLIENT_ID=<client id>
# FOCUSHELPER_RCHAT_OAUTH_CLIENT_SECRET=<client secret>
# FOCUSHELPER_RCHAT_OAUTH_REDIRECT_URI=https://<plugin host>/oauth/callback
# FOCUSHELPER_RCHAT_WEBHOOK_URL=https://<plugin host>/webhook
# FOCUSHELPER_RCHAT_PLUGIN_ADDR=127.0.0.1:9600
TEMPLATE
}

# focushelper_ensure_env_file <envfile>: creates it (0600) from the template if
# missing. An existing file, or a symlink, is never touched.
focushelper_ensure_env_file() {
	if [ -e "$1" ] || [ -L "$1" ]; then
		return 0
	fi
	(umask 077 && focushelper_env_template > "$1") && chmod 600 "$1"
}

# focushelper_launchd_env <envfile>: prints the KEY=VALUE lines, the file's first
# and then the shell's. A later line wins. Values are single-line. One matching
# pair of double or single quotes around a file value is stripped.
focushelper_launchd_env() {
	if [ -f "$1" ]; then
		sed '/^FOCUSHELPER_[A-Za-z0-9_]*=/!d
			s/^\([A-Za-z0-9_]*\)="\(.*\)"$/\1=\2/
			t
			s/^\([A-Za-z0-9_]*\)='\''\(.*\)'\''$/\1=\2/
		' "$1"
	fi
	env | sed -n '/^FOCUSHELPER_[A-Za-z0-9_]*=/p'
}

# focushelper_set_plist_env <plist> <key> <value>
focushelper_set_plist_env() {
	if plutil -replace "EnvironmentVariables.$2" -string "$3" "$1" 2>/dev/null; then
		return
	fi
	plutil -insert "EnvironmentVariables.$2" -string "$3" "$1"
}

# focushelper_write_launchd_env <envfile> <plist>
focushelper_write_launchd_env() {
	focushelper_launchd_env "$1" | while IFS= read -r line || [ -n "$line" ]; do
		focushelper_set_plist_env "$2" "${line%%=*}" "${line#*=}" || exit 1
	done
}
