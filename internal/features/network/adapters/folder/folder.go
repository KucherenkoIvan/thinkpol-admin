// Package folder is a space's folder, the one the builder's commands use: the
// draft is its spec, the maps are those built in it. What the spec has no place
// for (where the cards are, undo, the devices that wait to join) is in the
// repository behind it.
//
// Somebody else may write the spec at any time. Their text wins: it becomes the
// draft, and the edit that met it is refused.
package folder

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"net/netip"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/KucherenkoIvan/go-kernel/ddd"

	"github.com/KucherenkoIvan/thinkpol-vpn/keyfile"
	localapiv1 "github.com/KucherenkoIvan/thinkpol-vpn/proto/gen/thinkpol/localapi/v1"

	"github.com/KucherenkoIvan/thinkpol-admin/internal/devmap"
	"github.com/KucherenkoIvan/thinkpol-admin/internal/features/network/application/ports"
	"github.com/KucherenkoIvan/thinkpol-admin/internal/features/network/domain"
	"github.com/KucherenkoIvan/thinkpol-admin/internal/links"
)

// store keeps what the folder has no place for.
type store interface {
	Get(ctx context.Context, tx ddd.Transaction) (domain.Saved, error)
	Save(ctx context.Context, tx ddd.Transaction, s domain.Saved) error
}

type Folder struct {
	dir   string
	saved store
	links links.Space

	mu   sync.Mutex
	last reading
	keys *devmap.SpaceKeys // of a space that begins, until they are written
}

// reading is what the files said. Nothing in it is changed later.
type reading struct {
	whole                 bool // the folder is a space's: it isn't new again
	mapsStamp, draftStamp string

	text  string
	draft source
	keys  map[string]devmap.NodePublic // of the draft's nodes, by name

	shown  domain.Network
	ahead  domain.Ahead
	broken string // why the text is no spec: the rest is of the last that was

	lacks domain.Part // of a new space, and nothing but its name is read then
	name  string

	all    []devmap.PastMap
	maps   []domain.Map // the live one first
	past   []source     // theirs
	known  map[domain.NodeID]devmap.NodePublic
	places []domain.Place
	live   ports.Live
}

// Check says what a folder that is no space's has against becoming one, or what is
// missing in one that was. It changes nothing.
func Check(dir string) error {
	f := newFolder(dir, nil, nil)
	_, err := f.read()
	return err
}

// New reads the folder once, to say at once what is missing.
func New(dir string, saved store, thinkpol localapiv1.LocalServiceClient) (*Folder, error) {
	f := newFolder(dir, saved, thinkpol)
	_, err := f.read()
	return f, err
}

func newFolder(dir string, saved store, thinkpol localapiv1.LocalServiceClient) *Folder {
	f := &Folder{dir: dir, saved: saved}
	f.links = links.Space{KeysDir: f.path("keys"), Map: f.path("map.bin"), Spec: f.path("spec.yaml"), Thinkpol: thinkpol}
	return f
}

func (f *Folder) path(name string) string { return filepath.Join(f.dir, name) }

// MapFile is the last map's.
func (f *Folder) MapFile() string { return f.links.Map }

func (f *Folder) Live() ports.Live {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.last.live
}

func (f *Folder) publicFile(name string) string {
	return filepath.Join(f.links.KeysDir, keyfile.NodePublicFile(name))
}

// stamp differs once one of the files is written.
func stamp(paths ...string) string {
	var b strings.Builder
	for _, path := range paths {
		if info, err := os.Stat(path); err == nil {
			fmt.Fprintln(&b, path, info.Size(), info.ModTime().UnixNano())
		}
	}
	return b.String()
}

func (f *Folder) mapsStamp() string { return stamp(filepath.Join(f.links.KeysDir, devmap.SecretsFile)) }

func (f *Folder) draftStamp(r reading) string {
	public, _ := filepath.Glob(f.publicFile("*"))
	files := append(public, f.links.Spec)
	if r.draft.Spec != nil {
		for _, l := range r.draft.Lists {
			files = append(files, f.listFile(l.File))
		}
	}
	return stamp(files...)
}

func (f *Folder) listFile(file string) string {
	if filepath.IsAbs(file) {
		return file
	}
	return f.path(file)
}

