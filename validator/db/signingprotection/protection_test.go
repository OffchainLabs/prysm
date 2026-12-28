package signingprotection

import (
	"math"
	"testing"

	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/testing/require"
)

func TestCheckAndSaveAttestation(t *testing.T) {
	pubkey := pubkeyFromByte(1)

	type attestation struct {
		source, target primitives.Epoch
		refused        bool
	}

	tests := []struct {
		name         string
		attestations []attestation
	}{
		{
			name:         "first attestation",
			attestations: []attestation{{source: 0, target: 1}},
		},
		{
			name:         "increasing source and target",
			attestations: []attestation{{source: 1, target: 2}, {source: 2, target: 3}},
		},
		{
			name:         "same source, higher target",
			attestations: []attestation{{source: 1, target: 2}, {source: 1, target: 5}},
		},
		{
			name:         "same target (double vote, same leaf)",
			attestations: []attestation{{source: 1, target: 2}, {source: 1, target: 2, refused: true}},
		},
		{
			name:         "same target, different source",
			attestations: []attestation{{source: 1, target: 3}, {source: 2, target: 3, refused: true}},
		},
		{
			name:         "lower target",
			attestations: []attestation{{source: 1, target: 3}, {source: 1, target: 2, refused: true}},
		},
		{
			name:         "surrounding vote",
			attestations: []attestation{{source: 2, target: 3}, {source: 1, target: 4, refused: true}},
		},
		{
			name:         "source higher than target",
			attestations: []attestation{{source: 3, target: 2, refused: true}},
		},
		{
			name:         "a refusal does not change the watermarks",
			attestations: []attestation{{source: 2, target: 3}, {source: 1, target: 10, refused: true}, {source: 2, target: 4}},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			store, err := NewStore(t.TempDir(), genesisValidatorsRoot)
			require.NoError(t, err)

			var last *attestation
			for _, att := range tt.attestations {
				err := store.CheckAndSaveAttestation(pubkey, att.source, att.target)
				if att.refused {
					require.ErrorIs(t, err, ErrSigningRefused)
					continue
				}

				require.NoError(t, err)
				last = &att
			}

			protection, err := store.SigningProtection(pubkey)
			require.NoError(t, err)

			if last == nil {
				require.IsNil(t, protection.LastSignedAttestationSourceEpoch)
				require.IsNil(t, protection.LastSignedAttestationTargetEpoch)
				return
			}

			require.DeepEqual(t, new(uint64(last.source)), protection.LastSignedAttestationSourceEpoch)
			require.DeepEqual(t, new(uint64(last.target)), protection.LastSignedAttestationTargetEpoch)
		})
	}
}

func TestCheckAndSaveBlock(t *testing.T) {
	pubkey := pubkeyFromByte(1)

	t.Run("increasing slots", func(t *testing.T) {
		store, err := NewStore(t.TempDir(), genesisValidatorsRoot)
		require.NoError(t, err)

		require.NoError(t, store.CheckAndSaveBlock(pubkey, 0))
		require.NoError(t, store.CheckAndSaveBlock(pubkey, 1))
		require.NoError(t, store.CheckAndSaveBlock(pubkey, 10))
	})

	t.Run("same slot", func(t *testing.T) {
		store, err := NewStore(t.TempDir(), genesisValidatorsRoot)
		require.NoError(t, err)

		require.NoError(t, store.CheckAndSaveBlock(pubkey, 5))
		require.ErrorIs(t, store.CheckAndSaveBlock(pubkey, 5), ErrSigningRefused)
	})

	t.Run("lower slot", func(t *testing.T) {
		store, err := NewStore(t.TempDir(), genesisValidatorsRoot)
		require.NoError(t, err)

		require.NoError(t, store.CheckAndSaveBlock(pubkey, 5))
		require.ErrorIs(t, store.CheckAndSaveBlock(pubkey, 4), ErrSigningRefused)

		protection, err := store.SigningProtection(pubkey)
		require.NoError(t, err)
		require.DeepEqual(t, new(uint64(5)), protection.LastSignedBlockSlot)
	})

	t.Run("public keys are independent", func(t *testing.T) {
		store, err := NewStore(t.TempDir(), genesisValidatorsRoot)
		require.NoError(t, err)

		require.NoError(t, store.CheckAndSaveBlock(pubkeyFromByte(1), 5))
		require.NoError(t, store.CheckAndSaveBlock(pubkeyFromByte(2), 5))
	})
}

