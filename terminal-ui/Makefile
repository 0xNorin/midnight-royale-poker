# Public build and verification targets for Midnight Royale. See docs/TESTING.md.
export PATH := $(PATH):$(HOME)/go/bin:/usr/local/go/bin
VERSION := $(shell tr -d '\r\n' < VERSION)
COMMIT := $(shell git rev-parse --short HEAD 2>/dev/null || echo source)
BUILT := $(shell date -u +%Y%m%dT%H%M%SZ)
LDFLAGS := -s -w -X main.buildCommit=$(COMMIT) -X main.buildTime=$(BUILT) -X midnight-royale/internal/buildinfo.Version=$(VERSION) -X midnight-royale/internal/buildinfo.Commit=$(COMMIT) -X midnight-royale/internal/buildinfo.Built=$(BUILT)
BIN := bin/midnight-royale
SSH_BIN := bin/mrssh

SSH_LISTEN ?= 127.0.0.1:22222
SSH_AUDIO_LISTEN ?= 127.0.0.1:22223
SSH_HOST_KEY ?= .mrssh/id_ed25519
SOUND_PACK_DIR ?= bin/sound-pack
AMBIENCE_DIR ?=

.PHONY: check lint test portable build ssh-build build-all sound-pack ssh-local ssh-local-audio parity wire bench race cross

check: lint test portable validate

lint:
	@files="$$(gofmt -l .)"; [ -z "$$files" ] || { echo "run gofmt -w on:"; echo "$$files"; exit 1; }
	go vet ./...

test:
	go test -count=1 ./...

# Verify embedded artwork unpacks identically when FMA instructions are enabled.
portable:
	GOAMD64=v3 go test -count=1 ./internal/art ./internal/poseanim ./internal/ui -run 'Pack|Golden'

build:
	@mkdir -p $(dir $(BIN))
	CGO_ENABLED=0 go build -trimpath -ldflags "$(LDFLAGS)" -o $(BIN) .

ssh-build:
	@mkdir -p $(dir $(SSH_BIN))
	CGO_ENABLED=0 go build -trimpath -ldflags "$(LDFLAGS)" -o $(SSH_BIN) ./cmd/mrssh

build-all: build ssh-build

validate: build-all
	$(BIN) --validate-assets
	$(SSH_BIN) -validate-assets

sound-pack:
	go run ./cmd/packsound -src assets/sound $(if $(AMBIENCE_DIR),-ambience-dir "$(AMBIENCE_DIR)") -out $(SOUND_PACK_DIR) -version $(VERSION)

ssh-local: ssh-build
	@echo "Starting Midnight Royale SSH on $(SSH_LISTEN) (Ctrl+C to stop)"
	@echo "Connect: ssh -p $$(echo $(SSH_LISTEN) | awk -F: '{print $$NF}') 127.0.0.1"
	$(SSH_BIN) -listen $(SSH_LISTEN) -host-key $(SSH_HOST_KEY)

ssh-local-audio: ssh-build sound-pack
	@echo "Starting Midnight Royale SSH on $(SSH_LISTEN) with optional local audio on http://$(SSH_AUDIO_LISTEN)/ (Ctrl+C to stop)"
	@echo "Connect: ssh -p $$(echo $(SSH_LISTEN) | awk -F: '{print $$NF}') 127.0.0.1"
	$(SSH_BIN) -listen $(SSH_LISTEN) -host-key $(SSH_HOST_KEY) -audio-listen $(SSH_AUDIO_LISTEN) -sound-pack-dir $(SOUND_PACK_DIR)

# Verify desktop and mrssh share one verified codebase with strict dependency separation.
parity: build-all
	$(BIN) --validate-assets >/dev/null
	$(SSH_BIN) -validate-assets >/dev/null
	@desk_deps="$$(go list -deps .)"; \
	for bad in charm.land/wish charm.land/ssh midnight-royale/internal/sshserver midnight-royale/internal/profile/sqlite midnight-royale/internal/profileapi modernc.org/sqlite; do \
		if printf '%s\n' "$$desk_deps" | grep -qF "$$bad"; then \
			echo "FAIL: desktop binary depends on $$bad" >&2; exit 1; \
		fi; \
	done
	@ssh_deps="$$(go list -deps ./cmd/mrssh)"; \
	for bad in midnight-royale/internal/audio midnight-royale/assets/sound ebitengine/oto oggvorbis purego; do \
		if printf '%s\n' "$$ssh_deps" | grep -qF "$$bad"; then \
			echo "FAIL: mrssh binary depends on $$bad" >&2; exit 1; \
		fi; \
	done
	@desk_info="$$($(BIN) --build-info)"; \
	ssh_info="$$($(SSH_BIN) -build-info)"; \
	for key in version commit art_pack_sha256; do \
		dv="$$(printf '%s\n' "$$desk_info" | sed -n 's/^[[:space:]]*"'"$$key"'"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p')"; \
		sv="$$(printf '%s\n' "$$ssh_info" | sed -n 's/^[[:space:]]*"'"$$key"'"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p')"; \
		if [ -z "$$dv" ] || [ "$$dv" != "$$sv" ]; then \
			echo "FAIL: --build-info $$key mismatch: desktop=$$dv mrssh=$$sv" >&2; exit 1; \
		fi; \
	done
	go test -count=1 -v ./internal/sshserver -run '^TestParity'

wire:
	go test ./internal/ui -run 'TestWireBudget|TestAnimatedDrawerWire' -count=1 -v

bench:
	go test ./internal/ui ./internal/art -run '^$$' -bench . -benchmem

race:
	go test -race ./...

# Every release target (desktop + mrssh). Run `make -j5 cross` to build in parallel.
cross: cross-windows-amd64 cross-linux-amd64 cross-linux-arm64 cross-darwin-amd64 cross-darwin-arm64

cross-%:
	GOOS=$(word 1,$(subst -, ,$*)) GOARCH=$(word 2,$(subst -, ,$*)) CGO_ENABLED=0 go build -trimpath -ldflags "$(LDFLAGS)" -o /dev/null .
	GOOS=$(word 1,$(subst -, ,$*)) GOARCH=$(word 2,$(subst -, ,$*)) CGO_ENABLED=0 go build -trimpath -ldflags "$(LDFLAGS)" -o /dev/null ./cmd/mrssh
