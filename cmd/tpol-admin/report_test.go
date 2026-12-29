//go:build unix

package main

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTheInstalledThinkpolSavesAReport(t *testing.T) {
	h := newHome(t)
	link, _ := start(t, h.cfg)
	b := open(t, link)
	bin := t.TempDir()
	t.Setenv("PATH", bin)
	shown := filepath.Join(bin, "shown")
	program := func(name, script string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\n"+script+"\n"), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	save := func(code int, says string) {
		t.Helper()
		resp := b.do("POST", "/api/report?key="+b.key, "", nil)
		body := make([]byte, 1<<10)
		n, _ := resp.Body.Read(body)
		if resp.StatusCode != code || !strings.Contains(string(body[:n]), says) {
			t.Errorf("%d, %s; want %d, %s", resp.StatusCode, body[:n], code, says)
		}
	}

	save(http.StatusInternalServerError, "isn't installed")
	program("thinkpol", "exit 64")
	save(http.StatusInternalServerError, "saved no report")
	program("thinkpol", `[ "$*" = "report -save -socket `+h.cfg.socket+`" ] && echo "/a folder/report.txt"`)
	save(http.StatusInternalServerError, "/a folder/report.txt") // nothing here shows files
	for _, name := range []string{"open", "xdg-open"} {
		program(name, `echo "$*" >`+shown)
	}
	save(http.StatusOK, "{}")
	if got, err := os.ReadFile(shown); err != nil || !strings.Contains(string(got), "/a folder") {
		t.Errorf("shown %q, %v", got, err)
	}
}
