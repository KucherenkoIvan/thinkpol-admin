package domain

import (
	"fmt"
	"math"
	"net/netip"
	"reflect"
	"slices"
	"time"
)

// Space is everything the app knows about one network and saves.
type Space struct {
	Name string
	// Self is the machine the app runs on: new maps go out from it.
	Self  NodeID
	Draft Network
	// Maps are the published ones, the live one first.
	Maps []Map
	// Publishing lasts until every machine that can has taken the live map.
	Publishing bool
	// Has is the version of the map each published machine works by.
	Has     map[NodeID]int
	Invites map[NodeID]Invite
	// Places stay when a node goes, for when it comes back. They are no part
	// of a change, and undo leaves them alone.
	Places map[NodeID]Place

	Past, Future []Network // the drafts Undo and Redo go to, the nearest last
}

type Map struct {
	Version int
	At      time.Time
	Title   string
	Network Network
}

type InviteState string

const (
	InviteMaking  InviteState = "making"
	InviteReady   InviteState = "ready"
	InviteOpened  InviteState = "opened"
	InviteExpired InviteState = "expired"
)

// Invite is the link by which a new device joins.
type Invite struct {
	State   InviteState
	URL     string
	Expires time.Time
	Code    string // shown on both screens once somebody opened the link
}

type Place struct{ X, Y float64 }

const (
	maxDistance = 1_000_000 // from the canvas's origin along each axis
	maxNodes    = 30
	keptMaps    = 50
	keptDrafts  = 50

	columnWidth  = 352 // from a column of devices to the servers
	deviceColumn = 280 // from one column of devices to the next
	deviceRow    = 104
	serverRow    = 140
	perColumn    = 8
)

// Action changes the space or refuses, and then leaves it alone.
type Action func(*Space) error

func (s Space) live() Network { return s.Maps[0].Network }

// joined says that the node was in a published map, so it has its keys.
func (s Space) joined(id NodeID) bool {
	return slices.ContainsFunc(s.Maps, func(m Map) bool { return m.Network.node(id) != nil })
}

// waiting is a new device that hasn't joined: no map holds it yet.
func (s Space) waiting(id NodeID) bool {
	n := s.Draft.node(id)
	return n != nil && n.Kind == Device && !s.joined(id)
}

func (s Space) changes() []Change { return changes(s.live(), s.Draft, s.waiting) }

// Edit makes the next draft; the one before is what Undo goes back to.
func (s *Space) Edit(edit Edit) error {
	next, err := s.Draft.with(edit)
	if err != nil || reflect.DeepEqual(next, s.Draft) {
		return err
	}
	s.Past, s.Future = append(s.Past, s.Draft), nil
	if len(s.Past) > keptDrafts {
		s.Past = s.Past[1:]
	}
	s.Draft = next
	return nil
}

// Do is an edit as an action.
func Do(edit Edit) Action { return func(s *Space) error { return s.Edit(edit) } }

func (s *Space) Undo() error { return s.step(&s.Past, &s.Future) }
func (s *Space) Redo() error { return s.step(&s.Future, &s.Past) }

func (s *Space) step(from, to *[]Network) error {
	if len(*from) == 0 {
		return nil // the key was pressed once more
	}
	*to = append(*to, s.Draft)
	s.Draft = (*from)[len(*from)-1]
	*from = (*from)[:len(*from)-1]
	return nil
}

// Add puts a new node at a place, or without one below its own kind.
func (s *Space) Add(kind Kind, at *Place) (NodeID, error) {
	if kind != Server && kind != Device {
		return "", &NotFoundError{}
	}
	if len(s.Draft.Nodes) >= maxNodes {
		return "", refuse(fmt.Sprintf("a network has at most %d machines", maxNodes))
	}
	place := s.freePlace(kind)
	if at != nil {
		place = *at
	}
	id := NodeID(fmt.Sprintf("n%d", len(s.Places)+1)) // places only grow
	if err := s.put(id, place); err != nil {
		return "", err
	}
	node := Node{ID: id, Kind: kind, Icon: "laptop", Name: s.freeName("laptop"), IPv4: s.freeIPv4()}
	if kind == Server {
		node.Icon, node.Name, node.Camouflage = "server", s.freeName("server"), "www.example.com"
		node.Endpoints = []Endpoint{{Transport: "reality", Port: 443}, {Transport: "udp", Port: 443}}
	}
	return id, s.Edit(edit(func(n *Network) { n.Nodes = append(n.Nodes, node) }))
}

