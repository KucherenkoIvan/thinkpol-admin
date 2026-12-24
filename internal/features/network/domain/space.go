package domain

import (
	"cmp"
	"fmt"
	"math"
	"reflect"
	"slices"
	"strings"
	"time"
)

// Space is everything the app knows about one network. The maps and what is
// ahead come from the space's folder each time; the rest is saved.
type Space struct {
	Name  string
	Draft Network
	// Maps are the published ones, the live one first.
	Maps []Map `json:"-"`
	// Ahead is what a map of the draft would do.
	Ahead Ahead `json:"-"`
	// Read is the spec's text as it is in the folder. Reread says that somebody
	// else wrote it since the draft was saved; Broken is why it says no network.
	// The draft is the last one that did, then.
	Read   string `json:"-"`
	Reread bool   `json:"-"`
	Broken string `json:"-"`
	// Places stay when a node goes, for when it comes back. They are no part
	// of a change, and undo leaves them alone.
	Places map[NodeID]Place
	// Added counts the devices added here, to name the next.
	Added int

	Past, Future []Network // the drafts Undo and Redo go to, the nearest last
}

type Map struct {
	Version int // counts from 1
	// First and Last are the builder's versions that say the same, as a map with
	// only a link's place in it does.
	First, Last uint64
	Title       string
	Network     Network
}

type Ahead struct {
	// Problem is why no map can be built.
	Problem   string
	CutOff    []CutOff
	Reconnect []Pair
	// Unseen: the draft differs in what the canvas doesn't show, too. Seen is a
	// spec without that, if there is one.
	Unseen bool
	Seen   string
}

type CutOff struct {
	ID     NodeID
	Reason string
}

type Place struct{ X, Y float64 }

const (
	maxDistance = 1_000_000 // from the canvas's origin along each axis
	keptDrafts  = 50

	columnWidth  = 352 // from a column of devices to the servers
	deviceColumn = 280 // from one column of devices to the next
	deviceRow    = 104
	serverRow    = 140
	perColumn    = 8
)

// SpreadTime is how long a map is shown as on its way, at most.
const SpreadTime = time.Minute

// Action changes the space or refuses, and then leaves it alone.
type Action func(*Space) error

func (s Space) live() Network { return s.Maps[0].Network }

func (s Space) changes() []Change {
	all := changes(s.live(), s.Draft)
	if s.Ahead.Unseen {
		all = append(all, Change{ID: "spec:", Sign: "·", Words: words("spec.yaml", "other settings"), takeBack: func(n *Network) error {
			if s.Ahead.Seen == "" {
				return refuse("take it back in the file")
			}
			n.Source = s.Ahead.Seen
			return nil
		}})
	}
	return all
}

// Title says what a map changed.
func Title(was, now Network) string { return title(changes(was, now)) }

func title(changes []Change) string {
	if len(changes) == 0 {
		return "other settings"
	}
	title := changes[0].text()
	if changes[0].Sign == "−" {
		title = "− " + title
	}
	if len(changes) > 1 {
		title += fmt.Sprintf(" and %d more", len(changes)-1)
	}
	return title
}

