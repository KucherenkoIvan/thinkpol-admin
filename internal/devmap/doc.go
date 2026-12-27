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
//	  name: home                # overlay names <node>.home.tpol.internal (devices)
//	  ipv4: 100.64.0.0/10       # overlay IPv4 network, inside 100.64.0.0/10; default: the space's own /24
//	  ipv6: fd12:3456:789a::/48 # ULA /48; default: the space's own, from space.key
//	lists:                      # optional: GeoIP list blobs (`tpol-admin lists build`)
//	  - name: ru
//	    file: lists/ru.geoip    # relative to the spec's directory
//	nodes:
//	  - name: server-1          # also names the node's key files
//	    kind: server            # server | device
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
//	    ingress: true           # devices may connect (servers; default false)
//	    relay: true             # paths may go through it (servers; default false)
//	    egress: true            # internet traffic may leave (servers; default false)
//	  - name: device-a
//	    kind: device
//	    lists: [ru]             # optional: the lists the node uses
//	    chains: [us]            # optional: chains besides those the rules and presets use
//	    lan: true               # other devices may have paths to it (devices; default true)
//	    tunnel: true            # it gets the rules, chains and presets (devices; default true)
//	    exit: us                # optional: the chain of its default rule and presets
//	    exits: [nl]             # optional: chains its member may pick in its place
//	paths:                      # [one end, relays..., other end]
//	  - [device-a, server-1]
//	  - [device-a, server-1, device-b]
//	  - [device-a, [server-1, server-2], server-3]   # a list: used in this order
//	  - [device-b, {fastest: [server-1, server-2]}, server-3]   # the fastest first
//	links:                      # optional: the transports two neighbours try, in this order
//	  - {between: [device-a, server-1], transports: [reality], fallback: [udp]}   # fallback: last, and never picked by the member
//	  - {between: [server-1, server-2], transports: [udp], by_egress_interface: [udp]}   # out by server-1's server.egress.interface
//	rules:                      # optional, every device's: first match wins
//	  - domain-suffix:example.ru -> direct
//	  - default -> chain:nl
//	chains:
//	  - {name: nl, exit_node: server-3}   # a server with egress: true
//	  - {name: us, exit_node: server-4}
//	presets: {domestic: ru, chain: nl}   # optional: what the presets use
//
// Values may use ${NAME}, filled from the environment by `tpol-admin map build`,
// for addresses known only at run time (the lab's, which Docker assigns).
// Errors name the file, line and column of what is wrong.
//
// # Derivation
//
//   - Addresses: nodes without a fixed overlay address keep the one they had
//     in the last map, else get the lowest free host address of the network,
//     in spec order. The networks are the spec's, else the space's own: a
//     /24 that follows from its id ([IPv4Network]), and the random ULA /48
//     `tpol-admin space keygen` stored in space.key.
//   - Listeners: without listen, one per transport, port and address family
//     of the node's endpoints, bound to every address of the family
//     (0.0.0.0 or ::), with the endpoint's settings. Only servers have
//     endpoints and listeners.
//   - Transports that the builder doesn't know, such as a plugin's: any name,
//     the settings' text passed on unread. Address and settings may be left
//     out. The nodes that use it need the transport, and skip the endpoint
//     without.
//   - Peers: the two ends of a path are WireGuard peers. Each gets its
//     neighbour on the path as a candidate first hop; several paths between
//     the same ends add first hops in the order the paths are written,
//     which is the order failover follows. A hop that is a list stands for
//     one path per member, so everything below holds for each. With fastest,
//     a device's entry nodes on the way to a server, both ends' sections say that
//     the device picks, and a relay's right behind the entry nodes that it follows.
//   - Routes: each node inside a path (a server with relay: true; devices
//     don't relay) routes to both ends through its neighbours. Routes in which a packet
//     could go round in circles, following any next hop toward one
//     destination, are refused, and so are those that could take a packet to
//     a relay that doesn't know the end it comes from, and drops it.
//   - P2P links: p2p in links, between a device and a server that may be
//     behind home routers, or between two devices, of which the one declared first
//     dials. It has no endpoint in nodes: the dialer's has the
//     other's address in the space instead, where the two ask each other for a way
//     past the routers. So they need a path to each other that works without it: one more
//     transport in the link, or a path through other servers. A server without
//     endpoints can have p2p as a link's only transport; a longer path through that
//     link needs one beside it too. No path goes through a device.
//   - Help from outside the space (stun, nostr): in the sections of nodes with a
//     p2p link, with the addresses that the names have when the map is built. A name
//     without one is left out; if none of a kind has one, no map is built.
//   - Links: every pair of neighbours on a path is linked once. A device
//     dials the server, which must have ingress on, so no device's section
//     has the address of a server with ingress off; of two servers, the one
//     declared first dials. The
//     dialer's link lists the other node's endpoints, all or those of links; the
//     dialed node gets an inbound link per transport of these.
//   - Credentials: one random secret per link and transport: the dialer's
//     credential and the listener's verifier, the same bytes (udp's shared
//     secret, reality's 8-byte short id). The next maps keep it: see Link
//     secrets.
//   - Reality: each server with reality endpoints gets a listener key, an
//     X25519 key kept from map to map like the secrets; its reality
//     listeners' settings carry it with the target and server names, and
//     a dialer's reality endpoints the first server name, its public key
//     and the chrome fingerprint.
//   - Names: with a space name, each device's section holds it, the
//     device's own name and its peers' (a node is named only to the
//     devices that have it as a peer); servers' sections hold no names.
//   - Rules: every device's section gets the space's rules, with its own exit in
//     the default one, unless its tunnel is
//     off; then it also gets no chains, and keeps its paths to every exit node. One
//     without any path gets block for what they send through a chain.
//   - Chains: a device gets those the rules and presets use and those its
//     node names in chains and exits, and needs a path to the exit node of each. Its paths to other
//     chains' exit nodes are left out before anything is derived from them, so
//     neither section knows of the other node; an exit node that is also inside
//     a path the device keeps stays visible as what it is there.
//   - Overlay MTU: both ends of a path get the smallest budget of the links
//     between servers further on, over all their endpoints: the ends can't
//     see those links, and a relay drops what is too long for one.
//   - Ids: random, made by `thinkpol keygen` and kept in the node's files.
//   - Lists: ReadLists reads each list's file and checks it is a GeoIP list
//     blob. The header lists every list, unnamed (the availability set
//     servers hold and pass on); a node's section names the lists in its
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
// at a time, a dialer's previous secret always goes with its server's previous
// key, and a link added in between has its first secret for less than 30 days.
// Without new maps nothing is replaced.
//
// The file is written before the map. A crash in between leaves secrets no node
// has as the current ones and the nodes' own as the previous ones, and the next
// build makes a map of them.
//
// # Links
//
// The file also holds what the last map was built from ([Published]): the spec
// with its variables, the lists' hashes and the nodes' public keys. So the next
// map can have one change in it and none of the edits made to the files since:
// a place for a machine with a link, or that machine as a device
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
// A map travels between a device and a server that are WireGuard peers, over the
// overlay. A path between them works, whichever of the two maps each node has,
// if both maps have it, its ends keep their IPv4 addresses in the space, and on
// each link the same end dials and an endpoint stays: for reality, each map's
// listener must also take the name the other map's dialer asks for. The nodes
// that are in both maps must hang together over such paths as they did over all
// of the last map's. Of the parts they fall into, the largest with a server is
// the network, and the others are cut off. One comparison covers this map and
// the next: what stays works before, while and after this one spreads, and the
// next build compares with this one. A file without the last map, or none, means
// there is nothing to compare with.
//
//archcheck:ports-only builds and opens the map files for the commands, which work without a database
package devmap
