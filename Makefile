.DEFAULT_GOAL := build

GO ?= go
GOFMT ?= gofmt
GOLANGCI_LINT ?= golangci-lint
BIN_DIR ?= bin
BINARY ?= $(BIN_DIR)/notes
PACKAGES ?= ./...
CLI_PKG ?= ./cmd/notes
GOFILES := $(shell find . -name '*.go' -type f -not -path './.git/*' | sort)
CGO_ENABLED ?= 0
VERSION ?= dev-$(shell git rev-parse --short=8 HEAD 2>/dev/null || echo unknown)
COMMIT ?= $(shell git rev-parse HEAD 2>/dev/null || echo unknown)
BUILD_DATE ?= unknown
LDFLAGS ?= -X main.Version=$(VERSION) -X main.Commit=$(COMMIT) -X main.BuildDate=$(BUILD_DATE)
COVERPKG ?= github.com/naterator/notes/cmd/notes,github.com/naterator/notes/internal/category,github.com/naterator/notes/internal/config,github.com/naterator/notes/internal/newline,github.com/naterator/notes/internal/releaseattest,github.com/naterator/notes/internal/repolock,github.com/naterator/notes/internal/syncgit,github.com/naterator/notes/internal/termtext,github.com/naterator/notes/internal/theme,github.com/naterator/notes/internal/tui,github.com/naterator/notes/internal/update,github.com/naterator/notes/pkg/notebook
COVER_DIR ?= .cover
COVER_OUT ?= cover.out

.PHONY: help build run test test-race vet lint fmt fmt-check tidy check smoke cover check-coverage release-check ci clean

help: ## Show available targets
	@printf "Targets:\n"
	@awk 'BEGIN {FS = ":.*## "}; /^[a-zA-Z0-9_.-]+:.*## / {printf "  %-16s %s\n", $$1, $$2}' $(MAKEFILE_LIST)

build: ## Build the notes binary
	mkdir -p $(dir $(BINARY))
	CGO_ENABLED=$(CGO_ENABLED) $(GO) build -trimpath -ldflags="$(LDFLAGS)" -o $(BINARY) $(CLI_PKG)

run: ## Run notes without building a binary first
	$(GO) run $(CLI_PKG)

test: ## Run the Go test suite
	$(GO) test $(PACKAGES)

test-race: ## Run the Go test suite with the race detector
	$(GO) test -race -timeout=20m $(PACKAGES)

vet: ## Run go vet
	$(GO) vet $(PACKAGES)

lint: ## Check for ineffectual Go assignments (golangci-lint 2.15.0)
	$(GOLANGCI_LINT) run --no-config --enable-only ineffassign $(PACKAGES)

fmt: ## Format Go source files
	$(GOFMT) -w $(GOFILES)

fmt-check: ## Check whether Go source files are formatted
	@test -z "$$($(GOFMT) -l $(GOFILES))" || (echo "Run 'make fmt' to format files"; $(GOFMT) -l $(GOFILES); exit 1)

tidy: ## Tidy Go module dependencies
	$(GO) mod tidy

check: test vet fmt-check ## Run tests, vet, and the format check

smoke: ## Build a smoke binary and exercise it
	$(GO) build -trimpath -o notes-smoke $(CLI_PKG)
	python3 scripts/smoke_native.py ./notes-smoke

cover: ## Merge unit and smoke coverage into cover.out
	rm -rf -- "$(COVER_DIR)" "$(COVER_OUT)" notes-cover
	mkdir -p "$(COVER_DIR)/unit" "$(COVER_DIR)/smoke"
	$(GO) test -count=1 -cover -coverpkg=$(COVERPKG) ./... -args "-test.gocoverdir=$(CURDIR)/$(COVER_DIR)/unit"
	$(GO) build -trimpath -cover -coverpkg=$(COVERPKG) -o notes-cover $(CLI_PKG)
	GOCOVERDIR="$(CURDIR)/$(COVER_DIR)/smoke" python3 scripts/smoke_native.py ./notes-cover
	$(GO) tool covdata textfmt "-i=$(COVER_DIR)/unit,$(COVER_DIR)/smoke" -o "$(COVER_OUT)"
	$(GO) tool cover "-func=$(COVER_OUT)" | tail -1

check-coverage: cover ## Check merged coverage against the ratcheted floor
	bash scripts/check_coverage.sh "$(COVER_OUT)" .coverage-floor

release-check: ## Validate release target helpers
	sh scripts/test_release_targets.sh
	sh scripts/test_release_helpers.sh
	bash scripts/test_release_assets.sh

ci: fmt-check vet test-race smoke release-check ## Run the native CI job locally

clean: ## Remove built binaries and coverage output
	rm -f $(BINARY) $(BINARY).exe notes-smoke notes-cover
	rm -rf -- "$(COVER_DIR)" "$(COVER_OUT)"
