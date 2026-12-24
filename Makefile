# Development targets. `make help` lists them.

GOBIN := $(shell go env GOPATH)/bin
BIN := ui/node_modules/.bin
VITE := http://127.0.0.1:5173

.PHONY: help dev build test test-page lint fmt types tools

help: ## list targets
	@grep -E '^[a-z-]+:.*##' $(MAKEFILE_LIST) | awk -F':.*## ' '{printf "  %-10s %s\n", $$1, $$2}'

ui/node_modules: ui/package-lock.json
	cd ui && npm ci
	@touch $@

dev: ui/node_modules ## the app with the page hot-reloading from Vite, database in bin/dev
	@$(BIN)/vite ui --host 127.0.0.1 --port 5173 --strictPort & vite=$$!; \
	trap 'kill $$vite 2>/dev/null' EXIT; trap : INT TERM; \
	curl -s -o /dev/null --retry 20 --retry-delay 1 --retry-connrefused $(VITE) && kill -0 $$vite && \
	go run ./cmd/tpol-admin serve -dir bin/dev -dev-ui $(VITE)

build: ui/node_modules ## the page and the binary with it, into bin/
	cd ui && npm run build
	CGO_ENABLED=0 go build -trimpath -ldflags '-s -w' -o bin/tpol-admin ./cmd/tpol-admin

test: ## all tests
	go test ./...

test-page: build ## what the owner does on the page, in the installed Chrome
	node --test ui/test/page.test.mjs

lint: ui/node_modules ## gofmt check + go vet + golangci-lint + the page's types
	@fmtout=$$(gofmt -l cmd internal ui/embed.go); if [ -n "$$fmtout" ]; then echo "gofmt needed:"; echo "$$fmtout"; exit 1; fi
	go vet ./...
	$(GOBIN)/golangci-lint run ./...
	cd ui && npm run check

fmt: ## format the Go code
	gofmt -w cmd internal ui/embed.go

types: ## write the page's types from the Go ones
	go test ./internal/features/network/adapters/rest -run TestPageTypes -write

tools: ## install dev tools into GOPATH/bin
	go install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@latest
