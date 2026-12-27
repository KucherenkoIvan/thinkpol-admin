// Package ssh reaches other machines through the computer's own ssh, with the
// admin's keys and settings: the app never sees a key or a password.
//
// Everything on a command line there is a fixed text or went through quote.
package ssh

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/KucherenkoIvan/thinkpol-admin/internal/features/network/application/ports"
)

type Shell struct {
	config string // as -F takes it; empty: the admin's own
	known  string // the host keys that the admin accepted in the app

	mu      sync.Mutex
	private string // the folder of the shared connections' sockets, once there is one
}

func New(config, known string) *Shell { return &Shell{config: config, known: known} }

// Close ends the shared connections.
func (s *Shell) Close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.private == "" {
		return
	}
	sockets, _ := filepath.Glob(filepath.Join(s.private, "*"))
	for _, socket := range sockets {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		_ = exec.CommandContext(ctx, "ssh", "-F", "none", "-o", "ControlPath="+socket, "-O", "exit", "any").Run()
		cancel()
	}
	_ = os.RemoveAll(s.private)
	s.private = ""
}

func (s *Shell) sockets() (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.private == "" {
		dir := os.TempDir()
		if len(dir) > 20 { // a socket's path has a limit, and ssh adds to it
			dir = "/tmp"
		}
		private, err := os.MkdirTemp(dir, "tpol-")
		if err != nil {
			return "", err
		}
		s.private = private
	}
	return s.private, nil
}

// destination has nothing that ssh would take for an option.
var destination = regexp.MustCompile(`^(ssh://)?([A-Za-z0-9_][A-Za-z0-9_.-]*@)?(\[[0-9A-Fa-f:.]+\]|[A-Za-z0-9_][A-Za-z0-9_.:-]*)$`)

// remote runs $1 in sh with the arguments behind it, as root.
const remote = `PATH=$PATH:/usr/local/bin:/usr/sbin:/sbin LC_ALL=C; export PATH LC_ALL
if [ "$(id -u)" = 0 ]; then exec sh -c "$@"; fi
if ! sudo -n true 2>/dev/null; then echo "sudo asks for a password" >&2; exit 1; fi
exec sudo -n env PATH="$PATH" LC_ALL=C sh -c "$@"`

// quote makes one word of any text for a shell of the sh family.
func quote(text string) string { return "'" + strings.ReplaceAll(text, "'", `'\''`) + "'" }

func commandLine(c ports.Command) string {
	words := []string{"sh", "-c", quote(remote), "sh", quote(c.Script), "sh"}
	for _, arg := range c.Args {
		words = append(words, quote(arg))
	}
	return strings.Join(words, " ")
}

func (s *Shell) Run(ctx context.Context, address string, c ports.Command) (string, error) {
	private, err := s.sockets()
	if err != nil {
		return "", failed(err.Error())
	}
	known, err := s.knownHosts(ctx, address)
	if err != nil {
		return "", err
	}
	out, said, err := s.ssh(ctx, c.Input, address, commandLine(c),
		"ControlMaster=auto", "ControlPersist=60", "ControlPath="+filepath.Join(private, "%C"),
		"StrictHostKeyChecking=yes", "UserKnownHostsFile="+known, "UpdateHostKeys=no")
	if err == nil {
		return out, nil
	}
	return "", s.meaning(ctx, address, said, err)
}

