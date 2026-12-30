# Development targets. `make help` lists them.

GOBIN := $(shell go env GOPATH)/bin
BIN := ui/node_modules/.bin
VITE := http://127.0.0.1:5173
ARCHCHECK := github.com/KucherenkoIvan/go-kernel/archcheck/cmd/archcheck@v0.2.0

THINKPOL := github.com/KucherenkoIvan/thinkpol-vpn
LINUX := bin/thinkpol-linux-amd64 bin/thinkpol-linux-arm64
THINKPOL_DIR = $$(go list -m -f '{{.Dir}}' $(THINKPOL))
FILES = python3 -B $(THINKPOL_DIR)/release/files.py

VERSION := $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
BUILD = CGO_ENABLED=0 go build -trimpath -ldflags '-s -w -X main.version=$(VERSION)'

PLAY := go run ./internal/example/play bin/tpol-admin # the app on a new example space, in a temporary folder

.PHONY: help play dev build release dist test test-page lint fmt types tools

help: ## list targets
	@grep -E '^[a-z-]+:.*##' $(MAKEFILE_LIST) | awk -F':.*## ' '{printf "  %-10s %s\n", $$1, $$2}'

ui/node_modules: ui/package-lock.json
	cd ui && npm ci
	@touch $@

play: build ## the app on an example space of five machines, nothing real is touched
	@$(PLAY)

dev: ui/node_modules $(LINUX) ## the same with the page hot-reloading from Vite
	@$(BIN)/vite ui --host 127.0.0.1 --port 5173 --strictPort & vite=$$!; \
	trap 'kill $$vite 2>/dev/null' EXIT; trap : INT TERM; \
	curl -s -o /dev/null --retry 20 --retry-delay 1 --retry-connrefused $(VITE) && kill -0 $$vite && \
	$(BUILD) -o bin/tpol-admin ./cmd/tpol-admin && $(PLAY) -dev-ui $(VITE)

build: ui/node_modules $(LINUX) ## the page and the binary with it, into bin/
	cd ui && npm run build
	$(BUILD) -o bin/tpol-admin ./cmd/tpol-admin

bin/thinkpol-linux-%: Makefile go.mod go.sum ## the thinkpol for the machines it sets up, of the version that go.mod names
	go mod download $(THINKPOL)
	version="$(if $(TRY),$(VERSION),$$(go list -m -f '{{.Version}}' $(THINKPOL)))" && cd "$$(go list -m -f '{{.Dir}}' $(THINKPOL))" && GOOS=linux GOARCH=$* CGO_ENABLED=0 go build -trimpath \
		-ldflags "-s -w -X main.version=$$version" -o "$(CURDIR)/$@" ./cmd/thinkpol && LC_ALL=C grep -aqF "$$version" "$(CURDIR)/$@"

# VERSION=v0.5.0-try makes them without a tag, and with any thinkpol-vpn in go.mod.
# After the build the checkout is looked at again: nothing may have changed meanwhile.
TRY = $(filter command,$(origin VERSION))
RELEASE_VERSION = $(FILES) version $(if $(TRY),--try '$(VERSION)') .

release dist: export GOWORK := off
# The Go that thinkpol-vpn is built with, for both programs: go.mod names only the oldest that does.
release dist: export GOTOOLCHAIN = $(shell sed -n 's/^toolchain //p' "$(THINKPOL_DIR)/go.mod")
release: ## the files of a version for its release page, into dist/
	@go mod download $(THINKPOL)
	@version=$$($(RELEASE_VERSION)) && named=$$(go list -m -f '{{.Version}}{{if .Replace}}, replaced{{end}}' $(THINKPOL)) && \
	if [ "$$named" != "$$version" ] && [ -z "$(TRY)" ]; then echo "go.mod names thinkpol-vpn $$named, not $$version"; exit 1; fi && \
	$(MAKE) --no-print-directory -B VERSION=$$version $(LINUX) && $(MAKE) --no-print-directory VERSION=$$version dist && $(RELEASE_VERSION)

dist:
	cd ui && npm ci && npm run build
	mkdir -p dist
	for system in macos-arm64 linux-amd64 windows-amd64; do \
		out=bin/release/$$system os=$${system%-*} arch=$${system#*-} exe= pack=.tar.gz; \
		case $$os in macos) os=darwin;; windows) exe=.exe pack=.zip;; esac; \
		mkdir -p $$out && GOOS=$$os GOARCH=$$arch $(BUILD) -o $$out/tpol-admin$$exe ./cmd/tpol-admin && \
		$(FILES) licences --text LICENSE --text $(THINKPOL_DIR)/LICENSE --npm ui --other Rolldown ui/node_modules/rolldown/LICENSE \
			--go . ./cmd/tpol-admin $$os/$$arch --go $(THINKPOL_DIR) ./cmd/thinkpol linux/amd64 > $$out/licences.txt && \
		$(FILES) pack dist/tpol-admin-$$system$$pack $$out/tpol-admin$$exe $(LINUX) $$out/licences.txt || exit 1; \
	done
	$(FILES) check dist $(VERSION) .

test: ## all tests
	go test ./...

test-page: build ## what the admin does on the page, in the installed Chrome
	go build -o bin/play ./internal/example/play
	node --test ui/test/page.test.mjs

lint: ui/node_modules ## gofmt check + archcheck + go vet, for Windows too + golangci-lint + the page's types
	@fmtout=$$(gofmt -l cmd internal ui/embed.go); if [ -n "$$fmtout" ]; then echo "gofmt needed:"; echo "$$fmtout"; exit 1; fi
	go run $(ARCHCHECK)
	go vet ./...
	GOOS=windows go vet ./...
	$(GOBIN)/golangci-lint run ./...
	cd ui && npm run check

fmt: ## format the Go code
	gofmt -w cmd internal ui/embed.go

types: ## write the page's types from the Go ones
	go test ./internal/features/network/adapters/rest -run TestPageTypes -write

tools: ## install dev tools into GOPATH/bin
	go install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@latest
