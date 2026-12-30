package edit

import (
	"cmp"
	"errors"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/KucherenkoIvan/thinkpol-admin/internal/features/network/domain"
)

// View is all the page draws: the published network and the draft over each
// other, with every rule already applied. Times are Unix milliseconds, 0 for
// none.
type View struct {
	Lacks      domain.Part   `json:"lacks"` // what a new space gets next, empty once it has all
	Name       string        `json:"name"`
	Problem    string        `json:"problem"`    // why nothing is known of the nodes
	Allow      string        `json:"allow"`      // what to run here, for this computer refuses switches of the map
	Version    int           `json:"version"`    // of the last map
	RestoredOf int64         `json:"restoredOf"` // when the map in the backup was made, until the next is
	Publishing bool          `json:"publishing"`
	NodeCount  int           `json:"nodeCount"`
	Online     int           `json:"online"`
	Known      int           `json:"known"` // nodes whose map is known
	UpToDate   int           `json:"upToDate"`
	Alarms     []Alarm       `json:"alarms"`
	Nodes      []NodeView    `json:"nodes"`
	Links      []LinkView    `json:"links"`
	Talks      []TalkView    `json:"talks"`
	Routes     []Route       `json:"routes"`
	ExitNodes  []ExitNode    `json:"exitNodes"`
	Changes    []Change      `json:"changes"`
	Reconnect  []string      `json:"reconnect"`
	CutOff     []string      `json:"cutOff"`
	Unsent     bool          `json:"unsent"`    // the last map is built and not out
	CantBuild  string        `json:"cantBuild"` // why no map can be made
	CantGoOut  string        `json:"cantGoOut"` // why no map can go out from this computer, whoever else is cut off
	MovedAway  bool          `json:"movedAway"` // some are cut off for a new address
	Maps       []MapSummary  `json:"maps"`
	Defaults   []DefaultView `json:"defaults"` // the space's
	CanUndo    bool          `json:"canUndo"`
	CanRedo    bool          `json:"canRedo"`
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
	Says    string   `json:"says"`
	Since   int64    `json:"since"`
	Affects []string `json:"affects"`
}

type NodeView struct {
	ID        domain.NodeID `json:"id"`
	Name      string        `json:"name"`
	ClosedOff bool          `json:"closedOff"` // shown as a server, not a device
	LetsOut   bool          `json:"letsOut"`   // others' traffic
	Switches  []HereSwitch  `json:"switches"`  // of this computer
	Icon      string        `json:"icon"`
	X         float64       `json:"x"`
	Y         float64       `json:"y"`
	State     State         `json:"state"`
	CutOff    bool          `json:"cutOff"`
	Has       int           `json:"has"`      // the version of its map, 0 if that is unknown
	UpToDate  bool          `json:"upToDate"` // with the newest one, even while it is going out
	// Network and Overlay are what the card says in each layer.
	Network    string        `json:"network"`
	Overlay    string        `json:"overlay"`
	Hostname   string        `json:"hostname"`
	IPv4       string        `json:"ipv4"`
	Settings   []Setting     `json:"settings"`
	Defaults   []DefaultView `json:"defaults"`   // for the options that it can have
	OldAddress string        `json:"oldAddress"` // kept beside the new one
	ExitNode   domain.NodeID `json:"exitNode"`
	Waiting    bool          `json:"waiting"` // for its owner to join
	Invite     string        `json:"invite"`
	InviteURL  string        `json:"inviteUrl"`
	Expires    int64         `json:"expires"`
	JoinCode   string        `json:"joinCode"`
	AsksLAN    bool          `json:"asksLan"`
	AsksTunnel bool          `json:"asksTunnel"`
	HasExit    bool          `json:"hasExit"` // there is an exit node for its tunnel
	NoWay      string        `json:"noWay"`   // the exit nodes that can't be reached from where it joins, where none can
	Wrong      string        `json:"wrong"`   // what is, as the card says it
	Health     NodeHealth    `json:"health"`
}

// NodeHealth is known while the admin looks, and what is wrong at any time.
type NodeHealth struct {
	Says     string     `json:"says"`     // why nothing comes from it
	Since    int64      `json:"since"`    // 0 where it isn't known
	Problems []string   `json:"problems"` // as it tells them
	Happened []Happened `json:"happened"` // in the last minutes, the newest first
}

