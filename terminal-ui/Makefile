# Everything a change needs: `make check`. See docs/TESTING.md.
export PATH := $(PATH):$(HOME)/go/bin:/usr/local/go/bin
VERSION := $(shell tr -d '\r\n' < VERSION)
COMMIT := $(shell git -C .. rev-parse --short HEAD 2>/dev/null || echo unknown)
BUILT := $(shell date -u +%Y%m%dT%H%M%SZ)
LDFLAGS := -s -w -X midnight-royale/internal/buildinfo.Version=$(VERSION) -X midnight-royale/internal/buildinfo.Commit=$(COMMIT) -X midnight-royale/internal/buildinfo.Built=$(BUILT)
BIN := bin/midnight-royale
SSH_BIN := bin/mrssh
AUDIO_HELPER_BIN := bin/mraudio

.PHONY: check lint test build ssh-build audio-helper-build build-all ssh-local ssh-local-audio sound-pack ssh-test ssh-load audio-test parity smoke perf bench wire cross portable art golden release-open

check: lint test portable smoke perf

lint:
	@files="$$(gofmt -l . | grep -Ev '^(test-artifacts|lab)/' || true)"; [ -z "$$files" ] || { echo "run gofmt -w on:"; echo "$$files"; exit 1; }
	go vet ./...

test:
	go test ./...

# The artwork must unpack to the same pixels on processors that fuse
# multiply and add, such as Apple Silicon. GOAMD64=v3 does so on a PC as well.
portable:
	GOAMD64=v3 go test ./internal/art ./internal/ui -run 'Pack|Golden'

build:
	CGO_ENABLED=0 go build -trimpath -ldflags "$(LDFLAGS)" -o $(BIN) .

ssh-build:
	CGO_ENABLED=0 go build -trimpath -ldflags "$(LDFLAGS)" -o $(SSH_BIN) ./cmd/mrssh

audio-helper-build:
	CGO_ENABLED=0 go build -trimpath -ldflags "$(LDFLAGS)" -o $(AUDIO_HELPER_BIN) ./cmd/mraudio

build-all: build ssh-build audio-helper-build

SSH_LISTEN ?= 127.0.0.1:22222
SSH_AUDIO_LISTEN ?= 127.0.0.1:22223
SSH_HOST_KEY ?= .mrssh/id_ed25519
SOUND_PACK_DIR ?= bin/sound-pack

sound-pack:
	go run ./cmd/packsound -src assets/sound -out $(SOUND_PACK_DIR) -version $(VERSION)

ssh-local: ssh-build
	@echo "Starting Midnight Royale SSH on $(SSH_LISTEN) (Ctrl+C to stop)"
	@echo "Connect: ssh -p $$(echo $(SSH_LISTEN) | awk -F: '{print $$NF}') 127.0.0.1"
	$(SSH_BIN) -listen $(SSH_LISTEN) -host-key $(SSH_HOST_KEY)

ssh-local-audio: ssh-build sound-pack
	@echo "Starting Midnight Royale SSH on $(SSH_LISTEN) with optional local audio on http://$(SSH_AUDIO_LISTEN)/ (Ctrl+C to stop)"
	@echo "Connect: ssh -p $$(echo $(SSH_LISTEN) | awk -F: '{print $$NF}') 127.0.0.1"
	$(SSH_BIN) -listen $(SSH_LISTEN) -host-key $(SSH_HOST_KEY) -audio-listen $(SSH_AUDIO_LISTEN) -sound-pack-dir $(SOUND_PACK_DIR)

audio-test: ssh-build audio-helper-build sound-pack
	go test -count=1 -v ./internal/sshaudio ./cmd/mraudio
	python3 scripts/audio_browser_test.py $(SSH_BIN) $(SOUND_PACK_DIR) $(AUDIO_HELPER_BIN)

ssh-test: ssh-build
	go test -count=1 -v ./internal/sshserver -run 'TestTrueColor|TestSecurity|TestMenuAndRealSSH|TestHealthcheck|TestConfig'
	python3 scripts/ssh_test.py $(SSH_BIN)

