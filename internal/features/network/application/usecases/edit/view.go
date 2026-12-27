package edit

import (
	"cmp"
	"slices"
	"strconv"
	"time"

	"github.com/KucherenkoIvan/thinkpol-admin/internal/features/network/domain"
)

// View is all the page draws: the published network and the draft over each
// other, with every rule already applied. Times are Unix milliseconds, 0 for
// none.
type View struct {
	Name       string       `json:"name"`
	Problem    string       `json:"problem"` // why nothing is known of the machines
	Version    int          `json:"version"` // of the last map
	Publishing bool         `json:"publishing"`
	Machines   int          `json:"machines"`
	Online     int          `json:"online"` // of those that are known
	Known      int          `json:"known"`  // machines whose map is known
	UpToDate   int          `json:"upToDate"`
	Alarms     []Alarm      `json:"alarms"`
	Nodes      []NodeView   `json:"nodes"`
	Links      []LinkView   `json:"links"`
	Talks      []TalkView   `json:"talks"`
	Routes     []Route      `json:"routes"`
	Exits      []Exit       `json:"exits"`
	Changes    []Change     `json:"changes"`
	Reconnect  []string     `json:"reconnect"`
	CutOff     []string     `json:"cutOff"`
	Unsent     bool         `json:"unsent"`    // the last map is built and not out
	CantBuild  string       `json:"cantBuild"` // why no map can be made
	MovedAway  bool         `json:"movedAway"` // some are cut off for a new address
	Maps       []MapSummary `json:"maps"`
	CanUndo    bool         `json:"canUndo"`
	CanRedo    bool         `json:"canRedo"`
}

// State is of a thing on the drawing: in both maps, or in one.
type State string

const (
	Live    State = "live"
	New     State = "new"
	Gone    State = "gone"
	Changed State = "changed"
)

func state(before, now, same bool) State {
	switch {
	case !before:
		return New
	case !now:
		return Gone
	case !same:
		return Changed
	}
	return Live
}

type Alarm struct {
	On      string   `json:"on"` // a node or a pair
	Name    string   `json:"name"`
	Since   int64    `json:"since"`
	Affects []string `json:"affects"`
}

type NodeView struct {
	ID       domain.NodeID `json:"id"`
	Name     string        `json:"name"`
	Kind     domain.Kind   `json:"kind"`
	Icon     string        `json:"icon"`
	X        float64       `json:"x"`
	Y        float64       `json:"y"`
	State    State         `json:"state"`
	CutOff   bool          `json:"cutOff"`
	Has      int           `json:"has"`      // the version of its map, 0 if that is unknown
	UpToDate bool          `json:"upToDate"` // with the newest one, even while it is going out
	// domain.Network and Overlay are what the card says in each layer.
	Network    string        `json:"network"`
	Overlay    string        `json:"overlay"`
	Hostname   string        `json:"hostname"`
	IPv4       string        `json:"ipv4"`
	Settings   []Setting     `json:"settings"`
	OldAddress string        `json:"oldAddress"` // kept beside the new one
	Exit       domain.NodeID `json:"exit"`
	Waiting    bool          `json:"waiting"` // for its owner to join
	Invite     string        `json:"invite"`
	InviteURL  string        `json:"inviteUrl"`
	Expires    int64         `json:"expires"`
	Code       string        `json:"code"`
}

// Setting has Was when the published value is another.
type Setting struct {
	Key   string `json:"key"`
	Value string `json:"value"`
	Was   string `json:"was"`
}

type LinkView struct {
	ID         string          `json:"id"`
	From       domain.NodeID   `json:"from"` // a device before its server
	To         domain.NodeID   `json:"to"`
	State      State           `json:"state"`
	Known      bool            `json:"known"` // it is this machine's
	Down       bool            `json:"down"`
	Since      int64           `json:"since"` // when it went down
	InUse      string          `json:"inUse"`
	Traffic    float64         `json:"traffic"`
	Transports []TransportView `json:"transports"`
}

type TransportView struct {
	Name    string `json:"name"`
	On      bool   `json:"on"`
	Changed bool   `json:"changed"`
	Says    string `json:"says"`
}

type TalkView struct {
	ID    string        `json:"id"`
	A     domain.NodeID `json:"a"`
	B     domain.NodeID `json:"b"`
	State State         `json:"state"`
}

