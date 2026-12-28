package main

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"google.golang.org/grpc"

	"github.com/KucherenkoIvan/thinkpol-vpn/keyfile"
	"github.com/KucherenkoIvan/thinkpol-vpn/netmap"

	"github.com/KucherenkoIvan/thinkpol-admin/internal/devmap"
	"github.com/KucherenkoIvan/thinkpol-admin/internal/example"
	"github.com/KucherenkoIvan/thinkpol-admin/internal/features/network/application/usecases/edit"
	"github.com/KucherenkoIvan/thinkpol-admin/internal/features/network/domain"
	"github.com/KucherenkoIvan/thinkpol-admin/ui"
)

// start runs the real app and returns its link and a function that stops it.
func start(t *testing.T, cfg config) (link *url.URL, stop func()) {
	t.Helper()
	cfg.noOpen = true
	ctx, cancel := context.WithCancel(context.Background())
	out, in := io.Pipe()
	stopped := make(chan error, 1)
	go func() {
		err := serve(ctx, cfg, in)
		_ = in.CloseWithError(io.EOF)
		stopped <- err
	}()
	line, err := bufio.NewReader(out).ReadString('\n')
	if err != nil {
		t.Fatalf("no link: %v, %v", err, <-stopped)
	}
	stop = func() {
		cancel()
		if err := <-stopped; err != nil {
			t.Errorf("stopping: %v", err)
		}
		stopped <- nil // stopping twice is fine
	}
	t.Cleanup(stop)
	if link, err = url.Parse(strings.TrimSpace(line)); err != nil {
		t.Fatal(err)
	}
	return link, stop
}

// home is the example space with its thinkpol.
type home struct {
	*example.Thinkpol
	cfg config
	ids map[string]domain.NodeID
}

func newHome(t *testing.T) home {
	t.Helper()
	dir, err := os.MkdirTemp("", "tp") // short: a socket's path has a limit
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	if err := example.New(dir, example.Spec); err != nil {
		t.Fatal(err)
	}
	h := home{cfg: config{dir: dir, socket: example.Socket(filepath.Join(dir, "api"))}, ids: map[string]domain.NodeID{}}
	var srv *grpc.Server
	if h.Thinkpol, srv, err = example.Listen(dir, h.cfg.socket); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(srv.Stop)
	names, err := devmap.ReadNames(filepath.Join(dir, "keys"))
	if err != nil {
		t.Fatal(err)
	}
	for id, name := range names {
		h.ids[name] = domain.NodeID(id.String())
	}
	return h
}

// say puts ids in the place of the machines' names, as <name>.
func (h home) say(text string) string {
	for name, id := range h.ids {
		text = strings.ReplaceAll(text, "<"+name+">", string(id))
	}
	return text
}

type browser struct {
	t      *testing.T
	client *http.Client
	origin string
	key    string
	opened *http.Response // the link's answer
}

// open visits the link as the admin's browser does.
func open(t *testing.T, link *url.URL) *browser {
	t.Helper()
	jar, _ := cookiejar.New(nil)
	b := &browser{t: t, client: &http.Client{Jar: jar}, origin: "http://" + link.Host}
	resp := b.do("GET", link.RequestURI(), "", nil)
	body, _ := io.ReadAll(resp.Body)
	key := regexp.MustCompile(`data-key="(\w+)"`).FindSubmatch(body)
	if resp.StatusCode != http.StatusOK || key == nil {
		t.Fatalf("the link answers %d, %s", resp.StatusCode, body)
	}
	b.key, b.opened = string(key[1]), resp
	c := resp.Cookies()
	if len(c) != 1 || !c[0].HttpOnly || c[0].SameSite != http.SameSiteStrictMode {
		t.Fatalf("cookies %v", c)
	}
	return b
}

func checkHeaders(t *testing.T, resp *http.Response) {
	t.Helper()
	for name, want := range map[string]string{
		"Content-Security-Policy": "default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self'; " +
			"connect-src 'self'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'",
		"Referrer-Policy":        "no-referrer",
		"X-Content-Type-Options": "nosniff",
	} {
		if got := resp.Header.Get(name); got != want {
			t.Errorf("%s: %s is %q", resp.Request.URL.Path, name, got)
		}
	}
}

// newStranger is any other program: it has no cookie.
func newStranger(t *testing.T, link *url.URL) *browser {
	return &browser{t: t, origin: "http://" + link.Host, client: &http.Client{}}
}

