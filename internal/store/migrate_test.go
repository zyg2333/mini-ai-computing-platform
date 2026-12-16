package store_test

import (
	"io/fs"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/zyg2333/mini-ai-computing-platform/internal/store"
)

func openAndCheckVersion(t *testing.T, path string, migrations fs.FS, want int) {
	t.Helper()
	s, err := store.Open(t.Context(), path, migrations)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := s.Close(); err != nil {
			t.Error(err)
		}
	}()

	version, err := s.SchemaVersion(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if version != want {
		t.Fatalf("schema version = %d, want %d", version, want)
	}
}

func TestReopenAppliesOnlyPendingMigrations(t *testing.T) {
	path := filepath.Join(t.TempDir(), "platform.db")
	migrations := fstest.MapFS{
		"001_create.sql": {Data: []byte("CREATE TABLE items (id INTEGER PRIMARY KEY);")},
	}
	openAndCheckVersion(t, path, migrations, 1)
	migrations["002_insert.sql"] = &fstest.MapFile{Data: []byte("INSERT INTO items VALUES (1);")}
	openAndCheckVersion(t, path, migrations, 2)
	openAndCheckVersion(t, path, migrations, 2)
}

func TestOpenRejectsNewerSchema(t *testing.T) {
	path := filepath.Join(t.TempDir(), "platform.db")
	migrations := fstest.MapFS{
		"001_create.sql": {Data: []byte("CREATE TABLE items (id INTEGER PRIMARY KEY);")},
	}
	openAndCheckVersion(t, path, migrations, 1)

	s, err := store.Open(t.Context(), path, fstest.MapFS{})
	if err == nil {
		s.Close()
		t.Fatal("opened schema version 1 with no known migrations")
	}
	if !strings.Contains(err.Error(), "schema version 1") || !strings.Contains(err.Error(), "0") {
		t.Fatalf("error %q does not identify database and supported versions", err)
	}
	openAndCheckVersion(t, path, migrations, 1)
}

func TestOpenRollsBackOnlyTheFailedMigration(t *testing.T) {
	path := filepath.Join(t.TempDir(), "platform.db")
	const addName = "ALTER TABLE items ADD COLUMN name TEXT;"
	migrations := fstest.MapFS{
		"001_create.sql": {Data: []byte("CREATE TABLE items (id INTEGER PRIMARY KEY);")},
		"002_name.sql":   {Data: []byte(addName + " INSERT INTO missing VALUES (1);")},
	}
	s, err := store.Open(t.Context(), path, migrations)
	if err == nil {
		s.Close()
		t.Fatal("opened database despite a failed migration")
	}
	if !strings.Contains(err.Error(), "002_name.sql") {
		t.Fatalf("error %q does not identify the failed migration", err)
	}

	// The first migration must already be committed, even with its source unavailable.
	delete(migrations, "002_name.sql")
	migrations["001_create.sql"] = &fstest.MapFile{Data: []byte("SELECT * FROM items;")}
	openAndCheckVersion(t, path, migrations, 1)

	// Retrying the ALTER would fail if the first statement had survived.
	migrations["002_name.sql"] = &fstest.MapFile{Data: []byte(addName)}
	openAndCheckVersion(t, path, migrations, 2)
}

func TestOpenRejectsInvalidMigrationNumbersBeforeApplyingAny(t *testing.T) {
	for _, name := range []string{"001_duplicate.sql", "003_gap.sql", "02_short.sql", "0020_long.sql", "other.sql"} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "platform.db")
			migrations := fstest.MapFS{
				"001_create.sql": {Data: []byte("CREATE TABLE items (id INTEGER PRIMARY KEY);")},
				name:             {Data: []byte("SELECT 1;")},
			}
			s, err := store.Open(t.Context(), path, migrations)
			if err == nil {
				s.Close()
				t.Fatalf("accepted invalid migration %q", name)
			}
			if !strings.Contains(err.Error(), name) {
				t.Errorf("error %q does not identify %q", err, name)
			}
			openAndCheckVersion(t, path, fstest.MapFS{}, 0)
		})
	}
}

func TestOpenWithoutMigrationsStartsAtVersionZero(t *testing.T) {
	path := filepath.Join(t.TempDir(), "platform.db")
	s, err := store.Open(t.Context(), path, fstest.MapFS{})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	version, err := s.SchemaVersion(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if version != 0 {
		t.Errorf("schema version = %d, want 0", version)
	}
}

func TestOpenAppliesMigrationsInOrder(t *testing.T) {
	path := filepath.Join(t.TempDir(), "platform.db")
	migrations := fstest.MapFS{
		"002_insert.sql": {Data: []byte("INSERT INTO items VALUES (1);")},
		"001_create.sql": {Data: []byte("CREATE TABLE items (id INTEGER PRIMARY KEY);")},
	}
	s, err := store.Open(t.Context(), path, migrations)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	version, err := s.SchemaVersion(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if version != 2 {
		t.Errorf("schema version = %d, want 2", version)
	}
}
