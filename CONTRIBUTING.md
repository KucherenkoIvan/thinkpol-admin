# Contributing

This is a personal project, kept up in spare time. Small fixes are welcome as they are. Before a big change, open an issue and say what you plan: it may not fit, and an answer may take a while.

## Build and test

You need Git, `make`, [Go](https://go.dev/dl/) 1.21 or later and [Node.js](https://nodejs.org) 22.12 or later.

```sh
make tools      # once: golangci-lint, into Go's bin folder
make build      # bin/tpol-admin, with the page in it
make test       # the Go tests
make test-page  # what an admin does on the page, in the installed Chrome
make lint       # format, linters, the page's types
```

`make dev` is `make play` with the page reloading as you edit it. While either runs, a line typed into it makes something happen in the example: `down relay`, `up`, `off`, `allow`, `join <join link>`. `internal/example/play` has them all. [Inside the app](docs/inside.md) says where things are.

There is no CI. Run the tests and the linter yourself before you open a pull request.

## What a change needs

- A test that fails without it.
- The docs that it makes wrong, corrected in the same change.
- As little code as does the job. A new npm package needs a reason.
- Nothing that lets anything but the admin's browser session in, or has the page load something from outside.
- Map formats, key files and link settings belong to [thinkpol-vpn](https://github.com/KucherenkoIvan/thinkpol-vpn). Change them there.

## Commits

[Conventional commits](https://www.conventionalcommits.org) in English: `fix: keep the kill switch on while a map changes`. Name a branch after what it does. One change for each pull request.

Nothing private goes into code, tests, docs or commit messages: no keys, no join links, no names or addresses of real people, servers and networks. Use `192.0.2.1`, `2001:db8::1` and `example.net`.

[AGENTS.md](AGENTS.md) has the rules and conventions in short, for people and for coding agents.

What you send is under the repository's [licence](LICENSE).
