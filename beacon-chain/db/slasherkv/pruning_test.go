package slasherkv

import (
	"context"
	"fmt"
	"testing"
	"time"

	slashertypes "github.com/OffchainLabs/prysm/v7/beacon-chain/slasher/types"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/runtime/version"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"github.com/OffchainLabs/prysm/v7/time/slots"
	bolt "go.etcd.io/bbolt"
)

func TestStore_PruneProposalsAtEpoch(t *testing.T) {
	ctx := t.Context()

	// If the lowest stored epoch in the database is >= the end epoch of the pruning process,
	// there is nothing to prune, so we also expect exiting early.
	t.Run("lowest_stored_epoch_greater_than_pruning_limit_epoch", func(t *testing.T) {
		beaconDB := setupDB(t)

		// With a current epoch of 30 and a history length of 10, we should be pruning
		// everything before epoch (30 - 10) = 20.
		currentEpoch := primitives.Epoch(30)
		historyLength := primitives.Epoch(10)

		pruningLimitEpoch := currentEpoch - historyLength
		lowestStoredSlot, err := slots.EpochEnd(pruningLimitEpoch)
		require.NoError(t, err)

		err = beaconDB.db.Update(func(tx *bolt.Tx) error {
			bkt := tx.Bucket(proposalRecordsBucket)
			key := keyForValidatorProposal(lowestStoredSlot+1, 0 /* proposer index */)
			return bkt.Put(key, []byte("hi"))
		})
		require.NoError(t, err)

		txID := lastTxID(t, beaconDB)
		numPruned, err := beaconDB.PruneProposalsAtEpoch(ctx, pruningLimitEpoch)
		require.NoError(t, err)
		require.Equal(t, uint(0), numPruned)
		require.Equal(t, txID, lastTxID(t, beaconDB))
	})

	t.Run("prune_and_verify_deletions", func(t *testing.T) {
		beaconDB := setupDB(t)

		params.SetupTestConfigCleanup(t)
		config := params.BeaconConfig()
		config.SlotsPerEpoch = 2
		params.OverrideBeaconConfig(config)

		historyLength := primitives.Epoch(10)
		currentEpoch := primitives.Epoch(30)
		pruningLimitEpoch := currentEpoch - historyLength

		// We create proposals from genesis to the current epoch, with 2 proposals
		// at each slot to ensure the entire pruning logic works correctly.
		slotsPerEpoch := params.BeaconConfig().SlotsPerEpoch
		expectedNumPruned := 2 * uint(pruningLimitEpoch+1) * uint(slotsPerEpoch)

		proposals := make([]*slashertypes.SignedBlockHeaderWrapper, 0, uint64(currentEpoch)*uint64(slotsPerEpoch)*2)
		for i := range currentEpoch {
			startSlot, err := slots.EpochStart(i)
			require.NoError(t, err)
			endSlot, err := slots.EpochStart(i + 1)
			require.NoError(t, err)
			for j := startSlot; j < endSlot; j++ {
				prop1 := createProposalWrapper(t, j, 0 /* proposer index */, []byte{0})
				prop2 := createProposalWrapper(t, j, 1 /* proposer index */, []byte{1})
				proposals = append(proposals, prop1, prop2)
			}
		}

		require.NoError(t, beaconDB.SaveBlockProposals(ctx, proposals))

		// We expect pruning completes without an issue and properly logs progress.
		actualNumPruned, err := beaconDB.PruneProposalsAtEpoch(ctx, pruningLimitEpoch)
		require.NoError(t, err)
		require.Equal(t, expectedNumPruned, actualNumPruned)

		// Everything before epoch 10 should be deleted.
		for i := range pruningLimitEpoch {
			err = beaconDB.db.View(func(tx *bolt.Tx) error {
				bkt := tx.Bucket(proposalRecordsBucket)
				startSlot, err := slots.EpochStart(i)
				require.NoError(t, err)
				endSlot, err := slots.EpochStart(i + 1)
				require.NoError(t, err)
				for j := startSlot; j < endSlot; j++ {
					prop1Key := keyForValidatorProposal(j, 0)
					prop2Key := keyForValidatorProposal(j, 1)
					if bkt.Get(prop1Key) != nil {
						return fmt.Errorf("proposal still exists for epoch %d, validator 0", j)
					}
					if bkt.Get(prop2Key) != nil {
						return fmt.Errorf("proposal still exists for slot %d, validator 1", j)
					}
				}
				return nil
			})
			require.NoError(t, err)
		}
	})
}