// Route is one device's traffic to the server it leaves from: all of it, or
// what goes to the sites there.
type Route struct {
	Device domain.NodeID `json:"device"`
	Server domain.NodeID `json:"server"`
	Sites  bool          `json:"sites"`
	State  State         `json:"state"`
}

type Exit struct {
	Server domain.NodeID `json:"server"`
	// Sites is empty where everything else leaves.
	Sites []string `json:"sites"`
	State State    `json:"state"`
}

// Change is one line of what differs between the published map and the draft.
type Change struct {
	ID    string `json:"id"`
	Sign  string `json:"sign"`
	Words []Word `json:"words"`
	On    string `json:"on"` // the node or the pair to show it on
}

type Word struct {
	Text  string `json:"text"`
	Quiet bool   `json:"quiet"`
}

type MapSummary struct {
	Version int    `json:"version"`
	At      int64  `json:"at"`
	Title   string `json:"title"`
}

// Pull is what a line pulled to a node would do.
type Pull struct {
	To   domain.NodeID `json:"to"`
	Says string        `json:"says"`
	Can  bool          `json:"can"`
}

// Samples are the last hour of one link, the newest last.
type Samples struct {
	// Delays are in milliseconds, 0 where nothing came through.
	Delays []float64 `json:"delays"`
}

func millis(t time.Time) int64 {
	if t.IsZero() {
		return 0
	}
	return t.UnixMilli()
}

// drawing has what the parts of a view are made from.
type drawing struct {
	*domain.Space
	state    domain.SpaceSnapshot
	old, now domain.Network
	all      domain.Network // the nodes of both
	health   domain.Health
}

func NewView(s *domain.Space, health domain.Health, now time.Time) View {
	space := s.Snapshot()
	d := drawing{Space: s, state: space, old: s.Live(), now: space.Draft, health: health}
	d.all.Nodes = slices.Concat(d.now.Nodes, gone(d.old.Nodes, d.now.Nodes, func(n domain.Node) domain.NodeID { return n.ID }))
	v := View{
		Name: space.Name, Problem: health.Problem, Version: space.Maps[0].Version, Publishing: s.OnItsWay(health, now), Machines: len(d.old.Nodes),
		Alarms: d.alarms(), Nodes: []NodeView{}, Links: []LinkView{}, Talks: []TalkView{}, Routes: d.routes(),
		Changes: []Change{}, Reconnect: []string{}, CutOff: []string{}, MovedAway: len(s.MovedAway()) > 0,
		Unsent: s.Unsent(health, now), CantBuild: s.CantBuild(),
		Maps: []MapSummary{}, CanUndo: len(space.Past) > 0, CanRedo: len(space.Future) > 0,
	}
	v.Exits = d.exits(v.Routes)
	for _, c := range s.Changes() {
		change := Change{ID: c.ID, Sign: c.Sign, On: c.On}
		for _, w := range c.Words {
			change.Words = append(change.Words, Word(w))
		}
		v.Changes = append(v.Changes, change)
	}
	for _, n := range d.old.Nodes {
		build, known := health.Builds[n.ID]
		if !known {
			continue
		}
		v.Known++
		if build >= space.Maps[0].First {
			v.UpToDate++
		}
		if l, linked := health.Links[domain.Between(health.Self, n.ID)]; !linked || l.Up {
			v.Online++
		}
	}
	for _, n := range d.all.Nodes {
		v.Nodes = append(v.Nodes, d.node(n))
	}
	for _, l := range slices.Concat(d.now.Links, gone(d.old.Links, d.now.Links, func(l domain.Link) domain.Pair { return l.Pair })) {
		v.Links = append(v.Links, d.link(l))
	}
	for _, p := range slices.Concat(d.now.Talks, gone(d.old.Talks, d.now.Talks, func(p domain.Pair) domain.Pair { return p })) {
		v.Talks = append(v.Talks, TalkView{ID: p.String(), A: p.A, B: p.B, State: state(slices.Contains(d.old.Talks, p), slices.Contains(d.now.Talks, p), true)})
	}
	for _, p := range space.Ahead.Reconnect {
		v.Reconnect = append(v.Reconnect, d.pairName(p))
	}
	for _, c := range space.Ahead.CutOff {
		v.CutOff = append(v.CutOff, d.name(c.ID))
	}
	for _, m := range space.Maps {
		v.Maps = append(v.Maps, MapSummary{Version: m.Version, At: time.Unix(int64(m.First), 0).UnixMilli(), Title: m.Title}) //nolint:gosec // a Unix time
	}
	return v
}