func (f *Folder) read() (reading, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	r := f.last
	if !r.whole {
		lacks, name, err := f.lacks()
		if lacks != "" || err != nil {
			return reading{lacks: lacks, name: name}, err
		}
	}
	text, err := os.ReadFile(f.links.Spec)
	mapsStamp := f.mapsStamp()
	if err == nil && mapsStamp == r.mapsStamp && string(text) == r.text && f.draftStamp(r) == r.draftStamp {
		return r, nil
	}
	if err == nil && (!r.whole || mapsStamp != r.mapsStamp) {
		err = f.readMaps(&r)
	}
	if err != nil && f.last.whole { // it was there when the app began
		r = f.last
		r.broken = f.line(err)
		return r, nil
	} else if err != nil {
		return r, err
	}
	r.mapsStamp, r.text = mapsStamp, string(text)
	if err := f.readDraft(&r); err != nil {
		if r.draft.Spec == nil && r.past == nil {
			return r, err
		}
		if r.broken = f.line(err); r.draft.Spec == nil { // it was never read
			r.draft, r.shown = r.past[0], r.maps[0].Network
		}
	}
	r.whole, r.draftStamp = true, f.draftStamp(r)
	f.last = r
	return r, nil
}

func (f *Folder) readMaps(r *reading) error {
	r.places, r.all, r.known, r.maps, r.past, r.live = nil, nil, map[domain.NodeID]devmap.NodePublic{}, nil, nil, ports.Live{}
	if devmap.NeverBuilt(f.links.KeysDir, f.links.Map) {
		_, err := devmap.LoadKeys(f.links.KeysDir, &devmap.Spec{})
		return err
	}
	published, err := devmap.ReadPublished(f.links.KeysDir, time.Now())
	if err != nil {
		return err
	}
	all, err := published.History(f.links.KeysDir)
	if err != nil {
		return err
	}
	r.all = all
	for _, p := range published.Places() {
		r.places = append(r.places, domain.Place{
			Node: domain.NodeID(p.Node), Approved: p.Decision == devmap.Approved, Declined: p.Decision == devmap.Declined, Until: p.Until,
		})
	}
	for i, m := range all {
		for _, pub := range m.Nodes {
			r.known[domain.NodeID(pub.ID.String())] = pub
		}
		if i > 0 && sameMap(m, all[i-1]) {
			r.maps[0].Last = m.Version
			continue
		}
		s := source{m.Spec, idsOf(m.Spec, m.Nodes)}
		now := domain.Map{Version: len(r.maps) + 1, First: m.Version, Last: m.Version, Network: s.network()}
		r.maps, r.past = slices.Insert(r.maps, 0, now), slices.Insert(r.past, 0, s)
	}
	r.live = ports.Live{
		Space: published.Space().String(), Name: published.Spec.SpaceName, Version: published.Version(),
		Nodes: map[netip.Addr]domain.NodeID{},
	}
	addresses := published.Addresses()
	for i, n := range r.maps[0].Network.Nodes {
		r.maps[0].Network.Nodes[i].IPv4 = addresses[string(n.ID)][0]
		for _, at := range addresses[string(n.ID)] {
			r.live.Nodes[at] = n.ID
		}
		if n.Tells() {
			r.live.Telling = append(r.live.Telling, n.ID)
		}
		if n.Serves() {
			r.live.Servers = append(r.live.Servers, n.ID)
		}
	}
	return nil
}

func sameMap(a, b devmap.PastMap) bool {
	return a.Spec.Source == b.Spec.Source && reflect.DeepEqual(a.Nodes, b.Nodes) &&
		reflect.DeepEqual(a.Spec.Vars, b.Spec.Vars) && reflect.DeepEqual(a.Spec.Lists, b.Spec.Lists)
}

func (f *Folder) readDraft(r *reading) error {
	s, err := devmap.ParseSpec(f.links.Spec, []byte(r.text), func(name string) (string, bool) {
		if v, ok := os.LookupEnv(name); ok {
			return v, true
		}
		for _, s := range r.past { // an earlier map's text may be back
			if v, ok := s.Vars[name]; ok {
				return v, true
			}
		}
		return "", false
	})
	if err != nil {
		return err
	}
	r.broken, r.keys = "", map[string]devmap.NodePublic{}
	for _, n := range s.Nodes {
		if pub, err := devmap.ReadNodePublic(f.publicFile(n.Name)); err == nil {
			r.keys[n.Name] = pub
		}
	}
	r.draft = source{s, ids{}}
	keys, found := maps.Clone(r.keys), slices.Collect(maps.Values(r.keys))
	for name, id := range r.liveSpec().ids { // the file may have gone with a rename
		if _, there := keys[name]; !there && !slices.Contains(found, r.known[id]) {
			keys[name] = r.known[id]
		}
	}
	r.draft = source{s, idsOf(s, keys)}
	r.shown = r.draft.network()
	f.lookAhead(r)
	return nil
}

