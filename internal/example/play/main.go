// Command play runs the app on the example space (make play). On its input it
// takes what happens there: down <server>, off, up, join <link>, restart, and
// spec <words>, by which somebody else writes the spec.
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
	if err := run(os.Args[1], os.Args[2:]); err != nil {
		fmt.Fprintln(os.Stderr, "play:", err)
		os.Exit(1)
	}
}

func run(program string, flags []string) error {
	dir, err := os.MkdirTemp("", "tp") // short: a socket's path has a limit
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	socket := filepath.Join(dir, "api")
	if err := example.New(dir, example.Spec); err != nil {
		return err
	}
	thinkpol, srv, err := example.Listen(dir, socket)
	if err != nil {
		return err
	}
	defer srv.Stop()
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
		app := exec.Command(program, append([]string{"serve", "-socket", socket}, append(flags, dir)...)...)
		app.Stdout, app.Stderr = os.Stdout, os.Stderr
		if err := app.Start(); err != nil {
			return err
		}
		ended := make(chan error, 1)
		go func() { ended <- app.Wait() }()
		again, err := follow(words, ended, thinkpol, filepath.Join(dir, "spec.yaml"))
		_ = app.Process.Signal(os.Interrupt)
		if <-ended; err != nil || !again { // what went wrong in the app it said itself
			return err
		}
	}
}

// follow does what the words say until they or the app end, or the app is to
// start again.
func follow(words <-chan string, ended chan error, thinkpol *example.Thinkpol, spec string) (again bool, err error) {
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
			case word == "off":
				thinkpol.Off()
			case word == "up":
				thinkpol.Up()
			case word == "join":
				code, err := thinkpol.Ask(about)
				if err != nil {
					code = err.Error()
				}
				fmt.Println("join code", code)
			case word == "spec": // somebody else writes it
				if err := os.WriteFile(spec, []byte(strings.ReplaceAll(example.Spec, "# rented until May", about)), 0o600); err != nil {
					return false, err
				}
			}
		}
	}
}
