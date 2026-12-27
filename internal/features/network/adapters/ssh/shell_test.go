package ssh

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/KucherenkoIvan/thinkpol-admin/internal/example"
	"github.com/KucherenkoIvan/thinkpol-admin/internal/features/network/application/ports"
)

func TestMain(m *testing.M) {
	example.StandIn()
	os.Exit(m.Run())
}

// hostile is what somebody would write to have a shell do more than it was told.
var hostile = []string{
	"", " ", "'", "''", `\'`, `'\''`, `'; touch pwned; '`, `"; touch pwned; "`, "$(touch pwned)", "`touch pwned`", "a\nb", "a\n", "\n; touch pwned\n",
	"$HOME", "*", "~", "-n", "--", "%s", "a\\", "\\", "!!", "a&touch pwned&", "|touch pwned", ">pwned", "#", "\x1b[31m", "é'é",
}

// The login shell there takes the line apart, and then the first sh, and sudo's.
func TestNothingGetsOutOfItsQuotes(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("HOME", t.TempDir())
	// one that is not root goes through sudo: this one only runs what it is given
	path := t.TempDir()
	if err := os.WriteFile(filepath.Join(path, "sudo"), []byte("#!/bin/sh\nshift\nexec \"$@\"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", path+":"+os.Getenv("PATH"))
	shells := []string{"sh"}
	for _, other := range []string{"bash", "dash", "zsh"} {
		if _, err := exec.LookPath(other); err == nil {
			shells = append(shells, other)
		}
	}
	for _, shell := range shells {
		line := commandLine(ports.Command{Script: `for a; do printf '%s\0' "$a"; done; cat`, Args: hostile})
		cmd := exec.Command(shell, "-c", line)
		cmd.Stdin = strings.NewReader("the input")
		out, err := cmd.Output()
		if want := strings.Join(hostile, "\x00") + "\x00the input"; err != nil || string(out) != want {
			t.Errorf("%s: %v\n got %q\nwant %q", shell, err, out, want)
		}
	}
	if files, _ := os.ReadDir("."); len(files) > 0 {
		t.Errorf("it ran something: %v", files)
	}
}

func newShell(t *testing.T) (s *Shell, dir string) {
	t.Helper()
	dir = t.TempDir()
	there, err := example.Machines(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", there.Path)
	s = New(there.Config, filepath.Join(dir, "known hosts"))
	t.Cleanup(s.Close)
	return s, dir
}

func arch(t *testing.T, s *Shell, address string) (string, *ports.ShellError) {
	t.Helper()
	out, err := s.Run(t.Context(), address, ports.Command{Script: "uname -m"})
	var is *ports.ShellError
	if err != nil && !errors.As(err, &is) {
		t.Fatalf("%s: %v", address, err)
	}
	return out, is
}

func TestAHostKeyIsAcceptedByTheAdminOnly(t *testing.T) {
	s, dir := newShell(t)
	const address = "root@never-seen"
	_, err := arch(t, s, address)
	if err == nil || err.Kind != ports.NewHostKey || !strings.HasPrefix(err.Says, "SHA256:") {
		t.Fatalf("%+v", err)
	}
	if _, again := arch(t, s, address); again == nil || again.Kind != ports.NewHostKey {
		t.Errorf("being asked about it was enough: %+v", again)
	}
	var is *ports.ShellError
	if other := s.Accept(t.Context(), address, "SHA256:another"); !errors.As(other, &is) || is.Kind != ports.ChangedHostKey {
		t.Errorf("another key than was shown: %v", other)
	}
	if err := s.Accept(t.Context(), address, err.Says); err != nil {
		t.Fatal(err)
	}
	if out, err := arch(t, s, address); err != nil || out != "x86_64\n" {
		t.Errorf("accepted: %q, %+v", out, err)
	}
	if err := example.MachineAt(dir, "never-seen").Set("is", "changed"); err != nil {
		t.Fatal(err)
	}
	if _, err := arch(t, s, address); err == nil || err.Kind != ports.ChangedHostKey {
		t.Errorf("another machine: %+v", err)
	}
	if log := example.MachineAt(dir, "never-seen").Log(); !strings.Contains(log, "StrictHostKeyChecking=yes") || !strings.Contains(log, "BatchMode=yes") {
		t.Errorf("ssh got %q", log)
	}
}

func TestWhatSSHSaysIsUnderstood(t *testing.T) {
	s, dir := newShell(t)
	off := example.MachineAt(dir, "off")
	if err := off.Set("is", "off"); err != nil {
		t.Fatal(err)
	}
	for address, want := range map[string]ports.ShellError{
		"root@no-key-there": {Kind: ports.NoKeyThere},
		"off":               {Kind: ports.NotReached, Says: "connection refused"},
		"nowhere":           {Kind: ports.NotReached, Says: "name or service not known"},
	} {
		if _, err := arch(t, s, address); err == nil || *err != want {
			t.Errorf("%s: %+v", address, err)
		}
	}
	if _, err := s.Run(t.Context(), "rented", ports.Command{Script: "echo wrong >&2"}); err == nil || err.Error() != "the stand-in knows no such script" {
		t.Errorf("a command that fails: %v", err)
	}
	for _, option := range []string{"-oProxyCommand=touch pwned", "root@-oProxyCommand=x", "a b", "a;b", "$(a)", "", "a\nb", "ssh://-x", "@a"} {
		if _, err := arch(t, s, option); err == nil || !strings.Contains(err.Says, "an address is like") {
			t.Errorf("%q went to ssh: %+v", option, err)
		}
	}
	for _, fine := range []string{"rented", "root@rented", "ssh://root@rented"} {
		if _, err := arch(t, s, fine); err != nil {
			t.Errorf("%q: %+v", fine, err)
		}
	}
}

func TestTheAddressesOffered(t *testing.T) {
	config := filepath.Join(t.TempDir(), "config")
	text := "Host one two *.example.net !not\n  HostName 192.0.2.1\nhost=three\nHost *\n\tHost \"four\" one\nMatch host five\n# Host six\nHost -oX\n"
	if err := os.WriteFile(config, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := New(config, "").Addresses(); !slices.Equal(got, []string{"one", "two", "three", "four"}) {
		t.Errorf("%q", got)
	}
	if got := New(config+"x", "").Addresses(); len(got) != 0 {
		t.Errorf("without a file: %q", got)
	}
}