func (b *browser) do(method, path, body string, change func(*http.Request)) *http.Response {
	b.t.Helper()
	req, err := http.NewRequest(method, b.origin+path, strings.NewReader(body))
	if err != nil {
		b.t.Fatal(err)
	}
	if change != nil {
		change(req)
	}
	resp, err := b.client.Do(req)
	if err != nil {
		b.t.Fatal(err)
	}
	b.t.Cleanup(func() { _ = resp.Body.Close() })
	return resp
}

// tab opens the live stream; next waits for the next view on it.
func (b *browser) tab() (next func() edit.View) { return stream[edit.View](b) }

// stream has of each view what a T has.
func stream[T any](b *browser) (next func() T) {
	b.t.Helper()
	resp := b.do("GET", "/api/view?key="+b.key, "", nil)
	if resp.StatusCode != http.StatusOK {
		b.t.Fatalf("the stream answers %d", resp.StatusCode)
	}
	lines := bufio.NewScanner(resp.Body)
	return func() (v T) {
		b.t.Helper()
		for lines.Scan() {
			if data, ok := strings.CutPrefix(lines.Text(), "data:"); ok {
				if err := json.Unmarshal([]byte(data), &v); err != nil {
					b.t.Fatal(err)
				}
				return v
			}
		}
		b.t.Fatalf("the stream ended: %v", lines.Err())
		return v
	}
}

// act does one thing as the page does, and returns the answer.
func (b *browser) act(action string) (code int, body string) {
	b.t.Helper()
	resp := b.do("POST", "/api/actions?key="+b.key, action, nil)
	text, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(text)
}

func (b *browser) get(path string, into any) {
	b.t.Helper()
	resp := b.do("GET", path+"?key="+b.key, "", nil)
	if err := json.NewDecoder(resp.Body).Decode(into); err != nil || resp.StatusCode != http.StatusOK {
		b.t.Fatalf("%s: %d, %v", path, resp.StatusCode, err)
	}
}

func placeOf(t *testing.T, v edit.View, id domain.NodeID) domain.Position {
	t.Helper()
	for _, n := range v.Nodes {
		if n.ID == id {
			return domain.Position{X: n.X, Y: n.Y}
		}
	}
	t.Fatalf("no %s in %v", id, v)
	return domain.Position{}
}

func TestOnlyTheAdminsBrowserGetsIn(t *testing.T) {
	h := newHome(t)
	link, _ := start(t, h.cfg)
	stranger := newStranger(t, link)

	wrong := *link
	wrong.RawQuery = "token=guess"
	if code := stranger.do("GET", wrong.RequestURI(), "", nil).StatusCode; code != http.StatusUnauthorized {
		t.Errorf("a wrong token: %d", code)
	}
	if code := stranger.do("GET", "/open", "", nil).StatusCode; code != http.StatusUnauthorized {
		t.Errorf("no token: %d", code)
	}

	foreign := map[string]func(*http.Request){
		"a foreign Host":          func(r *http.Request) { r.Host = "attacker.example" },
		"localhost as Host":       func(r *http.Request) { r.Host = "localhost:" + link.Port() },
		"a foreign Origin":        func(r *http.Request) { r.Header.Set("Origin", "http://attacker.example") },
		"another port's Origin":   func(r *http.Request) { r.Header.Set("Origin", "http://127.0.0.1:1") },
		"an opaque page's Origin": func(r *http.Request) { r.Header.Set("Origin", "null") },
	}
	for name, change := range foreign {
		if code := stranger.do("GET", link.RequestURI(), "", change).StatusCode; code != http.StatusForbidden {
			t.Errorf("the link with %s: %d", name, code)
		}
	}

	admin := open(t, link) // the refused ones didn't use it up
	if code := stranger.do("GET", link.RequestURI(), "", nil).StatusCode; code != http.StatusUnauthorized {
		t.Errorf("a used token: %d", code)
	}

	move := h.say(`{"do":"move","on":"<laptop>","place":{"x":1,"y":2}}`)
	api := "/api/view?key=" + admin.key
	post := "/api/actions?key=" + admin.key
	routes := []struct{ method, path string }{
		{"GET", "/"}, {"GET", "/index.html"}, {"GET", "/nowhere"}, {"GET", api}, {"GET", "/api/view/"}, {"POST", post}, {"POST", "/open"},
		{"GET", "/api/pulls/network/laptop?key=" + admin.key}, {"GET", "/api/samples/laptop~relay?key=" + admin.key},
		{"GET", "/api/addresses?key=" + admin.key}, {"GET", "/api/recovery-key?key=" + admin.key},
	}
	for _, r := range routes {
		if code := stranger.do(r.method, r.path, move, nil).StatusCode; code != http.StatusUnauthorized {
			t.Errorf("%s %s without a cookie: %d", r.method, r.path, code)
		}
		for name, change := range foreign {
			if code := admin.do(r.method, r.path, move, change).StatusCode; code != http.StatusForbidden {
				t.Errorf("%s %s with the session and %s: %d", r.method, r.path, name, code)
			}
		}
	}

	for _, r := range []struct{ method, path string }{{"GET", "/api/view"}, {"GET", "/api/recovery-key"}, {"POST", "/api/actions?key=guess"}} {
		if code := admin.do(r.method, r.path, move, nil).StatusCode; code != http.StatusUnauthorized {
			t.Errorf("%s %s with the cookie but not the key: %d", r.method, r.path, code)
		}
	}
	if v := admin.tab()(); placeOf(t, v, h.ids["laptop"]) == (domain.Position{X: 1, Y: 2}) || v.NodeCount != 5 {
		t.Error("a refused request changed something")
	}
	sameOrigin := func(r *http.Request) { r.Header.Set("Origin", admin.origin) }
	if code := admin.do("POST", post, move, sameOrigin).StatusCode; code != http.StatusOK {
		t.Errorf("the owner's own request: %d", code)
	}
}

