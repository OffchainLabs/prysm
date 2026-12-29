package kv

import (
	"context"
	"fmt"

	bolt "go.etcd.io/bbolt"
)

var (
	migrationCompleted          = []byte("done")
	migrationStateValidatorsKey = []byte("migration_state_validator")
)

type migration func(context.Context, *bolt.DB) error

var migrations = []migration{
	migrateArchivedIndex,
	migrateBlockSlotIndex,
	migrateFinalizedParent,
}

// RunMigrations defined in the migrations array.
func (s *Store) RunMigrations(ctx context.Context) error {
	ok, err := s.isStateValidatorMigrationOver()
	if err != nil {
		return fmt.Errorf("check state validator migration: %w", err)
	}
	if ok {
		log.Warn("This database uses the deprecated historical state representation schema. A later release will remove support for it, " +
			"and the node must then be resynced. To store states in less space, resync with --enable-state-diff and a new --datadir. " +
			"Do not use --clear-db for this, because it leaves state-diff disabled. To keep all historical states, use --enable-archive.")
	}
	for _, m := range migrations {
		if err := m(ctx, s.db); err != nil {
			return err
		}
	}
	return nil
}
