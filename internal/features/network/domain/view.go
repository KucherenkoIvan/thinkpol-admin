package domain

import (
	"cmp"
	"slices"
	"strconv"
	"time"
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
	ID       NodeID  `json:"id"`
	Name     string  `json:"name"`
	Kind     Kind    `json:"kind"`
	Icon     string  `json:"icon"`
	X        float64 `json:"x"`
	Y        float64 `json:"y"`
	State    State   `json:"state"`
	CutOff   bool    `json:"cutOff"`
	Has      int     `json:"has"`      // the version of its map, 0 if that is unknown
	UpToDate bool    `json:"upToDate"` // with the newest one, even while it is going out
	// Network and Overlay are what the card says in each layer.
	Network    string    `json:"network"`
	Overlay    string    `json:"overlay"`
	Hostname   string    `json:"hostname"`
	IPv4       string    `json:"ipv4"`
	Settings   []Setting `json:"settings"`
	OldAddress string    `json:"oldAddress"` // kept beside the new one
	Exit       NodeID    `json:"exit"`
	Waiting    bool      `json:"waiting"` // for its owner to join
	Invite     string    `json:"invite"`
	InviteURL  string    `json:"inviteUrl"`
	Expires    int64     `json:"expires"`
	Code       string    `json:"code"`
}

// Setting has Was when the published value is another.
type Setting struct {
	Key   string `json:"key"`
	Value string `json:"value"`
	Was   string `json:"was"`
}

type LinkView struct {
	ID         string          `json:"id"`
	From       NodeID          `json:"from"` // a device before its server
	To         NodeID          `json:"to"`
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
	ID    string `json:"id"`
	A     NodeID `json:"a"`
	B     NodeID `json:"b"`
	State State  `json:"state"`
}

// Route is one device's traffic to the server it leaves from: all of it, or
// what goes to the sites there.
type Route struct {
	Device NodeID `json:"device"`
	Server NodeID `json:"server"`
	Sites  bool   `json:"sites"`
	State  State  `json:"state"`
}

type Exit struct {
	Server NodeID `json:"server"`
	// Sites is empty where everything else leaves.
	Sites []string `json:"sites"`
	State State    `json:"state"`
}

type MapSummary struct {
	Version int    `json:"version"`
	At      int64  `json:"at"`
	Title   string `json:"title"`
}

func millis(t time.Time) int64 {
	if t.IsZero() {
		return 0
	}
	return t.UnixMilli()
}

// drawing has what the parts of a view are made from.
type drawing struct {
	Space
	old, now Network
	health   Health
}

