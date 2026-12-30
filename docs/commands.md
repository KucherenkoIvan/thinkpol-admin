# Commands

What `tpol-admin` does without the page. The words are those of [Using the admin app](guide.md).

## Maps by hand

The commands that make a space's signed maps from a YAML spec. `tpol-admin <command> -h` lists a command's flags.

| Command | |
|---|---|
| `space keygen` | a space's keys: the signing key stays here, the recovery key goes offline |
| `map spec` | the spec's format, annotated |
| `map build <spec.yaml>` | build and sign a map |
| `map rotate <spec.yaml>` | the same, with new link secrets |
| `map send` | give the built map to the thinkpol on this computer; it spreads from there |
| `map inspect <map.bin>` | check a map and print what is in it |
| `lists build <source>` | GeoIP lists for a spec, from a v2fly or DB-IP file |

A node's own keys are made on that machine by `thinkpol keygen`; the builder needs only their public file.

`tpol-admin version` prints which version it is.

## Letting a machine in by a join link

Run these in the space's folder, on one of its devices with thinkpol running. The space's last map must be built and sent.

| Command | |
|---|---|
| `link new <name> -via <server>` | print a join link for one machine; it works for 7 days |
| `link list` | the join links, and who asks to join: the machine, what it wants, its join code |
| `link approve <name> <join code>` | let it in. The join code is six digits that its owner reads out to you, by voice |
| `link decline <name>` | end the join link; the machine is told |

Each sends the next map at once, made from the last one with only that change; other edits of the spec wait for `map build`. `approve` adds the machine to `spec.yaml` as well (`-spec` for another file). It takes the two switches of its join request unless you say otherwise:

- **`-lan=true|false`:** a path to every other device, through the join link's server, and through a second server for a device connected elsewhere.
- **`-tunnel=true|false`:** the space's rules, with paths to the exit nodes they use.