func (f *Folder) lookAhead(r *reading) {
	r.ahead = domain.Ahead{NoWay: noWay(r)}
	if len(r.maps) == 0 && len(r.draft.Nodes) == 0 { // nothing is wrong with a new space
		return
	}
	p, err := f.preview(r.draft.Spec)
	if err != nil {
		r.ahead.Problem = f.line(err)
	}
	for _, c := range p.CutOff {
		r.ahead.CutOff = append(r.ahead.CutOff, domain.CutOff{ID: r.liveSpec().ids[c.Name], Reason: c.Reason})
	}
	for _, l := range p.Reconnect {
		r.ahead.Reconnect = append(r.ahead.Reconnect, domain.Between(domain.NodeID(l[0].String()), domain.NodeID(l[1].String())))
	}
	for id, at := range p.IPv4 {
		if n := r.shown.Node(domain.NodeID(id.String())); n != nil {
			n.IPv4 = at
		}
	}
	// What the canvas shows of the draft, written into the live map's spec, is the
	// draft but for the rest.
	seen, err := rewrite(r.liveSpec(), r.shown, r.past)
	if r.ahead.Unseen = err != nil || !reflect.DeepEqual(plain(seen.Spec), plain(r.draft.Spec)); err == nil {
		r.ahead.Seen = seen.Source
	}
}

// noWay looks in the last map's spec and in the draft: Approve adds the device to both.
func noWay(r *reading) map[domain.NodeID]map[domain.NodeID]domain.NodeID {
	all := map[domain.NodeID]map[domain.NodeID]domain.NodeID{}
	for _, server := range r.liveSpec().Nodes {
		if !server.Ingress {
			continue
		}
		id := r.liveSpec().ids[server.Name]
		all[id] = map[domain.NodeID]domain.NodeID{}
		for _, exit := range r.draft.ids {
			for _, s := range []source{r.liveSpec(), r.draft} {
				from, to := s.name(id), s.name(exit)
				if to == "" {
					all[id][exit] = exit
				} else if from != "" && all[id][exit] == "" {
					all[id][exit] = s.ids[s.NoWayOut(from, to)]
				}
			}
		}
	}
	return all
}

func (f *Folder) preview(s *devmap.Spec) (devmap.Preview, error) {
	if err := devmap.ReadLists(s, os.ReadFile); err != nil {
		return devmap.Preview{}, err
	}
	keys, err := devmap.LoadKeys(f.links.KeysDir, s)
	if err != nil {
		return devmap.Preview{}, err
	}
	return devmap.LookAhead(s, keys, f.links.KeysDir, time.Now())
}

// plain is a spec without where things are written and in which order, as far as
// that says nothing.
func plain(s *devmap.Spec) map[string]any {
	name := func(node int) string { return s.Nodes[node].Name }
	all := map[string]any{"space": s.SpaceName, "presets": s.Presets, "ipv4": s.IPv4Network, "ipv6": s.IPv6Network, "stun": s.STUN, "nostr": s.Nostr,
		"defaults": s.Defaults, "switch defaults": s.SwitchDefaults}
	for _, l := range s.Lists {
		l.Pos = devmap.Pos{}
		all["list "+l.Name] = l
	}
	for _, ch := range s.Chains {
		all["chain "+ch.Name] = name(ch.ExitNode)
	}
	for _, o := range s.Orders {
		a, b := name(o.Between[0]), name(o.Between[1])
		all["order "+min(a, b)+" "+max(a, b)] = []any{o.Transports, o.ByEgressInterface, o.Suspend}
	}
	for _, p := range s.Paths {
		path := make([]string, len(p.Nodes))
		for i, n := range p.Nodes {
			path[i] = name(n)
		}
		all["path "+strings.Join(path, " ")] = p.Fastest
	}
	var rules []string
	for i, r := range s.Rules {
		if site := "site " + r.Match.Value; devmap.IsSite(r) && all[site] == nil {
			all[site] = []any{r.Action, s.Before(i)}
		} else if !devmap.IsSite(r) {
			rules = append(rules, r.String())
		}
	}
	all["rules"] = rules
	for _, n := range s.Nodes {
		lists, chains := map[string]bool{}, map[string]bool{}
		for _, l := range n.Lists {
			lists[s.Lists[l].Name] = true
		}
		for _, ch := range n.Chains {
			chains[s.Chains[ch].Name] = true
		}
		var exits []string
		for _, ch := range n.Exits {
			exits = append(exits, s.Chains[ch].Name)
		}
		if n.Reality != nil {
			reality := *n.Reality
			reality.Pos, n.Reality = devmap.Pos{}, &reality
		}
		n.Pos, n.Lists, n.Chains, n.Exits = devmap.Pos{}, nil, nil, nil
		all["node "+n.Name] = []any{n, lists, chains, exits}
	}
	return all
}