func (s Space) freePlace(kind Kind) Place {
	free := Place{}
	if kind == Server {
		free.X = columnWidth
	}
	first := true
	for _, n := range s.Draft.Nodes {
		if n.Kind == kind {
			p := s.Places[n.ID]
			if first {
				free = p
			}
			free.Y, first = max(free.Y, p.Y), false
		}
	}
	if !first {
		free.Y += deviceRow
	}
	return free
}

func (s Space) freeName(base string) string {
	for i, name := 2, base; ; i++ {
		taken := func(n Node) bool { return n.Name == name }
		if find(s.Draft.Nodes, taken) == nil && find(s.live().Nodes, taken) == nil {
			return name
		}
		name = fmt.Sprintf("%s-%d", base, i)
	}
}

// freeIPv4 was in none of the maps kept: each of them can be restored.
func (s Space) freeIPv4() netip.Addr {
	for addr := netip.MustParseAddr("100.64.0.1"); ; addr = addr.Next() {
		taken := func(n Network) bool { return find(n.Nodes, func(o Node) bool { return o.IPv4 == addr }) != nil }
		if !taken(s.Draft) && !slices.ContainsFunc(s.Maps, func(m Map) bool { return taken(m.Network) }) {
			return addr
		}
	}
}

func (s *Space) Move(id NodeID, to Place) error {
	if s.Draft.node(id) == nil && s.live().node(id) == nil {
		return &NotFoundError{}
	}
	return s.put(id, to)
}

func (s *Space) put(id NodeID, to Place) error {
	if math.Abs(to.X) > maxDistance || math.Abs(to.Y) > maxDistance {
		return refuse("too far")
	}
	if s.Places == nil {
		s.Places = map[NodeID]Place{}
	}
	s.Places[id] = to
	return nil
}

// Arrange puts devices on the left and servers beside them.
func (s *Space) Arrange() error {
	devices, servers := 0, 0
	for _, n := range s.Draft.Nodes {
		if n.Kind == Device {
			devices++
		} else {
			servers++
		}
	}
	columns := max(1, (devices+perColumn-1)/perColumn)
	rows := (devices + columns - 1) / columns
	device, server := 0, 0
	for _, n := range s.Draft.Nodes {
		if n.Kind == Device {
			column := device / rows
			// every other column is half a row lower, so that links pass between
			s.Places[n.ID] = Place{X: float64(column * deviceColumn), Y: float64(device%rows*deviceRow + column%2*deviceRow/2)}
			device++
		} else {
			s.Places[n.ID] = Place{
				X: float64((columns-1)*deviceColumn + columnWidth),
				Y: float64((rows-1)*deviceRow/2 - (servers-1)*serverRow/2 + server*serverRow),
			}
			server++
		}
	}
	return nil
}

// TakeBack undoes one line of the list of changes.
func (s *Space) TakeBack(change string) error {
	c := find(s.changes(), func(c Change) bool { return c.ID == change })
	if c == nil {
		return &NotFoundError{}
	}
	return s.Edit(c.takeBack)
}

func (s *Space) TakeAllBack() error {
	return s.Edit(s.goBack(s.live()))
}

// Restore makes an earlier map the draft, so what it changes is seen first.
func (s *Space) Restore(version int) error {
	m := find(s.Maps, func(m Map) bool { return m.Version == version })
	if m == nil {
		return &NotFoundError{}
	}
	return s.Edit(s.goBack(m.Network))
}

// goBack leaves the devices that wait to join: they are in no map.
func (s Space) goBack(to Network) Edit {
	return edit(func(n *Network) {
		*n = to.clone()
		for _, o := range s.Draft.Nodes {
			if s.waiting(o.ID) {
				n.copyNode(s.Draft, o.ID)
			}
		}
	})
}

// KeepOldAddresses adds the live address to every server that would be cut
// off for having a new one.
func (s *Space) KeepOldAddresses() error {
	return s.Edit(edit(func(n *Network) {
		for _, id := range s.movedAway() {
			server := n.node(id)
			server.setAddresses(server.addresses()[0], s.live().node(id).addresses()[0])
		}
	}))
}

