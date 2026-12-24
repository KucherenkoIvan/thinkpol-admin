// Package storage owns the embedded database: opening it and applying the
// schema. Migrations live here — never in the repo root, never in features.
package storage

import (
	"context"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"os"

	"github.com/KucherenkoIvan/go-kernel/sqlite"
)

//go:embed migrations/*.sql
var migrationsFS embed.FS

// Open opens (creating if missing) the database file, readable by its owner
// only, and applies migrations.
func Open(ctx context.Context, path string) (*sqlite.Client, error) {
	// SQLite gives its side files the mode of the database.
	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	err = file.Chmod(0o600) // it may have existed with another mode
	if err := errors.Join(err, file.Close()); err != nil {
		return nil, err
	}

	db, err := sqlite.Open(path)
	if err != nil {
		return nil, err
	}

	migrations, err := fs.Sub(migrationsFS, "migrations")
	if err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("storage: embedded migrations: %w", err)
	}
	if err := db.Migrate(ctx, migrations); err != nil {
		_ = db.Close()
		return nil, err
	}
	return db, nil
}
