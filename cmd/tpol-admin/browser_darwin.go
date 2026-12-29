package main

import (
	"os/exec"
	"strings"
)

// openBrowser passes the link through stdin: any program can read another's
// arguments, and the first to use the link gets the session.
func openBrowser(link string) error {
	osascript := exec.Command("osascript", "-")
	osascript.Stdin = strings.NewReader(`open location "` + link + `"`)
	return osascript.Run()
}

func showFile(path string) error { return exec.Command("open", "-R", path).Run() }

func thinkpolProgram() (string, error) { return exec.LookPath("thinkpol") }
