package db

import (
	"os"
	"path/filepath"
	"testing"

	fieldparams "github.com/OffchainLabs/prysm/v7/config/fieldparams"
	"github.com/OffchainLabs/prysm/v7/config/proposer"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"github.com/OffchainLabs/prysm/v7/validator/db/filesystem"
	"github.com/OffchainLabs/prysm/v7/validator/db/iface"
	"github.com/OffchainLabs/prysm/v7/validator/db/kv"
)

var (
	izarLayoutGenesisValidatorsRoot = []byte{0xaa, 0xbb}
	izarLayoutGraffitiFileHash      = [32]byte{0x01}
	izarLayoutGraffitiOrderedIndex  = uint64(7)
	izarLayoutPubkey                = [fieldparams.BLSPubkeyLength]byte{0x02}
)

// fillLegacyDatabase writes a configuration and a BLS slashing protection history into `legacy`, then closes it.
func fillLegacyDatabase(t *testing.T, legacy iface.ValidatorDB) *proposer.Settings {
	ctx := t.Context()

	require.NoError(t, legacy.SaveGenesisValidatorsRoot(ctx, izarLayoutGenesisValidatorsRoot))

	_, err := legacy.GraffitiOrderedIndex(ctx, izarLayoutGraffitiFileHash)
	require.NoError(t, err)
	require.NoError(t, legacy.SaveGraffitiOrderedIndex(ctx, izarLayoutGraffitiOrderedIndex))

	settings := &proposer.Settings{
		DefaultConfig: &proposer.Option{
			FeeRecipientConfig: &proposer.FeeRecipientConfig{FeeRecipient: getFeeRecipientFromString(t, "0xe688b84b23f322a994A53dbF8E15FA82CDB71127")},
			BuilderConfig:      &proposer.BuilderConfig{Enabled: true, GasLimit: 42},
		},
	}
	require.NoError(t, legacy.SaveProposerSettings(ctx, settings))

	require.NoError(t, legacy.SaveProposalHistoryForSlot(ctx, izarLayoutPubkey, primitives.Slot(10), []byte{0x03}))
	attestation := &ethpb.IndexedAttestation{Data: &ethpb.AttestationData{
		BeaconBlockRoot: make([]byte, fieldparams.RootLength),
		Source:          &ethpb.Checkpoint{Epoch: 1, Root: make([]byte, fieldparams.RootLength)},
		Target:          &ethpb.Checkpoint{Epoch: 2, Root: make([]byte, fieldparams.RootLength)},
	}}
	require.NoError(t, legacy.SaveAttestationForPubKey(ctx, izarLayoutPubkey, []byte{0x04}, attestation))

	require.NoError(t, legacy.Close())
	return settings
}

// requireMovedConfiguration checks that `store` holds the configuration written by fillLegacyDatabase, and no BLS history.
func requireMovedConfiguration(t *testing.T, store *filesystem.ConfigurationStore, settings *proposer.Settings) {
	ctx := t.Context()

	genesisValidatorsRoot, err := store.GenesisValidatorsRoot(ctx)
	require.NoError(t, err)
	require.DeepEqual(t, izarLayoutGenesisValidatorsRoot, genesisValidatorsRoot)

	fileHash, exists, err := store.GraffitiFileHash()
	require.NoError(t, err)
	require.Equal(t, true, exists)
	require.Equal(t, izarLayoutGraffitiFileHash, fileHash)

	orderedIndex, err := store.GraffitiOrderedIndex(ctx, izarLayoutGraffitiFileHash)
	require.NoError(t, err)
	require.Equal(t, izarLayoutGraffitiOrderedIndex, orderedIndex)

	actualSettings, err := store.ProposerSettings(ctx)
	require.NoError(t, err)
	require.DeepEqual(t, settings, actualSettings)

	entries, err := os.ReadDir(store.DatabasePath())
	require.NoError(t, err)
	for _, entry := range entries {
		require.NotEqual(t, "slashing-protection", entry.Name(), "the BLS slashing protection must not be converted")
	}
}

// requireExists fails if `path` does not exist, or exists while `exists` is false.
func requireExists(t *testing.T, path string, exists bool) {
	_, err := os.Lstat(path)
	if exists {
		require.NoError(t, err)
		return
	}

	require.Equal(t, true, os.IsNotExist(err), "%s should not exist", path)
}