func TestTheSessionGetsThePage(t *testing.T) {
	link, _ := start(t, newHome(t).cfg)
	admin := open(t, link)
	checkHeaders(t, admin.opened)
	resp := admin.do("GET", "/", "", nil)
	checkHeaders(t, resp)
	body, _ := io.ReadAll(resp.Body)
	page, err := ui.Dist.ReadFile("dist/index.html")
	if err != nil {
		t.Skip("the page isn't built")
	}
	if resp.StatusCode != http.StatusOK {
		t.Errorf("the page: %d", resp.StatusCode)
	}
	if string(body) != string(page) {
		t.Errorf("not the page: %s", body)
	}
}

func (b *browser) ok(action string) string {
	b.t.Helper()
	code, body := b.act(action)
	if code != http.StatusOK {
		b.t.Fatalf("%s: %d, %s", action, code, body)
	}
	return body
}

// until reads views until one is as wanted.
func until[T any](t *testing.T, next func() T, is func(T) bool) T {
	t.Helper()
	var last T
	_, _, line, _ := runtime.Caller(1)
	timeout := time.AfterFunc(10*time.Second, func() { panic(fmt.Sprintf("line %d: the view never came, the last is %+v", line, last)) })
	defer timeout.Stop()
	for {
		if last = next(); is(last) {
			return last
		}
	}
}

