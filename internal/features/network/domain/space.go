package domain

import (
	"fmt"
	"maps"
	"reflect"
	"slices"
	"time"

	"github.com/KucherenkoIvan/go-kernel/ddd"
)

// Space is one network with its draft beside the published maps. It is part
// saved, and part what its folder says each time.
type Space struct {
	ddd.EventRecorder[ddd.DomainEvent]
	state  SpaceSnapshot
	reread bool // somebody else wrote the spec since the draft was saved
}

type SpaceSnapshot struct {
	Saved
	Folder
}

// Saved is what the folder has no place for.
type Saved struct {
	// Draft is with the devices that wait to join.
	Draft        Network
	Past, Future []Network // the drafts Undo and Redo go to, the nearest last
	// Positions stay when a node goes, for when it comes back. They are no part
	// of a change, and undo leaves them alone.
	Positions map[NodeID]Position
	// Added counts the devices added here, to name the next.
	Added int
}

// Folder is what the space's folder says.
type Folder struct {
	Name string
	Text string // the spec's
	// Broken is why the text says no network. Shown is what the last one that did says.
	Broken string
	Shown  Network
	// Maps are the published ones, the live one first.
	Maps   []Map
	Places []Place
	// Ahead is what a map of the draft would do.
	Ahead Ahead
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

const keptDrafts = 50

// RestoreSpace puts together what was saved and what the folder says now.
// Somebody else may write the spec at any time. Their text wins: it becomes the
// draft, and the drafts before it are gone.
func RestoreSpace(state SpaceSnapshot, now time.Time) *Space {
	s := &Space{state: state}
	source := state.Draft.Source
	if state.Broken == "" && source != state.Text {
		s.reread = source != ""
		s.state.Past, s.state.Future = nil, nil
	}
	if state.Broken == "" || source == "" {
		s.state.Draft = state.Shown.Clone()
		s.state.Draft.keepWaiting(state.Draft)
	}
	s.state.Positions = maps.Clone(state.Positions)
	if s.state.Positions == nil {
		s.state.Positions = map[NodeID]Position{}
	}
	s.settle(now)
	return s
}

// Snapshot is a copy. The networks in it are shared: no edit changes one in place.
func (s *Space) Snapshot() SpaceSnapshot {
	state := s.state
	state.Positions = maps.Clone(state.Positions)
	state.Past, state.Future = slices.Clone(state.Past), slices.Clone(state.Future)
	return state
}

func (s *Space) changed() { s.PushEvent(NewSpaceChangedEvent()) }

// CheckSeen refuses once after somebody else wrote the spec: what is asked was
// meant for what the admin saw.
func (s *Space) CheckSeen() error {
	if s.reread {
		return specChanged()
	}
	return nil
}

// CheckUnchanged refuses to go on when the folder says something else by now.
func (s *Space) CheckUnchanged(text, broken string) error {
	if text != s.state.Text || broken != s.state.Broken {
		return specChanged()
	}
	return nil
}

// TakeIn keeps what the folder says now.
func (s *Space) TakeIn() error {
	s.changed()
	return nil
}

// Action changes the space or refuses, and then leaves it alone.
type Action func(*Space) error

func (s *Space) Live() Network { return s.state.Maps[0].Network }

func (s *Space) Changes() []Change {
	all := changes(s.Live(), s.state.Draft)
	if s.state.Ahead.Unseen {
		all = append(all, Change{ID: "spec:", Sign: "·", Words: words("spec.yaml", "other settings"), takeBack: func(n *Network) error {
			if s.state.Ahead.Seen == "" {
				return refuse("take it back in the file")
			}
			n.Source = s.state.Ahead.Seen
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
	if s.state.Broken != "" {
		return refuse(s.state.Broken)
	}
	next, err := s.state.Draft.with(edit)
	if err != nil {
		return err
	}
	same := next
	if same.Source == "" {
		same.Source = s.state.Draft.Source
	}
	if reflect.DeepEqual(same, s.state.Draft) {
		return nil
	}
	s.state.Past, s.state.Future = append(s.state.Past, s.state.Draft), nil
	if len(s.state.Past) > keptDrafts {
		s.state.Past = s.state.Past[1:]
	}
	s.state.Draft = next
	s.changed()
	return nil
}

// Do is an edit as an action.
func Do(edit Edit) Action { return func(s *Space) error { return s.Edit(edit) } }

func (s *Space) Undo() error { return s.step(&s.state.Past, &s.state.Future) }
func (s *Space) Redo() error { return s.step(&s.state.Future, &s.state.Past) }

func (s *Space) step(from, to *[]Network) error {
	if s.state.Broken != "" {
		return refuse(s.state.Broken)
	}
	if len(*from) == 0 {
		return nil // the key was pressed once more
	}
	*to = append(*to, s.state.Draft)
	s.state.Draft = (*from)[len(*from)-1]
	*from = (*from)[:len(*from)-1]
	s.changed()
	return nil
}

// TakeBack undoes one line of the list of changes.
func (s *Space) TakeBack(change string) error {
	c := find(s.Changes(), func(c Change) bool { return c.ID == change })
	if c == nil {
		return &NotFoundError{}
	}
	return s.Edit(c.takeBack)
}

func (s *Space) TakeAllBack() error {
	return s.Edit(s.goBack(s.Live()))
}

// Restore makes an earlier map the draft, so what it changes is seen first.
func (s *Space) Restore(version int) error {
	m := find(s.state.Maps, func(m Map) bool { return m.Version == version })
	if m == nil {
		return &NotFoundError{}
	}
	return s.Edit(s.goBack(m.Network))
}

// goBack leaves the devices that wait to join: they are in no map.
func (s *Space) goBack(to Network) Edit {
	return edit(func(n *Network) {
		*n = to.Clone()
		n.keepWaiting(s.state.Draft)
	})
}

// keepWaiting takes over the devices that wait to join.
func (n *Network) keepWaiting(from Network) {
	for _, o := range from.Nodes {
		if o.Invite != nil && n.Node(o.ID) == nil {
			n.copyNode(from, o.ID)
		}
	}
}
