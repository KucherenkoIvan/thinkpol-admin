# thinkpol-admin

The admin's app of [thinkpol](https://github.com/KucherenkoIvan/thinkpol-vpn), a private network for your own people: your computers, phones and rented servers, wherever they are. Such a network is called a **space**. Here its admin draws the space on a canvas, lets machines in, sets servers up over SSH, and publishes the signed file that tells every machine its part, the **map**.

![The canvas with an example space. Lines join a laptop, a desktop and a file server to two servers, and those to the internet. Two sites leave by one server, everything else by the other.](docs/images/canvas.png)

It is one program, `tpol-admin`. It runs on the admin's own computer and opens in their browser. It is for whoever runs a space. The people who only use one need [thinkpol-tray](https://github.com/KucherenkoIvan/thinkpol-tray) or [thinkpol-android](https://github.com/KucherenkoIvan/thinkpol-android).

## How far it is

Early and little used. Nobody from outside has reviewed its security, and commands and formats change without notice. There are no files to download yet, so you build it yourself.

What works:

- making a space, with a recovery key and backups
- drawing who connects to whom and where internet traffic leaves
- setting up a Linux server over SSH
- letting a machine in by a link, after comparing six digits
- seeing which links between servers are down
- making maps and letting machines in by [commands](docs/commands.md) instead

What it doesn't do:

- It is no hosted panel. It answers only the browser on the computer it runs on, and one admin.
- It keeps the space's signing key in the space's folder, unencrypted. Other users of the computer can't read it, but its administrators can. Whoever has a copy of that folder can change the space.
- It hides nothing by itself. What the space's traffic shows is on [thinkpol-vpn's page](https://github.com/KucherenkoIvan/thinkpol-vpn#what-it-hides-and-what-it-doesnt).

## What it runs on

macOS, Windows and Linux. The servers it sets up are Linux with systemd, x86-64 or arm64, which your own `ssh` reaches as root or with a `sudo` that asks for no password.

## Try it

You need Git, `make`, [Go](https://go.dev/dl/) 1.21 or later, which downloads a newer one if it has to, and [Node.js](https://nodejs.org) 22.12 or later.

```sh
git clone https://github.com/KucherenkoIvan/thinkpol-admin
cd thinkpol-admin
make play
```

This opens an example space of five machines in a temporary folder, with stand-ins for thinkpol, `ssh` and the servers. Building it downloads Go and npm packages; the example itself contacts no other computer. On Linux it prints a link to open yourself. Ctrl+C ends it. To begin with an empty space instead, after that:

```sh
go run ./internal/example/play bin/tpol-admin -new
```

You can draw a space of your own right away. To publish it and to let machines in, [thinkpol](https://github.com/KucherenkoIvan/thinkpol-vpn#try-it) has to run on this computer. The [guide](docs/guide.md) goes on from there:

```sh
make build
bin/tpol-admin serve ~/my-space
```

## How it is put together

A Go program with the page inside it, React and TypeScript, and a small SQLite database beside the space's files. Nothing gets in but the one browser that opened the link it prints, and the page loads nothing from outside. More is in [Inside the app](docs/inside.md).

It is one of five repositories; [thinkpol-vpn](https://github.com/KucherenkoIvan/thinkpol-vpn#how-it-is-put-together) says how they belong together.

## Docs

- [Using the app](docs/guide.md)
- [Commands](docs/commands.md)
- [Inside the app](docs/inside.md)

## Problems

Something doesn't work: [open an issue](https://github.com/KucherenkoIvan/thinkpol-admin/issues). A security hole: [report it privately](SECURITY.md). To change something: [CONTRIBUTING.md](CONTRIBUTING.md).

## Licence

[0BSD](LICENSE)