// gone are the old ones that aren't there now.
func gone[T any, K comparable](old, now []T, key func(T) K) []T {
	return slices.DeleteFunc(slices.Clone(old), func(o T) bool {
		return slices.ContainsFunc(now, func(n T) bool { return key(n) == key(o) })
	})
}

func (d drawing) name(id domain.NodeID) string { return d.all.Node(id).Name }

func (d drawing) pairName(p domain.Pair) string {
	a, b := d.all.Ends(p)
	return d.name(a) + " – " + d.name(b)
}

func (d drawing) down(p domain.Pair) bool {
	l, known := d.health.Links[p]
	return known && !l.Up && d.old.Link(p) != nil
}

func (d drawing) alarms() []Alarm {
	alarms := []Alarm{}
	for _, l := range d.old.Links {
		if !d.down(l.Pair) {
			continue
		}
		affects := []string{}
		if device, _ := d.all.Ends(l.Pair); d.old.Node(device).Kind == domain.Device {
			affects = append(affects, d.name(device)+" "+d.wayAround(device))
		}
		alarms = append(alarms, Alarm{On: l.String(), Name: d.pairName(l.Pair), Since: millis(d.health.Links[l.Pair].Since), Affects: affects})
	}
	return alarms
}

func (d drawing) wayAround(device domain.NodeID) string {
	for _, l := range d.old.Links {
		if l.Has(device) && d.health.Links[l.Pair].Up {
			return "goes through " + d.name(l.Other(device))
		}
	}
	return "is cut off"
}

func (d drawing) node(n domain.Node) NodeView {
	was, now := d.old.Node(n.ID), d.now.Node(n.ID)
	v := NodeView{
		ID: n.ID, Name: n.Name, Kind: n.Kind, Icon: n.Icon, X: d.state.Positions[n.ID].X, Y: d.state.Positions[n.ID].Y,
		State: state(was != nil, now != nil, true), Has: d.Number(d.health.Builds[n.ID]),
		Hostname: n.Name, Settings: []Setting{}, Exit: d.now.ExitFor(n.ID), Waiting: n.Invite != nil,
	}
	v.UpToDate = v.Has == d.state.Maps[0].Version
	if d.state.Name != "" {
		v.Hostname += "." + d.state.Name + ".tpol.internal"
	}
	if n.IPv4.IsValid() {
		v.IPv4 = n.IPv4.String()
	}
	if v.Waiting && n.Invite.URL != "" && d.now.Linked(n.ID) { // without a link there is nothing to join
		v.Invite, v.InviteURL, v.Expires, v.Code = "ready", n.Invite.URL, millis(n.Invite.Expires), d.health.Codes[string(n.Invite.Place)]
		if n.Invite.Over {
			v.Invite = "expired"
		} else if v.Code != "" {
			v.Invite = "opened"
		}
	}
	if was != nil && now != nil {
		if was.Name != n.Name || !slices.Equal(was.Endpoints, n.Endpoints) {
			v.State = Changed
		}
	}
	if len(n.Endpoints) > 0 {
		if was == nil || len(was.Endpoints) == 0 {
			was = &n
		}
		v.setting("address", n.Addresses()[0].String(), was.Addresses()[0].String())
		v.setting("port", strconv.Itoa(int(n.Port())), strconv.Itoa(int(was.Port())))
		if n.Camouflage != "" {
			v.setting("camouflage", n.Camouflage, n.Camouflage)
		}
		if all := n.Addresses(); len(all) > 1 {
			v.OldAddress = all[1].String()
			v.Settings[0].Was = "" // it is still there
		}
	}
	v.Network, v.Overlay = d.says(n, v)
	if i := slices.IndexFunc(d.state.Ahead.CutOff, func(c domain.CutOff) bool { return c.ID == n.ID }); i >= 0 && now != nil {
		v.CutOff, v.Network, v.Overlay = true, d.state.Ahead.CutOff[i].Reason, d.state.Ahead.CutOff[i].Reason
	}
	return v
}

func (v *NodeView) setting(key, value, was string) {
	if was == value {
		was = ""
	}
	v.Settings = append(v.Settings, Setting{Key: key, Value: value, Was: was})
}

