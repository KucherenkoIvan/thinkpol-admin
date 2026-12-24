// Package sqlite keeps the machines' places in the embedded database.
package sqlite

import (
	"context"
	"fmt"

	"github.com/KucherenkoIvan/go-kernel/ddd"
	kernelsqlite "github.com/KucherenkoIvan/go-kernel/sqlite"

	"github.com/KucherenkoIvan/thinkpol-admin/internal/features/network/domain"
)

type PlaceRepository struct {
	db *kernelsqlite.Client
}

func NewPlaceRepository(db *kernelsqlite.Client) *PlaceRepository {
	return &PlaceRepository{db: db}
}

func (r *PlaceRepository) Save(ctx context.Context, tx ddd.Transaction, id domain.MachineID, place domain.Place) error {
	_, err := r.db.Resolve(tx).ExecContext(ctx, `
		INSERT INTO machine_places (machine_id, x, y)
		VALUES ($1, $2, $3)
		ON CONFLICT (machine_id) DO UPDATE SET x = excluded.x, y = excluded.y`,
		string(id), place.X, place.Y)
	if err != nil {
		return fmt.Errorf("saving a machine's place: %w", err)
	}
	return nil
}

type PlaceReader struct {
	db *kernelsqlite.Client
}

func NewPlaceReader(db *kernelsqlite.Client) *PlaceReader {
	return &PlaceReader{db: db}
}

func (r *PlaceReader) All(ctx context.Context, tx ddd.Transaction) (map[domain.MachineID]domain.Place, error) {
	rows, err := r.db.Resolve(tx).QueryContext(ctx, `SELECT machine_id, x, y FROM machine_places`)
	if err != nil {
		return nil, fmt.Errorf("reading the machines' places: %w", err)
	}
	defer rows.Close() //nolint:errcheck // read-only cursor

	places := map[domain.MachineID]domain.Place{}
	for rows.Next() {
		var (
			id    domain.MachineID
			place domain.Place
		)
		if err := rows.Scan(&id, &place.X, &place.Y); err != nil {
			return nil, fmt.Errorf("reading the machines' places: %w", err)
		}
		places[id] = place
	}
	return places, rows.Err()
}
