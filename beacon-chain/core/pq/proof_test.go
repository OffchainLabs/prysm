package pq

import (
	"math"
	"testing"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/signing"
	state_native "github.com/OffchainLabs/prysm/v7/beacon-chain/state/state-native"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	leanpq "leanvm.org/go"
)

func TestAttestationLeafIndex(t *testing.T) {
	tests := []struct {
		epoch primitives.Epoch
		leaf  uint64
	}{
		{epoch: 0, leaf: 1 << 15},
		{epoch: 1 << 29, leaf: 1<<29 + 1<<15},
		{epoch: 1 << 53, leaf: 1<<53 + 1<<15},
		{epoch: math.MaxUint64 - 1<<15, leaf: math.MaxUint64},
	}
	for _, tt := range tests {
		leaf, err := attestationLeafIndex(tt.epoch)
		require.NoError(t, err)
		require.Equal(t, tt.leaf, leaf)
	}

	_, err := attestationLeafIndex(math.MaxUint64 - 1<<15 + 1)
	require.ErrorContains(t, "overflows uint64", err)
}

// A target epoch beyond the attestation leaves is valid, so only the proof decides.
func TestVerifyIndexedAttestationProof_LargeTargetEpoch(t *testing.T) {
	key, err := leanpq.XmssSecretKeyFromSeed([32]byte{0x01})
	require.NoError(t, err)
	defer key.Close()
	pubkey, err := key.PublicKey()
	require.NoError(t, err)

	st, err := state_native.New(&ethpb.BeaconState{
		Fork:                  &ethpb.Fork{PreviousVersion: make([]byte, 4), CurrentVersion: make([]byte, 4)},
		GenesisValidatorsRoot: make([]byte, 32),
		Validators:            []*ethpb.Validator{{PublicKey: append(make([]byte, 16), pubkey[:]...)}},
	})
	require.NoError(t, err)

	attestation := func(epoch primitives.Epoch) (*ethpb.IndexedAttestationPQ, [32]byte) {
		data := &ethpb.AttestationData{
			BeaconBlockRoot: make([]byte, 32),
			Source:          &ethpb.Checkpoint{Root: make([]byte, 32)},
			Target:          &ethpb.Checkpoint{Epoch: epoch, Root: make([]byte, 32)},
		}
		domain, err := signing.Domain(st.Fork(), epoch, params.BeaconConfig().DomainBeaconAttester, st.GenesisValidatorsRoot())
		require.NoError(t, err)
		message, err := signing.ComputeSigningRoot(data, domain)
		require.NoError(t, err)
		return &ethpb.IndexedAttestationPQ{AttestingIndices: []uint64{0}, Data: data}, message
	}

	t.Run("epoch 2^29, signed at the first builder bid leaf", func(t *testing.T) {
		att, message := attestation(1 << 29)
		signature, err := key.Sign(message, 1<<29+1<<15)
		require.NoError(t, err)
		att.Proof = signature[:]
		require.NoError(t, VerifyIndexedAttestationProof(st, att))
	})

	t.Run("epoch 2^53, no 32-bit signature is at its leaf", func(t *testing.T) {
		att, message := attestation(1 << 53)
		signature, err := key.Sign(message, 1<<15)
		require.NoError(t, err)
		att.Proof = signature[:]
		require.ErrorIs(t, VerifyIndexedAttestationProof(st, att), ErrInvalidAttestationProof)
	})

	t.Run("epoch 2^64-2^15, the leaf overflows", func(t *testing.T) {
		att, message := attestation(math.MaxUint64 - 1<<15 + 1)
		signature, err := key.Sign(message, 1<<15)
		require.NoError(t, err)
		att.Proof = signature[:]
		err = VerifyIndexedAttestationProof(st, att)
		require.ErrorContains(t, "overflows uint64", err)
	})
}