// line is the first thing an error says, as the admin reads it on the canvas.
func (f *Folder) line(err error) string {
	var at *devmap.Error
	text := err.Error()
	if errors.As(err, &at) {
		if text = at.Msg; at.Pos.Line > 0 {
			text = fmt.Sprintf("spec.yaml, line %d: %s", at.Pos.Line, text)
		}
	}
	text, _, _ = strings.Cut(text, "\n")
	text, _, _ = strings.Cut(text, " (")
	text = strings.TrimPrefix(text, f.links.Spec+": ")
	return strings.ReplaceAll(text, f.dir+string(filepath.Separator), "")
}

// outcome tells what the builder refuses from what went wrong on this computer.
func (f *Folder) outcome(err error) error {
	var refused *devmap.Refusal
	var spec *devmap.Error
	switch {
	case err == nil:
		return nil
	case errors.As(err, &refused), errors.As(err, &spec):
		return &ports.RefusedError{Reason: f.line(err)}
	}
	return &ports.FailedError{Reason: f.line(err)}
}

func (f *Folder) Get(ctx context.Context, tx ddd.Transaction) (*domain.Space, error) {
	says, saved, err := f.both(ctx, tx)
	if err != nil {
		return nil, err
	}
	return domain.RestoreSpace(domain.SpaceSnapshot{Saved: saved, Folder: says}, time.Now()), nil
}

func (f *Folder) Canvas(ctx context.Context, tx ddd.Transaction) (domain.CanvasReadModel, error) {
	says, saved, err := f.both(ctx, tx)
	return domain.CanvasReadModel{
		Folder: says, Draft: saved.Draft, Positions: saved.Positions, Machines: saved.Machines, Computer: saved.Computer, Restored: saved.Restored, Backups: saved.Backups, CanUndo: len(saved.Past) > 0, CanRedo: len(saved.Future) > 0,
	}, err
}

func (f *Folder) both(ctx context.Context, tx ddd.Transaction) (domain.Folder, domain.Saved, error) {
	r, err := f.read()
	if err != nil {
		return domain.Folder{}, domain.Saved{}, f.outcome(err)
	}
	saved, err := f.saved.Get(ctx, tx)
	if r.lacks != "" {
		return domain.Folder{Lacks: r.lacks, Name: r.name, Broken: "the space has no keys yet"}, saved, f.outcome(err)
	}
	return domain.Folder{
		Name: r.draft.SpaceName, Text: r.text, Broken: r.broken, Shown: r.shown, Maps: r.maps, Places: r.places, Ahead: r.ahead,
	}, saved, f.outcome(err)
}

// Save writes the files last: if saving fails after that, the spec counts as
// written by somebody else.
func (f *Folder) Save(ctx context.Context, tx ddd.Transaction, space *domain.Space) error {
	s := space.Snapshot()
	if s.Broken != "" {
		return f.outcome(f.saved.Save(ctx, tx, s.Saved))
	}
	r, err := f.readFor(space)
	if err != nil {
		return err
	}
	want := s.Draft.Joined()
	if s.Draft.Source == "" {
		if s.Draft.Source, err = compose(r, want); err != nil {
			return &ports.RefusedError{Reason: f.line(err)}
		}
	}
	missing, err := f.publicFiles(r, want)
	if err != nil {
		return err
	}
	if err := f.saved.Save(ctx, tx, s.Saved); err != nil || s.Draft.Source == r.text && len(missing) == 0 {
		return f.outcome(err)
	}
	return f.outcome(f.write(r, s.Draft.Source, want, missing))
}