// Happened is on the link to a node, or a problem of the node's own.
type Happened struct {
	At    int64  `json:"at"`
	Link  string `json:"link"`
	Says  string `json:"says"`
	Wrong bool   `json:"wrong"`
}

// HereSwitch can be pressed unless Cant says why not.
type HereSwitch struct {
	Name    domain.Switch `json:"name"`
	On      bool          `json:"on"`
	Changed bool          `json:"changed"`
	Cant    string        `json:"cant"`
}

// Setting has Was when the published value is another.
type Setting struct {
	Key   string `json:"key"`
	Value string `json:"value"`
	Was   string `json:"was"`
}

// DefaultView is of one option.
type DefaultView struct {
	Key     string `json:"key"`
	Value   string `json:"value"` // empty where only thinkpol has one
	Own     bool   `json:"own"`   // or a node has it from the space
	Changed bool   `json:"changed"`
	// Unlike are the neighbours on a link that have another value where both ends need the same.
	Unlike []string `json:"unlike"`
}

type LinkView struct {
	ID         string          `json:"id"`
	From       domain.NodeID   `json:"from"` // a device before its server
	To         domain.NodeID   `json:"to"`
	State      State           `json:"state"`
	Known      bool            `json:"known"` // it is this computer's
	Down       bool            `json:"down"`
	Since      int64           `json:"since"` // when it went down
	InUse      string          `json:"inUse"`
	Traffic    float64         `json:"traffic"`
	Transports []TransportView `json:"transports"`
	Told       []LinkTold      `json:"told"`

	Suspend        string `json:"suspend"` // "true", "false", or empty: as the nodes say
	SuspendChanged bool   `json:"suspendChanged"`
	MaySuspend     bool   `json:"maySuspend"`
}