func TestAChangeReachesOtherTabsAndOutlivesTheApp(t *testing.T) {
	h := newHome(t)
	link, stop := start(t, h.cfg)
	b := open(t, link)
	first, second := b.tab(), b.tab()
	if v := first(); v.NodeCount != 5 || len(v.Links) != 7 || len(v.Changes) != 0 {
		t.Fatalf("%+v", v)
	}
	want := domain.Position{X: -12.5}
	b.ok(h.say(`{"do":"move","on":"<nas>","place":{"x":-12.5,"y":0}}`))
	for _, next := range []func() edit.View{first, second} {
		until(t, next, func(v edit.View) bool { return placeOf(t, v, h.ids["nas"]) == want })
	}
	if body := b.ok(`{"do":"add","place":{"x":7,"y":8}}`); !strings.Contains(body, `"added":"n1"`) {
		t.Errorf("adding: %s", body)
	}
	b.ok(h.say(`{"do":"rename","on":"<nas>","to":"attic"}`))
	b.ok(`{"do":"undo"}`)
	b.ok(`{"do":"redo"}`)
	b.ok(h.say(`{"do":"remove","on":"<desktop>"}`))
	b.ok(h.say(`{"do":"take-back","on":"node:<desktop>"}`))

	pair := domain.Between(h.ids["nas"], h.ids["relay"]).String()
	for action, want := range map[string]struct {
		code int
		body string
	}{
		`{"do":"move","on":"toaster","place":{"x":1,"y":1}}`:          {http.StatusNotFound, "not_found"},
		`{"do":"move","on":"<nas>"}`:                                  {http.StatusBadRequest, "unknown_action"},
		`{"do":"move","on":"<nas>","place":{"x":1000001}}`:            {http.StatusBadRequest, "too far"},
		`{"do":"rename","on":"<nas>","to":"relay"}`:                   {http.StatusBadRequest, "there would be two nodes named relay"},
		`{"do":"pull","layer":"network","on":"<nas>","to":"<relay>"}`: {http.StatusBadRequest, "already linked"},
		`{"do":"pull","layer":"network","on":"<nas>","to":"n1"}`:      {http.StatusBadRequest, "only to a server"},
		`{"do":"restore","on":"last"}`:                                {http.StatusNotFound, "not_found"},
		`{"do":"approve","on":"<nas>","to":"123 456"}`:                {http.StatusNotFound, "not_found"},
		`{"do":"decline","on":"n1"}`:                                  {http.StatusBadRequest, "no link to a server"},
		`{"do":"dance"}`:                                              {http.StatusBadRequest, "unknown_action"},
		`{"on":"<nas>"}`:                                              {http.StatusBadRequest, "invalid_request"},
		`not json`:                                                    {http.StatusBadRequest, "invalid_request"},
	} {
		if code, body := b.act(h.say(action)); code != want.code || !strings.Contains(body, want.body) {
			t.Errorf("%s: %d, %s", action, code, body)
		}
	}
	var pulls []edit.Pull
	if b.get(h.say("/api/pulls/network/<nas>"), &pulls); len(pulls) != 5 {
		t.Errorf("%+v", pulls)
	}
	var samples edit.Samples
	if b.get("/api/samples/"+pair, &samples); samples.Delays == nil || len(samples.Delays) != 0 {
		t.Errorf("another machine's link: %+v", samples)
	}

	stop() // with both streams still open
	link, _ = start(t, h.cfg)
	v := open(t, link).tab()()
	if got := placeOf(t, v, h.ids["nas"]); got != want {
		t.Errorf("after a restart: %v, want %v", got, want)
	}
	if len(v.Changes) != 1 || !v.CanUndo || len(v.Nodes) != 6 {
		t.Errorf("after a restart: %+v", v)
	}
	if h.Handed != 1 {
		t.Error("a map went out that nobody published")
	}
}

func hasMap(v edit.View, id domain.NodeID) int {
	for _, n := range v.Nodes {
		if n.ID == id {
			return n.Has
		}
	}
	return -1
}

func TestPublish(t *testing.T) {
	h := newHome(t)
	link, _ := start(t, h.cfg)
	b := open(t, link)
	next := b.tab()
	known := func(v edit.View) bool { return v.Known == 3 && v.Online == 3 && v.Problem == "" }
	v := until(t, next, known)
	if hasMap(v, h.ids["laptop"]) != 1 || hasMap(v, h.ids["relay"]) != 1 || hasMap(v, h.ids["nas"]) != 0 {
		t.Errorf("%+v", v.Nodes)
	}
	mine := domain.Between(h.ids["laptop"], h.ids["relay"]).String()
	var samples edit.Samples
	if b.get("/api/samples/"+mine, &samples); len(samples.Delays) != 1 || samples.Delays[0] <= 0 {
		t.Errorf("%+v", samples)
	}

	// this machine still sees the server that its traffic doesn't leave from any more
	b.ok(h.say(`{"do":"exit","on":"<laptop>","to":"<relay>"}`))
	b.ok(`{"do":"publish"}`)
	v = until(t, next, func(v edit.View) bool { return v.Version == 2 && v.UpToDate == 3 && !v.Publishing && !v.CanUndo })
	if len(v.Changes) != 0 || v.Maps[0].Title != "laptop internet through relay" {
		t.Errorf("%+v, %+v", v.Changes, v.Maps)
	}
	s, err := h.Section("laptop")
	if err != nil || !slices.ContainsFunc(s.Rules, func(r netmap.Rule) bool { return r.String() == "default -> chain:far" }) {
		t.Errorf("laptop's rules in the map that went out: %v, %v", s.Rules, err)
	}

	// whose only server moves is cut off, and the admin has the last word
	h.ids["pair"] = domain.NodeID(domain.Between(h.ids["nas"], h.ids["relay-home"]).String())
	b.ok(h.say(`{"do":"unlink","on":"<pair>"}`))
	b.ok(`{"do":"publish"}`)
	until(t, next, func(v edit.View) bool { return v.Version == 3 && !v.Publishing })
	b.ok(h.say(`{"do":"address","on":"<relay>","to":"203.0.113.1"}`))
	if _, body := b.act(`{"do":"publish"}`); !strings.Contains(body, "it would cut off ") {
		t.Error(body)
	}
	b.ok(`{"do":"publish","to":"anyway"}`)
	until(t, next, func(v edit.View) bool { return v.Version == 4 && !v.Publishing })
	b.ok(h.say(`{"do":"remove","on":"<laptop>"}`))
	if _, body := b.act(`{"do":"publish","to":"anyway"}`); !strings.Contains(body, "this computer would leave the space") {
		t.Error(body)
	}
	b.ok(`{"do":"undo"}`)

	// an earlier map is the spec it was made from
	b.ok(`{"do":"restore","on":"1"}`)
	if text, _ := os.ReadFile(filepath.Join(h.cfg.dir, "spec.yaml")); string(text) != example.Spec {
		t.Errorf("%s", text)
	}
	if h.Handed != 4 {
		t.Errorf("%d maps were sent", h.Handed)
	}
}