// ssh never asks anything, and leaves out what the admin's settings may add to a
// connection.
func (s *Shell) ssh(ctx context.Context, input []byte, address, command string, options ...string) (out, said string, err error) {
	if !destination.MatchString(address) {
		return "", "", failed("an address is like root@192.0.2.1")
	}
	args := []string{"-T"}
	if s.config != "" {
		args = append(args, "-F", s.config)
	}
	for _, o := range append([]string{
		"BatchMode=yes", "ConnectTimeout=10", "ServerAliveInterval=5", "ServerAliveCountMax=3", "LogLevel=ERROR", "Compression=yes",
		"RemoteCommand=none", "ClearAllForwardings=yes", "ForwardAgent=no", "ForwardX11=no", "PermitLocalCommand=no",
	}, options...) {
		args = append(args, "-o", o)
	}
	if command == "" {
		args = append(args, "-G")
	}
	args = append(args, "--", address)
	if command != "" {
		args = append(args, command)
	}
	cmd := exec.CommandContext(ctx, "ssh", args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdin, cmd.Stdout, cmd.Stderr = bytes.NewReader(input), &stdout, &stderr
	cmd.WaitDelay = time.Second // the shared connection may hold them open
	if err = cmd.Run(); errors.Is(err, exec.ErrWaitDelay) {
		err = nil
	}
	return stdout.String(), stderr.String(), cmp.Or(ctx.Err(), err)
}

func failed(why string) error { return &ports.ShellError{Kind: ports.CommandFailed, Says: why} }

const sshFailed = 255 // its exit status, where a command's own is another

func (s *Shell) meaning(ctx context.Context, address, said string, err error) error {
	var known *ports.ShellError
	var exit *exec.ExitError
	switch {
	case errors.As(err, &known):
		return known
	case ctx.Err() != nil:
		return &ports.ShellError{Kind: ports.NotReached, Says: "no answer"}
	case !errors.As(err, &exit):
		return failed(err.Error()) // there is no ssh
	case exit.ExitCode() != sshFailed:
		return failed(lastLine(said))
	case strings.Contains(said, "HOST IDENTIFICATION HAS CHANGED"):
		return &ports.ShellError{Kind: ports.ChangedHostKey}
	case strings.Contains(said, "Host key verification failed"):
		key, err := s.offered(ctx, address)
		if err != nil {
			return err
		}
		return &ports.ShellError{Kind: ports.NewHostKey, Says: key.fingerprint}
	case strings.Contains(said, "Permission denied"):
		return &ports.ShellError{Kind: ports.NoKeyThere}
	}
	said = lastLine(said)
	return &ports.ShellError{Kind: ports.NotReached, Says: strings.ToLower(strings.TrimSpace(said[strings.LastIndex(said, ": ")+1:]))}
}

func lastLine(text string) string {
	text = strings.TrimSpace(text)
	return strings.TrimSpace(text[strings.LastIndexByte(text, '\n')+1:])
}

// knownHosts are the admin's own files behind the app's.
func (s *Shell) knownHosts(ctx context.Context, address string) (string, error) {
	settings, said, err := s.ssh(ctx, nil, address, "")
	if err != nil {
		return "", s.meaning(ctx, address, said, err)
	}
	files := []string{`"` + strings.ReplaceAll(s.known, "%", "%%") + `"`}
	for line := range strings.Lines(settings) {
		if theirs, ok := strings.CutPrefix(line, "userknownhostsfile "); ok {
			files = append(files, strings.TrimSpace(theirs))
		}
	}
	return strings.Join(files, " "), nil
}

type hostKey struct{ line, fingerprint string }

// offered is the key that a machine shows, taken in nowhere.
func (s *Shell) offered(ctx context.Context, address string) (hostKey, error) {
	private, err := s.sockets()
	if err != nil {
		return hostKey{}, failed(err.Error())
	}
	dir, err := os.MkdirTemp(private, "key")
	if err != nil {
		return hostKey{}, failed(err.Error())
	}
	defer func() { _ = os.RemoveAll(dir) }()
	file := filepath.Join(dir, "known_hosts")
	_, said, _ := s.ssh(ctx, nil, address, "true",
		"ControlPath=none", "StrictHostKeyChecking=accept-new", "UserKnownHostsFile="+file, "GlobalKnownHostsFile=none",
		"PreferredAuthentications=none")
	text, err := os.ReadFile(file)
	line := strings.TrimSpace(string(text))
	fields := strings.Fields(line)
	if err != nil || len(fields) < 3 {
		return hostKey{}, &ports.ShellError{Kind: ports.NotReached, Says: lastLine(said)}
	}
	blob, err := base64.StdEncoding.DecodeString(fields[2])
	if err != nil {
		return hostKey{}, failed(err.Error())
	}
	sum := sha256.Sum256(blob)
	return hostKey{line, "SHA256:" + base64.RawStdEncoding.EncodeToString(sum[:])}, nil
}

func (s *Shell) Accept(ctx context.Context, address, fingerprint string) error {
	key, err := s.offered(ctx, address)
	if err != nil {
		return err
	}
	if key.fingerprint != fingerprint {
		return &ports.ShellError{Kind: ports.ChangedHostKey}
	}
	f, err := os.OpenFile(s.known, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return failed(err.Error())
	}
	_, err = f.WriteString(key.line + "\n")
	if err := errors.Join(err, f.Close()); err != nil {
		return failed(err.Error())
	}
	return nil
}

// Addresses are the names after Host in the settings, but for patterns.
func (s *Shell) Addresses() []string {
	all := []string{}
	path := s.config
	if path == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return all
		}
		path = filepath.Join(home, ".ssh", "config")
	}
	f, err := os.Open(path)
	if err != nil {
		return all
	}
	defer func() { _ = f.Close() }()
	for lines := bufio.NewScanner(f); lines.Scan(); {
		words := strings.Fields(strings.Replace(lines.Text(), "=", " ", 1))
		if len(words) == 0 || !strings.EqualFold(words[0], "host") {
			continue
		}
		for _, name := range words[1:] {
			if name = strings.Trim(name, `"`); destination.MatchString(name) && !slices.Contains(all, name) {
				all = append(all, name)
			}
		}
	}
	return all
}
