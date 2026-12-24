package main

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/KucherenkoIvan/thinkpol-admin/internal/features/network/domain"
)

// start runs the real app and returns its link and a function that stops it.
func start(t *testing.T, cfg config) (link *url.URL, stop func()) {
	t.Helper()
	cfg.addr, cfg.noOpen = "127.0.0.1:0", true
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

type browser struct {
	t      *testing.T
	client *http.Client
	origin string
	key    string
}

// open visits the link as the owner's browser does.
func open(t *testing.T, link *url.URL) *browser {
	t.Helper()
	jar, _ := cookiejar.New(nil)
	b := &browser{t: t, client: &http.Client{Jar: jar}, origin: "http://" + link.Host}
	b.client.CheckRedirect = func(req *http.Request, _ []*http.Request) error {
		b.key = req.URL.Fragment
		return http.ErrUseLastResponse
	}
	resp, err := b.client.Get(link.String())
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusSeeOther || strings.Contains(resp.Header.Get("Location"), "token") {
		t.Fatalf("the link answers %d to %q", resp.StatusCode, resp.Header.Get("Location"))
	}
	c := resp.Cookies()
	if len(c) != 1 || !c[0].HttpOnly || c[0].SameSite != http.SameSiteStrictMode {
		t.Fatalf("cookies %v", c)
	}
	return b
}

// newStranger is any other program: no cookie, and it sees each answer
// itself, not the one a redirect leads to.
func newStranger(t *testing.T, link *url.URL) *browser {
	return &browser{t: t, origin: "http://" + link.Host, client: &http.Client{
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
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

// tab opens the live stream; next waits for the next drawing on it.
func (b *browser) tab() (next func() domain.Drawing) {
	b.t.Helper()
	resp := b.do("GET", "/api/drawing?key="+b.key, "", nil)
	if resp.StatusCode != http.StatusOK {
		b.t.Fatalf("the stream answers %d", resp.StatusCode)
	}
	lines := bufio.NewScanner(resp.Body)
	return func() (d domain.Drawing) {
		b.t.Helper()
		for lines.Scan() {
			if data, ok := strings.CutPrefix(lines.Text(), "data:"); ok {
				if err := json.Unmarshal([]byte(data), &d); err != nil {
					b.t.Fatal(err)
				}
				return d
			}
		}
		b.t.Fatalf("the stream ended: %v", lines.Err())
		return d
	}
}

func (b *browser) move(machine, place string) int {
	b.t.Helper()
	return b.do("PUT", "/api/machines/"+machine+"/place?key="+b.key, place, nil).StatusCode
}

func placeOf(t *testing.T, d domain.Drawing, id domain.MachineID) domain.Place {
	t.Helper()
	for _, m := range d.Machines {
		if m.ID == id {
			return domain.Place{X: m.X, Y: m.Y}
		}
	}
	t.Fatalf("no %s in %v", id, d)
	return domain.Place{}
}

func TestOnlyTheOwnersBrowserGetsIn(t *testing.T) {
	link, _ := start(t, config{dir: t.TempDir()})
	stranger := newStranger(t, link)

	wrong := *link
	wrong.RawQuery = "token=guess"
	if code := stranger.do("GET", wrong.RequestURI(), "", nil).StatusCode; code != http.StatusUnauthorized {
		t.Errorf("a wrong token: %d", code)
	}
	if code := stranger.do("GET", "/open", "", nil).StatusCode; code != http.StatusUnauthorized {
		t.Errorf("no token: %d", code)
	}

	owner := open(t, link)
	if code := stranger.do("GET", link.RequestURI(), "", nil).StatusCode; code != http.StatusUnauthorized {
		t.Errorf("a used token: %d", code)
	}

	const place = `{"x":1,"y":2}`
	api := "/api/drawing?key=" + owner.key
	put := "/api/machines/laptop/place?key=" + owner.key
	routes := []struct{ method, path string }{
		{"GET", "/"}, {"GET", "/index.html"}, {"GET", "/nowhere"}, {"GET", api}, {"GET", "/api/drawing/"}, {"PUT", put}, {"POST", "/open"},
	}
	for _, r := range routes {
		if code := stranger.do(r.method, r.path, place, nil).StatusCode; code != http.StatusUnauthorized {
			t.Errorf("%s %s without a cookie: %d", r.method, r.path, code)
		}
		for name, change := range map[string]func(*http.Request){
			"a foreign Host":          func(r *http.Request) { r.Host = "attacker.example" },
			"localhost as Host":       func(r *http.Request) { r.Host = "localhost:" + link.Port() },
			"a foreign Origin":        func(r *http.Request) { r.Header.Set("Origin", "http://attacker.example") },
			"another port's Origin":   func(r *http.Request) { r.Header.Set("Origin", "http://127.0.0.1:1") },
			"an opaque page's Origin": func(r *http.Request) { r.Header.Set("Origin", "null") },
		} {
			if code := owner.do(r.method, r.path, place, change).StatusCode; code != http.StatusForbidden {
				t.Errorf("%s %s with the session and %s: %d", r.method, r.path, name, code)
			}
		}
	}

	for _, r := range []struct{ method, path string }{{"GET", "/api/drawing"}, {"PUT", "/api/machines/laptop/place?key=guess"}} {
		if code := owner.do(r.method, r.path, place, nil).StatusCode; code != http.StatusUnauthorized {
			t.Errorf("%s %s with the cookie but not the key: %d", r.method, r.path, code)
		}
	}
	if got := placeOf(t, owner.tab()(), "laptop"); got == (domain.Place{X: 1, Y: 2}) {
		t.Error("a refused request moved a machine")
	}
	sameOrigin := func(r *http.Request) { r.Header.Set("Origin", owner.origin) }
	if code := owner.do("PUT", put, place, sameOrigin).StatusCode; code != http.StatusNoContent {
		t.Errorf("the owner's own request: %d", code)
	}
}

func TestAPlaceReachesOtherTabsAndOutlivesTheApp(t *testing.T) {
	dir := t.TempDir()
	link, stop := start(t, config{dir: dir})
	b := open(t, link)
	first, second := b.tab(), b.tab()
	if d := first(); len(d.Machines) != 5 || len(d.Links) != 4 {
		t.Fatalf("the demo network: %v", d)
	}
	second()

	if code := b.move("phone", `{"x":-12.5,"y":0}`); code != http.StatusNoContent {
		t.Fatalf("moving: %d", code)
	}
	want := domain.Place{X: -12.5}
	for _, next := range []func() domain.Drawing{first, second} {
		if got := placeOf(t, next(), "phone"); got != want {
			t.Errorf("a tab sees %v, want %v", got, want)
		}
	}
	if code := b.move("toaster", `{"x":1,"y":1}`); code != http.StatusNotFound {
		t.Errorf("moving an unknown machine: %d", code)
	}
	if code := b.move("phone", `{"x":1}`); code != http.StatusBadRequest {
		t.Errorf("half a place: %d", code)
	}

	stop() // with both streams still open
	link, _ = start(t, config{dir: dir})
	if got := placeOf(t, open(t, link).tab()(), "phone"); got != want {
		t.Errorf("after a restart: %v, want %v", got, want)
	}
}

func TestTheDevelopmentPageIsBehindTheSessionToo(t *testing.T) {
	vite := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "from vite, cookie:"+r.Header.Get("Cookie"))
	}))
	defer vite.Close()
	link, _ := start(t, config{dir: t.TempDir(), devUI: vite.URL})

	stranger := newStranger(t, link)
	if code := stranger.do("GET", "/src/main.tsx", "", nil).StatusCode; code != http.StatusUnauthorized {
		t.Errorf("without a cookie: %d", code)
	}
	body, _ := io.ReadAll(open(t, link).do("GET", "/src/main.tsx", "", nil).Body)
	if string(body) != "from vite, cookie:" {
		t.Errorf("with the session: %q", body)
	}
}

func TestOnlyLoopback(t *testing.T) {
	for _, addr := range []string{":0", "0.0.0.0:0", "192.0.2.1:0"} {
		if err := serve(context.Background(), config{dir: t.TempDir(), addr: addr, noOpen: true}, io.Discard); err == nil {
			t.Errorf("%s: accepted", addr)
		}
	}
}
