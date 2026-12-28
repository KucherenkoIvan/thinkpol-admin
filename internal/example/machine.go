package example

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/KucherenkoIvan/thinkpol-vpn/keyfile"
	"github.com/KucherenkoIvan/thinkpol-vpn/netmap"

	"github.com/KucherenkoIvan/thinkpol-admin/internal/devmap"
)

// Machine is one that a stand-in for ssh reaches: a folder with the files that were put
// on it. These say how it is, and are changed by whoever plays:
//
//	is      no-key, new-key, changed, off
//	look    what it says of itself in place of a line about the same
//	clock   how far it is off, with nothing that sets it; no-ntp: nothing could, or late: that
//	        hasn't the time yet
//	holder  the program at the port asked for
//	cut     the connection breaks before a script with this in it, once
//	cut+    the same, after it
type Machine struct{ Dir string }

func MachineAt(dir, name string) Machine { return Machine{filepath.Join(dir, "machines", name)} }

// SSH is what makes a program take this one for ssh, which calls StandIn.
type SSH struct{ Config, Path string }

// Machines makes some to set up: rented is as it should be.
func Machines(dir string) (SSH, error) {
	hosts, path := "", filepath.Join(dir, "path")
	for _, m := range []struct{ name, file, word string }{
		{"rented", "", ""}, {"with-a-site", "holder", "nginx"}, {"no-key-there", "is", "no-key"}, {"never-seen", "is", "new-key"},
	} {
		if err := MachineAt(dir, m.name).Set(m.file, m.word); err != nil {
			return SSH{}, err
		}
		hosts += "Host " + m.name + "\n"
	}
	if err := os.Mkdir(path, 0o700); err != nil {
		return SSH{}, err
	}
	self, err := os.Executable()
	if err != nil {
		return SSH{}, err
	}
	for _, name := range []string{"ssh", "sh"} {
		if err := os.Symlink(self, filepath.Join(path, name)); err != nil {
			return SSH{}, err
		}
	}
	config := filepath.Join(dir, "machines", "config")
	return SSH{config, path + ":" + os.Getenv("PATH")}, os.WriteFile(config, []byte(hosts), 0o600)
}

const machineEnv = "TPOL_EXAMPLE_MACHINE"

