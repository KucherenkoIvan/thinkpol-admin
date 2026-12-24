# tpol-admin

The web app in which the owner of a thinkpol network edits it on a canvas. One program that runs on the owner's computer and opens in their browser.

So far the network is a built-in example: its machines, their health and what happens to them are played by the program, nothing real is touched. The line *Example* above the canvas makes things happen there, or loads a network of 28 machines.

```sh
make build
bin/tpol-admin serve
```

`serve` prints a link, and on macOS opens it in the browser. The link works once; for another browser, restart the program.

| Flag | |
|---|---|
| `-dir <folder>` | where the database lives, the current folder by default |
| `-no-open` | only print the link |

## On the canvas

- **Network** shows what is connected to what, **Overlay** where traffic goes. Pull a line from a card's square to another card: in Network it links a machine to a server, in Overlay it sends a device's traffic out through a server or lets two devices talk.
- Press a card or a link for its settings and its health. Right-click a card to rename or remove it.
- A new device joins by a link: send it, compare the code, press Approve. That puts out a map with only this device added.
- Everything else waits as a list of changes under **Publish**, with who has to reconnect and who would be cut off. Each line can be taken back. An earlier map can be restored from the list of maps.
- Undo and Redo work until a map is published. The draft and its history survive a restart.

| Key | |
|---|---|
| Cmd or Ctrl+Z, with Shift | undo, redo |
| 1, 2 | Network, Overlay |
| Tab, Enter | go through the cards and links, open one |
| Arrows | move the open card |
| Delete | remove what is selected |
| Escape | let go of a line, close the windows |

## Maps by hand

The commands that make a space's signed maps from a YAML spec. `tpol-admin <command> -h` lists a command's flags.

| Command | |
|---|---|
| `space keygen` | a space's keys: the signing key stays here, the recovery key goes offline |
| `map spec` | the spec's format, annotated |
| `map build <spec.yaml>` | build and sign a map |
| `map rotate <spec.yaml>` | the same, with new link secrets |
| `map send` | give the built map to the thinkpol on this machine; it spreads from there |
| `map inspect <map.bin>` | check a map and print what is in it |
| `lists build <source>` | GeoIP lists for a spec, from a v2fly or DB-IP file |

A machine's own keys are made on that machine by `thinkpol keygen`; the builder needs only their public file.

## Letting a machine in by a link

Run these in the space's folder, on one of its devices with thinkpol running. The space's last map must be built and sent.

| Command | |
|---|---|
| `link new <name> -via <server>` | print a link for one machine; it works for 7 days |
| `link list` | the links, and who asks to join: the machine, what it wants, its six digits |
| `link approve <name> <code>` | let it in. The code is what its user reads out to you, by voice |
| `link decline <name>` | end the link; the machine is told |

Each sends the next map at once, made from the last one with only that change; other edits of the spec wait for `map build`. `approve` adds the machine to `spec.yaml` as well (`-spec` for another file). It takes the machine's own two switches unless you say otherwise:

- **`-overlay=true|false`:** a path to every other device, through the link's server, and through a second server for a device connected elsewhere.
- **`-tunnel=true|false`:** the space's rules, with paths to the exits they use.

## Who gets in

The app will hold a signing key, so nothing but the owner's browser session may reach it.

- The link's token is swapped for a session cookie (HttpOnly, SameSite=Strict) and a key. The app listens on a free port of `127.0.0.1`, a new one each time. Everything but the link answers 401 without the cookie.
- The API needs the key as well. A browser sends the cookies of `127.0.0.1` to every port on it, so another local server can learn the cookie. It can't learn the key, which the page keeps in its own origin's storage.
- A request with another `Host` or `Origin` is refused. `localhost` counts as another host.
- The page may load and talk to nothing but this server (Content-Security-Policy).

The secrets live in memory and end with the process. The database file is readable by its owner only.

## Development

Go, Node and `golangci-lint` (`make tools`).

`make dev` runs the app with the page from Vite, reloading as you edit. Requests still go through the Go server and its session. `make test-page` does what an owner would, in the installed Chrome against the real program. `make help` lists the rest. Go work needs no build of the page.

## Layout

```
cmd/tpol-admin/              composition root, and the tests of the whole app
internal/
  shared/infra/storage/      embedded database and migrations
  shared/infra/web/          session, headers, the page
  devmap/                    the map builder: spec, keys, link secrets
  links/                     links: make, list, approve, decline
  features/network/          domain, ports, use-cases, adapters (example, sqlite, rest)
ui/                          the page: React, TypeScript, Vite, React Flow
```

The rules are in `features/network/domain`: a network is one value, an edit makes the next one or refuses with a reason. The page draws what it is given and asks.

All colours, fonts, borders and line widths are variables in `ui/src/look.css`.

The page has one live stream, `GET /api/view`: everything it draws at once, and again after every change. It is closed while the tab is hidden. Its types, `ui/src/api.gen.ts`, are written from the Go ones by `make types`, and a test fails when they differ.

## License

[0BSD](LICENSE).
