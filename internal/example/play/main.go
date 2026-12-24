// Command play runs the app on the example space (make play). On its input it
// takes what happens there: down <server>, off, up, join <link>.
package main

import (
	"bufio"
	"fmt"
	"os"
	"os/exec"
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
	for words := bufio.NewScanner(os.Stdin); ; {
		app := exec.Command(program, append([]string{"serve", "-socket", socket}, append(flags, dir)...)...)
		app.Stdout, app.Stderr = os.Stdout, os.Stderr
		if err := app.Start(); err != nil {
			return err
		}
		again := false
		for !again && words.Scan() {
			word, about, _ := strings.Cut(words.Text(), " ")
			switch word {
			case "down":
				thinkpol.Down(about)
			case "off":
				thinkpol.Off()
			case "up":
				thinkpol.Up()
			case "join":
				if code, err := thinkpol.Ask(about); err != nil {
					fmt.Println(err)
				} else {
					fmt.Println("code", code)
				}
			case "spec": // somebody else writes it
				if err := os.WriteFile(filepath.Join(dir, "spec.yaml"), []byte(strings.ReplaceAll(example.Spec, "# rented until May", about)), 0o600); err != nil {
					return err
				}
			case "restart":
				again = true
			}
		}
		_ = app.Process.Signal(os.Interrupt)
		if err := app.Wait(); err != nil || !again {
			return err
		}
	}
}
