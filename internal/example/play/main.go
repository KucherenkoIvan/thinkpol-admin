// Command play runs the app on the example space (make play), with -home on the one of this
// computer and a server, or with -new in an empty folder. On its input it takes what
// happens there: down <server>, cut <node> <node>, stop <server>, ails <server> <problem>,
// off, up, allow, join <link>, restart, spec <words>, by which somebody else writes the
// spec, and machine <name> <file> <words>, which is how a machine reached over SSH is (see
// example.Machine).
package main

import (
	"bufio"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"

	"github.com/KucherenkoIvan/thinkpol-admin/internal/example"
)

func main() {
	example.StandIn()
	if err := run(os.Args[1], os.Args[2:]); err != nil {
		fmt.Fprintln(os.Stderr, "play:", err)
		os.Exit(1)
	}
}

func run(program string, flags []string) error {
	root, err := os.MkdirTemp("", "tp") // short: a socket's path has a limit
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(root) }()
	socket, dir := example.Socket(filepath.Join(root, "api")), filepath.Join(root, "space")
	empty := len(flags) > 0 && flags[0] == "-new"
	if empty {
		flags, err = flags[1:], os.Mkdir(dir, 0o700)
	} else if len(flags) > 0 && flags[0] == "-home" {
		flags, err = flags[1:], example.New(dir, example.AtHome)
	} else {
		err = example.New(dir, example.Spec)
	}
	if err != nil {
		return err
	}
	thinkpol, srv, err := example.Listen(dir, socket)
	if err != nil {
		return err
	}
	defer srv.Stop()
	thinkpol.Allow(!empty)
	home := filepath.Join(root, "home") // the owner's own is none of the example's business
	if err := os.MkdirAll(filepath.Join(home, "Library", "Mobile Documents", "com~apple~CloudDocs"), 0o700); err != nil {
		return err
	}
	ssh, err := example.Machines(root)
	if err != nil {
		return err
	}
	interrupt := make(chan os.Signal, 1)
	signal.Notify(interrupt, os.Interrupt) // it is the app's too, which ends then
	words := make(chan string)
	go func() {
		defer close(words)
		for in := bufio.NewScanner(os.Stdin); in.Scan(); {
			words <- in.Text()
		}
	}()
	for {
		app := exec.Command(program, append([]string{"serve", "-socket", socket, "-ssh-config", ssh.Config}, append(flags, dir)...)...)
		app.Stdout, app.Stderr = os.Stdout, os.Stderr
		app.Env = append(os.Environ(), "PATH="+ssh.Path, "HOME="+home)
		if err := app.Start(); err != nil {
			return err
		}
		ended := make(chan error, 1)
		go func() { ended <- app.Wait() }()
		again, err := follow(words, ended, thinkpol, root)
		_ = app.Process.Signal(os.Interrupt)
		if <-ended; err != nil || !again { // what went wrong in the app it said itself
			return err
		}
	}
}

// follow does what the words say until they or the app end, or the app is to
// start again.
func follow(words <-chan string, ended chan error, thinkpol *example.Thinkpol, root string) (again bool, err error) {
	for {
		select {
		case err := <-ended:
			ended <- err
			return false, nil
		case text, more := <-words:
			word, about, _ := strings.Cut(text, " ")
			switch {
			case !more:
				return false, nil
			case word == "restart":
				return true, nil
			case word == "down":
				thinkpol.Down(about)
			case word == "cut":
				a, b, _ := strings.Cut(about, " ")
				thinkpol.Cut(a, b)
			case word == "stop":
				thinkpol.Stop(about)
			case word == "ails":
				server, problem, _ := strings.Cut(about, " ")
				thinkpol.Ails(server, problem)
			case word == "off":
				thinkpol.Off()
			case word == "allow":
				thinkpol.Allow(true)
			case word == "up":
				thinkpol.Up()
			case word == "join":
				code, err := thinkpol.Ask(about)
				if err != nil {
					code = err.Error()
				}
				fmt.Println("join code", code)
			case word == "spec": // somebody else writes it
				if err := os.WriteFile(filepath.Join(root, "space", "spec.yaml"), []byte(strings.ReplaceAll(example.Spec, "# rented until May", about)), 0o600); err != nil {
					return false, err
				}
			case word == "machine":
				name, about, _ := strings.Cut(about, " ")
				file, words, _ := strings.Cut(about, " ")
				if err := example.MachineAt(root, name).Set(file, words); err != nil {
					return false, err
				}
			}
		}
	}
}
