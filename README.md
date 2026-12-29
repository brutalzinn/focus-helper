# focus-helper

A Go daemon that watches how long you stay in hyperfocus and fires escalating alerts. See `AGENTS.md` for build,
configuration and architecture notes.

## RChat plugin (critical alerts)

focus-helper can connect to RChat as an agent plugin. `time_critical` alerts are then sent as `/wakeup` messages, and
confirming one on your device acknowledges the alert. The plugin is optional: without
`FOCUSHELPER_RCHAT_OAUTH_CLIENT_ID` nothing starts.

`<plugin host>` below is the public HTTPS host name that reaches the plugin listener.

1. An RChat admin creates the OAuth client:

   ```sh
   php artisan passport:client --name="Focus Helper" --redirect_uri=https://<plugin host>/oauth/callback
   ```

   The client name sets the agent, `focushelper@<company>`.
2. Put the `FOCUSHELPER_RCHAT_*` values in `~/Library/Application Support/focushelper/focushelper.env`, one `KEY=VALUE`
   per line, `chmod 600`. `make install-macos` creates a commented template on first run and never overwrites the file.
   Then run `make install-macos` or a commandme `update` to load it into the service. `FOCUSHELPER_*` variables in the
   shell override the file for that install. Never commit the client secret.

   | Variable | Value |
   |---|---|
   | `FOCUSHELPER_RCHAT_DOMAIN` | RChat login domain, e.g. `chatme.rchat.tech` |
   | `FOCUSHELPER_RCHAT_OAUTH_CLIENT_ID` | client id from step 1 |
   | `FOCUSHELPER_RCHAT_OAUTH_CLIENT_SECRET` | client secret from step 1 |
   | `FOCUSHELPER_RCHAT_OAUTH_REDIRECT_URI` | `https://<plugin host>/oauth/callback` |
   | `FOCUSHELPER_RCHAT_WEBHOOK_URL` | `https://<plugin host>/webhook` |
   | `FOCUSHELPER_RCHAT_PLUGIN_ADDR` | listen address, default `127.0.0.1:9600` |
   | `FOCUSHELPER_RCHAT_ENABLED` | `true` turns on the `RCHAT_WAKEUP` action (default `false`) |
   | `FOCUSHELPER_RCHAT_CHANNEL` | external id of the alert channel, used with `FOCUSHELPER_RCHAT_SOURCE`; required unless `FOCUSHELPER_RCHAT_CONVERSATION` is set |
   | `FOCUSHELPER_RCHAT_CONVERSATION` | external id of an existing conversation to post to, instead of channel + source; wins when both are set |
   | `FOCUSHELPER_RCHAT_TARGET` | agent category or user to wake (required) |
   | `FOCUSHELPER_RCHAT_SOURCE` | conversation source name, default `focus-helper` |
   | `FOCUSHELPER_RCHAT_TIMEOUT` | send timeout, default `5s` |

   `FOCUSHELPER_RCHAT_URL` and `FOCUSHELPER_RCHAT_TOKEN` are no longer used: the URL and token come from the connection.
3. Open `https://<plugin host>/connect` as a company integrations manager. The connection, including the agent token, is
   saved as `focushelper/rchat-connection.json` in the user config directory, readable only by you (`0600`).
4. Add the agent to the alert channel.
5. `RCHAT_WAKEUP` alerts are now sent by "Focus Helper". Confirming one on the device within an hour acknowledges the
   alert.
6. To disconnect, use Settings → Plugins → Disconnect in RChat, or run this on the focus-helper machine:

   ```sh
   curl -X POST http://127.0.0.1:9600/disconnect
   ```

   `/disconnect` only accepts loopback requests that did not pass through a proxy, so
   `https://<plugin host>/disconnect` answers 403.
7. Nginx Proxy Manager: add a proxy host for `<plugin host>`:
   - scheme `http`, forward host/IP = the machine running focus-helper, port `9600`;
   - SSL tab: request a Let's Encrypt certificate and enable Force SSL;
   - if NPM runs in Docker or on another machine, set `FOCUSHELPER_RCHAT_PLUGIN_ADDR=0.0.0.0:9600` and forward to the
     focus-helper machine's LAN IP.

### Sending any RChat message: `request`

An `RCHAT_WAKEUP` action can carry a `request` object: the exact body of RChat's `POST /api/custom/messages` (see its
Swagger page for every field). It replaces `channel_id`, `source_name`, `conversation_id`, `target`, `text` and
`metadata` of the action, which are then ignored. focus-helper only:

- expands `%vars%` (`%level%`, `%subject%`, `%activity_duration%`, ...) in every string value, at any depth;
- puts `/wakeup ` before `content`, unless it already starts with `/`.

Wake one agent category in an existing conversation:

```json
{
  "type": "RCHAT_WAKEUP",
  "request": {
    "conversation_id": "837d321e-179f-47d7-b4c4-c626de77aaa7",
    "content": "/wakeup %username% is in hyperfocus for %activity_duration%. Take a break now. @Paciente"
  }
}
```

Wake every agent, posting into each open conversation tagged `urgent`:

```json
{
  "type": "RCHAT_WAKEUP",
  "request": {
    "tags": ["urgent"],
    "content": "Hyperfocus alert (%level%): %subject%",
    "notify": { "roles": ["agent"] },
    "metadata": { "source": "focus-helper", "level": "%level%" }
  }
}
```

A confirmation from any of the conversations the message reached acknowledges the alert. Without `request` the action
works as described above.
