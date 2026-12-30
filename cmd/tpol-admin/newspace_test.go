package main

import (
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"flag"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"

	"google.golang.org/grpc"

	"github.com/KucherenkoIvan/thinkpol-admin/internal/devmap"
	"github.com/KucherenkoIvan/thinkpol-admin/internal/example"
	"github.com/KucherenkoIvan/thinkpol-admin/internal/features/network/adapters/rest"
	"github.com/KucherenkoIvan/thinkpol-admin/internal/features/network/application/usecases/edit"
	"github.com/KucherenkoIvan/thinkpol-admin/internal/features/network/domain"
)

// newFolder is an empty one, with a thinkpol that is in no space.
func newFolder(t *testing.T) home {
	t.Helper()
	root, err := os.MkdirTemp("", "tp") // short: a socket's path has a limit
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	h := home{cfg: config{dir: filepath.Join(root, "space"), socket: example.Socket(filepath.Join(root, "api"))}}
	if err := os.Mkdir(h.cfg.dir, 0o700); err != nil {
		t.Fatal(err)
	}
	var srv *grpc.Server
	if h.Thinkpol, srv, err = example.Listen(h.cfg.dir, h.cfg.socket); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(srv.Stop)
	return h
}

func (b *browser) recoveryKey() (key rest.RecoveryKeyResponse) {
	b.t.Helper()
	resp := b.do("GET", "/api/recovery-key?key="+b.key, "", nil)
	if err := json.NewDecoder(resp.Body).Decode(&key); err != nil || resp.StatusCode != http.StatusOK {
		b.t.Fatalf("%d, %v", resp.StatusCode, err)
	}
	if kept := resp.Header.Get("Cache-Control"); kept != "no-store" {
		b.t.Errorf("a cache may keep the recovery key: %q", kept)
	}
	return key
}

// secret is the private key in a key's file.
func secret(t *testing.T, key rest.RecoveryKeyResponse) string {
	t.Helper()
	found := regexp.MustCompile(`(?m)^recovery-private-key: ".*?([0-9a-f]{64})"$`).FindStringSubmatch(key.Text)
	if found == nil {
		t.Fatalf("no recovery key in %d bytes", len(key.Text))
	}
	return found[1]
}

func lacks(part domain.Part) func(edit.View) bool {
	return func(v edit.View) bool { return v.Lacks == part }
}

func TestServeMakesTheFolderOfANewSpace(t *testing.T) {
	h := newFolder(t)
	h.cfg.dir = filepath.Join(filepath.Dir(h.cfg.dir), "another")
	link, _ := start(t, h.cfg)
	until(t, open(t, link).tab(), lacks(domain.ItsName))
	if runtime.GOOS != "windows" {
		if info, err := os.Stat(h.cfg.dir); err != nil || info.Mode().Perm() != 0o700 {
			t.Errorf("the folder: %v, %v", info, err)
		}
	}
}

func TestServeMakesNoFoldersAboveIt(t *testing.T) {
	h := newFolder(t)
	absent := filepath.Join(h.cfg.dir, "typo")
	h.cfg.dir = filepath.Join(absent, "more", "space")
	err := serve(t.Context(), h.cfg, io.Discard)
	if err == nil || !strings.HasSuffix(err.Error(), "there is no "+absent) {
		t.Errorf("%v", err)
	}
	if _, err := os.Stat(absent); !os.IsNotExist(err) {
		t.Errorf("made: %v", err)
	}
}

