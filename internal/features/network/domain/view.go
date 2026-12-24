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
	Version    int          `json:"version"` // of the last map that is out
	Publishing bool         `json:"publishing"`
	Machines   int          `json:"machines"`
	Online     int          `json:"online"`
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

// Trouble is how a node or a link fails: broken needs the owner, off doesn't.
type Trouble string

const (
	Broken Trouble = "broken"
	Off    Trouble = "off"
)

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
	Trouble  Trouble `json:"trouble"`
	Since    int64   `json:"since"`
	CutOff   bool    `json:"cutOff"`
	Has      int     `json:"has"`      // the version of its map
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
	Trouble    Trouble         `json:"trouble"`
	Since      int64           `json:"since"`
	Alone      bool            `json:"alone"` // the fault is the link's, not an end's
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
	Broken bool   `json:"broken"`
}

type Exit struct {
	Server NodeID `json:"server"`
	// Sites is empty where everything else leaves.
	Sites  []string `json:"sites"`
	State  State    `json:"state"`
	Broken bool     `json:"broken"`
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
	cut      []NodeID
}

func (s Space) View(health Health) View {
	d := drawing{Space: s, old: s.live(), now: s.Draft, health: health, cut: cutOff(s.live(), s.Draft, s.Self)}
	v := View{
		Name: s.Name, Version: s.Maps[0].Version, Publishing: s.Publishing, Machines: len(d.old.Nodes),
		Alarms: d.alarms(), Nodes: []NodeView{}, Links: []LinkView{}, Talks: []TalkView{}, Routes: d.routes(),
		Changes: s.changes(), Reconnect: []string{}, CutOff: []string{}, MovedAway: len(s.movedAway()) > 0,
		Maps: []MapSummary{}, CanUndo: len(s.Past) > 0, CanRedo: len(s.Future) > 0,
	}
	v.Exits = d.exits(v.Routes)
	if s.Publishing {
		v.Version--
	}
	if v.Changes == nil {
		v.Changes = []Change{}
	}
	for _, n := range d.old.Nodes {
		if !d.silent(n.ID) {
			v.Online++
		}
		if s.Has[n.ID] == s.Maps[0].Version {
			v.UpToDate++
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
	for _, p := range reconnecting(d.old, d.now) {
		v.Reconnect = append(v.Reconnect, d.pairName(p))
	}
	for _, id := range d.cut {
		v.CutOff = append(v.CutOff, d.name(id))
	}
	for _, m := range s.Maps {
		v.Maps = append(v.Maps, MapSummary{Version: m.Version, At: millis(m.At), Title: m.Title})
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

func (d drawing) silent(id NodeID) bool {
	_, silent := d.health.Silent[id]
	return silent && d.old.node(id) != nil
}

func (d drawing) nodeTrouble(n Node) (Trouble, time.Time) {
	switch {
	case !d.silent(n.ID):
		return "", time.Time{}
	case n.Kind == Server:
		return Broken, d.health.Silent[n.ID]
	default: // devices are switched off, that is no trouble
		return Off, d.health.Silent[n.ID]
	}
}

// linkTrouble of a published link; alone when both its ends answer.
func (d drawing) linkTrouble(p Pair) (_ Trouble, since time.Time, alone bool) {
	if d.old.link(p) == nil {
		return "", since, false
	}
	var worst Trouble
	for _, id := range []NodeID{p.A, p.B} {
		if trouble, at := d.nodeTrouble(*d.old.node(id)); trouble != "" && worst != Off {
			worst, since = trouble, at
		}
	}
	if worst != "" {
		return worst, since, false
	}
	if at, down := d.health.Down[p]; down {
		return Broken, at, true
	}
	return "", since, false
}

func (d drawing) alarms() []Alarm {
	alarms := []Alarm{}
	for _, n := range d.old.Nodes {
		if trouble, since := d.nodeTrouble(n); trouble == Broken {
			affects := append([]string{}, d.old.sitesThrough(n.ID)...)
			for _, o := range d.old.Nodes {
				if d.old.exitOf(o.Chain) == n.ID {
					affects = append(affects, o.Name)
				}
			}
			alarms = append(alarms, Alarm{On: string(n.ID), Name: d.name(n.ID), Since: millis(since), Affects: affects})
		}
	}
	for _, l := range d.old.Links {
		if trouble, since, alone := d.linkTrouble(l.Pair); trouble == Broken && alone {
			affects := []string{}
			if device, _ := d.ends(l.Pair); d.old.node(device).Kind == Device {
				affects = append(affects, d.name(device)+" "+d.wayAround(device))
			}
			alarms = append(alarms, Alarm{On: l.String(), Name: d.pairName(l.Pair), Since: millis(since), Affects: affects})
		}
	}
	return alarms
}

func (d drawing) wayAround(device NodeID) string {
	for _, l := range d.old.Links {
		if trouble, _, _ := d.linkTrouble(l.Pair); l.has(device) && l.works() && trouble == "" {
			return "goes through " + d.name(l.other(device))
		}
	}
	return "is cut off"
}

func (d drawing) node(n Node) NodeView {
	was, now := d.old.node(n.ID), d.now.node(n.ID)
	trouble, since := d.nodeTrouble(n)
	invite := d.Invites[n.ID]
	v := NodeView{
		ID: n.ID, Name: n.Name, Kind: n.Kind, Icon: n.Icon, X: d.Places[n.ID].X, Y: d.Places[n.ID].Y,
		State: state(was != nil, now != nil, true), Trouble: trouble, Since: millis(since),
		CutOff: slices.Contains(d.cut, n.ID), Has: d.Has[n.ID], UpToDate: d.Has[n.ID] == d.Maps[0].Version,
		Hostname: n.Name + "." + d.Name + ".tpol.internal", IPv4: n.IPv4.String(), Settings: []Setting{},
		Exit: d.now.exitFor(n.ID), Waiting: d.waiting(n.ID),
	}
	if v.Waiting && d.now.linked(n.ID) { // without a link there is nothing to join
		v.Invite, v.InviteURL, v.Expires, v.Code = string(invite.State), invite.URL, millis(invite.Expires), invite.Code
	}
	if was != nil && now != nil {
		if was.Name != n.Name || was.Camouflage != n.Camouflage || !slices.Equal(was.Endpoints, n.Endpoints) {
			v.State = Changed
		}
	}
	if n.Kind == Server {
		if was == nil {
			was = &n
		}
		v.setting("address", showAddr(n.addresses()[0]), showAddr(was.addresses()[0]))
		v.setting("port", strconv.Itoa(int(n.port())), strconv.Itoa(int(was.port())))
		v.setting("camouflage", n.Camouflage, was.Camouflage)
		if all := n.addresses(); len(all) > 1 {
			v.OldAddress = showAddr(all[1])
			v.Settings[0].Was = "" // it is still there
		}
	}
	v.Network, v.Overlay = d.says(n, v)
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
	case v.Waiting && v.Invite == string(InviteMaking):
		return both("making a link")
	case v.Waiting && v.Invite == string(InviteExpired):
		return both("link expired")
	case v.Waiting && v.Invite == string(InviteOpened):
		return both("")
	case v.Waiting:
		return both("waiting")
	case v.State == New: // it had joined and comes back
		return both("new")
	case v.Has == 0:
		return both("connecting")
	case v.Trouble == Broken:
		return both("no answer")
	case v.Trouble == Off:
		return both("offline")
	case n.Kind == Device && v.Exit == "":
		return "", "no internet"
	case n.Kind == Device:
		return "", "via " + d.now.node(v.Exit).Name
	}
	mine, all := 0, 0
	for _, o := range d.now.Nodes {
		if exit := d.now.exitOf(o.Chain); exit != "" {
			all++
			if exit == n.ID {
				mine++
			}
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
	trouble, since, alone := d.linkTrouble(l.Pair)
	v := LinkView{
		ID: l.String(), From: from, To: to, State: state(was != nil, now != nil, was != nil && l.equal(*was)),
		Trouble: trouble, Since: millis(since), Alone: alone, InUse: l.inUse(), Traffic: d.health.Traffic[l.Pair],
		Transports: []TransportView{},
	}
	for _, t := range l.Transports {
		view := TransportView{Name: t.Name, On: !t.Off}
		if was != nil {
			before := find(was.Transports, func(o Transport) bool { return o.Name == t.Name })
			view.Changed = before != nil && before.Off != t.Off
		}
		switch {
		case t.Off || was == nil:
		case trouble != "":
			view.Says = "no answer"
		case t.Name == v.InUse:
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
			routes = append(routes, Route{Device: n.ID, Server: shown, State: state(was == shown, exit == shown, true), Broken: d.silent(shown)})
		}
	}
	for _, s := range d.nodes() {
		sites, was := d.now.sitesThrough(s.ID), d.old.sitesThrough(s.ID)
		if len(sites) == 0 && len(was) == 0 {
			continue
		}
		for _, n := range d.now.Nodes {
			if n.Kind == Device && d.now.linked(n.ID) {
				routes = append(routes, Route{Device: n.ID, Server: s.ID, Sites: true, Broken: d.silent(s.ID),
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
		e := Exit{Server: r.Server, Sites: []string{}, State: r.State, Broken: r.Broken}
		if r.Sites {
			now, was := d.now.sitesThrough(r.Server), d.old.sitesThrough(r.Server)
			e.State = state(len(was) > 0, len(now) > 0, slices.Equal(now, was))
			if e.Sites = now; len(now) == 0 {
				e.Sites = was
			}
		}
		exits = append(exits, e)
	}
	return exits
}
