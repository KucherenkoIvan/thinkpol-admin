//go:build !darwin && !windows

package main

import (
	"os/exec"
	"path/filepath"
)

func openBrowser(string) error { return nil }

func showFile(path string) error { return exec.Command("xdg-open", filepath.Dir(path)).Run() }

func thinkpolProgram() (string, error) { return exec.LookPath("thinkpol") }
