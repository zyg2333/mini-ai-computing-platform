package store

import (
	"context"
	"embed"
	"fmt"
	"io/fs"
	"path"
	"regexp"
	"strings"
)

//go:embed migrations
var embeddedMigrations embed.FS

var migrationNamePattern = regexp.MustCompile(`^[0-9]{3}([_-].+)?\.sql$`)

// Migrations returns the SQL directory bundled with the platform.
func Migrations() fs.FS {
	files, err := fs.Sub(embeddedMigrations, "migrations")
	if err != nil {
		panic(err)
	}
	return files
}

func (s *Store) migrate(ctx context.Context, files fs.FS) error {
	entries, err := fs.ReadDir(files, ".")
	if err != nil {
		return fmt.Errorf("list migrations: %w", err)
	}
	// ReadDir sorts by name. With fixed-width numbers this is also version order.
	var names []string
	for _, entry := range entries {
		name := entry.Name()
		if !strings.EqualFold(path.Ext(name), ".sql") {
			continue
		}
		want := fmt.Sprintf("%03d", len(names)+1)
		if entry.IsDir() || !migrationNamePattern.MatchString(name) || !strings.HasPrefix(name, want) {
			return fmt.Errorf("invalid migration %q: expected %s.sql or %s_description.sql", name, want, want)
		}
		names = append(names, name)
	}

	s.maxSchemaVersion = len(names)
	current, err := s.SchemaVersion(ctx)
	// The first query opens the connection. Two openers enabling WAL on a new
	// database can get SQLITE_BUSY immediately. Retry only this initial read.
	if isBusy(err) {
		current, err = s.SchemaVersion(ctx)
	}
	if err != nil {
		return err
	}
	for i, name := range names {
		if i+1 <= current {
			continue
		}
		script, err := fs.ReadFile(files, name)
		if err != nil {
			return fmt.Errorf("read migration %s: %w", name, err)
		}
		if err := s.applyMigration(ctx, i+1, string(script)); err != nil {
			return fmt.Errorf("apply migration %s: %w", name, err)
		}
	}
	return nil
}

func (s *Store) applyMigration(ctx context.Context, version int, script string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	// Another opener may have migrated the database before we got the write lock.
	current, err := s.readSchemaVersion(ctx, tx)
	if err != nil {
		return err
	}
	if current >= version {
		return nil
	}
	if current != version-1 {
		return fmt.Errorf("database schema version changed from %d to %d during startup", version-1, current)
	}

	if _, err := tx.ExecContext(ctx, script); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, fmt.Sprintf("PRAGMA user_version = %d", version)); err != nil {
		return err
	}
	return tx.Commit()
}
