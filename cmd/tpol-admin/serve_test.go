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
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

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

type browser struct {
	t      *testing.T
	client *http.Client
	origin string
	key    string
	opened *http.Response // the link's answer
}

// open visits the link as the owner's browser does.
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
func (b *browser) tab() (next func() domain.View) {
	b.t.Helper()
	resp := b.do("GET", "/api/view?key="+b.key, "", nil)
	if resp.StatusCode != http.StatusOK {
		b.t.Fatalf("the stream answers %d", resp.StatusCode)
	}
	lines := bufio.NewScanner(resp.Body)
	return func() (v domain.View) {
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

func placeOf(t *testing.T, v domain.View, id domain.NodeID) domain.Place {
	t.Helper()
	for _, n := range v.Nodes {
		if n.ID == id {
			return domain.Place{X: n.X, Y: n.Y}
		}
	}
	t.Fatalf("no %s in %v", id, v)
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

	owner := open(t, link) // the refused ones didn't use it up
	if code := stranger.do("GET", link.RequestURI(), "", nil).StatusCode; code != http.StatusUnauthorized {
		t.Errorf("a used token: %d", code)
	}

	const move = `{"do":"move","on":"laptop","place":{"x":1,"y":2}}`
	api := "/api/view?key=" + owner.key
	post := "/api/actions?key=" + owner.key
	routes := []struct{ method, path string }{
		{"GET", "/"}, {"GET", "/index.html"}, {"GET", "/nowhere"}, {"GET", api}, {"GET", "/api/view/"}, {"POST", post}, {"POST", "/open"},
		{"GET", "/api/pulls/network/laptop?key=" + owner.key}, {"GET", "/api/samples/laptop~relay?key=" + owner.key},
		{"GET", "/api/example?key=" + owner.key}, {"POST", "/api/example/large?key=" + owner.key},
	}
	for _, r := range routes {
		if code := stranger.do(r.method, r.path, move, nil).StatusCode; code != http.StatusUnauthorized {
			t.Errorf("%s %s without a cookie: %d", r.method, r.path, code)
		}
		for name, change := range foreign {
			if code := owner.do(r.method, r.path, move, change).StatusCode; code != http.StatusForbidden {
				t.Errorf("%s %s with the session and %s: %d", r.method, r.path, name, code)
			}
		}
	}

	for _, r := range []struct{ method, path string }{{"GET", "/api/view"}, {"POST", "/api/actions?key=guess"}, {"POST", "/api/example/large"}} {
		if code := owner.do(r.method, r.path, move, nil).StatusCode; code != http.StatusUnauthorized {
			t.Errorf("%s %s with the cookie but not the key: %d", r.method, r.path, code)
		}
	}
	if v := owner.tab()(); placeOf(t, v, "laptop") == (domain.Place{X: 1, Y: 2}) || v.Machines != 5 {
		t.Error("a refused request changed something")
	}
	sameOrigin := func(r *http.Request) { r.Header.Set("Origin", owner.origin) }
	if code := owner.do("POST", post, move, sameOrigin).StatusCode; code != http.StatusOK {
		t.Errorf("the owner's own request: %d", code)
	}
}

func TestTheSessionGetsThePage(t *testing.T) {
	link, _ := start(t, config{dir: t.TempDir()})
	owner := open(t, link)
	checkHeaders(t, owner.opened)
	resp := owner.do("GET", "/", "", nil)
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

func TestAChangeReachesOtherTabsAndOutlivesTheApp(t *testing.T) {
	dir := t.TempDir()
	link, stop := start(t, config{dir: dir})
	b := open(t, link)
	first, second := b.tab(), b.tab()
	if v := first(); v.Machines != 5 || len(v.Links) != 7 || len(v.Changes) != 0 {
		t.Fatalf("the example: %+v", v)
	}
	second()

	ok := func(action string) string {
		t.Helper()
		code, body := b.act(action)
		if code != http.StatusOK {
			t.Fatalf("%s: %d, %s", action, code, body)
		}
		return body
	}
	ok(`{"do":"move","on":"nas","place":{"x":-12.5,"y":0}}`)
	want := domain.Place{X: -12.5}
	for _, next := range []func() domain.View{first, second} {
		if got := placeOf(t, next(), "nas"); got != want {
			t.Errorf("a tab sees %v, want %v", got, want)
		}
	}
	if body := ok(`{"do":"add","to":"server","place":{"x":7,"y":8}}`); body != `{"added":"n6"}` {
		t.Errorf("adding: %s", body)
	}
	ok(`{"do":"pull","layer":"network","on":"nas","to":"n6"}`)
	ok(`{"do":"undo"}`)
	ok(`{"do":"redo"}`)
	ok(`{"do":"raise-transport","on":"relay~nas","to":"udp"}`)
	ok(`{"do":"take-back","on":"link:nas~relay"}`)

	for action, want := range map[string]struct {
		code int
		body string
	}{
		`{"do":"move","on":"toaster","place":{"x":1,"y":1}}`:   {http.StatusNotFound, "not_found"},
		`{"do":"move","on":"nas"}`:                             {http.StatusNotFound, "not_found"},
		`{"do":"move","on":"nas","place":{"x":1000001}}`:       {http.StatusBadRequest, "too far"},
		`{"do":"rename","on":"nas","to":"relay"}`:              {http.StatusBadRequest, "there would be two machines named relay"},
		`{"do":"pull","layer":"network","on":"nas","to":"n6"}`: {http.StatusBadRequest, "already linked"},
		`{"do":"restore","on":"last"}`:                         {http.StatusNotFound, "not_found"},
		`{"do":"dance"}`:                                       {http.StatusBadRequest, "unknown_action"},
		`{"on":"nas"}`:                                         {http.StatusBadRequest, "invalid_request"},
		`not json`:                                             {http.StatusBadRequest, "invalid_request"},
	} {
		if code, body := b.act(action); code != want.code || !strings.Contains(body, want.body) {
			t.Errorf("%s: %d, %s", action, code, body)
		}
	}

	var pulls []domain.Pull
	if b.get("/api/pulls/network/nas", &pulls); len(pulls) != 5 {
		t.Errorf("%+v", pulls)
	}
	var samples domain.Samples
	if b.get("/api/samples/nas~relay", &samples); len(samples.Delays) != 40 || samples.Delays[39] <= 0 {
		t.Errorf("%+v", samples)
	}

	stop() // with both streams still open
	link, _ = start(t, config{dir: dir})
	b = open(t, link)
	v := b.tab()()
	if got := placeOf(t, v, "nas"); got != want {
		t.Errorf("after a restart: %v, want %v", got, want)
	}
	if len(v.Changes) != 2 || !v.CanUndo {
		t.Errorf("after a restart: %+v", v.Changes)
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

func TestTheDatabaseIsTheOwnersOnly(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "tpol-admin.db"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	start(t, config{dir: dir})
	files, err := os.ReadDir(dir)
	if err != nil || len(files) < 2 {
		t.Fatalf("want the database and its side files, got %v, %v", files, err)
	}
	for _, f := range files {
		if info, err := f.Info(); err != nil || info.Mode().Perm() != 0o600 {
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
