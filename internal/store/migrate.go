package store

import (
	"context"
	"embed"
	"fmt"
	"io/fs"
	"regexp"
	"strings"
)

//go:embed migrations
var embedded embed.FS

var migrationName = regexp.MustCompile(`^[0-9]{3}([_-].+)?\.sql$`)

// Migrations returns the SQL directory bundled with the platform.
func Migrations() fs.FS {
	files, err := fs.Sub(embedded, "migrations")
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
		if !strings.HasSuffix(name, ".sql") {
			continue
		}
		want := fmt.Sprintf("%03d", len(names)+1)
		if entry.IsDir() || !migrationName.MatchString(name) || !strings.HasPrefix(name, want) {
			return fmt.Errorf("invalid migration %q: expected %s.sql or %s_description.sql", name, want, want)
		}
		names = append(names, name)
	}

	current, err := s.SchemaVersion(ctx)
	if err != nil {
		return err
	}
	if current > len(names) {
		return fmt.Errorf("database schema version %d is newer than the maximum supported version %d", current, len(names))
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
	var current int
	if err := tx.QueryRowContext(ctx, "PRAGMA user_version").Scan(&current); err != nil {
		return fmt.Errorf("recheck schema version: %w", err)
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
