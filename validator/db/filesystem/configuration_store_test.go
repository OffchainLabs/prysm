package filesystem

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	fieldparams "github.com/OffchainLabs/prysm/v7/config/fieldparams"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/testing/require"
)

func TestNewConfigurationStore(t *testing.T) {
	t.Run("keeps the configuration file in the data directory", func(t *testing.T) {
		dataDir := t.TempDir()
		store := NewConfigurationStore(dataDir)

		require.Equal(t, dataDir, store.DatabasePath())
		require.Equal(t, filepath.Join(dataDir, configurationFileName), store.ConfigurationFilePath())

		require.NoError(t, store.SaveGenesisValidatorsRoot(t.Context(), []byte{0xaa}))

		entries, err := os.ReadDir(dataDir)
		require.NoError(t, err)
		require.Equal(t, 1, len(entries))
		require.Equal(t, configurationFileName, entries[0].Name())
	})
}

func TestConfigurationStore_HasConfiguration(t *testing.T) {
	t.Run("no configuration file", func(t *testing.T) {
		exists, err := NewConfigurationStore(t.TempDir()).HasConfiguration()
		require.NoError(t, err)
		require.Equal(t, false, exists)
	})

	t.Run("configuration file", func(t *testing.T) {
		store := NewConfigurationStore(t.TempDir())
		require.NoError(t, store.SaveGraffitiOrderedIndex(t.Context(), 1))

		exists, err := store.HasConfiguration()
		require.NoError(t, err)
		require.Equal(t, true, exists)
	})
}

func TestConfigurationStore_InitializeConfiguration(t *testing.T) {
	t.Run("writes the whole configuration", func(t *testing.T) {
		store := NewConfigurationStore(t.TempDir())

		root := "0xaa"
		fileHash := "0x0100000000000000000000000000000000000000000000000000000000000000"
		configuration := &Configuration{
			GenesisValidatorsRoot: &root,
			Graffiti:              &Graffiti{OrderedIndex: 3, FileHash: &fileHash},
		}

		require.NoError(t, store.InitializeConfiguration(configuration))

		genesisValidatorsRoot, err := store.GenesisValidatorsRoot(t.Context())
		require.NoError(t, err)
		require.DeepEqual(t, []byte{0xaa}, genesisValidatorsRoot)

		orderedIndex, err := store.GraffitiOrderedIndex(t.Context(), [32]byte{0x01})
		require.NoError(t, err)
		require.Equal(t, uint64(3), orderedIndex)
	})

	t.Run("an empty configuration still creates the file", func(t *testing.T) {
		store := NewConfigurationStore(t.TempDir())
		require.NoError(t, store.InitializeConfiguration(&Configuration{}))

		exists, err := store.HasConfiguration()
		require.NoError(t, err)
		require.Equal(t, true, exists)
	})

	t.Run("nil configuration", func(t *testing.T) {
		require.ErrorContains(t, "nil configuration", NewConfigurationStore(t.TempDir()).InitializeConfiguration(nil))
	})
}

func TestConfigurationStore_ClearDB(t *testing.T) {
	t.Run("removes only the configuration file", func(t *testing.T) {
		dataDir := t.TempDir()
		store := NewConfigurationStore(dataDir)
		require.NoError(t, store.SaveGraffitiOrderedIndex(t.Context(), 1))

		otherPath := filepath.Join(dataDir, "signing-protection")
		require.NoError(t, os.Mkdir(otherPath, 0o700))

		require.NoError(t, store.ClearDB())

		exists, err := store.HasConfiguration()
		require.NoError(t, err)
		require.Equal(t, false, exists)

		_, err = os.Stat(otherPath)
		require.NoError(t, err)
	})

	t.Run("no configuration file", func(t *testing.T) {
		require.NoError(t, NewConfigurationStore(t.TempDir()).ClearDB())
	})
}

func TestConfigurationStore_Backup(t *testing.T) {
	t.Run("copies the configuration file", func(t *testing.T) {
		store := NewConfigurationStore(t.TempDir())
		require.NoError(t, store.SaveGraffitiOrderedIndex(t.Context(), 1))

		outputDir := t.TempDir()
		require.NoError(t, store.Backup(t.Context(), outputDir, true))

		backups, err := os.ReadDir(filepath.Join(outputDir, backupsDirectoryName))
		require.NoError(t, err)
		require.Equal(t, 1, len(backups))

		backup, err := os.ReadFile(filepath.Join(outputDir, backupsDirectoryName, backups[0].Name(), configurationFileName))
		require.NoError(t, err)

		original, err := os.ReadFile(store.ConfigurationFilePath())
		require.NoError(t, err)
		require.Equal(t, true, bytes.Equal(original, backup))
	})

	t.Run("no configuration file", func(t *testing.T) {
		require.NoError(t, NewConfigurationStore(t.TempDir()).Backup(t.Context(), t.TempDir(), true))
	})
}