func (d drawing) says(n domain.Node, v NodeView) (network, overlay string) {
	both := func(text string) (string, string) { return text, text }
	switch {
	case v.State == Gone:
		return both("removed")
	case v.State == New && n.Kind == domain.Server:
		return both("new")
	case v.Waiting && !d.now.Linked(n.ID):
		return both("no link")
	case v.Waiting && v.Invite == "expired":
		return both("link expired")
	case v.Waiting && v.Invite == "opened":
		return both("")
	case v.Waiting:
		return both("waiting")
	case v.State == New: // somebody wrote it in the spec
		return both("new")
	case n.Kind == domain.Device && v.Exit == "":
		return "", "direct"
	case n.Kind == domain.Device:
		return "", "via " + d.now.Node(v.Exit).Name
	}
	mine, all := 0, 0
	for _, o := range d.now.Nodes {
		if o.Kind == domain.Device && !o.Outside {
			all++
		}
		if o.Exit == n.ID {
			mine++
		}
	}
	switch {
	case mine > 0:
		return "", "exit for " + strconv.Itoa(mine)
	case len(d.now.SitesThrough(n.ID)) > 0:
		return "", "exit for " + strconv.Itoa(all)
	}
	return "", "no traffic out"
}

func (d drawing) link(l domain.Link) LinkView {
	from, to := d.all.Ends(l.Pair)
	was, now := d.old.Link(l.Pair), d.now.Link(l.Pair)
	health, known := d.health.Links[l.Pair]
	v := LinkView{
		ID: l.String(), From: from, To: to, State: state(was != nil, now != nil, was != nil && l.Equal(*was)),
		Known: known, Down: d.down(l.Pair), InUse: cmp.Or(health.Transport, l.First()), Traffic: health.Traffic, Transports: []TransportView{},
	}
	if v.Down {
		v.Since = millis(health.Since)
	}
	for _, t := range l.Transports {
		view := TransportView{Name: t.Name, On: !t.Off}
		if was != nil {
			view.Changed = slices.Contains(was.Transports, domain.Transport{Name: t.Name, Off: !t.Off})
		}
		switch {
		case t.Off || was == nil || !known:
		case v.Down:
			view.Says = "no answer"
		case t.Name == health.Transport:
			view.Says = "in use"
		default:
			view.Says = "ready"
		}
		v.Transports = append(v.Transports, view)
	}
	return v
}

func (d drawing) routes() []Route {
	routes := []Route{}
	for _, n := range d.all.Nodes {
		exit, was := d.now.ExitFor(n.ID), d.old.ExitFor(n.ID)
		if shown := cmp.Or(exit, was); shown != "" {
			routes = append(routes, Route{Device: n.ID, Server: shown, State: state(was == shown, exit == shown, true)})
		}
	}
	for _, s := range d.all.Nodes {
		sites, was := d.now.SitesThrough(s.ID), d.old.SitesThrough(s.ID)
		if len(sites) == 0 && len(was) == 0 {
			continue
		}
		for _, n := range d.now.Nodes {
			if n.Kind == domain.Device && !n.Outside && d.now.Linked(n.ID) {
				routes = append(routes, Route{Device: n.ID, Server: s.ID, Sites: true,
					State: state(len(was) > 0 && d.old.Node(n.ID) != nil, len(sites) > 0, true)})
			}
		}
	}
	return routes
}

// exits are the ends of the routes, two at a server that has both kinds.
func (d drawing) exits(routes []Route) []Exit {
	exits := []Exit{}
	for _, r := range routes {
		same := func(o Exit) bool { return o.Server == r.Server && (len(o.Sites) > 0) == r.Sites }
		if i := slices.IndexFunc(exits, same); i >= 0 {
			if !r.Sites && r.State != exits[i].State {
				exits[i].State = Live // some of it was there and stays
			}
			continue
		}
		e := Exit{Server: r.Server, Sites: []string{}, State: r.State}
		if r.Sites {
			now, was := d.now.SitesThrough(r.Server), d.old.SitesThrough(r.Server)
			e.State = state(len(was) > 0, len(now) > 0, domain.SameSites(now, was))
			if e.Sites = now; len(now) == 0 {
				e.Sites = was
			}
		}
		exits = append(exits, e)
	}
	return exits
}
