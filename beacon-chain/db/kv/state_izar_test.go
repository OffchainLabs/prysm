package kv

import (
	"testing"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	"github.com/OffchainLabs/prysm/v7/config/features"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/runtime/version"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"github.com/OffchainLabs/prysm/v7/testing/util"
	"github.com/golang/snappy"
	bolt "go.etcd.io/bbolt"
)

func pqState(t *testing.T, slot primitives.Slot, validators int) state.BeaconState {
	t.Helper()
	st, err := util.NewBeaconStateIzar(util.WithActiveValidatorsIzar(validators, 32_000_000_000), func(s *ethpb.BeaconStateIzar) error {
		for i, val := range s.Validators {
			val.PublicKey[0] = byte(i + 1)
		}
		return nil
	})
	require.NoError(t, err)
	require.NoError(t, st.SetSlot(slot))
	return st
}

func stateRoot(t *testing.T, st state.BeaconState) [32]byte {
	t.Helper()
	root, err := st.HashTreeRoot(t.Context())
	require.NoError(t, err)
	return root
}

func TestState_Izar_ValidatorsInTheSharedTable(t *testing.T) {
	resetCfg := features.InitWithReset(&features.Flags{EnableHistoricalSpaceRepresentation: true})
	defer resetCfg()
	db := setupDB(t)
	ctx := t.Context()
	st := pqState(t, 100, 10)
	validators := st.ToContainer().(*ethpb.BeaconStateIzar).Validators
	r := [32]byte{'A'}

	require.NoError(t, db.SaveState(ctx, st, r))

	require.NoError(t, db.db.View(func(tx *bolt.Tx) error {
		dec, err := snappy.Decode(nil, tx.Bucket(stateBucket).Get(r[:]))
		require.NoError(t, err)
		require.Equal(t, true, hasIzarKey(dec))
		stored := &ethpb.BeaconStateIzar{}
		require.NoError(t, stored.UnmarshalSSZ(dec[len(izarKey):]))
		require.Equal(t, 0, len(stored.Validators))

		hashes, err := snappy.Decode(nil, tx.Bucket(blockRootValidatorHashesBucket).Get(r[:]))
		require.NoError(t, err)
		require.Equal(t, len(validators)*hashLength, len(hashes))
		for i, val := range validators {
			root, err := val.HashTreeRoot()
			require.NoError(t, err)
			require.DeepEqual(t, root[:], hashes[i*hashLength:(i+1)*hashLength])
			stored, err := snappy.Decode(nil, tx.Bucket(stateValidatorsBucket).Get(root[:]))
			require.NoError(t, err)
			want, err := val.MarshalSSZ()
			require.NoError(t, err)
			require.DeepEqual(t, want, stored)
		}
		return nil
	}))

	saved, err := db.State(ctx, r)
	require.NoError(t, err)
	require.Equal(t, version.Izar, saved.Version())
	require.Equal(t, stateRoot(t, st), stateRoot(t, saved))

	// The bucket must serve the entries once the cache is gone.
	db.validatorEntryCache.Clear()
	saved, err = db.State(ctx, r)
	require.NoError(t, err)
	require.Equal(t, stateRoot(t, st), stateRoot(t, saved))
}

func TestState_Izar_SharedValidatorsAreStoredOnce(t *testing.T) {
	resetCfg := features.InitWithReset(&features.Flags{EnableHistoricalSpaceRepresentation: true})
	defer resetCfg()
	db := setupDB(t)
	ctx := t.Context()
	first := pqState(t, 100, 10)
	second := first.Copy()
	require.NoError(t, second.SetSlot(132))
	val, err := second.ValidatorAtIndex(3)
	require.NoError(t, err)
	val.Slashed = true
	require.NoError(t, second.UpdateValidatorAtIndex(3, val))

	require.NoError(t, db.SaveState(ctx, first, [32]byte{'A'}))
	require.NoError(t, db.SaveState(ctx, second, [32]byte{'B'}))

	require.NoError(t, db.db.View(func(tx *bolt.Tx) error {
		require.Equal(t, 11, tx.Bucket(stateValidatorsBucket).Stats().KeyN)
		return nil
	}))
	for r, want := range map[[32]byte]state.BeaconState{{'A'}: first, {'B'}: second} {
		saved, err := db.State(ctx, r)
		require.NoError(t, err)
		require.Equal(t, stateRoot(t, want), stateRoot(t, saved))
	}
}

func TestState_Izar_InlineValidatorsBeforeTheMigration(t *testing.T) {
	db := setupDB(t)
	ctx := t.Context()
	require.NoError(t, db.db.Update(func(tx *bolt.Tx) error {
		return tx.Bucket(migrationsBucket).Delete(migrationStateValidatorsKey)
	}))
	st := pqState(t, 100, 10)
	r := [32]byte{'A'}

	require.NoError(t, db.SaveState(ctx, st, r))

	saved, err := db.State(ctx, r)
	require.NoError(t, err)
	require.Equal(t, 10, saved.NumValidators())
	require.Equal(t, stateRoot(t, st), stateRoot(t, saved))
}

func TestState_Izar_ValidatorEntryOfAnotherFork(t *testing.T) {
	resetCfg := features.InitWithReset(&features.Flags{EnableHistoricalSpaceRepresentation: true})
	defer resetCfg()
	db := setupDB(t)
	ctx := t.Context()
	st := pqState(t, 100, 2)
	r := [32]byte{'A'}
	require.NoError(t, db.SaveState(ctx, st, r))

	_, err := loadValidatorEntries[ethpb.Validator](ctx, db, r)
	require.ErrorContains(t, "belongs to another fork", err)
}

func TestDecodeStateSnapshot_Izar(t *testing.T) {
	st := pqState(t, 100, 4)
	enc, err := encodeStateWithKey(st)
	require.NoError(t, err)
	dec, err := snappy.Decode(nil, enc)
	require.NoError(t, err)

	saved, err := decodeStateSnapshot(dec)
	require.NoError(t, err)
	require.Equal(t, version.Izar, saved.Version())
	require.Equal(t, stateRoot(t, st), stateRoot(t, saved))
}