func TestTheSpacesDefaultsReachTheMaps(t *testing.T) {
	h := newHome(t)
	link, _ := start(t, h.cfg)
	b := open(t, link)
	next := b.tab()
	until(t, next, func(v edit.View) bool { return v.Known == 3 && v.Problem == "" })
	nodes := slices.Sorted(maps.Keys(h.ids))
	sections := func() map[string]netmap.NodeSettings {
		t.Helper()
		all := map[string]netmap.NodeSettings{}
		for _, name := range nodes {
			s, err := h.Section(name)
			if err != nil {
				t.Fatal(err)
			}
			all[name] = s.Node
		}
		return all
	}
	publish := func(version int) map[string]netmap.NodeSettings {
		t.Helper()
		b.ok(`{"do":"publish"}`)
		until(t, next, func(v edit.View) bool { return v.Version == version && v.UpToDate == 3 && !v.Publishing })
		return sections()
	}
	idle := func(n netmap.NodeSettings) string {
		if i := n.Defaults.Links["udp"].IdleCheck; i != nil {
			return i.Min.String()
		}
		return ""
	}
	killSwitch := func(n netmap.NodeSettings) string {
		if on := n.Defaults.KillSwitch; on != nil {
			return strconv.FormatBool(*on)
		}
		return ""
	}
	want := func(all map[string]netmap.NodeSettings, what func(netmap.NodeSettings) string, want map[string]string) {
		t.Helper()
		for name, n := range all {
			if what(n) != want[name] {
				t.Errorf("%s has %q, want %q", name, what(n), want[name])
			}
		}
	}

	b.ok(`{"do":"default","option":"kill_switch","to":"on"}`)
	b.ok(h.say(`{"do":"default","on":"<nas>","option":"kill_switch","to":"off"}`))
	b.ok(`{"do":"default","option":"transports.udp.idle_check","to":"30s-1m"}`)
	b.ok(h.say(`{"do":"default","on":"<relay>","option":"transports.udp.idle_check","to":"20s-1m"}`))
	all := publish(2)
	want(all, killSwitch, map[string]string{"laptop": "true", "desktop": "true", "nas": "false"})
	want(all, idle, map[string]string{"laptop": "30s", "desktop": "30s", "nas": "30s", "relay": "20s", "relay-home": "30s"})

	// one that is set back follows the space again
	b.ok(h.say(`{"do":"default","on":"<nas>","option":"kill_switch","to":""}`))
	want(publish(3), killSwitch, map[string]string{"laptop": "true", "desktop": "true", "nas": "true"})
	b.ok(`{"do":"default","option":"kill_switch","to":"off"}`)
	was := publish(4)
	want(was, killSwitch, map[string]string{"laptop": "false", "desktop": "false", "nas": "false"})

	// those of the switches are for nodes to come
	for _, name := range domain.SwitchNames {
		b.ok(`{"do":"default","option":"` + string(name) + `","to":"on"}`)
	}
	for name, n := range publish(5) {
		if n.Switches != was[name].Switches {
			t.Errorf("%s had %+v and has %+v", name, was[name].Switches, n.Switches)
		}
	}

	// the file alone builds the same map
	keys, spec := filepath.Join(h.cfg.dir, "keys"), filepath.Join(h.cfg.dir, "spec.yaml")
	file := filepath.Join(h.cfg.dir, "map.bin")
	mustRunCLI(t, "map", "build", "-keys", keys, "-out", file, spec)
	m, err := netmap.Verify(readTestFile(t, file), devmapTrust(t, keys))
	if err != nil {
		t.Fatal(err)
	}
	for name, n := range sections() {
		k, err := devmap.ReadNodeKey(filepath.Join(keys, keyfile.NodeKeyFile(name)))
		if err != nil {
			t.Fatal(err)
		}
		if built, err := m.Open(k.Map); err != nil || !reflect.DeepEqual(built.Node, n) {
			t.Errorf("%s: %v, by the command\n%+v\nand by the app\n%+v", name, err, built.Node, n)
		}
	}
}