func TestStore_PruneAttestations_OK(t *testing.T) {
	ctx := t.Context()

	// If the lowest stored epoch in the database is >= the end epoch of the pruning process,
	// there is nothing to prune, so we also expect exiting early.
	t.Run("lowest_stored_epoch_greater_than_pruning_limit_epoch", func(t *testing.T) {
		beaconDB := setupDB(t)

		// With a current epoch of 30 and a history length of 10, we should be pruning
		// everything before epoch (30 - 10) = 20.
		currentEpoch := primitives.Epoch(30)
		historyLength := primitives.Epoch(10)

		pruningLimitEpoch := currentEpoch - historyLength
		lowestStoredEpoch := pruningLimitEpoch

		err := beaconDB.db.Update(func(tx *bolt.Tx) error {
			bkt := tx.Bucket(attestationDataRootsBucket)
			key := append(
				encodeTargetEpoch(lowestStoredEpoch+1),
				encodeValidatorIndex(primitives.ValidatorIndex(0))...,
			)
			return bkt.Put(key, []byte("hi"))
		})
		require.NoError(t, err)

		txID := lastTxID(t, beaconDB)
		numPruned, err := beaconDB.PruneAttestationsAtEpoch(ctx, pruningLimitEpoch)
		require.Equal(t, uint(0), numPruned)
		require.NoError(t, err)
		require.Equal(t, txID, lastTxID(t, beaconDB))
	})

	t.Run("prune_and_verify_deletions", func(t *testing.T) {
		beaconDB := setupDB(t)

		params.SetupTestConfigCleanup(t)
		config := params.BeaconConfig()
		config.SlotsPerEpoch = 2
		params.OverrideBeaconConfig(config)

		historyLength := primitives.Epoch(10)
		currentEpoch := primitives.Epoch(30)
		pruningLimitEpoch := currentEpoch - historyLength

		// We create attestations from genesis to the current epoch, with 2 attestations
		// at each slot to ensure the entire pruning logic works correctly.
		slotsPerEpoch := params.BeaconConfig().SlotsPerEpoch
		expectedNumPruned := 2 * uint(pruningLimitEpoch+1) * uint(slotsPerEpoch)

		attestations := make([]*slashertypes.IndexedAttestationWrapper, 0, uint64(currentEpoch)*uint64(slotsPerEpoch)*2)
		for i := range currentEpoch {
			startSlot, err := slots.EpochStart(i)
			require.NoError(t, err)
			endSlot, err := slots.EpochStart(i + 1)
			require.NoError(t, err)
			for j := startSlot; j < endSlot; j++ {
				attester1 := uint64(2 * j)
				attester2 := uint64(2*j + 1)
				target := i
				var source primitives.Epoch
				if i > 0 {
					source = target - 1
				}
				att1 := createAttestationWrapper(version.Phase0, source, target, []uint64{attester1}, []byte{0})
				att2 := createAttestationWrapper(version.Phase0, source, target, []uint64{attester2}, []byte{1})
				attestations = append(attestations, att1, att2)
			}
		}

		require.NoError(t, beaconDB.SaveAttestationRecordsForValidators(ctx, attestations))

		// We expect pruning completes without an issue.
		actualNumPruned, err := beaconDB.PruneAttestationsAtEpoch(ctx, pruningLimitEpoch)
		require.NoError(t, err)
		require.Equal(t, expectedNumPruned, actualNumPruned)

		// Everything before epoch 10 should be deleted.
		for i := range pruningLimitEpoch {
			err = beaconDB.db.View(func(tx *bolt.Tx) error {
				bkt := tx.Bucket(attestationDataRootsBucket)
				startSlot, err := slots.EpochStart(i)
				require.NoError(t, err)
				endSlot, err := slots.EpochStart(i + 1)
				require.NoError(t, err)
				for j := startSlot; j < endSlot; j++ {
					attester1 := primitives.ValidatorIndex(j + 10)
					attester2 := primitives.ValidatorIndex(j + 11)
					key1 := append(encodeTargetEpoch(i), encodeValidatorIndex(attester1)...)
					key2 := append(encodeTargetEpoch(i), encodeValidatorIndex(attester2)...)
					if bkt.Get(key1) != nil {
						return fmt.Errorf("still exists for epoch %d, validator %d", i, attester1)
					}
					if bkt.Get(key2) != nil {
						return fmt.Errorf("still exists for slot %d, validator %d", i, attester2)
					}
				}
				return nil
			})
			require.NoError(t, err)
		}
	})
}

func TestStore_PruneAttestations_KeepsProgressAfterTimeout(t *testing.T) {
	beaconDB := setupDB(t)
	const pruneEpoch, vals = primitives.Epoch(2), 10_000

	err := beaconDB.db.Update(func(tx *bolt.Tx) error {
		bkt := tx.Bucket(attestationDataRootsBucket)
		for e := range pruneEpoch + 2 {
			for v := range primitives.ValidatorIndex(vals) {
				if err := bkt.Put(append(encodeTargetEpoch(e), encodeValidatorIndex(v)...), []byte("root")); err != nil {
					return err
				}
			}
		}
		return nil
	})
	require.NoError(t, err)

	expired, cancel := context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
	defer cancel()

	numPruned, err := beaconDB.PruneAttestationsAtEpoch(expired, pruneEpoch)
	require.NoError(t, err)
	require.Equal(t, true, numPruned > 0 && numPruned < uint(pruneEpoch+1)*vals)
	total := numPruned
	for numPruned > 0 {
		numPruned, err = beaconDB.PruneAttestationsAtEpoch(expired, pruneEpoch)
		require.NoError(t, err)
		total += numPruned
	}
	require.Equal(t, uint(pruneEpoch+1)*vals, total)

	err = beaconDB.db.View(func(tx *bolt.Tx) error {
		k, _ := tx.Bucket(attestationDataRootsBucket).Cursor().First()
		require.DeepEqual(t, encodeTargetEpoch(pruneEpoch+1), k[:8])
		require.Equal(t, vals, tx.Bucket(attestationDataRootsBucket).Stats().KeyN)
		return nil
	})
	require.NoError(t, err)
}

func lastTxID(t *testing.T, s *Store) int {
	var id int
	require.NoError(t, s.db.View(func(tx *bolt.Tx) error {
		id = tx.ID()
		return nil
	}))
	return id
}