// StandIn is what a program does that was started as ssh, or by that as the other
// machine's sh, and then exits. A machine is a folder beside the file that -F names.
func StandIn() {
	switch name, args := filepath.Base(os.Args[0]), os.Args[1:]; name {
	case "ssh":
		os.Exit(asSSH(args))
	case "sh":
		// sh -c <the script that becomes root> sh <script> sh <args>
		m := Machine{os.Getenv(machineEnv)}
		input, err := io.ReadAll(os.Stdin)
		if err != nil {
			panic(err)
		}
		out, err := m.Run(args[3], args[5:], input)
		_, _ = fmt.Print(out)
		if err != nil {
			_, _ = fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		os.Exit(0)
	}
}

const sshFailed = 255

func asSSH(args []string) int {
	fail := func(says string) int {
		_, _ = fmt.Fprintln(os.Stderr, says)
		return sshFailed
	}
	options, config := map[string]string{}, ""
	for i, arg := range args {
		switch arg {
		case "-F":
			config = args[i+1]
		case "-o":
			key, value, _ := strings.Cut(args[i+1], "=")
			options[key] = value
		case "-O":
			return 0
		}
	}
	at := slices.Index(args, "--")
	address := args[at+1]
	host := address[strings.LastIndexByte(address, '@')+1:]
	if slices.Contains(args, "-G") {
		_, _ = fmt.Println("userknownhostsfile " + filepath.Join(filepath.Dir(config), "theirs"))
		return 0
	}
	m := Machine{filepath.Join(filepath.Dir(config), host)}
	if _, err := os.Stat(m.Dir); err != nil {
		return fail("ssh: Could not resolve hostname " + host + ": Name or service not known")
	}
	is := m.word("is")
	if is == "off" {
		return fail("ssh: connect to host " + host + " port 22: Connection refused")
	}
	key := host + " ssh-ed25519 " + base64.StdEncoding.EncodeToString([]byte("the key of "+host))
	files := options["UserKnownHostsFile"]
	if quoted := strings.Split(files, `"`); len(quoted) > 1 {
		files = quoted[1]
	}
	if options["StrictHostKeyChecking"] == "accept-new" {
		_ = os.WriteFile(files, []byte(key+"\n"), 0o600)
		return fail("Permission denied (publickey).")
	}
	known, _ := os.ReadFile(files)
	switch {
	case is == "changed":
		return fail("@    WARNING: REMOTE HOST IDENTIFICATION HAS CHANGED!     @\nHost key verification failed.")
	case is == "new-key" && !strings.Contains(string(known), key):
		return fail("No ED25519 host key is known for " + host + " and you have requested strict checking.\nHost key verification failed.")
	case is == "no-key":
		return fail("root@" + host + ": Permission denied (publickey).")
	}
	m.log(strings.Join(args, " "))
	cmd := exec.Command("/bin/sh", "-c", args[at+2]) // it takes the words out of their quotes
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	cmd.Env = append(os.Environ(), machineEnv+"="+m.Dir)
	if m.cut("cut", args[at+2]) {
		return fail("")
	}
	err := cmd.Run()
	if m.cut("cut+", args[at+2]) {
		return fail("")
	}
	if err != nil {
		return 1
	}
	return 0
}

func (m Machine) cut(file, script string) bool {
	if at := m.word(file); at != "" && strings.Contains(script, at) {
		return os.Remove(filepath.Join(m.Dir, file)) == nil
	}
	return false
}

func (m Machine) word(file string) string {
	text, _ := os.ReadFile(filepath.Join(m.Dir, file))
	return strings.TrimSpace(string(text))
}

// Set writes one of the files that say how it is, or takes it away.
func (m Machine) Set(file, word string) error {
	if err := os.MkdirAll(m.Dir, 0o700); err != nil || file == "" {
		return err
	}
	if word == "" {
		_ = os.Remove(filepath.Join(m.Dir, file))
		return nil
	}
	return os.WriteFile(filepath.Join(m.Dir, file), []byte(word), 0o600)
}

// log keeps all that came to the machine.
func (m Machine) log(text string) { m.add("log", text) }

// changed keeps what became another there.
func (m Machine) changed(what string) { m.add("changes", what) }

func (m Machine) add(file, text string) {
	f, err := os.OpenFile(filepath.Join(m.Dir, file), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err == nil {
		_, _ = f.WriteString(text + "\n")
		_ = f.Close()
	}
}

// Log is all that ssh was given for it, Changes what it did with that.
func (m Machine) Log() string     { return m.word("log") }
func (m Machine) Changes() string { return m.word("changes") }

// Allowed is what its config.json allows, and Keys what KeyFile has.
func (m Machine) Allowed() string { return m.read(service) }

// Modes are those that its config.json may have, isolation for a server.
func (m Machine) Modes() string   { return m.read(modes) }
func (m Machine) Keys() string    { return m.read(nodeKey) }
func (m Machine) KeyFile() string { return m.path(nodeKey) }

// RunsMap has it run the map there as if that were of this version.
func (m Machine) RunsMap(version string) error { return m.write(runs, []byte(version)) }

func (m Machine) path(name string) string { return filepath.Join(m.Dir, "root", name) }

func (m Machine) has(name string) bool {
	_, err := os.Stat(m.path(name))
	return err == nil
}

func (m Machine) write(name string, data []byte) error {
	m.changed(name)
	if err := os.MkdirAll(filepath.Dir(m.path(name)), 0o700); err != nil {
		return err
	}
	return os.WriteFile(m.path(name), data, 0o600)
}

func (m Machine) read(name string) string {
	data, _ := os.ReadFile(m.path(name))
	return string(data)
}

const (
	program  = "/usr/local/bin/thinkpol"
	nodeKey  = "/var/lib/thinkpol/space/node.key"
	mapFile  = "/var/lib/thinkpol/space/map.bin"
	service  = "service" // with the switches allowed
	modes    = "modes"
	runs     = "runs-map" // the version
	journald = "journald"
)

// Run does what the app's scripts do, as far as the app sees it.
func (m Machine) Run(script string, args []string, input []byte) (string, error) {
	m.log(strings.Join(append([]string{script}, args...), " ") + "\n" + string(input))
	if out, err := exec.Command("/bin/sh", "-n", "-c", script).CombinedOutput(); err != nil {
		return "", fmt.Errorf("no script: %s", out)
	}
	if pace, err := time.ParseDuration(m.word("pace")); err == nil {
		time.Sleep(pace)
	}
	done := func(is bool) (string, error) {
		if is {
			return "done\n", nil
		}
		return "", nil
	}
	is := func(part string) bool { return strings.Contains(script, part) }
	switch {
	case is("say systemd yes"):
		says := "system Linux\narch x86_64\nname Debian GNU/Linux 13\nsystemd yes\ntun yes\naddress 10.0.0.7\naddress 2001:db8::7\naddress 203.0.113.5\nspace \n"
		if key, _, other := strings.Cut(m.word("look"), " "); other {
			says = regexp.MustCompile("(?m)^"+key+" .*\n").ReplaceAllString(says, "") + m.word("look")
		}
		return says, nil
	case is("ss -Hltnp"):
		return m.word("holder"), nil
	case is("camouflage check"):
		if !m.has(program) && !m.has("/var/lib/thinkpol-setup/thinkpol") {
			return "", fmt.Errorf("no thinkpol there")
		}
		if strings.HasPrefix(args[0], "old") {
			return "", fmt.Errorf("thinkpol camouflage check: no TLS 1.3")
		}
		return "192.0.2.80:443 9ms\n", nil
	case is("didn't arrive whole"):
		if sum := sha256.Sum256(input); hex.EncodeToString(sum[:]) != args[2] {
			return "", fmt.Errorf("it didn't arrive whole")
		}
		return "", m.write(args[0], input)
	case is("install -m 755"):
		return "", m.write(program, []byte(m.read(args[0])))
	case is(`"$t" version`):
		return done(m.has(program))
	case is(`"$2  -"`):
		sum := sha256.Sum256([]byte(m.read(args[0])))
		return done(hex.EncodeToString(sum[:]) == args[1])
	case script == "uname -m":
		return "x86_64\n", nil
	case is("config Storage"):
		return done(m.has(journald))
	case is("Storage=volatile"):
		return "", m.write(journald, nil)
	case is("node keys"):
		return m.keys(input, args[0])
	case is("CanNTP"):
		off, _ := time.ParseDuration(m.word("clock"))
		ntp := map[bool]string{true: "yes", false: "no"}[off == 0 || m.has("ntp")]
		if m.has("ntp") && m.word("no-ntp") != "late" {
			off = 0
		}
		can := map[bool]string{true: "no", false: "yes"}[m.word("no-ntp") == "no"]
		return fmt.Sprintf("NTP=%s\nCanNTP=%s\nNTPSynchronized=no\nNow=%d\n", ntp, can, time.Now().Add(off).Unix()), nil
	case is("set-ntp true"):
		return "", m.write("ntp", nil)
	case is("service install"):
		if err := m.write(modes, []byte(args[1])); err != nil {
			return "", err
		}
		return "", m.write(service, []byte(args[0]))
	case is("is-enabled"):
		return done(m.read(service) == args[0] && m.read(modes) == args[1])
	case is("reload-or-restart"):
		if !m.has(mapFile) {
			return "", fmt.Errorf("no map there")
		}
		return "", m.write(runs, []byte(args[0]))
	case is("map version"):
		has, _ := strconv.Atoi(m.read(runs))
		least, _ := strconv.Atoi(args[0])
		return done(has >= least && has < least+3600 && strings.Contains(hex.EncodeToString([]byte(m.read(mapFile))), args[2]))
	case is("systemctl restart thinkpol.service"):
		return "", m.write(service, []byte(args[0]))
	case is("rm -rf /var/lib/thinkpol-setup"):
		return "", os.RemoveAll(m.path("/var/lib/thinkpol-setup"))
	}
	return "", fmt.Errorf("the stand-in knows no such script")
}

func (m Machine) keys(trust []byte, node string) (string, error) {
	if !m.has(program) {
		return "", fmt.Errorf("no thinkpol there")
	}
	var k keyfile.NodeKeys
	if text := m.read(nodeKey); text != "" {
		if err := json.Unmarshal([]byte(text), &k); err != nil {
			return "", err
		}
	} else if node == "node" {
		return "", fmt.Errorf("its keys are gone: remove it and set it up anew")
	} else {
		k = keyfile.NewNodeKeys()
		text, err := json.Marshal(k)
		if err != nil {
			return "", err
		}
		if err := m.write(nodeKey, text); err != nil {
			return "", err
		}
	}
	if !bytes.Contains(trust, []byte("space-id")) {
		return "", fmt.Errorf("no public file of a space")
	}
	dir, err := os.MkdirTemp(m.Dir, "pub")
	if err != nil {
		return "", err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	pub := devmap.NodePublic{ID: k.ID, Map: k.Map.Public(), WireGuard: k.WireGuard.Public()}
	if err := devmap.WriteNodePublic(dir, "node", pub); err != nil {
		return "", err
	}
	text, err := os.ReadFile(filepath.Join(dir, keyfile.NodePublicFile("node")))
	return string(text), err
}

// MapThere says whether the map put on the machine has a section for the node there.
func (m Machine) MapThere(trust netmap.Trust) (netmap.Section, error) {
	var k keyfile.NodeKeys
	if err := json.Unmarshal([]byte(m.read(nodeKey)), &k); err != nil {
		return netmap.Section{}, err
	}
	sealed, err := netmap.Verify([]byte(m.read(mapFile)), trust)
	if err != nil {
		return netmap.Section{}, err
	}
	return sealed.Open(k.Map)
}