func (s Space) View(health Health, now time.Time) View {
	d := drawing{Space: s, old: s.live(), now: s.Draft, health: health}
	v := View{
		Name: s.Name, Problem: health.Problem, Version: s.Maps[0].Version, Publishing: s.onItsWay(health, now), Machines: len(d.old.Nodes),
		Alarms: d.alarms(), Nodes: []NodeView{}, Links: []LinkView{}, Talks: []TalkView{}, Routes: d.routes(),
		Changes: s.changes(), Reconnect: []string{}, CutOff: []string{}, MovedAway: len(s.movedAway()) > 0,
		Unsent: s.Unsent(health, now), CantBuild: s.cantBuild(),
		Maps: []MapSummary{}, CanUndo: len(s.Past) > 0, CanRedo: len(s.Future) > 0,
	}
	v.Exits = d.exits(v.Routes)
	if v.Changes == nil {
		v.Changes = []Change{}
	}
	for _, n := range d.old.Nodes {
		build, known := health.Builds[n.ID]
		if !known {
			continue
		}
		v.Known++
		if build >= s.Maps[0].First {
			v.UpToDate++
		}
		if l, linked := health.Links[Between(health.Self, n.ID)]; !linked || l.Up {
			v.Online++
		}
	}
	for _, n := range d.nodes() {
		v.Nodes = append(v.Nodes, d.node(n))
	}
	for _, l := range slices.Concat(d.now.Links, gone(d.old.Links, d.now.Links, func(l Link) Pair { return l.Pair })) {
		v.Links = append(v.Links, d.link(l))
	}
	for _, p := range slices.Concat(d.now.Talks, gone(d.old.Talks, d.now.Talks, func(p Pair) Pair { return p })) {
		v.Talks = append(v.Talks, TalkView{ID: p.String(), A: p.A, B: p.B, State: state(slices.Contains(d.old.Talks, p), slices.Contains(d.now.Talks, p), true)})
	}
	for _, p := range s.Ahead.Reconnect {
		v.Reconnect = append(v.Reconnect, d.pairName(p))
	}
	for _, c := range s.Ahead.CutOff {
		v.CutOff = append(v.CutOff, d.name(c.ID))
	}
	for _, m := range s.Maps {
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

func (d drawing) nodes() []Node {
	return slices.Concat(d.now.Nodes, gone(d.old.Nodes, d.now.Nodes, func(n Node) NodeID { return n.ID }))
}

func (d drawing) name(id NodeID) string {
	return find(d.nodes(), func(n Node) bool { return n.ID == id }).Name
}

func (d drawing) ends(p Pair) (NodeID, NodeID) {
	return Network{Nodes: d.nodes()}.ends(p)
}

func (d drawing) pairName(p Pair) string {
	a, b := d.ends(p)
	return d.name(a) + " – " + d.name(b)
}

func (d drawing) down(p Pair) bool {
	l, known := d.health.Links[p]
	return known && !l.Up && d.old.link(p) != nil
}

func (d drawing) alarms() []Alarm {
	alarms := []Alarm{}
	for _, l := range d.old.Links {
		if !d.down(l.Pair) {
			continue
		}
		affects := []string{}
		if device, _ := d.ends(l.Pair); d.old.node(device).Kind == Device {
			affects = append(affects, d.name(device)+" "+d.wayAround(device))
		}
		alarms = append(alarms, Alarm{On: l.String(), Name: d.pairName(l.Pair), Since: millis(d.health.Links[l.Pair].Since), Affects: affects})
	}
	return alarms
}

func (d drawing) wayAround(device NodeID) string {
	for _, l := range d.old.Links {
		if l.has(device) && d.health.Links[l.Pair].Up {
			return "goes through " + d.name(l.other(device))
		}
	}
	return "is cut off"
}

func (d drawing) node(n Node) NodeView {
	was, now := d.old.node(n.ID), d.now.node(n.ID)
	v := NodeView{
		ID: n.ID, Name: n.Name, Kind: n.Kind, Icon: n.Icon, X: d.Places[n.ID].X, Y: d.Places[n.ID].Y,
		State: state(was != nil, now != nil, true), Has: d.number(d.health.Builds[n.ID]),
		Hostname: n.Name, Settings: []Setting{}, Exit: d.now.exitFor(n.ID), Waiting: n.Invite != nil,
	}
	v.UpToDate = v.Has == d.Maps[0].Version
	if d.Name != "" {
		v.Hostname += "." + d.Name + ".tpol.internal"
	}
	if n.IPv4.IsValid() {
		v.IPv4 = n.IPv4.String()
	}
	if v.Waiting && n.Invite.URL != "" && d.now.linked(n.ID) { // without a link there is nothing to join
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
		v.setting("address", n.addresses()[0].String(), was.addresses()[0].String())
		v.setting("port", strconv.Itoa(int(n.port())), strconv.Itoa(int(was.port())))
		if n.Camouflage != "" {
			v.setting("camouflage", n.Camouflage, n.Camouflage)
		}
		if all := n.addresses(); len(all) > 1 {
			v.OldAddress = all[1].String()
			v.Settings[0].Was = "" // it is still there
		}
	}
	v.Network, v.Overlay = d.says(n, v)
	if i := slices.IndexFunc(d.Ahead.CutOff, func(c CutOff) bool { return c.ID == n.ID }); i >= 0 && now != nil {
		v.CutOff, v.Network, v.Overlay = true, d.Ahead.CutOff[i].Reason, d.Ahead.CutOff[i].Reason
	}
	return v
}

func (v *NodeView) setting(key, value, was string) {
	if was == value {
		was = ""
	}
	v.Settings = append(v.Settings, Setting{Key: key, Value: value, Was: was})
}

func (d drawing) says(n Node, v NodeView) (network, overlay string) {
	both := func(text string) (string, string) { return text, text }
	switch {
	case v.State == Gone:
		return both("removed")
	case v.State == New && n.Kind == Server:
		return both("new")
	case v.Waiting && !d.now.linked(n.ID):
		return both("no link")
	case v.Waiting && v.Invite == "expired":
		return both("link expired")
	case v.Waiting && v.Invite == "opened":
		return both("")
	case v.Waiting:
		return both("waiting")
	case v.State == New: // somebody wrote it in the spec
		return both("new")
	case n.Kind == Device && v.Exit == "":
		return "", "direct"
	case n.Kind == Device:
		return "", "via " + d.now.node(v.Exit).Name
	}
	mine, all := 0, 0
	for _, o := range d.now.Nodes {
		if o.Kind == Device && !o.Outside {
			all++
		}
		if o.Exit == n.ID {
			mine++
		}
	}
	switch {
	case mine > 0:
		return "", "exit for " + strconv.Itoa(mine)
	case len(d.now.sitesThrough(n.ID)) > 0:
		return "", "exit for " + strconv.Itoa(all)
	}
	return "", "no traffic out"
}

func (d drawing) link(l Link) LinkView {
	from, to := d.ends(l.Pair)
	was, now := d.old.link(l.Pair), d.now.link(l.Pair)
	health, known := d.health.Links[l.Pair]
	v := LinkView{
		ID: l.String(), From: from, To: to, State: state(was != nil, now != nil, was != nil && l.equal(*was)),
		Known: known, Down: d.down(l.Pair), InUse: cmp.Or(health.Transport, l.first()), Traffic: health.Traffic, Transports: []TransportView{},
	}
	if v.Down {
		v.Since = millis(health.Since)
	}
	for _, t := range l.Transports {
		view := TransportView{Name: t.Name, On: !t.Off}
		if was != nil {
			before := find(was.Transports, func(o Transport) bool { return o.Name == t.Name })
			view.Changed = before != nil && before.Off != t.Off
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
	for _, n := range d.nodes() {
		exit, was := d.now.exitFor(n.ID), d.old.exitFor(n.ID)
		if shown := cmp.Or(exit, was); shown != "" {
			routes = append(routes, Route{Device: n.ID, Server: shown, State: state(was == shown, exit == shown, true)})
		}
	}
	for _, s := range d.nodes() {
		sites, was := d.now.sitesThrough(s.ID), d.old.sitesThrough(s.ID)
		if len(sites) == 0 && len(was) == 0 {
			continue
		}
		for _, n := range d.now.Nodes {
			if n.Kind == Device && !n.Outside && d.now.linked(n.ID) {
				routes = append(routes, Route{Device: n.ID, Server: s.ID, Sites: true,
					State: state(len(was) > 0 && d.old.node(n.ID) != nil, len(sites) > 0, true)})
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
		if e := find(exits, same); e != nil {
			if !r.Sites && r.State != e.State {
				e.State = Live // some of it was there and stays
			}
			continue
		}
		e := Exit{Server: r.Server, Sites: []string{}, State: r.State}
		if r.Sites {
			now, was := d.now.sitesThrough(r.Server), d.old.sitesThrough(r.Server)
			e.State = state(len(was) > 0, len(now) > 0, sameSites(now, was))
			if e.Sites = now; len(now) == 0 {
				e.Sites = was
			}
		}
		exits = append(exits, e)
	}
	return exits
}