// readFor reads what the space was made of, or fails.
func (f *Folder) readFor(space *domain.Space) (reading, error) {
	r, err := f.read()
	if err != nil {
		return r, f.outcome(err)
	}
	return r, space.CheckUnchanged(r.text, r.broken)
}

// compose starts from the live map's spec if that leads to the draft, so that
// edits taken back one by one leave nothing.
func compose(r reading, want domain.Network) (string, error) {
	if live, err := rewrite(r.liveSpec(), r.shown, r.past); err == nil && live.Source == r.text {
		if next, err := rewrite(r.liveSpec(), want, r.past); err == nil {
			return next.Source, nil
		}
	}
	next, err := rewrite(r.draft, want, r.past)
	return next.Source, err
}

// publicFiles are those that a node of the network lacks under its name.
func (f *Folder) publicFiles(r reading, want domain.Network) (map[string]devmap.NodePublic, error) {
	missing := map[string]devmap.NodePublic{}
	for _, n := range want.Nodes {
		pub, known := r.known[n.ID]
		for name, id := range r.draft.ids {
			if key, ok := r.keys[name]; ok && id == n.ID {
				pub, known = key, true
			}
		}
		_, ours := r.keys[n.Name]
		if ours && r.draft.ids[n.Name] == n.ID || !known {
			continue
		}
		if ours {
			owner := r.draft.ids[n.Name]
			if _, kept := r.known[owner]; !kept && want.Node(owner) == nil {
				return nil, &ports.KeyTakenError{File: "keys/" + keyfile.NodePublicFile(n.Name)}
			}
		} else {
			if there, err := f.nameFree(r, n.Name, pub); err != nil {
				return nil, err
			} else if there {
				continue
			}
		}
		missing[n.Name] = pub
	}
	return missing, nil
}

// nameFree says whether the keys are there already under the name. Those of a node that is
// out of the space and the draft may be replaced: the maps before have them.
func (f *Folder) nameFree(r reading, name string, pub devmap.NodePublic) (there bool, err error) {
	has, err := devmap.ReadNodePublic(f.publicFile(name))
	id := domain.NodeID(has.ID.String())
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return false, nil
	case err == nil && has == pub:
		return true, nil
	case err == nil && r.shown.Node(id) == nil && devmap.Left(r.all, has):
		return false, nil
	case err == nil && r.shown.Node(id) == nil && len(r.maps) > 0 && r.maps[0].Network.Node(id) != nil:
		return false, &ports.RefusedError{Reason: name + " is in the space until you publish"}
	}
	return false, &ports.KeyTakenError{File: "keys/" + keyfile.NodePublicFile(name)}
}

// write leaves private keys alone: they are named after what the machine was
// called when it made them.
func (f *Folder) write(r reading, text string, want domain.Network, missing map[string]devmap.NodePublic) error {
	for name, pub := range missing {
		if err := devmap.ReplaceNodePublic(f.links.KeysDir, name, pub); err != nil {
			return err
		}
	}
	if err := devmap.ReplaceFile(f.links.Spec, []byte(text)); err != nil {
		return err
	}
	files, err := filepath.Glob(f.publicFile("*"))
	for _, file := range files {
		pub, rerr := devmap.ReadNodePublic(file)
		of := want.Node(domain.NodeID(pub.ID.String()))
		under := func(n domain.Node) bool { return f.publicFile(n.Name) == file }
		if rerr == nil && of != nil && !under(*of) && !slices.ContainsFunc(want.Nodes, under) {
			err = errors.Join(err, os.Remove(file)) // its name before
		}
	}
	return err
}

// Watch calls changed after a file here was written, the app's own ones too.
func (f *Folder) Watch(ctx context.Context, changed func(context.Context) error) error {
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	stamp := func() string {
		f.mu.Lock()
		defer f.mu.Unlock()
		return f.mapsStamp() + f.draftStamp(f.last)
	}
	for seen := stamp(); ; {
		select {
		case <-tick.C:
		case <-ctx.Done():
			return nil
		}
		if now := stamp(); now != seen {
			seen = now
			_ = changed(ctx) // the page shows what is wrong with them
		}
	}
}
