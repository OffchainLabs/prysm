package util

import (
	"testing"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/signing"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	state_native "github.com/OffchainLabs/prysm/v7/beacon-chain/state/state-native"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"github.com/OffchainLabs/prysm/v7/time/slots"
	"github.com/OffchainLabs/prysm/v7/validator/db/signingprotection"
	"github.com/OffchainLabs/prysm/v7/validator/xmsssigner"
	leanpq "leanvm.org/go"
)

// NewBeaconStatePQWithXMSSKeys returns a PQ state at `slot` holding `count` active validators,
// and the leanXMSS secret keys of these validators. Validator `i` uses the key derived from the seed {i+1}.
// The keys are closed when the test ends.
func NewBeaconStatePQWithXMSSKeys(t testing.TB, count int, slot primitives.Slot) (state.BeaconState, []*leanpq.XmssSecretKey) {
	cfg := params.BeaconConfig()
	keys := make([]*leanpq.XmssSecretKey, count)
	validators := make([]*ethpb.ValidatorPQ, count)
	balances := make([]uint64, count)
	for i := range count {
		key, err := leanpq.XmssSecretKeyFromSeed([32]byte{byte(i + 1)})
		require.NoError(t, err)
		t.Cleanup(key.Close)
		pubkey, err := key.PublicKey()
		require.NoError(t, err)
		keys[i] = key
		validators[i] = &ethpb.ValidatorPQ{
			PublicKey:                  pubkey[:],
			VrfRoot:                    make([]byte, 32),
			WithdrawalCredentials:      make([]byte, 32),
			EffectiveBalance:           cfg.MaxEffectiveBalance,
			ActivationEligibilityEpoch: 0,
			ActivationEpoch:            0,
			ExitEpoch:                  cfg.FarFutureEpoch,
			WithdrawableEpoch:          cfg.FarFutureEpoch,
		}
		balances[i] = cfg.MaxEffectiveBalance
	}

	st, err := state_native.New(&ethpb.BeaconStatePQ{
		Slot:                  slot,
		GenesisValidatorsRoot: make([]byte, 32),
		Fork: &ethpb.Fork{
			PreviousVersion: cfg.PQForkVersion,
			CurrentVersion:  cfg.PQForkVersion,
			Epoch:           0,
		},
		Validators:                validators,
		Balances:                  balances,
		DepositRequestsStartIndex: cfg.UnsetDepositRequestsStartIndex,
		FinalizedCheckpoint:       &ethpb.Checkpoint{Root: make([]byte, 32)},
	})
	require.NoError(t, err)
	return st, keys
}

// SignBeaconBlockHeaderPQ signs `header` with `key`, as the proposer of `header.Slot`, against the fork of `st`.
func SignBeaconBlockHeaderPQ(t testing.TB, st state.ReadOnlyBeaconState, key *leanpq.XmssSecretKey, header *ethpb.BeaconBlockHeader) *ethpb.SignedBeaconBlockHeaderPQ {
	domain, err := signing.Domain(st.Fork(), slots.ToEpoch(header.Slot), params.BeaconConfig().DomainBeaconProposer, st.GenesisValidatorsRoot())
	require.NoError(t, err)
	root, err := header.HashTreeRoot()
	require.NoError(t, err)
	signingRoot, err := signing.ComputeSigningRootForRoot(root, domain)
	require.NoError(t, err)
	leafIndex, err := xmsssigner.SlotLeafIndex(header.Slot, signingprotection.Block)
	require.NoError(t, err)
	sig, err := key.Sign(signingRoot, leafIndex)
	require.NoError(t, err)
	return &ethpb.SignedBeaconBlockHeaderPQ{Header: header, Signature: sig[:]}
}

// NewProposerSlashingPQ returns a valid PQ proposer slashing of validator `index` at `slot`:
// two headers that differ only by their body root, both signed with `key`.
func NewProposerSlashingPQ(t testing.TB, st state.ReadOnlyBeaconState, key *leanpq.XmssSecretKey, index primitives.ValidatorIndex, slot primitives.Slot) *ethpb.ProposerSlashingPQ {
	header := func(body byte) *ethpb.BeaconBlockHeader {
		return &ethpb.BeaconBlockHeader{
			Slot:          slot,
			ProposerIndex: index,
			ParentRoot:    make([]byte, 32),
			StateRoot:     make([]byte, 32),
			BodyRoot:      append([]byte{body}, make([]byte, 31)...),
		}
	}
	return &ethpb.ProposerSlashingPQ{
		Header_1: SignBeaconBlockHeaderPQ(t, st, key, header(1)),
		Header_2: SignBeaconBlockHeaderPQ(t, st, key, header(2)),
	}
}
