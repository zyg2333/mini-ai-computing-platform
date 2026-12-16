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
