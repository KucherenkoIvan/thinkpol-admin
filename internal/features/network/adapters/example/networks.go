// Package example is a made-up network and the machines in it, to try the app
// on until it reads a real space.
package example

import (
	"fmt"
	"net/netip"
	"time"

	"github.com/KucherenkoIvan/thinkpol-admin/internal/features/network/domain"
)

type builder struct {
	domain.Network
	hosts int
}

func (b *builder) node(id domain.NodeID, kind domain.Kind, icon string) *domain.Node {
	b.hosts++
	b.Nodes = append(b.Nodes, domain.Node{ID: id, Name: string(id), Kind: kind, Icon: icon, IPv4: netip.AddrFrom4([4]byte{100, 64, 0, byte(b.hosts)})})
	return &b.Nodes[len(b.Nodes)-1]
}

func (b *builder) server(id domain.NodeID, addr, camouflage string) {
	n := b.node(id, domain.Server, "server")
	n.Camouflage = camouflage
	for _, transport := range []string{"reality", "udp"} {
		n.Endpoints = append(n.Endpoints, domain.Endpoint{Transport: transport, Addr: netip.MustParseAddr(addr), Port: 443})
	}
	b.Chains = append(b.Chains, domain.Chain{Name: string(id), Hops: [][]domain.NodeID{{id}}})
}

func (b *builder) device(id domain.NodeID, icon string, exit domain.NodeID) {
	b.node(id, domain.Device, icon).Chain = string(exit)
}

func (b *builder) link(from, to domain.NodeID, transports ...string) {
	l := domain.Link{Pair: domain.Between(from, to)}
	for _, t := range transports {
		l.Transports = append(l.Transports, domain.Transport{Name: t})
	}
	b.Links = append(b.Links, l)
}

// space has the network as map 12, the same without its newest device as 11,
// and that without its sites as 10.
func (b *builder) space(newest domain.NodeID, now time.Time) domain.Space {
	s := domain.Space{
		Name: "example", Self: "laptop", Draft: b.Network, Has: map[domain.NodeID]int{}, Places: map[domain.NodeID]domain.Place{},
		Maps: []domain.Map{{Version: 12, At: now.Add(-2 * time.Hour), Title: string(newest), Network: b.Network}},
	}
	for _, n := range b.Nodes {
		s.Has[n.ID] = 12
	}
	_ = s.Arrange()
	before := func(title string, ago time.Duration, act domain.Action) {
		if err := act(&s); err != nil {
			panic(err) // a mistake in this file
		}
		s.Maps = append(s.Maps, domain.Map{Version: s.Maps[len(s.Maps)-1].Version - 1, At: now.Add(-ago), Title: title, Network: s.Draft})
	}
	before("sites through relay", 26*time.Hour, domain.Do(domain.Remove(newest)))
	before("nas", 80*time.Hour, domain.Do(func(n *domain.Network) error {
		n.Rules = nil
		return nil
	}))
	s.Draft, s.Past = b.Network, nil
	return s
}

// Small has 5 machines.
func Small(now time.Time) domain.Space {
	b := &builder{}
	b.device("laptop", "laptop", "relay-home")
	b.device("desktop", "pc", "relay-home")
	b.device("nas", "box", "relay-home")
	b.server("relay-home", "192.0.2.10", "www.example.net")
	b.server("relay", "198.51.100.7", "www.example.org")
	for _, d := range b.Nodes[:3] {
		b.link(d.ID, "relay-home", "udp", "reality")
		b.link(d.ID, "relay", "reality", "udp")
	}
	b.link("relay-home", "relay", "reality", "udp")
	b.Rules = []domain.Rule{{Site: "example.com", Chain: "relay"}, {Site: "example.org", Chain: "relay"}}
	b.Talks = []domain.Pair{domain.Between("laptop", "nas"), domain.Between("laptop", "desktop"), domain.Between("desktop", "nas")}
	return b.space("desktop", now)
}

// Large has 28: every device is linked to two of the four servers.
func Large(now time.Time) domain.Space {
	b := &builder{}
	servers := []domain.NodeID{"relay-home", "relay", "relay-2", "relay-3"}
	icons := []string{"laptop", "phone", "pc", "box"}
	names := map[string]string{"laptop": "laptop", "phone": "phone", "pc": "desktop", "box": "nas"}
	for i := range 24 {
		icon := icons[i%len(icons)]
		id := names[icon]
		if n := i/len(icons) + 1; n > 1 {
			id = fmt.Sprintf("%s-%d", id, n)
		}
		b.device(domain.NodeID(id), icon, servers[i/len(icons)%len(servers)])
	}
	b.server("relay-home", "192.0.2.10", "www.example.net")
	b.server("relay", "198.51.100.7", "www.example.org")
	b.server("relay-2", "198.51.100.8", "www.example.org")
	b.server("relay-3", "203.0.113.9", "www.example.com")
	for i, d := range b.Nodes[:24] {
		first := i / len(icons) % len(servers)
		b.link(d.ID, servers[first], "udp", "reality")
		b.link(d.ID, servers[(first+1)%len(servers)], "reality", "udp")
		if i > 0 && i%3 == 0 {
			b.Talks = append(b.Talks, domain.Between("laptop", d.ID))
		}
	}
	for i := range servers {
		for j := range i {
			b.link(servers[j], servers[i], "reality", "udp")
		}
	}
	b.Rules = []domain.Rule{{Site: "example.com", Chain: "relay"}, {Site: "example.org", Chain: "relay"}}
	return b.space("nas-6", now)
}