SESSIONS ?= 32
ssh-load: ssh-build
	MR_SSH_LOAD=1 MR_SSH_SESSIONS=$(SESSIONS) MR_SSH_DURATION=$(DURATION) go test ./internal/sshserver -count=1 -timeout=0 -run '^TestSSH(Load|ProfileLoad)$$' -v

parity:
	python3 scripts/parity_check.py

smoke: build
	bash scripts/smoke_startup.sh $(BIN)
	$(BIN) --validate-assets

# Size, start time and memory against the budgets. Linux only.
# Compare with another build: make perf OLD=path/to/binary
perf: build
	python3 scripts/perf.py $(BIN) $(OLD)

# Time and allocations per screen.
bench:
	go test ./internal/ui ./internal/art -run '^$$' -bench . -benchmem

# Bytes sent to the terminal per step, which is what a player on SSH waits for.
wire:
	go test ./internal/ui -run 'TestWireBudget|TestAnimatedDrawerWire' -count=1 -v

# Every platform the release is built for. `make -j5 cross` builds them at once.
cross: cross-windows-amd64 cross-linux-amd64 cross-linux-arm64 cross-darwin-amd64 cross-darwin-arm64

cross-%:
	GOOS=$(word 1,$(subst -, ,$*)) GOARCH=$(word 2,$(subst -, ,$*)) CGO_ENABLED=0 go build -trimpath -ldflags "$(LDFLAGS)" -o /dev/null .
	GOOS=$(word 1,$(subst -, ,$*)) GOARCH=$(word 2,$(subst -, ,$*)) CGO_ENABLED=0 go build -trimpath -ldflags "$(LDFLAGS)" -o /dev/null ./cmd/mraudio

# Rebuild assets/art.pack from ../players/terminal-artwork.
art:
	go run ./cmd/packart

# Accept the current screens as correct. Look at the diff before committing.
golden:
	go test ./internal/ui -run Golden -update

.PHONY: deep race fuzz terminal captures
FUZZTIME ?= 15s

deep: terminal
	MR_DEEP=1 go test ./internal/game ./internal/ui -count=1 -run 'EveryFiveCardHand|RandomMatches|SceneViewports|ResizeSweep|SessionSoak' -v
	$(MAKE) race
	$(MAKE) fuzz

race:
	go test -race ./...

fuzz:
	go test ./internal/art -run '^$$' -fuzz '^FuzzPack$$' -parallel 3 -fuzztime=$(FUZZTIME)
	go test ./internal/progress -run '^$$' -fuzz '^FuzzSave$$' -parallel 3 -fuzztime=$(FUZZTIME)
	go test ./internal/ui -run '^$$' -fuzz '^FuzzInput$$' -parallel 3 -fuzztime=$(FUZZTIME)

terminal: build
	python3 scripts/terminal_test.py $(BIN)

captures: build
	mkdir -p bin/captures
	MR_CAPTURE=bin/captures python3 scripts/terminal_test.py $(BIN)
	python3 scripts/render_capture.py bin/captures/*.ans

.PHONY: mutations
mutations:
	python3 scripts/mutations.py

.PHONY: soak repeat replay conpty verify-all
DURATION ?= 2m
RUNS ?= 100
SEED ?= 4242
CASE ?=
soak:
	MR_DEEP=1 MR_SOAK=$(DURATION) go test ./internal/ui -count=1 -timeout=0 -run '^TestSessionSoak$$' -v

repeat: build
	python3 scripts/repeat_runner.py --runs $(RUNS) --seed $(SEED)

replay:
	@if [ -z "$(CASE)" ]; then echo "usage: make replay CASE=test-artifacts/<case>"; exit 2; fi
	python3 scripts/replay_case.py "$(CASE)"

conpty:
	python3 scripts/conpty_test.py

verify-all:
	python3 scripts/verify_all.py

release-open:
	bash scripts/build_open_release.sh
