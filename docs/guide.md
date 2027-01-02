# Using the admin app

The app is where the admin of a [thinkpol](https://github.com/KucherenkoIvan/thinkpol-vpn) network, a **space**, draws it and lets machines in. A machine in a space is a **node**. The signed file that tells every node its part is the **map**.

```sh
make build
bin/tpol-admin serve ~/my-space
```

A folder that is empty or isn't there yet gets a new space; a space made with the [commands](commands.md) opens as it is: `spec.yaml`, `keys/`, `map.bin`. `serve` prints a link, and on macOS and Windows opens it in the browser. The link works once; for another browser, restart the program. Run it on one of the space's devices, or on one that is to become its first, with thinkpol running: new maps go out through it. Without that everything works but Publish, joining, and removing a device that has an open invite. It runs on macOS, Windows and Linux; on Windows it takes the folder's rights from everybody but you, SYSTEM and the administrators.

| Flag | |
|---|---|
| `-no-open` | only print the link |
| `-socket <path>` | thinkpol's local API, if it isn't in the usual place |
| `-ssh-config <file>` | settings for `ssh` instead of your own |

## Switches

What a node does is five switches:

| Switch | On means |
|---|---|
| **Ingress** | other nodes may connect to it |
| **Relay** | it passes on other nodes' traffic |
| **Egress** | the space's internet traffic may leave from it |
| **LAN** | it reaches the space's nodes and they reach it |
| **Tunnel** | its own internet traffic goes through the space |

The first three also need a yes on the machine itself, in thinkpol's `config.json`. Setting a machine up over SSH gives it.

## A new space

First [build and install thinkpol](https://github.com/KucherenkoIvan/thinkpol-vpn#try-it) on this computer. Then start the app with an empty folder.

1. Name it.
2. Save or print its **recovery key**: it is what replaces the signing key if that is lost or stolen. It is shown until you say OK, is in no file of the folder, and is a new one if the app is closed before that. Keep it on another computer or on paper; a browser puts a saved one into its downloads. Say here which folder gets the **backups**, too.
3. **This computer** makes it a node: its thinkpol makes the keys, and only the public ones leave it. LAN and Tunnel are the switches a machine that joins by a link has, and are as **Defaults** has them for new nodes. A computer that runs another space leaves it for this one when the first map is published, and stays its member: switch back in thinkpol.
4. **Node** sets up a machine of yours, and a line links this computer to it.
5. **Publish** brings the first map to the machines over SSH, and to this computer last. Cut off half way, it says "Not sent", and Send goes on.

Step 4 may be left out: **a space needs no server.** Others then join at this computer. Give it LAN and Ingress in its window, turn on the public STUN servers and Nostr relays under Defaults, and publish; a new device's window has the same switches. thinkpol on this computer allows no ingress by itself, and the window shows the command that does; it takes nothing from other spaces of this computer. Then pull a line from a new device to this computer. The space's devices ask those public servers for the way to each other, and the servers see their addresses.

The app may be closed in any step, and opens where it was. A folder that has only a part of a space is refused, and nothing in it is changed.

## Backups, and a space on another computer

After every map the app puts a backup into the folder you picked, and keeps the last ten. A backup has what the next map is made of, and only the recovery key opens it. The signing key isn't in it, nor what you changed and didn't publish. The app sends it nowhere: pick a folder that is copied elsewhere, such as one in iCloud Drive, or a stick.

The key beside the space's name opens **Backups**: the folder, and Check, which tries your recovery key on the newest backup. "No backup" stands there while no folder is picked or the last map isn't in it.

First update thinkpol on every machine: a server with an older one refuses the map of a restored space, and doesn't start again after that. To go on from another computer, start the app in an empty folder with thinkpol running, press **Restore…**, and pick the backup and the recovery key. The space gets a new signing key, and the computer that was the admin's is marked for removal; take that back if you still have it. Add this computer and publish. The map goes to your machines over SSH, so this computer needs its own way into them, and to one that it is linked to at least. From then on no node takes a map signed with the old key. A node that was off follows once it reaches another.

A backup is as old as its map. What was let in after it has to join again.

## On the canvas

- **Network** shows what is connected to what, **Overlay** where traffic goes. Pull a line from a card's square to another card: in Network it links a node to a server, in Overlay it sends a device's traffic out through a server or lets two devices talk. A server is a node that runs closed off, a device is any other.
- Press a card or a link for its settings and its health. Health lists a node's links by its own word, or by a server's at their other end, its problems, and what happened in the last minutes. Nodes with ingress, relay or egress tell that to this app alone, and only while the page is open. Right-click a card to rename or remove it. An exit that has its machine's name gets the new one too, if that has at most 32 characters; a member who picked it by the old name goes out by the space's until they pick again. The name of a removed node is free once a map without it is published.
- The canvas marks what is wrong with the servers: a link between two of them, or between one and this computer, that is down, one that nobody hears, one that tells a problem. A device that is off isn't wrong. It takes up to a minute to show.
- **Node** sets a machine up over SSH: a Linux with systemd and a public address, x86-64 or arm64, that your own `ssh` reaches as root, or with a `sudo` that asks for no password. Say what it is to do and press Set up; Publish brings it its first map. Cut off half way, it goes on where it was, and Set up repairs a node the same way. Its keys are made there and stay there; none of yours goes to it.
- **Defaults** has the space's value for each option: a node follows it until it gets its own, under Defaults in its window, and × there goes back to the space's. What its member chose, or its `config.json` says, goes ahead of both. The switches there are for new nodes: they are on beforehand for a machine that you set up over SSH and for this computer, and change no node that is there. A device that joins by a link asks for its own.
- **Public STUN servers** and **Public Nostr relays**, also under Defaults, are off until you turn them on. By them devices find a computer that has no public address, or a server that is blocked.
- **Games and the like that look for each other on the local network** find each other in the space with `broadcasts: true` under `space` in `spec.yaml`. The canvas has no switch for it. Members' computers with Linux or Windows then hear each other, and [what that tells them](https://github.com/KucherenkoIvan/thinkpol-vpn/blob/master/RESIDUAL-RISKS.md#devices-and-the-map) is RR118.
- A new device joins by a join link: send it, compare the join code, and press Approve. Its card has LAN and Tunnel as the device asks for them: switch what you want to give it first. Tunnel is there where a node of the space lets traffic out; with several of them and no default one, set the device's Internet through first. "No way to" and a name stands in its place where that exit node can't be reached from the node it joins at: another node has to pass the traffic on, with Relay on in the published map. Approve puts out a map with only this device added.
- Everything else waits as a list of changes under **Publish**, with who has to reconnect and who would be cut off. Each line can be taken back. Cutting others off is yours to decide; where this computer would be cut off, or leave the space, Publish is off. Publish builds the next map and gives it to thinkpol. An earlier map can be restored from the list of maps.
- Undo and Redo work until a map is published or a join link is made. They survive a restart.

An edit is written into `spec.yaml` at once, and only the lines it is about: comments, order and what the canvas doesn't show stay. A device given another exit node keeps its link to the old one, which the spec then says with `chains:`. The spec may be edited by hand as well, also while the app runs; the canvas follows, and Undo starts anew. Cards' places, the history and what the app knows of the machines it set up are in `tpol-admin.db` beside the spec, the host keys you accepted in `known_hosts`.

**Save report** puts a file on the desktop, to send to whoever helps you when something doesn't work: how this computer's thinkpol is and what it logged, without keys, join links or public addresses. The app sends it nowhere.

| Key | |
|---|---|
| Cmd or Ctrl+Z, with Shift | undo, redo |
| 1, 2 | Network, Overlay |
| Tab, Enter | go through the cards and links, open one |
| Arrows | move the open card |
| Delete | remove what is selected |
| Escape | let go of a line, close the windows |

## More

Everything the app does to a map can be done by [commands](commands.md) too.