// Edit makes the next draft; the one before is what Undo goes back to.
func (s *Space) Edit(edit Edit) error {
	if s.Broken != "" {
		return refuse(s.Broken)
	}
	next, err := s.Draft.with(edit)
	if err != nil {
		return err
	}
	same := next
	if same.Source == "" {
		same.Source = s.Draft.Source
	}
	if reflect.DeepEqual(same, s.Draft) {
		return nil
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
	if s.Broken != "" {
		return refuse(s.Broken)
	}
	if len(*from) == 0 {
		return nil // the key was pressed once more
	}
	*to = append(*to, s.Draft)
	s.Draft = (*from)[len(*from)-1]
	*from = (*from)[:len(*from)-1]
	return nil
}

// Add puts a new device at a place, or without one below the others. It isn't in
// the space until it joins.
func (s *Space) Add(at *Place) (NodeID, error) {
	place := s.freePlace(Device)
	if at != nil {
		place = *at
	}
	s.Added++
	id := NodeID(fmt.Sprintf("n%d", s.Added))
	if err := s.put(id, place); err != nil {
		return "", err
	}
	node := Node{ID: id, Kind: Device, Icon: "laptop", Name: s.freeName("laptop"), Invite: &Invite{}}
	return id, s.Edit(edit(func(n *Network) { n.Nodes = append(n.Nodes, node) }))
}

// Placed gives every node a place that has none yet.
func (s *Space) Placed() {
	if len(s.Places) == 0 {
		s.Places = map[NodeID]Place{}
		_ = s.Arrange()
	}
	for _, n := range slices.Concat(s.Draft.Nodes, s.live().Nodes) {
		if _, ok := s.Places[n.ID]; !ok {
			s.Places[n.ID] = s.freePlace(n.Kind)
		}
	}
}

func (s Space) freePlace(kind Kind) Place {
	free := Place{}
	if kind == Server {
		free.X = columnWidth
	}
	first := true
	for _, n := range s.Draft.Nodes {
		if p, ok := s.Places[n.ID]; ok && n.Kind == kind {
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
		*n = to.Clone()
		n.KeepWaiting(s.Draft)
	})
}

// KeepWaiting takes over the devices that wait to join.
func (n *Network) KeepWaiting(from Network) {
	for _, o := range from.Nodes {
		if o.Invite != nil && n.node(o.ID) == nil {
			n.copyNode(from, o.ID)
		}
	}
}

// KeepOldAddresses adds the live address to every server that moved, when that
// cuts somebody off.
func (s *Space) KeepOldAddresses() error {
	return s.Edit(edit(func(n *Network) {
		for _, id := range s.movedAway() {
			server, was := n.node(id), s.live().node(id)
			for _, e := range was.Endpoints {
				if e.Addr == was.addresses()[0] && !slices.Contains(server.Endpoints, e) {
					server.Endpoints = append(server.Endpoints, e)
				}
			}
		}
	}))
}

func (s Space) movedAway() []NodeID {
	var moved []NodeID
	for _, now := range s.Draft.Nodes {
		was := s.live().node(now.ID)
		if len(s.Ahead.CutOff) > 0 && was != nil && len(now.addresses()) > 0 && len(was.addresses()) > 0 &&
			!slices.Contains(now.addresses(), was.addresses()[0]) && now.port() == was.port() {
			moved = append(moved, now.ID)
		}
	}
	return moved
}

func (s Space) cantBuild() string { return cmp.Or(s.Broken, s.Ahead.Problem) }

// Unsent says that the last map was built and this machine doesn't have it.
func (s Space) Unsent(h Health, now time.Time) bool {
	build, known := h.Builds[h.Self]
	return known && build < s.Maps[0].Last && !s.onItsWay(h, now)
}

// onItsWay lasts until every machine that is known has the last map, a minute at
// most.
func (s Space) onItsWay(h Health, now time.Time) bool {
	if now.Sub(h.Sent) > SpreadTime {
		return false
	}
	for id, build := range h.Builds {
		if s.live().node(id) != nil && build < s.Maps[0].Last {
			return true
		}
	}
	return false
}

// CheckPublish refuses a map that the owner wouldn't want. Anyway is their answer
// to who would be cut off.
func (s Space) CheckPublish(h Health, now time.Time, anyway bool) error {
	switch {
	case h.Problem != "":
		return refuse(h.Problem)
	case h.Self == "":
		return refuse("this machine isn't connected")
	case s.onItsWay(h, now):
		return refuse("a map is on its way")
	case s.Unsent(h, now):
		return nil
	case s.cantBuild() != "":
		return refuse(s.cantBuild())
	case len(s.changes()) == 0:
		return refuse("nothing to publish")
	case s.Draft.node(h.Self) == nil:
		return refuse("this machine would leave the space")
	}
	var names []string
	for _, c := range s.Ahead.CutOff {
		if c.ID == h.Self {
			return refuse("this machine would be cut off")
		}
		names = append(names, s.Draft.node(c.ID).Name)
	}
	if len(names) > 0 && !anyway {
		return refuse("it would cut off " + strings.Join(names, ", "))
	}
	return nil
}

// Published forgets the drafts before.
func (s *Space) Published() error {
	s.Past, s.Future = nil, nil
	return nil
}

// Number is the map that a machine with a builder's version runs, 0 for one the
// app doesn't have.
func (s Space) number(build uint64) int {
	for _, m := range s.Maps {
		if m.First <= build && build <= m.Last {
			return m.Version
		}
	}
	return 0
}
