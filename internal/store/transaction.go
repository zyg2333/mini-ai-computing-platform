package store

import (
	"context"
	"database/sql"
)

type Tx struct {
	tx          *sql.Tx
	afterCommit []func()
}

// AfterCommit registers a local notification. It runs synchronously only
// after a successful commit, while the caller may still hold its write lock.
func (t *Tx) AfterCommit(notify func()) {
	t.afterCommit = append(t.afterCommit, notify)
}

// Write runs fn in a single BEGIN IMMEDIATE transaction.
func (s *Store) Write(ctx context.Context, fn func(*Tx) error) error {
	return s.transaction(ctx, nil, fn)
}

// Read keeps all queries in fn on the same snapshot.
func (s *Store) Read(ctx context.Context, fn func(*Tx) error) error {
	return s.transaction(ctx, &sql.TxOptions{ReadOnly: true}, fn)
}

func (s *Store) transaction(ctx context.Context, opts *sql.TxOptions, fn func(*Tx) error) error {
	tx, err := s.db.BeginTx(ctx, opts)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	current := &Tx{tx: tx}
	if err := fn(current); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	for _, notify := range current.afterCommit {
		notify()
	}
	return nil
}