func TestAMapThatIsNotOut(t *testing.T) {
	h := newHome(t)
	if err := example.Build(h.cfg.dir); err != nil { // by the command, and not sent
		t.Fatal(err)
	}
	link, _ := start(t, h.cfg)
	b := open(t, link)
	next := b.tab()
	until(t, next, func(v edit.View) bool { return v.Unsent })
	b.ok(h.say(`{"do":"rename","on":"<nas>","to":"attic"}`))
	b.ok(`{"do":"publish"}`)
	v := until(t, next, func(v edit.View) bool { return !v.Unsent && !v.Publishing })
	if h.Handed != 2 || len(v.Changes) != 1 || v.Version != 1 {
		t.Errorf("%d sent, %+v", h.Handed, v)
	}

	// a map or a name that can't be written is no refusal, and the draft stays
	b.ok(h.say(`{"do":"exit","on":"<nas>","to":"<relay>"}`))
	keys := filepath.Join(h.cfg.dir, "keys")
	mode := func(mode os.FileMode) {
		if err := os.Chmod(keys, mode); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() { mode(0o700) }) // so that it can be removed
	mode(0o500)
	for _, act := range []string{`{"do":"publish"}`, h.say(`{"do":"rename","on":"<nas>","to":"cellar"}`)} {
		if code, body := b.act(act); code != http.StatusInternalServerError || !strings.Contains(body, "permission denied") || strings.Contains(body, h.cfg.dir) {
			t.Errorf("%s: %d, %s", act, code, body)
		}
	}
	mode(0o700)
	if v := b.tab()(); len(v.Changes) != 2 || !v.CanUndo || v.Version != 1 {
		t.Errorf("%+v", v)
	}

	h.Off()
	until(t, next, func(v edit.View) bool { return v.Problem == "thinkpol is off on this computer" && v.Online == 0 })
	if _, body := b.act(`{"do":"publish"}`); !strings.Contains(body, "thinkpol is off") || h.Handed != 2 {
		t.Error(body)
	}
	h.Up()
	h.Down("relay")
	v = until(t, next, func(v edit.View) bool { return len(v.Alarms) == 1 && v.Online == 2 })
	if v.Alarms[0].Name != "laptop – relay" {
		t.Errorf("%+v", v)
	}
}

func TestSomebodyElseWritesTheSpec(t *testing.T) {
	h := newHome(t)
	link, _ := start(t, h.cfg)
	b := open(t, link)
	next := b.tab()
	b.ok(h.say(`{"do":"rename","on":"<nas>","to":"attic"}`))
	write := func(text string) {
		t.Helper()
		if err := devmap.ReplaceFile(filepath.Join(h.cfg.dir, "spec.yaml"), []byte(text)); err != nil {
			t.Fatal(err)
		}
	}
	// their text has the old name, whose public file went with the rename
	write(strings.Replace(example.Spec, "exit_node: relay}", "exit_node: relay-home}", 1))
	v := until(t, next, func(v edit.View) bool {
		return !v.CanUndo && len(v.Changes) > 0 && v.Changes[0].ID != "name:"+string(h.ids["nas"])
	})
	if len(v.Changes) != 3 { // the sites of both servers, and a chain that has another's exit
		t.Errorf("%+v", v.Changes)
	}
	if v.CantBuild != "" { // for a moment
		until(t, next, func(v edit.View) bool { return v.CantBuild == "" })
	}
	write("nodes: [")
	v = until(t, next, func(v edit.View) bool { return v.CantBuild != "" })
	if !strings.HasPrefix(v.CantBuild, "spec.yaml, line 1: ") || len(v.Nodes) != 5 {
		t.Errorf("%+v", v)
	}
	write(example.Spec)
	until(t, next, func(v edit.View) bool { return v.CantBuild == "" && len(v.Changes) == 0 })
}

