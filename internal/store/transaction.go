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
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := fn(&Tx{tx: tx}); err != nil {
		return err
	}
	return tx.Commit()
}
