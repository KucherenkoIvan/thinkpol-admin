package sqlite

import (
	"path/filepath"
	"testing"

	"github.com/KucherenkoIvan/go-kernel/ddd"

	"github.com/KucherenkoIvan/thinkpol-admin/internal/features/network/domain"
	"github.com/KucherenkoIvan/thinkpol-admin/internal/shared/infra/storage"
)

// The owner's database has rows that the app wrote before.
func TestARowWrittenBefore(t *testing.T) {
	path := filepath.Join(t.TempDir(), "db")
	db, err := storage.Open(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Resolve(ddd.NoTransaction).ExecContext(t.Context(), `
		DELETE FROM schema_migrations WHERE version > '0004';
		INSERT INTO space (id, body) VALUES (1, CAST($1 AS blob))`,
		`{"Draft":{"Source":"now","Nodes":[{"ID":"n1","Name":"tablet","Invite":{"Place":"a1","URL":"thinkpol://x"}}]},`+
			`"Past":[{"Source":"before"}],"Future":[{"Source":"after"}],"Places":{"n1":{"X":3,"Y":4}},"Added":1,`+
			`"Machines":{"n1":{"SSH":"root@a","HasMap":true},"n2":{"SSH":"root@b","HasMap":false}}}`); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	if db, err = storage.Open(t.Context(), path); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	s, err := New(db).Get(t.Context(), ddd.NoTransaction)
	if err != nil {
		t.Fatal(err)
	}
	if s.Draft.Source != "now" || len(s.Draft.Nodes) != 1 || s.Draft.Nodes[0].Invite == nil || s.Draft.Nodes[0].Invite.Place != "a1" ||
		len(s.Past) != 1 || len(s.Future) != 1 || s.Positions["n1"] != (domain.Position{X: 3, Y: 4}) || s.Added != 1 ||
		s.Machines["n1"].HasMap == 0 || s.Machines["n1"].SSH != "root@a" || s.Machines["n2"].HasMap != 0 || s.Machines["n2"].SSH != "root@b" {
		t.Errorf("read %+v", s)
	}
}
