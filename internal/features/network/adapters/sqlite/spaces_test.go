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
	db, err := storage.Open(t.Context(), filepath.Join(t.TempDir(), "db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if _, err := db.Resolve(ddd.NoTransaction).ExecContext(t.Context(), `INSERT INTO space (id, body) VALUES (1, $1)`,
		`{"Draft":{"Source":"now","Nodes":[{"ID":"n1","Name":"tablet","Invite":{"Place":"a1","URL":"thinkpol://x"}}]},`+
			`"Past":[{"Source":"before"}],"Future":[{"Source":"after"}],"Places":{"n1":{"X":3,"Y":4}},"Added":1}`); err != nil {
		t.Fatal(err)
	}
	s, err := New(db).Get(t.Context(), ddd.NoTransaction)
	if err != nil {
		t.Fatal(err)
	}
	if s.Draft.Source != "now" || len(s.Draft.Nodes) != 1 || s.Draft.Nodes[0].Invite == nil || s.Draft.Nodes[0].Invite.Place != "a1" ||
		len(s.Past) != 1 || len(s.Future) != 1 || s.Positions["n1"] != (domain.Position{X: 3, Y: 4}) || s.Added != 1 {
		t.Errorf("read %+v", s)
	}
}
