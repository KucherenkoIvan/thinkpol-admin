# Agent instructions

A single-binary web app on [go-kernel](https://github.com/KucherenkoIvan/go-kernel). The kernel's [architecture docs](https://github.com/KucherenkoIvan/go-kernel/blob/master/docs/architecture/1-service-structure.md) and package guides are the source of truth — read them before restructuring anything. [README.md](README.md) says what the app does, [docs/inside.md](docs/inside.md) who may reach it and where things are.

## Hard rules

1. **Nothing but the admin's browser session gets in.** Routes go after `RequireCookie` in `cmd/tpol-admin/main.go`, API routes into the group with `RequireKey`. A new way in needs a case in `TestOnlyTheAdminsBrowserGetsIn`. GET handlers change nothing.
2. **The page loads nothing from outside.** Don't loosen the Content-Security-Policy.
3. **Layer discipline** (lint-enforced where possible):
   - `domain/` imports only the stdlib and `go-kernel/ddd`. `Space` keeps its state to itself: `RestoreSpace` and `Snapshot` are for its repository and the commands.
   - `application/` imports domain and ports — never `adapters/` or `shared/infra/`.
   - Features never import other features; cross-feature needs go through `internal/shared/ports/`.
   - `gin.Context` never leaves `adapters/rest/` and `shared/infra/web/`; use-cases take `context.Context` + typed arguments.
   - Queries go through Reader ports and read-models — never through repositories, and never use `Space`. What both sides need is a function of networks.
4. **Business rules live in the domain.** Expected failures are `ddd.DomainError` values; `httpapi.WithErrorStatus` in `main.go` maps those that aren't 400s. A `Refusal` is about what was asked, a `Failure` about doing it (a disk, thinkpol): the page shows the reason of both. An adapter makes neither: its errors are declared in `application/ports`, and `ports.Meant` says what they are to the admin.
5. **Schema changes are migrations** in `internal/shared/infra/storage/migrations/` — numbered, up-only, never edited after commit.
6. **There is no CI — you are the CI.** `make lint`, `make test` and `make build` must pass before every commit, and `make test-page` too when the page or what it asks for changed. Tests use real components; no sleeps, no polling.
7. **npm**: install scripts stay off, versions exact and at least 7 days old (`ui/.npmrc`), `npm ci` only. A new package needs a reason.
8. **Privacy.** The repository is public. Nothing from anybody's private or working life goes into code, docs, comments, tests, examples or commit messages: no people, employers, private projects or packages, servers, hosts, real addresses, providers or accounts, no absolute local paths or machine specs, nothing copied from closed code. Use documentation addresses (`192.0.2.0/24`, `2001:db8::/32`) and `example.net`. Read the staged changes for such things before every commit. When unsure, leave it out.
9. **The machine you work on is somebody's computer.** No `sudo`, nothing run as root, no system-wide installs or settings changes. Try things on the example space (`make play`), which touches no real thinkpol, `ssh` or server.

## Conventions

- English everywhere. Conventional commits. Call things what they are.
- Configuration is the commands' flags; no `os.Getenv`. The one exception is a map spec's `${NAME}` values.
- `internal/devmap`, the map builder, and `internal/links` on top of it are libraries and not features. What a node reads too (the map format, key files, lists, link settings) is thinkpol-vpn's: change it there, never copy it here.
- A feature has events only when something consumes them. They are past-tense facts published inside the transaction.
- Types shared with the page come from Go: change the Go type, run `make types`. A new type goes into the list in `adapters/rest/typescript_test.go`.
