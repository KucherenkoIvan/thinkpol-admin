# Development targets. `make help` lists them.

GOBIN := $(shell go env GOPATH)/bin
BIN := ui/node_modules/.bin
VITE := http://127.0.0.1:5173
ARCHCHECK := github.com/KucherenkoIvan/go-kernel/archcheck/cmd/archcheck@v0.2.0

THINKPOL := github.com/KucherenkoIvan/thinkpol-vpn
LINUX := bin/thinkpol-linux-amd64 bin/thinkpol-linux-arm64

PLAY := go run ./internal/example/play bin/tpol-admin # the app on a new example space, in a temporary folder

.PHONY: help play dev build test test-page lint fmt types tools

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
	go build -o bin/tpol-admin ./cmd/tpol-admin && $(PLAY) -dev-ui $(VITE)

build: ui/node_modules $(LINUX) ## the page and the binary with it, into bin/
	cd ui && npm run build
	CGO_ENABLED=0 go build -trimpath -ldflags '-s -w' -o bin/tpol-admin ./cmd/tpol-admin

bin/thinkpol-linux-%: Makefile go.mod go.sum ## the thinkpol for the machines it sets up, of the version that go.mod names
	version="$$(go list -m -f '{{.Version}}' $(THINKPOL))" && cd "$$(go list -m -f '{{.Dir}}' $(THINKPOL))" && GOOS=linux GOARCH=$* CGO_ENABLED=0 go build -trimpath \
		-ldflags "-s -w -X main.version=$$version" -o "$(CURDIR)/$@" ./cmd/thinkpol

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
