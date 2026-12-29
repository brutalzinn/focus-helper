// Package plugin makes focus-helper an RChat agent plugin (the Go port of
// RChat's example/plugins/atlas): OAuth connect, plugin webhook, JWT checks,
// back-channel logout and disconnect. See RChat docs/plugins.md.
package plugin

// Manifest is served at /.well-known/rchat-plugin.json (public, always).
var Manifest = map[string]any{
	"kinds":                  []string{"agent"},
	"connect_uri":            "/connect",
	"backchannel_logout_uri": "/api/auth/backchannel-logout",
	"events":                 []string{"wakeup.confirmed", "plugin.disconnected"},
	"description":            "Focus Helper: hyperfocus alerts. Sends /wakeup for critical alerts; your confirmation acknowledges them.",
}

// WebhookEvents are the events focus-helper subscribes its webhook to.
var WebhookEvents = []string{"wakeup.confirmed", "plugin.disconnected"}