// The app is closed and opened after each step, and goes on where it was.
func TestASpaceBeginsInAnEmptyFolder(t *testing.T) {
	h := newFolder(t)
	var recovery []string
	var b *browser
	var stop func()
	var next func() edit.View
	again := func() {
		if stop != nil {
			stop()
		}
		link, end := start(t, h.cfg)
		b, stop = open(t, link), end
		next = b.tab()
	}
	again()
	until(t, next, lacks(domain.ItsName))
	again()
	until(t, next, lacks(domain.ItsName))
	for _, bad := range []string{"", "My Home", "a.b", "-"} {
		if code, body := b.act(`{"do":"name-space","to":"` + bad + `"}`); code == http.StatusOK || !strings.Contains(body, "lowercase") {
			t.Errorf("the name %q: %d, %s", bad, code, body)
		}
	}
	for _, early := range []string{`{"do":"add"}`, `{"do":"add-machine"}`, `{"do":"add-computer","tunnel":true}`, `{"do":"publish"}`} {
		if code, _ := b.act(early); code == http.StatusOK {
			t.Errorf("%s in no space", early)
		}
	}
	other := b.tab()
	b.ok(`{"do":"name-space","to":"home"}`)
	until(t, other, lacks(domain.ItsKeys))
	if v := until(t, next, lacks(domain.ItsKeys)); v.Name != "home" {
		t.Errorf("the space is %q", v.Name)
	}
	if code, body := b.act(`{"do":"name-space","to":"garden"}`); code == http.StatusOK {
		t.Errorf("a second name: %s", body)
	}

	first := b.recoveryKey()
	if second := b.recoveryKey(); second != first {
		t.Error("another tab is shown another recovery key")
	}
	recovery = append(recovery, secret(t, first))
	again()
	until(t, next, lacks(domain.ItsKeys))
	if files, err := os.ReadDir(filepath.Join(h.cfg.dir, "keys")); err == nil {
		t.Errorf("keys of a space whose recovery key nobody has: %v", files)
	}
	key := b.recoveryKey()
	if code, _ := b.act(`{"do":"have-recovery-key","on":"` + first.Space + `"}`); code == http.StatusOK {
		t.Error("the recovery key saved before the app was closed is taken for the new one")
	}
	if key.Space == first.Space || secret(t, key) == recovery[0] {
		t.Error("the recovery key outlived the app")
	}
	recovery = append(recovery, secret(t, key))
	b.ok(`{"do":"have-recovery-key","on":"` + key.Space + `"}`)
	b.ok(`{"do":"have-recovery-key","on":"` + key.Space + `"}`) // the other tab's
	if resp := b.do("GET", "/api/recovery-key?key="+b.key, "", nil); resp.StatusCode == http.StatusOK {
		t.Error("the recovery key is still shown")
	}
	trust, err := devmap.ReadTrust(filepath.Join(h.cfg.dir, "keys", devmap.TrustFile))
	if err != nil || trust.SpaceID.String() != key.Space {
		t.Errorf("the space is %v, %v, not that of the recovery key", trust.SpaceID, err)
	}
	saved := filepath.Join(t.TempDir(), key.File)
	if err := os.WriteFile(saved, []byte(key.Text), 0o600); err != nil {
		t.Fatal(err)
	}
	if k, err := devmap.ReadRecoveryKey(saved); err != nil || !trust.RecoveryKey.Equal(k.Recovery.Public()) {
		t.Errorf("the saved recovery key isn't the space's: %v", err)
	}

	until(t, next, lacks(domain.ThisComputer))
	again()
	v := until(t, next, lacks(domain.ThisComputer))
	if v.Version != 0 || v.Name != "home" || v.CantBuild != "" || len(v.Changes)+len(v.Maps)+len(v.Nodes) > 0 {
		t.Errorf("the canvas of a new space: %+v", v)
	}
	for want, action := range map[string]string{
		"add this computer first": `{"do":"publish"}`, "switch one on": `{"do":"add-computer"}`,
	} {
		if code, body := b.act(action); code == http.StatusOK || !strings.Contains(body, want) {
			t.Errorf("%s: %d, %s", action, code, body)
		}
	}
	b.ok(`{"do":"add-machine"}`)
	b.ok(`{"do":"remove","on":"n1"}`)
	b.ok(`{"do":"add-computer","tunnel":true}`)
	b.ok(`{"do":"add-computer","tunnel":true}`)
	v = until(t, next, func(v edit.View) bool { return v.Lacks == "" && len(v.Nodes) == 1 })
	if n := v.Nodes[0]; n.Name != "laptop" || n.Network != "this computer" || n.ClosedOff || len(v.Changes) != 1 {
		t.Errorf("%+v, %+v", n, v.Changes)
	}
	b.ok(`{"do":"undo"}`)
	until(t, next, lacks(domain.ThisComputer))
	if spec, _ := os.ReadFile(filepath.Join(h.cfg.dir, "spec.yaml")); string(spec) != devmap.NewSpecText("home") {
		t.Errorf("taken back, the spec is %s", spec)
	}
	b.ok(`{"do":"redo"}`)
	again()
	until(t, next, func(v edit.View) bool { return v.Lacks == "" && len(v.Nodes) == 1 })
	b.ok(`{"do":"remove","on":"` + string(v.Nodes[0].ID) + `"}`)
	b.ok(`{"do":"add-computer","lan":true}`)
	if v = until(t, next, func(v edit.View) bool { return v.Lacks == "" && len(v.Nodes) == 1 }); v.Nodes[0].Name != "laptop" {
		t.Errorf("added again, it is %+v", v.Nodes[0])
	}
	if spec, _ := os.ReadFile(filepath.Join(h.cfg.dir, "spec.yaml")); !strings.Contains(string(spec), "tunnel: false") {
		t.Errorf("tunnel wasn't picked: %s", spec)
	}
	nowhereIn(t, h.cfg.dir, recovery)
	stop()
	nowhereIn(t, h.cfg.dir, recovery)
}

