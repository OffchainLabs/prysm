package kv

import (
	"testing"

	"github.com/OffchainLabs/prysm/v7/testing/require"
	logTest "github.com/sirupsen/logrus/hooks/test"
)

func TestRunMigrations_StateValidatorsWarning(t *testing.T) {
	const warning = "deprecated historical state representation schema"

	t.Run("migrated database", func(t *testing.T) {
		db := setupDB(t)
		markStateValidatorsMigrated(t, db)
		hook := logTest.NewGlobal()
		require.NoError(t, db.RunMigrations(t.Context()))
		require.LogsContain(t, hook, warning)
	})

	t.Run("new database", func(t *testing.T) {
		db := setupDB(t)
		hook := logTest.NewGlobal()
		require.NoError(t, db.RunMigrations(t.Context()))
		require.LogsDoNotContain(t, hook, warning)

		migrated, err := db.isStateValidatorMigrationOver()
		require.NoError(t, err)
		require.Equal(t, false, migrated)
	})
}