func TestOpenIzarConfigurationStore(t *testing.T) {
	t.Run("empty data directory", func(t *testing.T) {
		dataDir := t.TempDir()

		store, err := OpenIzarConfigurationStore(t.Context(), dataDir, dataDir)
		require.NoError(t, err)

		exists, err := store.HasConfiguration()
		require.NoError(t, err)
		require.Equal(t, false, exists)

		entries, err := os.ReadDir(dataDir)
		require.NoError(t, err)
		require.Equal(t, 0, len(entries))
	})

	t.Run("complete database", func(t *testing.T) {
		dataDir := t.TempDir()

		legacy, err := kv.NewKVStore(t.Context(), dataDir, nil)
		require.NoError(t, err)
		settings := fillLegacyDatabase(t, legacy)

		store, err := OpenIzarConfigurationStore(t.Context(), dataDir, dataDir)
		require.NoError(t, err)
		requireMovedConfiguration(t, store, settings)

		completePath := filepath.Join(dataDir, kv.ProtectionDbFileName)
		requireExists(t, completePath, false)
		requireExists(t, completePath+PreIzarSuffix, true)
		requireExists(t, filepath.Join(dataDir, filesystem.DatabaseDirName), false)
	})

	t.Run("complete database in another directory", func(t *testing.T) {
		dataDir, kvDataDir := t.TempDir(), t.TempDir()

		legacy, err := kv.NewKVStore(t.Context(), kvDataDir, nil)
		require.NoError(t, err)
		settings := fillLegacyDatabase(t, legacy)

		store, err := OpenIzarConfigurationStore(t.Context(), dataDir, kvDataDir)
		require.NoError(t, err)
		requireMovedConfiguration(t, store, settings)

		requireExists(t, filepath.Join(kvDataDir, kv.ProtectionDbFileName+PreIzarSuffix), true)
	})

	t.Run("minimal database", func(t *testing.T) {
		dataDir := t.TempDir()

		legacy, err := filesystem.NewStore(dataDir, nil)
		require.NoError(t, err)
		settings := fillLegacyDatabase(t, legacy)

		store, err := OpenIzarConfigurationStore(t.Context(), dataDir, dataDir)
		require.NoError(t, err)
		requireMovedConfiguration(t, store, settings)

		minimalPath := filepath.Join(dataDir, filesystem.DatabaseDirName)
		requireExists(t, minimalPath, false)
		requireExists(t, minimalPath+PreIzarSuffix, true)
	})

	t.Run("complete and minimal databases", func(t *testing.T) {
		dataDir := t.TempDir()

		complete, err := kv.NewKVStore(t.Context(), dataDir, nil)
		require.NoError(t, err)
		require.NoError(t, complete.Close())

		minimal, err := filesystem.NewStore(dataDir, nil)
		require.NoError(t, err)
		require.NoError(t, minimal.SaveGenesisValidatorsRoot(t.Context(), izarLayoutGenesisValidatorsRoot))

		_, err = OpenIzarConfigurationStore(t.Context(), dataDir, dataDir)
		require.ErrorContains(t, "remove one of them", err)

		requireExists(t, filepath.Join(dataDir, kv.ProtectionDbFileName), true)
		requireExists(t, filepath.Join(dataDir, filesystem.DatabaseDirName), true)
		requireExists(t, filesystem.NewConfigurationStore(dataDir).ConfigurationFilePath(), false)
	})

	t.Run("move interrupted before the rename", func(t *testing.T) {
		dataDir := t.TempDir()

		legacy, err := kv.NewKVStore(t.Context(), dataDir, nil)
		require.NoError(t, err)
		require.NoError(t, legacy.SaveGenesisValidatorsRoot(t.Context(), []byte{0x99}))
		require.NoError(t, legacy.Close())

		moved := filesystem.NewConfigurationStore(dataDir)
		require.NoError(t, moved.SaveGenesisValidatorsRoot(t.Context(), izarLayoutGenesisValidatorsRoot))

		store, err := OpenIzarConfigurationStore(t.Context(), dataDir, dataDir)
		require.NoError(t, err)

		genesisValidatorsRoot, err := store.GenesisValidatorsRoot(t.Context())
		require.NoError(t, err)
		require.DeepEqual(t, izarLayoutGenesisValidatorsRoot, genesisValidatorsRoot)

		requireExists(t, filepath.Join(dataDir, kv.ProtectionDbFileName+PreIzarSuffix), true)
	})

	t.Run("already renamed database", func(t *testing.T) {
		dataDir := t.TempDir()

		legacy, err := kv.NewKVStore(t.Context(), dataDir, nil)
		require.NoError(t, err)
		require.NoError(t, legacy.Close())

		completePath := filepath.Join(dataDir, kv.ProtectionDbFileName)
		require.NoError(t, os.WriteFile(completePath+PreIzarSuffix, []byte("older"), 0o600))

		_, err = OpenIzarConfigurationStore(t.Context(), dataDir, dataDir)
		require.ErrorContains(t, "remove one of them", err)

		requireExists(t, completePath, true)
	})

	t.Run("second start", func(t *testing.T) {
		dataDir := t.TempDir()

		legacy, err := filesystem.NewStore(dataDir, nil)
		require.NoError(t, err)
		settings := fillLegacyDatabase(t, legacy)

		_, err = OpenIzarConfigurationStore(t.Context(), dataDir, dataDir)
		require.NoError(t, err)

		store, err := OpenIzarConfigurationStore(t.Context(), dataDir, dataDir)
		require.NoError(t, err)
		requireMovedConfiguration(t, store, settings)
	})
}
