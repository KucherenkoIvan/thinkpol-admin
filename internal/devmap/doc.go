// Package devmap builds a space's signed maps from a YAML spec. It backs
// `tpol-admin map` and `tpol-admin space keygen`, and prints what `tpol-admin
// lists build` built (WriteListsReport). What both a builder and a node need
// (the map format, key files' layout, lists, the checks of a link's settings)
// is thinkpol-vpn's.
//
// # Spec
//
// A spec lists a space's nodes and the paths between them; everything else
// in the map is derived. [Reference] is the annotated format
// (`tpol-admin map spec` prints it):
//
//	space:                      # optional
//	  name: home                # overlay names <node>.home.tpol.internal
//	  ipv4: 100.64.0.0/10       # overlay IPv4 network, inside 100.64.0.0/10; default: the space's own /24
//	  ipv6: fd12:3456:789a::/48 # ULA /48; default: the space's own, from space.key
//	  broadcasts: true          # members' computers hear each other's broadcasts; default false
//	defaults:                   # optional: what a node does where neither its member nor its config.json says
//	  connect_on_boot: true
//	  lan: false                # a switch: only for a node that the app adds
//	lists:                      # optional: GeoIP list blobs (`tpol-admin lists build`)
//	  - name: dm
//	    file: lists/dm.geoip    # relative to the spec's directory
//	nodes:
//	  - name: server-1          # also names the node's key files
//	    ipv4: 100.64.0.1        # optional, as is ipv6
//	    endpoints:              # what other nodes dial: transport://ip:port
//	      - udp://192.0.2.1:4500
//	      - udp://[2001:db8::1]:4500
//	      - reality://192.0.2.1:443
//	      - {transport: pigeon, address: "192.0.2.1:4600", settings: loft-7}   # one the builder doesn't know
//	    listen:                 # optional, derived from endpoints
//	      - udp://0.0.0.0:4500
//	    reality:                # with reality endpoints: what they imitate
//	      target: 192.0.2.80:443
//	      server_names: [www.example.net]
//	    ingress: true           # other nodes may connect (default false)
//	    relay: true             # paths may go through it (default false)
//	    egress: true            # internet traffic may leave from it (default false)
//	    lan: false              # the space's nodes reach the machine, and it them (default true)
//	    tunnel: false           # its internet traffic goes by the rules (default true)
//	  - name: device-a
//	    lists: [dm]             # optional: the lists the node uses
//	    chains: [exit2]         # optional: chains besides those the rules and presets use
//	    exit: exit2             # optional: the chain of its default rule and presets
//	    exits: [exit1]          # optional: chains its member may pick in its place
//	    defaults:               # optional: its own, ahead of the space's
//	      kill_switch: true
//	paths:                      # [one end, relays..., other end]
//	  - [device-a, server-1]
//	  - [device-a, server-1, device-b]
//	  - [device-a, [server-1, server-2], server-3]   # a list: used in this order
//	  - [device-b, {fastest: [server-1, server-2]}, server-3]   # the fastest first
//	links:                      # optional: the transports two neighbours try, in this order
//	  - {between: [device-a, server-1], transports: [reality], fallback: [udp]}   # fallback: last, and never picked by the member
//	  - {between: [server-1, server-2], transports: [udp], by_egress_interface: [udp]}   # out by server-1's egress.interface
//	  - {between: [device-b, server-1], suspend: false}   # stays open while idle; true: suspends; without it, as the nodes say
//	rules:                      # optional, for every node with tunnel on: first match wins
//	  - domain-suffix:example.org -> direct
//	  - default -> chain:exit1
//	chains:
//	  - {name: exit1, exit_node: server-3}   # a node with egress: true
//	  - {name: exit2, exit_node: server-4}
//	presets: {domestic: dm, chain: exit1}   # optional: what the presets use
//
// Values may use ${NAME}, filled from the environment by `tpol-admin map build`,
// for addresses known only at run time (the lab's, which Docker assigns).
// Errors name the file, line and column of what is wrong.
//
// # Switches
//
// A node with LAN or tunnel on may let others in, relay and let traffic out as well. Its
// own traffic goes out by itself where the space's rules or its exit name it as the exit
// node. Whether a node with both
// off runs closed off is for its config.json; where the map depends on it, one that the
// space has a use for (ingress, relay, egress or a listener) counts as closed off and
// any other as a member's machine ([Node.RunsClosedOff]): who sleeps, who picks entry
// nodes, who dials whom by p2p.
//
// # Derivation
//
//   - Addresses: nodes without a fixed overlay address keep the one they had
//     in the last map, else get the lowest free host address of the network,
//     in spec order. The networks are the spec's, else the space's own: a
//     /24 that follows from its id ([IPv4Network]), and the random ULA /48
//     `tpol-admin space keygen` stored in space.key.
//   - Defaults: a node's own, and the space's for the rest that it can use
//     ([Spec.NodeDefaults]). Its section doesn't say which is which.
//   - Listeners: without listen, one per transport, port and address family
//     of the node's endpoints, bound to every address of the family
//     (0.0.0.0 or ::), with the endpoint's settings.
//   - Transports that the builder doesn't know, such as a plugin's: any name,
//     the settings' text passed on unread. Address and settings may be left
//     out. The nodes that use it need the transport, and skip the endpoint
//     without.
//   - Peers: the two ends of a path are WireGuard peers. Each gets its
//     neighbour on the path as a candidate first hop; several paths between
//     the same ends add first hops in the order the paths are written,
//     which is the order failover follows. A hop that is a list stands for
//     one path per member, so everything below holds for each. With fastest,
//     the section of the one that picks says so ([netmap.Peer].Fastest), and those of
//     the other end and of a relay right behind the entry nodes that they follow.
//   - Routes: each node inside a path (one with relay on) routes to both ends through its neighbours. Routes in which a packet
//     could go round in circles, following any next hop toward one
//     destination, are refused, and so are those that could take a packet to
//     a relay that doesn't know the end it comes from, and drops it.
//   - P2P links: p2p in links, dialed by a member's node; either end may be
//     behind a home router. Without endpoints at either, the one without ingress
//     dials the one with it, and of two alike a member's node one that runs closed
//     off, else the one declared first. It has no endpoint in nodes: the dialer's has the
//     other's address in the space instead, where the two ask each other for a way
//     past the routers. So they need a path to each other that works without it: one more
//     transport in the link, or a path through other nodes. One without
//     endpoints can have p2p as a link's only transport; a longer path through that
//     link needs one beside it too. Neither is needed where the two find each other
//     outside the space: stun and nostr are on, one of them has ingress on or runs closed
//     off, and they have a path to each other. So a space may have no server.
//   - Who may sleep: a member's node, unless it has ingress on. That one is looked for, and
//     asked for the map, as one that runs closed off is.
//   - Broadcasts: with broadcasts on, two ends of a path that both have LAN on hear each
//     other's ([netmap.Peer].Hears), unless one is a phone or only goes out through the other.
//   - Help from outside the space (stun, nostr): in the sections of nodes with a
//     p2p link or place, with the addresses that the names have when the map is built. A name
//     without one is left out; if none of a kind has one, no map is built.
//   - Links: every pair of neighbours on a path is linked once. The one
//     without endpoints dials the one with them, and of two with endpoints the one
//     declared first. A member's node links only to one with ingress on, so its section
//     never has the address of one with ingress off. The
//     dialer's link lists the other node's endpoints, all or those of links; the
//     dialed node gets an inbound link per transport of these.
//   - Credentials: one random secret per link and transport: the dialer's
//     credential and the listener's verifier, the same bytes (udp's shared
//     secret, reality's 8-byte short id). The next maps keep it: see Link
//     secrets.
//   - Reality: each node with reality endpoints gets a listener key, an
//     X25519 key kept from map to map like the secrets; its reality
//     listeners' settings carry it with the target and server names, and
//     a dialer's reality endpoints the first server name, its public key
//     and the chrome fingerprint.
//   - Names: with a space name, the section of a node with LAN or tunnel on holds
//     it, the node's own name and its peers'; other sections hold no names.
//   - Rules: a node with tunnel on gets the space's rules, with its own exit in
//     the default one. With tunnel off it gets neither rules nor chains, and keeps
//     its paths to every exit node. One without any path gets block for what they
//     send through a chain.
//   - Chains: a node with tunnel on gets those the rules and presets use and those its
//     node names in chains and exits, and needs a path to the exit node of each. Its paths to other
//     chains' exit nodes are left out before anything is derived from them, so
//     neither section knows of the other node; an exit node that is also inside
//     a path the node keeps stays visible as what it is there.
//   - Ways to a member's exit: a path between two members' machines says that they talk, so
//     the spec needs none to one that is an exit node. The map gets them, over the links there
//     are, and tells the exit node that such a peer only comes for its exit.
//   - Telemetry: a node with ingress, relay or egress on gets the public half of the app's
//     key. The admin's computer keeps all its paths and gets one, over the links there are,
//     to each of those nodes that runs closed off, as a node answers its peers only: none
//     where a relay would send anything another way for it.
//   - Overlay MTU: both ends of a path get the smallest budget of the links
//     between relays, or to a node that runs closed off, further on, over all their endpoints: the ends can't
//     see those links, and a relay drops what is too long for one.
//   - Ids: random, made by `thinkpol keygen` and kept in the node's files.
//   - Lists: ReadLists reads each list's file and checks it is a GeoIP list
//     blob. The header lists every list, unnamed (the availability set
//     those that run closed off hold and pass on); a node's section names the lists in its
//     lists. Nodes fetch the blobs from their peers, so some node needs a
//     copy among its seeds (space/seeds/<hex SHA-256>).
//
// # Keys
//
// A key directory holds space.key (space id, IPv6 network and signing key,
// private), space.pub (the trust anchor: space id, signing and recovery
// public keys) and, per node, <name>.key (id, map and WireGuard private
// keys, for that node only) and <name>.pub (id and public keys, all the map
// builder reads). recovery.key (private) belongs offline. Private files are
// written 0600 and refused when others can read them; no file is ever
// replaced, and a keygen run writes all its files or none. Each file is a
// few `field: "value"` lines laid out as keyfile says, each key
// value typed with a prefix naming its kind (tpmapsk:, tpwgpk:, …): a
// value of another kind or an untyped one is refused, naming the field, and
// no error quotes a value.
//
// # Link secrets
//
// link-secrets.json in the key directory holds the links' secrets and the
// reality listeners' keys, by node id, under the rules for private key files.
// A map takes what it needs from there, makes what is missing and leaves the
// file with exactly what it uses: a link or node that leaves the spec leaves
// the file, so a map built just to try a smaller spec loses secrets too, and a
// node with new keys has a new id and so gets new secrets.
//
// All are replaced together, by the first map built 30 days after the last
// replacement or by tpol-admin map rotate. A replaced one works for 30 more days,
// which the map tells both ends (PreviousCredential). So there are at most two
// at a time, a dialer's previous secret always goes with its listener's previous
// key, and a link added in between has its first secret for less than 30 days.
// Without new maps nothing is replaced.
//
// The file also has the app's key, which opens join requests and the nodes' telemetry and
// is never replaced, and which node is the admin's computer.
//
// The file is written before the map. A crash in between leaves secrets no node
// has as the current ones and the nodes' own as the previous ones, and the next
// build makes a map of them.
//
// # Backups
//
// A backup ([Backup]) is one file of what the next map is made of on another computer:
// the space's id and network, the link secrets, the last map's spec with the nodes'
// public keys, the lists in the space's folder, and what the admin app adds. The signing
// key and the app's key aren't in it: a restored space makes others. Nor is a private key of a node, which no map
// is built from. A line that names the format is followed by JSON in an anonymous NaCl box
// to the X25519 form of the recovery key's public half, so the builder can make one
// without the recovery key, and only that opens it. Nothing in it says who made it.
//
// Its name has the time of its map and the start of the public signing key, so that
// apps may share a folder: each looks at its own only ([Backups]). It is written
// under a hidden name and renamed when it is whole.
//
// A restore ([Backup.RestoreKeys]) has the recovery key sign a record of the new signing
// key (netmap's "Recovery"), kept in recovery-record.bin, which every map has from then
// on. Its key epoch is the time, so the nodes take the next map whatever versions the old
// key signed; with a clock behind the backup there is no restore. The next map replaces
// all link secrets, as whoever has the old computer has them, unless previous ones still
// work: then a node may have only those.
//
// # Links
//
// The file also holds what the last map was built from ([Published]): the spec
// with its variables, the lists' hashes and the nodes' public keys. So the next
// map can have one change in it and none of the edits made to the files since:
// a place for a machine with a link, or that machine as a node
// ([Spec.AddDevice] also adds it to the spec's text). A map built from the spec
// has the open links' places too, and replaces no secret while an approved
// machine may have only its link's.
//
// One command at a time changes a space: it locks the key directory.
//
// The maps directory in there has what each map was built from ([Published.History]).
//
// # Editing a spec
//
// The edits ([Spec.Rename], [Spec.SetExit] and the rest) change the lines of a
// spec's text that they are about and keep all others, comments included.
//
// # A map that would cut nodes off
//
// The file also remembers the last map: each node's name, addresses, endpoints
// and reality server names, who dials whom, and the paths. A map that would
// leave nodes where neither it nor the next one could reach them through the
// network isn't built, unless forced (tpol-admin map build -force).
//
// A map travels between a member's node and one that runs closed off that are WireGuard peers, over the
// overlay. A path between them works, whichever of the two maps each node has,
// if both maps have it, its ends keep their IPv4 addresses in the space, and on
// each link the same end dials and an endpoint stays: for reality, each map's
// listener must also take the name the other map's dialer asks for. The nodes
// that are in both maps must hang together over such paths as they did over all
// of the last map's. Of the parts they fall into, the largest with one that runs closed off is
// the network, and the others are cut off. Where no part has one, the
// admin's computer's is the network: the maps go out from it. A node that stays alone
// in the space has nobody to be cut off from. One comparison covers this map and
// the next: what stays works before, while and after this one spreads, and the
// next build compares with this one. A file without the last map, or none, means
// there is nothing to compare with.
//
//archcheck:ports-only builds and opens the map files for the commands, which work without a database
package devmap
