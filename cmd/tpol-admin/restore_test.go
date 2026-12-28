package main

import (
	"bytes"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/KucherenkoIvan/thinkpol-admin/internal/devmap"
	"github.com/KucherenkoIvan/thinkpol-admin/internal/features/network/adapters/rest"
	"github.com/KucherenkoIvan/thinkpol-admin/internal/features/network/domain"
)

func theBackup(t *testing.T, folder string) []byte {
	t.Helper()
	files, err := os.ReadDir(folder)
	if err != nil || len(files) != 1 {
		t.Fatalf("the folder has %v, %v", files, err)
	}
	backup, err := os.ReadFile(filepath.Join(folder, files[0].Name()))
	if err != nil {
		t.Fatal(err)
	}
	return backup
}

func does(t *testing.T, r rest.ActionRequest) string {
	t.Helper()
	text, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	return string(text)
}

func TestBackupsAndARestoreInTheApp(t *testing.T) {
	var logged bytes.Buffer
	was := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logged, &slog.HandlerOptions{Level: slog.LevelDebug})))
	defer slog.SetDefault(was)

	h := newHome(t)
	file := filepath.Join(h.cfg.dir, "keys", devmap.RecoveryKeyFile)
	key, err := devmap.ReadRecoveryKey(file)
	if err != nil {
		t.Fatal(err)
	}
	text, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(file, filepath.Join(t.TempDir(), devmap.RecoveryKeyFile)); err != nil { // as the admin is told to
		t.Fatal(err)
	}
	secret := []string{hex.EncodeToString(key.Recovery.Seed())}

	link, stop := start(t, h.cfg)
	b := open(t, link)
	next := stream[rest.View](b)
	if v := next(); v.Backup.Folder != "" || v.Backup.Of != 0 {
		t.Errorf("before a folder is picked: %+v", v.Backup)
	}
	for path, want := range map[string]string{"backups": "a folder is like", filepath.Join(t.TempDir(), "no", "such"): "no such folder", filepath.Join(h.cfg.dir, "spec.yaml"): "this is no folder"} {
		if code, body := b.act(does(t, rest.ActionRequest{Do: "keep-backups", To: path})); code == 200 || !strings.Contains(body, want) {
			t.Errorf("%s: %d, %s", path, code, body)
		}
	}
	drive := t.TempDir()
	folder := filepath.Join(drive, "thinkpol")
	b.ok(does(t, rest.ActionRequest{Do: "keep-backups", To: folder}))
	of := until(t, next, func(v rest.View) bool { return v.Backup.Folder == folder && v.Backup.Of > 0 }).Backup.Of
	backup := theBackup(t, folder)

	if err := os.Rename(folder, folder+"-gone"); err != nil {
		t.Fatal(err)
	}
	b.ok(h.say(`{"do":"rename","on":"<nas>","to":"attic"}`))
	b.ok(`{"do":"publish"}`)
	until(t, next, func(v rest.View) bool { return v.Backup.Problem == "the folder isn't there" && v.Backup.Of == 0 })
	if err := os.Rename(folder+"-gone", folder); err != nil {
		t.Fatal(err)
	}
	b.ok(does(t, rest.ActionRequest{Do: "keep-backups", To: folder + "/"}))
	newer := until(t, next, func(v rest.View) bool { return v.Backup.Of > 0 }).Backup.Of
	if newer <= of {
		t.Errorf("the backup is of %d, after one of %d", newer, of)
	}

	var answer rest.ActionResponse
	if err := json.Unmarshal([]byte(b.ok(does(t, rest.ActionRequest{Do: "check-backup", RecoveryKey: string(text)}))), &answer); err != nil || answer.Of != newer {
		t.Errorf("the key opens %+v, %v", answer, err)
	}
	if code, body := b.act(does(t, rest.ActionRequest{Do: "check-backup", RecoveryKey: strings.Repeat("0", 64)})); code == 200 || !strings.Contains(body, "doesn't open") {
		t.Errorf("another key: %d, %s", code, body)
	}
	stop()

	n := newFolder(t)
	link, stop = start(t, n.cfg)
	b = open(t, link)
	next = stream[rest.View](b)
	until(t, next, func(v rest.View) bool { return v.Lacks == domain.ItsName })
	// nothing of a request that is refused may be kept either
	if code, _ := b.act(does(t, rest.ActionRequest{Do: "restore-space", Backup: []byte("no backup"), RecoveryKey: string(text)})); code == 200 {
		t.Error("restored from nothing")
	}
	b.ok(does(t, rest.ActionRequest{Do: "restore-space", Backup: backup, RecoveryKey: string(text)}))
	v := until(t, next, func(v rest.View) bool { return v.Lacks == domain.ThisComputer })
	if v.RestoredOf != of || v.Name != "example" || v.Unsent || len(v.Changes) != 1 || v.Problem != "" {
		t.Errorf("restored: of %s, %+v", time.UnixMilli(v.RestoredOf), v)
	}
	for _, node := range v.Nodes {
		if gone := node.State == "gone"; gone != (node.Name == "laptop") {
			t.Errorf("%s is %s", node.Name, node.State)
		}
	}
	b.ok(`{"do":"add-computer","tunnel":true}`)
	until(t, next, func(v rest.View) bool { return v.Lacks == "" && len(v.Changes) > 1 })
	stop()
	link, stop = start(t, n.cfg)
	if v := stream[rest.View](open(t, link))(); v.RestoredOf != of || len(v.Changes) < 2 {
		t.Errorf("opened again: of %d, %+v", v.RestoredOf, v.Changes)
	}
	stop()

	for _, dir := range []string{h.cfg.dir, n.cfg.dir} {
		nowhereIn(t, dir, secret)
	}
	for name, written := range map[string]string{"the log": logged.String(), "the backup": string(backup)} {
		for _, way := range append(waysToWrite(t, secret[0]), base64.StdEncoding.EncodeToString(text)) {
			if strings.Contains(written, way) {
				t.Errorf("%s has the recovery key", name)
			}
		}
	}
}