func (s Space) movedAway() []NodeID {
	return slices.DeleteFunc(cutOff(s.live(), s.Draft, s.Self), func(id NodeID) bool {
		now, was := s.Draft.node(id), s.live().node(id)
		return now.Kind != Server || now.addresses()[0] == was.addresses()[0] || now.port() != was.port()
	})
}

func (s *Space) Publish(now time.Time) error {
	if s.Publishing {
		return refuse("a map is on its way")
	}
	changes := s.changes()
	if len(changes) == 0 {
		return refuse("nothing to publish")
	}
	title := changes[0].text()
	if changes[0].Sign == "−" {
		title = "− " + title
	}
	if len(changes) > 1 {
		title += fmt.Sprintf(" and %d more", len(changes)-1)
	}
	next := s.Draft.clone()
	for _, n := range s.Draft.Nodes {
		if s.waiting(n.ID) {
			next.remove(n.ID)
		}
	}
	s.publish(next, title, now)
	return nil
}

func (s *Space) publish(next Network, title string, now time.Time) {
	s.Maps = append([]Map{{Version: s.Maps[0].Version + 1, At: now, Title: title, Network: next}}, s.Maps...)
	s.Maps = s.Maps[:min(len(s.Maps), keptMaps)]
	s.Past, s.Future, s.Publishing = nil, nil, true
	for id := range s.Has {
		if next.node(id) == nil {
			delete(s.Has, id)
		}
	}
}

// Approve lets the device whose link was opened in, with a map that has
// nothing else new.
func (s *Space) Approve(id NodeID, now time.Time) error {
	if s.Draft.node(id) == nil || s.Invites[id].State != InviteOpened {
		return &NotFoundError{}
	}
	if s.Publishing {
		return refuse("a map is on its way")
	}
	next := s.live().clone()
	next.copyNode(s.Draft, id)
	if !next.linked(id) {
		return refuse("it has no link to a published server")
	}
	if err := next.checkNames(); err != nil {
		return err // the published map still has the other one
	}
	delete(s.Invites, id)
	s.publish(next, s.Draft.node(id).Name, now)
	return nil
}

func (s *Space) Decline(id NodeID) error {
	return s.setInvite(id, InviteOpened, Invite{State: InviteExpired})
}

func (s *Space) NewInvite(id NodeID) error {
	return s.setInvite(id, InviteExpired, Invite{State: InviteMaking})
}

// What follows is what the machines and the maker of links report.

func (s *Space) InviteMade(id NodeID, url string, expires time.Time) error {
	return s.setInvite(id, InviteMaking, Invite{State: InviteReady, URL: url, Expires: expires})
}

func (s *Space) InviteWasOpened(id NodeID, code string) error {
	return s.setInvite(id, InviteReady, Invite{State: InviteOpened, Code: code})
}

func (s *Space) InviteHasExpired(id NodeID) error {
	return s.setInvite(id, InviteReady, Invite{State: InviteExpired})
}

func (s *Space) setInvite(id NodeID, from InviteState, to Invite) error {
	if s.Invites[id].State != from {
		return &NotFoundError{}
	}
	s.Invites[id] = to
	return nil
}

// Took is a machine saying which map it works by now.
func (s *Space) Took(id NodeID, version int) error {
	if s.live().node(id) == nil {
		return &NotFoundError{}
	}
	if s.Has == nil {
		s.Has = map[NodeID]int{}
	}
	s.Has[id] = version
	return nil
}

func (s *Space) FinishPublishing() error {
	s.Publishing = false
	return nil
}

// Behind are the machines that don't have the live map and can still get it.
// One whose only way in went with a map it hasn't seen can't.
func (s Space) Behind() []NodeID {
	var behind []NodeID
	for _, n := range s.live().Nodes {
		has := s.Has[n.ID]
		if has == s.Maps[0].Version {
			continue
		}
		if was := find(s.Maps, func(m Map) bool { return m.Version == has }); has != 0 &&
			(was == nil || slices.Contains(cutOff(was.Network, s.live(), s.Self), n.ID)) {
			continue
		}
		behind = append(behind, n.ID)
	}
	return behind
}

func (s Space) IsDevice(id NodeID) bool {
	n := s.live().node(id)
	return n != nil && n.Kind == Device
}