// LinkTold is one end's word on a link.
type LinkTold struct {
	By        domain.NodeID    `json:"by"`
	State     domain.LinkState `json:"state"`
	Since     int64            `json:"since"` // 0 where it isn't known, as Delay and Speed
	Transport string           `json:"transport"`
	Failure   string           `json:"failure"` // the last
	Delay     float64          `json:"delay"`   // milliseconds
	Speed     float64          `json:"speed"`   // Mbit/s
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

type ExitNode struct {
	// Server is empty for the sites that go out directly. No route leads there.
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
	domain.CanvasReadModel
	comparison
	health domain.Health
	news   domain.News
}

// current is the draft as the space would have it by now. Somebody else may write
// the spec at any time, and their text wins.
func current(m domain.CanvasReadModel, now time.Time) domain.CanvasReadModel {
	if m.Broken == "" && m.Draft.Source != m.Text {
		m.CanUndo, m.CanRedo = false, false
	}
	if m.Broken == "" || m.Draft.Source == "" {
		m.Draft = m.Shown.WithWaiting(m.Draft)
	}
	if m.Positions = maps.Clone(m.Positions); m.Positions == nil {
		m.Positions = map[domain.NodeID]domain.Position{}
	}
	if m.Draft.Settle(m.Places, m.Positions, now) {
		m.CanUndo, m.CanRedo = false, false
	}
	m.Positions = filled(m.Positions, m.Draft, m.Last().Network)
	return m
}

func NewView(m domain.CanvasReadModel, health domain.Health, now time.Time) View {
	m = current(m, now)
	last := m.Last()
	health = health.WithComputer(m.Computer, last, m.Restored)
	d := drawing{CanvasReadModel: m, comparison: compare(last.Network, m.Draft), health: health, news: domain.NewNews(last.Network, health, now)}
	v := View{
		Lacks: m.Lacks, Name: m.Name, Problem: health.Problem, Allow: health.Allow, Version: last.Version, Publishing: last.OnItsWay(health, now), NodeCount: len(d.old.Nodes),
		Alarms: d.alarms(), Nodes: []NodeView{}, Links: []LinkView{}, Talks: []TalkView{}, Routes: d.routes(),
		Changes: d.changes(), Reconnect: []string{}, CutOff: []string{}, MovedAway: len(m.Ahead.CutOff) > 0 && len(d.now.MovedFrom(d.old)) > 0,
		CantBuild:  cmp.Or(m.Broken, m.Ahead.Problem),
		RestoredOf: millis(m.Restored.Of), Maps: []MapSummary{}, CanUndo: m.CanUndo, CanRedo: m.CanRedo,
	}
	v.ExitNodes, v.Defaults = d.exitNodes(v.Routes), defaults(d.old.Defaults, d.now.Defaults, last.Version > 0)
	if m.Ahead.Unseen {
		v.Changes = append(v.Changes, d.line(domain.Change{What: domain.SpecChange}))
	}
	v.Unsent = last.Unsent(health, now) && !m.Restored.Is() && (!health.Joins || len(v.Changes) == 0)
	if joins := health.Joins || last.Version == 0 && health.Self == ""; v.Lacks == "" && joins && m.Draft.Node(m.Computer) == nil {
		v.Lacks = domain.ThisComputer
	}
	var refused *domain.Refusal
	if err := health.CheckStays(m.Draft, m.Ahead); errors.As(err, &refused) && health.Self != "" && v.Lacks != domain.ThisComputer {
		v.CantGoOut = refused.Reason
	}
	for _, n := range d.old.Nodes {
		if health.Joins { // the space isn't there yet
			break
		}
		if health.Online(n.ID) {
			v.Online++
		}
		if build, known := health.Builds[n.ID]; known {
			v.Known++
			if build >= last.First {
				v.UpToDate++
			}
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
	for _, p := range m.Ahead.Reconnect {
		v.Reconnect = append(v.Reconnect, d.names(p, " – "))
	}
	for _, c := range m.Ahead.CutOff {
		v.CutOff = append(v.CutOff, d.name(c.ID))
	}
	for i, m := range m.Maps {
		says := "the first kept"
		if i+1 < len(d.Maps) {
			says = title(d.Maps[i+1].Network, m.Network)
		}
		v.Maps = append(v.Maps, MapSummary{Version: m.Version, At: time.Unix(int64(m.First), 0).UnixMilli(), Title: says}) //nolint:gosec // a Unix time
	}
	return v
}

// number is the map that a node with a builder's version runs, 0 for one the app
// doesn't have.
func (d drawing) number(build uint64) int {
	for _, m := range d.Maps {
		if m.First <= build && build <= m.Last {
			return m.Version
		}
	}
	return 0
}

// down is not so for a link of this computer's with a member's machine, which may be off.
func (d drawing) down(p domain.Pair) bool {
	l, known := d.health.Links[p]
	_, broken := d.news.Broken[p]
	return d.old.Link(p) != nil && (broken || known && !l.Up && d.old.Node(p.Other(d.health.Self)).Serves())
}

func (d drawing) downSince(p domain.Pair) int64 {
	if l, known := d.health.Links[p]; known && !l.Up {
		return millis(l.Since)
	}
	return millis(d.news.Broken[p].Since)
}

// wrong is what the card of a node says is.
func (d drawing) wrong(id domain.NodeID) string {
	if d.news.Unheard[id] == domain.Lost {
		return words("lost")
	}
	return words(d.news.Ails(id))
}

func (d drawing) alarms() []Alarm {
	alarms := []Alarm{}
	for _, n := range d.old.Nodes {
		if says := d.wrong(n.ID); says != "" {
			alarms = append(alarms, Alarm{On: string(n.ID), Name: d.name(n.ID), Says: says, Affects: []string{}})
		}
	}
	for _, l := range d.old.Links {
		if !d.down(l.Pair) {
			continue
		}
		affects := []string{}
		if device, _ := d.all.Ends(l.Pair); l.Has(d.health.Self) && !d.old.Node(device).ClosedOff {
			affects = append(affects, d.name(device)+" "+d.wayAround(device))
		}
		alarms = append(alarms, Alarm{On: l.String(), Name: d.names(l.Pair, " – "), Says: "no answer", Since: d.downSince(l.Pair), Affects: affects})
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
		ID: n.ID, Name: n.Name, ClosedOff: n.ClosedOff, LetsOut: n.Egress, Icon: n.Icon, X: d.Positions[n.ID].X, Y: d.Positions[n.ID].Y,
		State: state(was != nil, now != nil, true), Has: d.number(d.health.Builds[n.ID]),
		Hostname: n.Name, Switches: []HereSwitch{}, Settings: []Setting{}, Defaults: []DefaultView{}, ExitNode: d.now.ExitNodeFor(n.ID), Waiting: n.Invite != nil,
	}
	v.UpToDate = v.Has == d.Last().Version
	v.Wrong, v.Health = d.wrong(n.ID), d.told(n.ID)
	if d.Name != "" {
		v.Hostname += "." + d.Name + ".tpol.internal"
	}
	if n.IPv4.IsValid() {
		v.IPv4 = n.IPv4.String()
	}
	if v.Waiting && n.Invite.URL != "" && d.now.Linked(n.ID) { // without a link there is nothing to join
		v.Invite, v.InviteURL, v.Expires = "ready", n.Invite.URL, millis(n.Invite.Expires)
		asks := d.health.Requests[string(n.Invite.Place)]
		v.JoinCode, v.AsksLAN, v.AsksTunnel, v.HasExit = asks.Code, asks.LAN, asks.Tunnel, len(d.now.WaysOut(n.ID)) > 0
		v.NoWay = d.noWay(n.ID)
		if n.Invite.Over {
			v.Invite = "expired"
		} else if v.JoinCode != "" {
			v.Invite = "opened"
		}
	}
	if was != nil && now != nil {
		if was.Name != n.Name || !slices.Equal(was.Endpoints, n.Endpoints) {
			v.State = Changed
		}
	}
	if now != nil {
		v.Defaults = d.defaults(was, *now)
	}
	if now != nil && !n.ClosedOff && n.ID == cmp.Or(d.health.Self, d.Computer) {
		var refused *domain.Refusal
		for _, name := range domain.HereSwitches {
			s := HereSwitch{Name: name, On: n.Has(name), Changed: was != nil && was.Has(name) != n.Has(name)}
			if name == "egress" && !s.On && !d.health.LetsOut {
				continue
			}
			tried := d.now.Clone()
			if err := domain.SwitchHere(n.ID, name)(&tried); errors.As(err, &refused) {
				s.Cant = refused.Reason
			}
			v.Switches = append(v.Switches, s)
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
	if i := slices.IndexFunc(d.Ahead.CutOff, func(c domain.CutOff) bool { return c.ID == n.ID }); i >= 0 && now != nil {
		v.CutOff, v.Network, v.Overlay = true, d.Ahead.CutOff[i].Reason, d.Ahead.CutOff[i].Reason
	}
	return v
}

func (d drawing) noWay(device domain.NodeID) string {
	link := d.now.Links[slices.IndexFunc(d.now.Links, func(l domain.Link) bool { return l.Has(device) })]
	var missing []string
	for _, exit := range d.now.WaysOut(device) {
		to := d.Ahead.NoWay[link.Other(device)][exit]
		if to == "" {
			return ""
		}
		if name := d.name(to); !slices.Contains(missing, name) {
			missing = append(missing, name)
		}
	}
	return strings.Join(missing, ", ")
}

func defaults(was, now []domain.Default, published bool) []DefaultView {
	views := []DefaultView{}
	for _, d := range now {
		before := domain.Default{Key: d.Key}
		if i := slices.IndexFunc(was, func(o domain.Default) bool { return o.Key == d.Key }); i >= 0 {
			before = was[i]
		}
		views = append(views, DefaultView{Key: d.Key, Value: d.Value, Own: d.Own, Changed: published && d != before, Unlike: []string{}})
	}
	return views
}

func (d drawing) defaults(was *domain.Node, now domain.Node) []DefaultView {
	var before []domain.Default
	if was != nil {
		before = was.Defaults
	}
	views := defaults(before, now.Defaults, was != nil)
	for i, v := range views {
		for _, l := range d.now.Links {
			if !l.Has(now.ID) || !l.Needs(v.Key) {
				continue
			}
			other := d.now.Node(l.Other(now.ID))
			for _, o := range other.Defaults {
				if o.Key == v.Key && o.Value != v.Value {
					views[i].Unlike = append(views[i].Unlike, other.Name+" "+cmp.Or(o.Value, "built in"))
				}
			}
		}
	}
	return views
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
	case v.State == New && n.ID == d.Computer:
		return both("this computer")
	case v.State == New && n.ClosedOff:
		return both("new")
	case v.Waiting && !d.now.Linked(n.ID):
		return both("no link")
	case v.Waiting && v.Invite == "expired":
		return both("invite expired")
	case v.Waiting && v.Invite == "opened":
		return both("")
	case v.Waiting:
		return both("waiting")
	case v.State == New: // somebody wrote it in the spec
		return both("new")
	case v.Wrong != "":
		return both(v.Wrong)
	case n.ID == d.health.Self && d.health.Allow != "":
		return both("doesn't allow " + string(d.health.Refuses.Names()[0]))
	case !n.ClosedOff && v.ExitNode == "":
		return "", "direct"
	case !n.ClosedOff:
		return "", "via " + d.now.Node(v.ExitNode).Name
	}
	mine, all := 0, 0
	for _, o := range d.now.Nodes {
		if o.Tunnel {
			all++
		}
		if o.ExitNode == n.ID {
			mine++
		}
	}
	switch {
	case mine > 0:
		return "", "exit node for " + strconv.Itoa(mine)
	case len(d.now.SitesThrough(n.ID)) > 0:
		return "", "exit node for " + strconv.Itoa(all)
	}
	return "", "no traffic out"
}

func (d drawing) link(l domain.Link) LinkView {
	from, to := d.all.Ends(l.Pair)
	was, now := d.old.Link(l.Pair), d.now.Link(l.Pair)
	health, known := d.health.Links[l.Pair]
	v := LinkView{
		ID: l.String(), From: from, To: to, State: state(was != nil, now != nil, was != nil && l.Equal(*was)),
		Known: known, Down: d.down(l.Pair), InUse: cmp.Or(health.Transport, l.First()), Traffic: health.Traffic, Transports: []TransportView{}, Told: []LinkTold{},
		Suspend: l.Suspend, SuspendChanged: was != nil && l.Suspend != was.Suspend, MaySuspend: d.all.MaySuspend(l.Pair),
	}
	if v.Down {
		v.Since = d.downSince(l.Pair)
	}
	for _, t := range d.news.Told(l.Pair) {
		v.Told = append(v.Told, LinkTold{
			By: t.By, State: t.State, Since: millis(t.Since), Transport: t.Transport, Failure: words(t.Failure),
			Delay: float64(t.Delay.Microseconds()) / 1000, Speed: t.Speed,
		})
	}
	for _, t := range l.Transports {
		view := TransportView{Name: t.Name, On: !t.Off}
		if was != nil {
			view.Changed = slices.Contains(was.Transports, domain.Transport{Name: t.Name, Off: !t.Off})
		}
		switch {
		case t.Off || was == nil || !known:
		case v.Down, !health.Up:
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
		exit, was := d.now.ExitNodeFor(n.ID), d.old.ExitNodeFor(n.ID)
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
			if n.Tunnel && n.ID != s.ID && d.now.Linked(n.ID) {
				routes = append(routes, Route{Device: n.ID, Server: s.ID, Sites: true,
					State: state(len(was) > 0 && d.old.Node(n.ID) != nil, len(sites) > 0, true)})
			}
		}
	}
	return routes
}

// sites are those that go through a server, or that did if none does now.
func (d drawing) sites(server domain.NodeID) ExitNode {
	now, was := d.now.SitesThrough(server), d.old.SitesThrough(server)
	e := ExitNode{Server: server, Sites: now, State: state(len(was) > 0, len(now) > 0, domain.SameSites(now, was))}
	if len(now) == 0 {
		e.Sites = was
	}
	return e
}

// exitNodes are the ends of the routes, two at a server that has both kinds, and the
// direct sites.
func (d drawing) exitNodes(routes []Route) []ExitNode {
	exits := []ExitNode{}
	for _, r := range routes {
		same := func(o ExitNode) bool { return o.Server == r.Server && (len(o.Sites) > 0) == r.Sites }
		if i := slices.IndexFunc(exits, same); i >= 0 {
			if !r.Sites && r.State != exits[i].State {
				exits[i].State = Live // some of it was there and stays
			}
			continue
		}
		e := ExitNode{Server: r.Server, Sites: []string{}, State: r.State}
		if r.Sites {
			e = d.sites(r.Server)
		}
		exits = append(exits, e)
	}
	if direct := d.sites(""); len(direct.Sites) > 0 {
		exits = append(exits, direct)
	}
	return exits
}