func TestADeviceJoinsOnTheCanvas(t *testing.T) {
	h := newHome(t)
	link, _ := start(t, h.cfg)
	b := open(t, link)
	next := b.tab()
	until(t, next, func(v edit.View) bool { return v.Known == 3 })
	b.ok(h.say(`{"do":"rename","on":"<nas>","to":"attic"}`)) // waits for its own map

	device := func(v edit.View, id domain.NodeID) (n edit.NodeView) {
		for _, n = range v.Nodes {
			if n.ID == id {
				return n
			}
		}
		return edit.NodeView{}
	}
	invited := func(id string) string {
		t.Helper()
		v := until(t, next, func(v edit.View) bool { return device(v, domain.NodeID(id)).Invite == "ready" })
		if v.Unsent {
			t.Error("a map that this machine is about to take counts as not sent")
		}
		return device(v, domain.NodeID(id)).InviteURL
	}
	b.ok(`{"do":"add","place":{"x":70,"y":80}}`)
	b.ok(`{"do":"rename","on":"n1","to":"tablet"}`)
	b.ok(h.say(`{"do":"pull","layer":"network","on":"n1","to":"<relay>"}`))
	invited("n1")
	open := func(server string) (n int) {
		t.Helper()
		s, err := h.Section(server)
		if err != nil {
			t.Fatal(err)
		}
		for _, p := range s.Places {
			approved := slices.ContainsFunc(s.Peers, func(o netmap.Peer) bool { return o.ID == p.Node })
			if !p.Declined && !approved {
				n++
			}
		}
		return n
	}
	// through the other server after all, at once: the first link ends
	h.ids["wrong"] = domain.NodeID(domain.Between("n1", h.ids["relay"]).String())
	b.ok(h.say(`{"do":"unlink","on":"<wrong>"}`))
	if n := open("relay"); n > 0 {
		t.Errorf("%d links that nobody sees still work", n)
	}
	until(t, next, func(v edit.View) bool { return device(v, "n1").Invite == "" })
	b.ok(h.say(`{"do":"pull","layer":"network","on":"n1","to":"<relay-home>"}`))
	url := invited("n1")
	b.ok(h.say(`{"do":"exit","on":"n1","to":"<relay>"}`))
	code, err := h.Ask(url)
	if err != nil {
		t.Fatal(err)
	}
	until(t, next, func(v edit.View) bool { return device(v, "n1").JoinCode == code })
	if code, body := b.act(`{"do":"approve","on":"n1","to":"000 000"}`); code != http.StatusBadRequest || !strings.Contains(body, "shows another join code") {
		t.Error(body)
	}
	b.ok(h.say(`{"do":"rename","on":"<relay-home>","to":"home"}`))
	if _, body := b.act(`{"do":"approve","on":"n1","to":"` + code + `"}`); !strings.Contains(body, "publish home first") {
		t.Error(body)
	}
	b.ok(`{"do":"undo"}`)
	b.ok(`{"do":"approve","on":"n1","to":"` + code + `"}`)
	v := until(t, next, func(v edit.View) bool { return v.NodeCount == 6 })
	if len(v.Changes) != 1 || len(v.Nodes) != 6 || device(v, "n1").ID != "" {
		t.Errorf("%+v", v)
	}
	i := slices.IndexFunc(v.Nodes, func(n edit.NodeView) bool { return n.Name == "tablet" })
	if n := v.Nodes[i]; n.X != 70 || n.ExitNode != h.ids["relay"] || n.State != edit.Live {
		t.Errorf("%+v", n)
	}

	// one that is declined asks again with a new link
	b.ok(`{"do":"add"}`)
	b.ok(`{"do":"rename","on":"n2","to":"phone"}`)
	b.ok(h.say(`{"do":"pull","layer":"network","on":"<relay-home>","to":"n2"}`))
	b.ok(`{"do":"decline","on":"n2"}`)
	until(t, next, func(v edit.View) bool { return device(v, "n2").Invite == "expired" })
	b.ok(`{"do":"new-invite","on":"n2"}`)
	until(t, next, func(v edit.View) bool { return device(v, "n2").Invite == "ready" })
	b.ok(`{"do":"remove","on":"n2"}`)
	if n := open("relay-home"); n > 0 {
		t.Errorf("%d links that nobody sees still work", n)
	}
}

