// Package sqlite keeps in the embedded database what the space's folder has no
// place for.
package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/KucherenkoIvan/go-kernel/ddd"
	kernelsqlite "github.com/KucherenkoIvan/go-kernel/sqlite"

	"github.com/KucherenkoIvan/thinkpol-admin/internal/features/network/domain"
)

// Spaces saves what there is whole: it is small, and always read whole.
type Spaces struct{ db *kernelsqlite.Client }

func New(db *kernelsqlite.Client) *Spaces { return &Spaces{db: db} }

// row is domain.Saved as it is written.
type row struct {
	Draft        domain.Network
	Past, Future []domain.Network
	Positions    map[domain.NodeID]domain.Position `json:"Places"`
	Added        int
	Machines     map[domain.NodeID]domain.Machine
	Computer     domain.NodeID
	Backups      string
	Restored     domain.Restored
}

func (r *Spaces) Get(ctx context.Context, tx ddd.Transaction) (domain.Saved, error) {
	var body []byte
	var saved row
	err := r.db.Resolve(tx).QueryRowContext(ctx, `SELECT body FROM space`).Scan(&body)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.Saved{}, nil // empty to begin with
	}
	if err == nil {
		err = json.Unmarshal(body, &saved)
	}
	if err != nil {
		return domain.Saved{}, fmt.Errorf("reading the space: %w", err)
	}
	return domain.Saved(saved), nil
}

func (r *Spaces) Save(ctx context.Context, tx ddd.Transaction, saved domain.Saved) error {
	body, err := json.Marshal(row(saved))
	if err == nil {
		_, err = r.db.Resolve(tx).ExecContext(ctx, `
			INSERT INTO space (id, body) VALUES (1, $1)
			ON CONFLICT (id) DO UPDATE SET body = excluded.body`, body)
	}
	if err != nil {
		return fmt.Errorf("saving the space: %w", err)
	}
	return nil
}
