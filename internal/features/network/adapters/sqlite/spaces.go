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

// SpaceRepository saves the space whole: it is small, and always read whole.
type SpaceRepository struct{ db *kernelsqlite.Client }

func NewSpaceRepository(db *kernelsqlite.Client) *SpaceRepository { return &SpaceRepository{db: db} }

func (r *SpaceRepository) Get(ctx context.Context, tx ddd.Transaction) (space domain.Space, err error) {
	var body []byte
	err = r.db.Resolve(tx).QueryRowContext(ctx, `SELECT body FROM space`).Scan(&body)
	if errors.Is(err, sql.ErrNoRows) {
		return space, nil // empty to begin with
	}
	if err == nil {
		err = json.Unmarshal(body, &space)
	}
	if err != nil {
		return space, fmt.Errorf("reading the space: %w", err)
	}
	return space, nil
}

func (r *SpaceRepository) Save(ctx context.Context, tx ddd.Transaction, space domain.Space) error {
	body, err := json.Marshal(space)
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