func TestServeSaysWhatIsWrongWithTheFolder(t *testing.T) {
	h := newHome(t)
	start(t, h.cfg)
	remove := func(files ...string) func(dir string) {
		return func(dir string) {
			for _, f := range files {
				if err := os.RemoveAll(filepath.Join(dir, f)); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
	space := func(without ...string) string {
		dir := newHome(t).cfg.dir
		remove(append(without, "api")...)(dir)
		return dir
	}
	holiday := t.TempDir()
	if err := os.WriteFile(filepath.Join(holiday, "photo.jpg"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	readOnly := t.TempDir()
	if err := os.Chmod(readOnly, 0o500); err != nil { //nolint:gosec // a folder
		t.Fatal(err)
	}
	for name, c := range map[string]struct{ dir, want string }{
		"open already":               {h.cfg.dir, "another tpol-admin is working in"},
		"no folder":                  {filepath.Join(t.TempDir(), "none"), "no such file"},
		"something else's":           {holiday, "isn't empty"},
		"not writable":               {readOnly, "permission denied"},
		"without the spec":           {space("spec.yaml"), "has no spec.yaml"},
		"without its keys":           {space("keys"), "space.key is missing"},
		"without the signing key":    {space("keys/space.key"), "space.key: no such file"},
		"without the public keys":    {space("keys/space.pub"), "space.pub: no such file"},
		"without the secrets":        {space("keys/link-secrets.json"), "tpol-admin map build"},
		"with neither spec nor keys": {space("spec.yaml", "keys"), "has no spec.yaml"},
	} {
		before, _ := os.ReadDir(c.dir)
		err := serve(t.Context(), config{dir: c.dir, noOpen: true}, io.Discard)
		if err == nil || !strings.Contains(err.Error(), c.want) || strings.Contains(err.Error(), "\n") {
			t.Errorf("%s: %q, want %q", name, err, c.want)
		}
		if after, _ := os.ReadDir(c.dir); len(after) != len(before) {
			t.Errorf("%s: it left %v", name, after)
		}
	}
}

func TestTheDevelopmentPageIsBehindTheSessionToo(t *testing.T) {
	vite := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "from vite, cookie:"+r.Header.Get("Cookie"))
	}))
	defer vite.Close()
	cfg := newHome(t).cfg
	cfg.devUI = vite.URL
	link, _ := start(t, cfg)

	stranger := newStranger(t, link)
	if code := stranger.do("GET", "/src/main.tsx", "", nil).StatusCode; code != http.StatusUnauthorized {
		t.Errorf("without a cookie: %d", code)
	}
	body, _ := io.ReadAll(open(t, link).do("GET", "/src/main.tsx", "", nil).Body)
	if string(body) != "from vite, cookie:" {
		t.Errorf("with the session: %q", body)
	}
}

func TestTheDatabaseIsTheOwnersOnly(t *testing.T) {
	h := newHome(t)
	if err := os.WriteFile(filepath.Join(h.cfg.dir, "tpol-admin.db"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	start(t, h.cfg)
	files, err := filepath.Glob(filepath.Join(h.cfg.dir, "tpol-admin.db*"))
	if err != nil || len(files) < 2 {
		t.Fatalf("want the database and its side files, got %v, %v", files, err)
	}
	for _, f := range files {
		if info, err := os.Stat(f); err != nil || info.Mode().Perm() != 0o600 {
			t.Errorf("%v, %v", info, err)
		}
	}
}

func TestTheLinkIsNotInTheProcessList(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	t.Setenv("OUT", dir)
	standIn := "#!/bin/sh\necho \"$*\" >\"$OUT/args\"\ncat >\"$OUT/stdin\"\n"
	if err := os.WriteFile(filepath.Join(dir, "osascript"), []byte(standIn), 0o700); err != nil {
		t.Fatal(err)
	}
	openBrowser("http://127.0.0.1:1/open?token=secret")
	args, _ := os.ReadFile(filepath.Join(dir, "args"))
	stdin, _ := os.ReadFile(filepath.Join(dir, "stdin"))
	if string(args) != "-\n" || string(stdin) != `open location "http://127.0.0.1:1/open?token=secret"` {
		t.Errorf("arguments %q, stdin %q", args, stdin)
	}
}
