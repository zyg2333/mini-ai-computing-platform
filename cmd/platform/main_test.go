package main

import (
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

func TestRunRejectsInvalidArgumentsBeforeStartup(t *testing.T) {
	for _, tc := range []struct {
		arg  string
		want string
	}{
		{"--unknown", "unknown"},
		{"--log-level=invalid", "log-level"},
		{"unexpected", "unexpected"},
		{"--db=", "db"},
		{"--addr=", "addr"},
	} {
		t.Run(tc.arg, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "platform.db")
			err := run(t.Context(), []string{"--addr", "invalid", "--db", path, tc.arg})
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("run returned %v, want argument error containing %q", err, tc.want)
			}
			if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("expected no database file, stat returned %v", err)
			}
		})
	}
}

func TestRunRejectsUnopenableDatabaseBeforeListening(t *testing.T) {
	dir := t.TempDir()
	// The invalid address would produce a different error if run listened first.
	err := run(t.Context(), []string{"--addr", "invalid", "--db", dir})
	if err == nil || !strings.Contains(err.Error(), dir) {
		t.Fatalf("run returned %v, want database error for %q", err, dir)
	}
}

func TestRunRequiresIndexFileBeforeListening(t *testing.T) {
	dir := t.TempDir()
	db := filepath.Join(t.TempDir(), "platform.db")
	args := []string{"--addr", "invalid", "--db", db, "--web-dir", dir}
	if err := run(t.Context(), args); !errors.Is(err, os.ErrNotExist) || !strings.Contains(err.Error(), "index.html") {
		t.Fatalf("run returned %v, want missing index.html", err)
	}
	if err := os.Mkdir(filepath.Join(dir, "index.html"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := run(t.Context(), args); err == nil || !strings.Contains(err.Error(), "index.html") {
		t.Fatalf("run returned %v, want invalid index.html", err)
	}
}

func TestRunRejectsIndexOutsideWebDirectory(t *testing.T) {
	dir := t.TempDir()
	web := filepath.Join(dir, "web")
	if err := os.Mkdir(web, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "outside.html"), []byte("private"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../outside.html", filepath.Join(web, "index.html")); err != nil {
		t.Fatal(err)
	}
	err := run(t.Context(), []string{"--addr", "invalid", "--db", filepath.Join(dir, "platform.db"), "--web-dir", web})
	if err == nil || !strings.Contains(err.Error(), "index.html") {
		t.Fatalf("run returned %v, want rejection of index.html outside --web-dir", err)
	}
}

func TestRunReturnsListenErrorForOccupiedPort(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()

	path := filepath.Join(t.TempDir(), "platform.db")
	err = run(t.Context(), []string{"--addr", listener.Addr().String(), "--db", path})
	if !errors.Is(err, syscall.EADDRINUSE) {
		t.Fatalf("run returned %v, want address already in use", err)
	}
}
