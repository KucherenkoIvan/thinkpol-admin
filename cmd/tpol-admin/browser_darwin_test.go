package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestTheLinkIsNotInTheProcessList(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	t.Setenv("OUT", dir)
	standIn := "#!/bin/sh\necho \"$*\" >\"$OUT/args\"\ncat >\"$OUT/stdin\"\n"
	if err := os.WriteFile(filepath.Join(dir, "osascript"), []byte(standIn), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := openBrowser("http://127.0.0.1:1/open?token=secret"); err != nil {
		t.Fatal(err)
	}
	args, _ := os.ReadFile(filepath.Join(dir, "args"))
	stdin, _ := os.ReadFile(filepath.Join(dir, "stdin"))
	if string(args) != "-\n" || string(stdin) != `open location "http://127.0.0.1:1/open?token=secret"` {
		t.Errorf("arguments %q, stdin %q", args, stdin)
	}
}
