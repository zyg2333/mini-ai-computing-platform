package store

import (
	"context"
	"database/sql"
)

type Tx struct {
	tx *sql.Tx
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
	if err := fn(&Tx{tx: tx}); err != nil {
		return err
	}
	return tx.Commit()
}
