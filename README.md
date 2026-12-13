# focus-helper

A small desktop helper that watches how long you stay focused in your apps and,
when you pass a threshold, warns you with a Boeing-style cockpit voice.

- **Activity monitor**: robotgo reads the active window every `activity_check_rate`.
- **Alert levels**: Boeing crew alert levels (advisory / caution / warning / time_critical), each with a list of actions
  (`SPEAK_VOICE`, `SOUND`, `POPUP`, `YOUTUBE_AUDIO`, `WEBHOOK`, `STOP`).
- **Voice**: [goboeing](https://github.com/brutalzinn/goboeing) (git submodule), a gRPC
  TTS plugin with offline voice cloning and a cockpit-speaker filter.
- **YouTube audio**: [goyoutube](https://github.com/brutalzinn/goyoutube) (git submodule), a gRPC
  plugin that fetches and caches YouTube audio with yt-dlp for `YOUTUBE_AUDIO` actions.
- **MCP control server** on port 8089 (JSON-RPC) to trigger alerts and read state.

## Requirements (Debian/Ubuntu/WSL)

```sh
sudo apt install -y golang pkg-config libx11-dev libxtst-dev libgtk-3-dev \
  sox libsox-fmt-mp3 pulseaudio-utils
# for goyoutube (YOUTUBE_AUDIO actions)
sudo apt install -y ffmpeg yt-dlp
```

On WSL also install `libasound2-plugins libsox-fmt-pulse` so sound reaches WSLg.

## Build

```sh
make submodules     # fetch goboeing and goyoutube
make plugins        # build both plugins (see goboeing/README.md for its voice models)
make build          # build ./focushelper
make install        # copies binary + langs + profiles.json to ~/.config/focushelper
```

Put your alert sounds (e.g. `stall.mp3`, `airplane_communication_start.mp3`) in
`~/.config/focushelper/assets/`.

## Run

```sh
goboeing/bin/goboeing -models goboeing/models &   # voice plugin on 127.0.0.1:50051
goyoutube/bin/goyoutube &                          # YouTube plugin on 127.0.0.1:50052
./focushelper                                      # -profile default -debug
```

`FOCUSHELPER_GOBOEING_ADDR` and `FOCUSHELPER_GOYOUTUBE_ADDR` change the plugin addresses.

## Trigger alerts

```sh
# list levels
curl -s localhost:8089/mcp -d '{"jsonrpc":"2.0","id":1,"method":"get_alert_levels"}'
# fire level 3 (time_critical)
curl -s localhost:8089/mcp -d '{"jsonrpc":"2.0","id":1,"method":"trigger_alert","params":{"level_index":3}}'
```

Other methods: `trigger_hyperfocus`, `get_app_status`, `get_hyperfocus_status`,
`start_session`, `end_session`, `get_session_history`, `get_statistics`, `ping`.

## Configure

Edit `~/.config/focushelper/profiles.json`. Any value can use `${ENV_VAR:default}`.
The format is described by [`profiles.schema.json`](profiles.schema.json) (JSON Schema 2020-12); point your editor at it for completion and validation.
Everything is English only.
Alert texts are spoken as written; `%username%`, `%time%`, `%date%`, `%level%` and `%activity_duration%` are replaced.