func TestConfigurationStore_BLSSlashingProtection(t *testing.T) {
	ctx := t.Context()
	pubkey := [fieldparams.BLSPubkeyLength]byte{0x01}

	t.Run("reads report that nothing was signed", func(t *testing.T) {
		store := NewConfigurationStore(t.TempDir())

		require.NoError(t, store.UpdatePublicKeysBuckets([][fieldparams.BLSPubkeyLength]byte{pubkey}))

		_, exists, err := store.HighestSignedProposal(ctx, pubkey)
		require.NoError(t, err)
		require.Equal(t, false, exists)

		_, exists, err = store.LowestSignedProposal(ctx, pubkey)
		require.NoError(t, err)
		require.Equal(t, false, exists)

		proposals, err := store.ProposalHistoryForPubKey(ctx, pubkey)
		require.NoError(t, err)
		require.Equal(t, 0, len(proposals))

		_, slotExists, rootExists, err := store.ProposalHistoryForSlot(ctx, pubkey, 1)
		require.NoError(t, err)
		require.Equal(t, false, slotExists)
		require.Equal(t, false, rootExists)

		proposed, err := store.ProposedPublicKeys(ctx)
		require.NoError(t, err)
		require.Equal(t, 0, len(proposed))

		blacklisted, err := store.EIPImportBlacklistedPublicKeys(ctx)
		require.NoError(t, err)
		require.Equal(t, 0, len(blacklisted))

		root, err := store.SigningRootAtTargetEpoch(ctx, pubkey, 1)
		require.NoError(t, err)
		require.Equal(t, 0, len(root))

		_, exists, err = store.LowestSignedTargetEpoch(ctx, pubkey)
		require.NoError(t, err)
		require.Equal(t, false, exists)

		_, exists, err = store.LowestSignedSourceEpoch(ctx, pubkey)
		require.NoError(t, err)
		require.Equal(t, false, exists)

		attested, err := store.AttestedPublicKeys(ctx)
		require.NoError(t, err)
		require.Equal(t, 0, len(attested))

		history, err := store.AttestationHistoryForPubKey(ctx, pubkey)
		require.NoError(t, err)
		require.Equal(t, 0, len(history))
	})

	t.Run("writes and checks are refused", func(t *testing.T) {
		dataDir := t.TempDir()
		store := NewConfigurationStore(dataDir)
		attestation := &ethpb.IndexedAttestation{Data: &ethpb.AttestationData{
			Source: &ethpb.Checkpoint{Epoch: 1},
			Target: &ethpb.Checkpoint{Epoch: 2},
		}}

		require.ErrorIs(t, store.SaveProposalHistoryForSlot(ctx, pubkey, primitives.Slot(1), nil), ErrNoBLSSlashingProtection)
		require.ErrorIs(t, store.SlashableProposalCheck(ctx, pubkey, nil, [32]byte{}, false, nil), ErrNoBLSSlashingProtection)
		require.ErrorIs(t, store.SaveEIPImportBlacklistedPublicKeys(ctx, nil), ErrNoBLSSlashingProtection)
		require.ErrorIs(t, store.SlashableAttestationCheck(ctx, attestation, pubkey, [32]byte{}, false, nil), ErrNoBLSSlashingProtection)
		require.ErrorIs(t, store.SaveAttestationForPubKey(ctx, pubkey, nil, attestation), ErrNoBLSSlashingProtection)
		require.ErrorIs(t, store.SaveAttestationsForPubKey(ctx, pubkey, nil, []*ethpb.IndexedAttestation{attestation}), ErrNoBLSSlashingProtection)
		require.ErrorIs(t, store.ImportStandardProtectionJSON(ctx, bytes.NewBufferString("{}")), ErrNoBLSSlashingProtection)

		entries, err := os.ReadDir(dataDir)
		require.NoError(t, err)
		require.Equal(t, 0, len(entries))
	})
}
