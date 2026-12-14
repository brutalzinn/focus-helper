.PHONY: build build-debug run test test-coverage install clean submodules goboeing goyoutube plugins help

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
	@echo "✅ Binary ready"

build-debug:
	$(GOCMD) build -gcflags="all=-N -l" -o $(BINARY_NAME)-debug ./src/cmd/focus-helper

run:
	$(GOCMD) run ./src/cmd/focus-helper -debug

plugins: goboeing goyoutube

# Build the goyoutube audio plugin (needs yt-dlp + ffmpeg at runtime)
goyoutube:
	@$(MAKE) -C goyoutube build

# Build the goboeing voice plugin (needs its models, see goboeing/README.md)
goboeing:
	@$(MAKE) -C goboeing build

test:
	$(GOCMD) test ./src/...

test-coverage:
	$(GOCMD) test ./src/... -coverprofile=coverage.out
	$(GOCMD) tool cover -html=coverage.out -o coverage.html

install: build
	@sudo install -m 755 $(BINARY_NAME) /usr/local/bin/$(BINARY_NAME)
	@mkdir -p "$(CONFIG_DIR)/assets"
	@cp -n profiles.json profiles.debug.json "$(CONFIG_DIR)/" 2>/dev/null || true
	@echo "✅ Installed. Put alert sounds in $(CONFIG_DIR)/assets"

clean:
	@rm -f $(BINARY_NAME) $(BINARY_NAME)-debug coverage.out coverage.html

help:
	@echo "make submodules  - fetch goboeing and goyoutube"
	@echo "make build       - build focushelper"
	@echo "make plugins     - build goboeing (voice) and goyoutube (YouTube audio)"
	@echo "make run         - run in debug mode"
	@echo "make test        - run tests"
	@echo "make install     - install binary and config"
	@echo "make clean       - remove build output"
