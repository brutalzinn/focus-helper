.PHONY: install-macos sign-macos logs stop start build build-debug run test test-coverage install clean submodules goboeing goyoutube magi plugins help

BINARY_NAME=focushelper
ifeq ($(shell uname),Darwin)
CONFIG_DIR := $(HOME)/Library/Application Support/$(BINARY_NAME)
else
CONFIG_DIR := $(HOME)/.config/$(BINARY_NAME)
endif
GOCMD=go

.DEFAULT_GOAL := help

submodules:
	@git submodule update --init --recursive

build:
	$(GOCMD) build -ldflags="-w -s" -o $(BINARY_NAME) ./src/cmd/focus-helper
	$(GOCMD) build -ldflags="-w -s" -o $(BINARY_NAME)-mcp ./src/cmd/focushelper-mcp
	@echo "✅ Binary ready"

build-debug:
	$(GOCMD) build -gcflags="all=-N -l" -o $(BINARY_NAME)-debug ./src/cmd/focus-helper

run:
	$(GOCMD) run ./src/cmd/focus-helper -debug

plugins: goboeing goyoutube magi

# Build the goyoutube audio plugin (needs yt-dlp + ffmpeg at runtime)
goyoutube:
	@$(MAKE) -C goyoutube build

# Build the goboeing voice plugin (needs its models, see goboeing/README.md)
goboeing:
	@$(MAKE) -C goboeing build

# Build the magi decision plugin (three brains + gateway; any OpenAI-compatible endpoint, see magi.yaml)
magi:
	@$(MAKE) -C magi build

test:
	$(GOCMD) test ./src/...

test-coverage:
	$(GOCMD) test ./src/... -coverprofile=coverage.out
	$(GOCMD) tool cover -html=coverage.out -o coverage.html

install: build
	@sudo install -m 755 $(BINARY_NAME) /usr/local/bin/$(BINARY_NAME)
	@mkdir -p "$(CONFIG_DIR)/assets"
	@cp -n profiles.json profiles.debug.json "$(CONFIG_DIR)/" 2>/dev/null || true
	@mkdir -p "$(CONFIG_DIR)/assets/boeing" && cp -R goboeing/assets/boeing/. "$(CONFIG_DIR)/assets/boeing/" 2>/dev/null || true
	@echo "✅ Installed. Put alert sounds in $(CONFIG_DIR)/assets"

# Daily-use install on macOS: app, login service, Claude Code hooks (see scripts/install-macos.sh)
install-macos:
	@./scripts/install-macos.sh

# Re-sign the installed app with the local Keychain identity (keeps TCC grants)
sign-macos:
	@./scripts/sign-macos.sh

# Follow the macOS install's logs: app, launchd stdout (plugins), Claude hook failures
LOG_DIR := $(HOME)/Library/Logs/$(BINARY_NAME)
logs:
	@tail -n 50 -F "$(LOG_DIR)/focushelper.log" "$(LOG_DIR)/stdout.log" "$(LOG_DIR)/hook.log" 2>/dev/null

# Stop/start the macOS login service (unloading keeps KeepAlive from restarting it)
LAUNCH_AGENT := $(HOME)/Library/LaunchAgents/com.focushelper.app.plist
stop:
	@launchctl bootout gui/$$(id -u) "$(LAUNCH_AGENT)" 2>/dev/null || true
	@i=0; while pgrep -x $(BINARY_NAME) >/dev/null 2>&1 && [ $$i -lt 30 ]; do sleep 0.2; i=$$((i+1)); done
	@pkill -x $(BINARY_NAME) 2>/dev/null || true
	@pkill -x goboeing 2>/dev/null || true
	@pkill -x goyoutube 2>/dev/null || true
	@pkill -x focushelper-mcp 2>/dev/null || true
	@pkill -f 'magi-plugin.sh' 2>/dev/null || true
	@pkill -f 'magi/bin/melchior' 2>/dev/null || true
	@pkill -f 'magi/bin/balthasar' 2>/dev/null || true
	@pkill -f 'magi/bin/casper' 2>/dev/null || true
	@pkill -f 'magi/bin/gateway' 2>/dev/null || true
	@echo "focushelper and plugins stopped (runs again at next login, or: make start)"

start:
	@launchctl bootstrap gui/$$(id -u) "$(LAUNCH_AGENT)" 2>/dev/null || true
	@i=0; while ! curl -sf -m 2 -o /dev/null http://localhost:8089/health; do \
		i=$$((i+1)); \
		if [ $$i -ge 30 ]; then \
			echo "focushelper did not start; see $(LOG_DIR)/focushelper.log"; exit 1; \
		fi; \
		sleep 1; \
	done
	@echo "focushelper started (panel http://localhost:8000)"

clean:
	@rm -f $(BINARY_NAME) $(BINARY_NAME)-debug $(BINARY_NAME)-mcp coverage.out coverage.html

help:
	@echo "make submodules  - fetch goboeing, goyoutube and magi"
	@echo "make build       - build focushelper and the MCP bridge"
	@echo "make plugins     - build goboeing (voice), goyoutube (YouTube audio) and magi (decisions)"
	@echo "make run         - run in debug mode"
	@echo "make test        - run tests"
	@echo "make install     - install binary and config"
	@echo "make logs        - follow the macOS install's logs"
	@echo "make install-macos - install for daily use on macOS (login service, Claude hooks)"
	@echo "make sign-macos  - re-sign the installed app with the local Keychain identity"
	@echo "make stop        - stop the macOS login service and its plugins"
	@echo "make start       - start the macOS login service again"
	@echo "make clean       - remove build output"