func TestNextLeaf(t *testing.T) {
	pubkey := pubkeyFromByte(1)

	t.Run("never returns the preregistration leaf", func(t *testing.T) {
		store, err := NewStore(t.TempDir(), genesisValidatorsRoot)
		require.NoError(t, err)

		for expected := uint32(1); expected <= 3; expected++ {
			leaf, err := store.NextLeaf(pubkey, 0, math.MaxUint32)
			require.NoError(t, err)
			require.Equal(t, expected, leaf)
		}
	})

	t.Run("survives a restart", func(t *testing.T) {
		parent := t.TempDir()

		store, err := NewStore(parent, genesisValidatorsRoot)
		require.NoError(t, err)

		leaf, err := store.NextLeaf(pubkey, 0, math.MaxUint32)
		require.NoError(t, err)
		require.Equal(t, uint32(1), leaf)

		reopened, err := NewStore(parent, genesisValidatorsRoot)
		require.NoError(t, err)

		leaf, err = reopened.NextLeaf(pubkey, 0, math.MaxUint32)
		require.NoError(t, err)
		require.Equal(t, uint32(2), leaf)
	})

	t.Run("starts at the first leaf of a pruned key", func(t *testing.T) {
		store, err := NewStore(t.TempDir(), genesisValidatorsRoot)
		require.NoError(t, err)

		leaf, err := store.NextLeaf(pubkey, 100, 200)
		require.NoError(t, err)
		require.Equal(t, uint32(100), leaf)
	})

	t.Run("exhausted", func(t *testing.T) {
		store, err := NewStore(t.TempDir(), genesisValidatorsRoot)
		require.NoError(t, err)

		for expected := uint32(1); expected <= 2; expected++ {
			leaf, err := store.NextLeaf(pubkey, 0, 2)
			require.NoError(t, err)
			require.Equal(t, expected, leaf)
		}

		_, err = store.NextLeaf(pubkey, 0, 2)
		require.ErrorIs(t, err, ErrSigningRefused)

		protection, err := store.SigningProtection(pubkey)
		require.NoError(t, err)
		require.Equal(t, uint64(2), protection.LastSignedLeaf)
	})
}

func TestMerge(t *testing.T) {
	pubkey := pubkeyFromByte(1)

	t.Run("nil", func(t *testing.T) {
		store, err := NewStore(t.TempDir(), genesisValidatorsRoot)
		require.NoError(t, err)
		require.NoError(t, store.Merge(pubkey, nil))

		pubkeys, err := store.PublicKeys()
		require.NoError(t, err)
		require.Equal(t, 0, len(pubkeys))
	})

	t.Run("keeps the highest watermark of each field", func(t *testing.T) {
		store, err := NewStore(t.TempDir(), genesisValidatorsRoot)
		require.NoError(t, err)

		require.NoError(t, store.Merge(pubkey, &ValidatorSigningProtection{
			LastSignedLeaf:                   5,
			LastSignedAttestationSourceEpoch: new(uint64(10)),
			LastSignedAttestationTargetEpoch: new(uint64(11)),
			LastSignedBlockSlot:              new(uint64(100)),
		}))

		require.NoError(t, store.Merge(pubkey, &ValidatorSigningProtection{
			LastSignedLeaf:                   3,
			LastSignedAttestationSourceEpoch: new(uint64(12)),
			LastSignedAttestationTargetEpoch: new(uint64(9)),
			LastSignedBlockSlot:              new(uint64(200)),
		}))

		protection, err := store.SigningProtection(pubkey)
		require.NoError(t, err)

		expected := &ValidatorSigningProtection{
			LastSignedLeaf:                   5,
			LastSignedAttestationSourceEpoch: new(uint64(12)),
			LastSignedAttestationTargetEpoch: new(uint64(11)),
			LastSignedBlockSlot:              new(uint64(200)),
		}
		require.DeepEqual(t, expected, protection)
	})

	t.Run("does not alias the merged value", func(t *testing.T) {
		store, err := NewStore(t.TempDir(), genesisValidatorsRoot)
		require.NoError(t, err)

		other := &ValidatorSigningProtection{LastSignedBlockSlot: new(uint64(10))}
		require.NoError(t, store.Merge(pubkey, other))
		require.NoError(t, store.CheckAndSaveBlock(pubkey, 20))
		require.DeepEqual(t, new(uint64(10)), other.LastSignedBlockSlot)
	})
}
