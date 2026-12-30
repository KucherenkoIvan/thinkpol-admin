# Inside the app

## Who gets in

The app holds a signing key, so nothing but the admin's browser session may reach it.

- The link's token is swapped for a session cookie (HttpOnly, SameSite=Strict) and a key. The app listens on a free port of `127.0.0.1`, a new one each time. Everything but the link answers 401 without the cookie.
- The API needs the key as well. A browser sends the cookies of `127.0.0.1` to every port on it, so another local server can learn the cookie. It can't learn the key, which the page keeps in its own origin's storage.
- A request with another `Host` or `Origin` is refused. `localhost` counts as another host.
- The page may load and talk to nothing but this server (Content-Security-Policy).

The secrets live in memory and end with the process. The database file is readable by its owner only.

## Layout

```
cmd/tpol-admin/              composition root, and the tests of the whole app
internal/
  shared/infra/storage/      embedded database and migrations
  shared/infra/web/          session, headers, the page
  devmap/                    the map builder: spec, keys, link secrets, backups
  links/                     join links: make, list, approve, decline
  example/                   a space to try the app on, for `make play` and the tests
  features/network/          domain, ports, use-cases, adapters (folder, thinkpol, sqlite, rest, ssh, builds, outside)
ui/                          the page: React, TypeScript, Vite, React Flow
```

The rules are in `features/network/domain`: a network is one value, an edit makes the next one or refuses with a reason. Setting a machine up is a list of steps in `application/usecases/setup`; each asks whether it is done before it does anything. What the page draws is made of it in `application/usecases/edit`; the page draws what it is given and asks.

All colours, fonts, borders and line widths are variables in `ui/src/look.css`.

The page has one live stream, `GET /api/view`: everything it draws at once, and again after every change. It is closed while the tab is hidden. Its types, `ui/src/api.gen.ts`, are written from the Go ones by `make types`, and a test fails when they differ.