// nowhereIn looks for what was private in every file, the database's among them.
func nowhereIn(t *testing.T, dir string, secrets []string) {
	t.Helper()
	files := 0
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || !d.Type().IsRegular() || d.Name() == ".lock" { // nobody can open that one on Windows
			return err
		}
		files++
		text, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		for _, s := range secrets {
			for _, way := range waysToWrite(t, s) {
				if strings.Contains(string(text), way) {
					t.Errorf("%s has the recovery key", path)
				}
			}
		}
		return nil
	})
	if err != nil || files < 4 {
		t.Errorf("looked at %d files, %v", files, err)
	}
}

func waysToWrite(t *testing.T, seed string) []string {
	t.Helper()
	raw, err := hex.DecodeString(seed)
	if err != nil {
		t.Fatal(err)
	}
	return []string{seed, strings.ToUpper(seed), string(raw), base64.StdEncoding.EncodeToString(raw), base64.RawURLEncoding.EncodeToString(raw)}
}

func TestAFolderWithAnotherSpacesDatabase(t *testing.T) {
	h := newHome(t)
	link, stop := start(t, h.cfg)
	b := open(t, link)
	b.ok(`{"do":"add"}`)
	stop()
	for _, gone := range []string{"spec.yaml", "keys", "map.bin", "api"} {
		if err := os.RemoveAll(filepath.Join(h.cfg.dir, gone)); err != nil {
			t.Fatal(err)
		}
	}
	link, _ = start(t, h.cfg)
	if code, body := open(t, link).act(`{"do":"name-space","to":"home"}`); code == http.StatusOK || !strings.Contains(body, "tpol-admin.db") {
		t.Errorf("%d, %s", code, body)
	}
}

// What is written by hand stays, also in a space that has no map yet.
func TestASpaceOfTheCommandsWithoutAMap(t *testing.T) {
	h := newFolder(t)
	if err := runSpaceKeygen(flag.NewFlagSet("space keygen", flag.ContinueOnError), []string{"-out", filepath.Join(h.cfg.dir, "keys"), "-recovery-out", t.TempDir()}, io.Discard, io.Discard); err != nil {
		t.Fatal(err)
	}
	spec := filepath.Join(h.cfg.dir, "spec.yaml")
	const theirs = "# mine\nspace: {name: home} # sweet\n"
	if err := os.WriteFile(spec, []byte(theirs), 0o600); err != nil {
		t.Fatal(err)
	}
	link, _ := start(t, h.cfg)
	b := open(t, link)
	b.ok(`{"do":"add-computer","tunnel":true}`)
	v := until(t, b.tab(), func(v edit.View) bool { return len(v.Nodes) == 1 })
	if len(v.Changes) != 1 {
		t.Errorf("%+v", v.Changes)
	}
	if text, _ := os.ReadFile(spec); !strings.HasPrefix(string(text), theirs) {
		t.Errorf("%s", text)
	}
}
