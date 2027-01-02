package slashings

import (
	"bytes"
	"testing"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/signing"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	fieldparams "github.com/OffchainLabs/prysm/v7/config/fieldparams"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	xmsstest "github.com/OffchainLabs/prysm/v7/crypto/xmss/testing"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"github.com/OffchainLabs/prysm/v7/testing/util"
	"github.com/OffchainLabs/prysm/v7/time/slots"
)

func izarPoolState(t *testing.T, key xmsstest.Key) state.BeaconState {
	st, err := util.NewBeaconStateIzar(util.WithActiveValidatorsIzar(20, 32_000_000_000), func(s *ethpb.BeaconStateIzar) error {
		s.Slot = 9
		for _, v := range s.Validators {
			v.PublicKey = key.Pubkey
		}
		return nil
	})
	require.NoError(t, err)
	return st
}

func signedProposerSlashingIzar(t *testing.T, st state.BeaconState, key xmsstest.Key, index primitives.ValidatorIndex) *ethpb.ProposerSlashingIzar {
	sign := func(body byte) *ethpb.SignedBeaconBlockHeaderIzar {
		header := &ethpb.BeaconBlockHeader{
			Slot:          5,
			ProposerIndex: index,
			ParentRoot:    make([]byte, fieldparams.RootLength),
			StateRoot:     make([]byte, fieldparams.RootLength),
			BodyRoot:      bytes.Repeat([]byte{body}, fieldparams.RootLength),
		}
		domain, err := signing.Domain(st.Fork(), slots.ToEpoch(header.Slot), params.BeaconConfig().DomainBeaconProposer, st.GenesisValidatorsRoot())
		require.NoError(t, err)
		signingRoot, err := signing.ComputeSigningRoot(header, domain)
		require.NoError(t, err)
		return &ethpb.SignedBeaconBlockHeaderIzar{Header: header, Signature: key.Sign(t, signingRoot)}
	}
	return &ethpb.ProposerSlashingIzar{Header_1: sign(1), Header_2: sign(2)}
}

func unsignedProposerSlashingIzar(index primitives.ValidatorIndex) *ethpb.ProposerSlashingIzar {
	return &ethpb.ProposerSlashingIzar{
		Header_1: &ethpb.SignedBeaconBlockHeaderIzar{Header: &ethpb.BeaconBlockHeader{ProposerIndex: index}},
		Header_2: &ethpb.SignedBeaconBlockHeaderIzar{Header: &ethpb.BeaconBlockHeader{ProposerIndex: index}},
	}
}

func pendingIzarProposers(p *Pool) []primitives.ValidatorIndex {
	indices := make([]primitives.ValidatorIndex, len(p.pendingProposerSlashingIzar))
	for i, s := range p.pendingProposerSlashingIzar {
		indices[i] = s.Header_1.Header.ProposerIndex
	}
	return indices
}

func TestPool_InsertProposerSlashingIzar(t *testing.T) {
	ctx := t.Context()
	key := xmsstest.NewKey(t, 1)
	st := izarPoolState(t, key)
	p := NewPool()

	for _, index := range []primitives.ValidatorIndex{3, 1, 2} {
		require.NoError(t, p.InsertProposerSlashingIzar(ctx, st, signedProposerSlashingIzar(t, st, key, index)))
	}
	require.DeepEqual(t, []primitives.ValidatorIndex{1, 2, 3}, pendingIzarProposers(p))
	require.Equal(t, 0, len(p.pendingProposerSlashing))

	t.Run("a second slashing of a pending proposer", func(t *testing.T) {
		err := p.InsertProposerSlashingIzar(ctx, st, signedProposerSlashingIzar(t, st, key, 2))
		require.ErrorContains(t, "already exists in pending proposer slashings", err)
	})
	t.Run("a header signed by another key", func(t *testing.T) {
		err := p.InsertProposerSlashingIzar(ctx, st, signedProposerSlashingIzar(t, st, xmsstest.NewKey(t, 2), 4))
		require.ErrorContains(t, "could not verify proposer slashing", err)
	})
	t.Run("a proposer slashed in a recent block", func(t *testing.T) {
		p.included[5] = true
		err := p.InsertProposerSlashingIzar(ctx, st, signedProposerSlashingIzar(t, st, key, 5))
		require.ErrorContains(t, "validator at index 5 cannot be slashed", err)
	})
	require.DeepEqual(t, []primitives.ValidatorIndex{1, 2, 3}, pendingIzarProposers(p))
}

func TestPool_PendingProposerSlashingsIzar(t *testing.T) {
	ctx := t.Context()
	st := izarPoolState(t, xmsstest.NewKey(t, 1))
	limit := params.BeaconConfig().MaxProposerSlashings
	p := NewPool()
	for i := range limit + 2 {
		p.pendingProposerSlashingIzar = append(p.pendingProposerSlashingIzar, unsignedProposerSlashingIzar(primitives.ValidatorIndex(i)))
	}

	require.Equal(t, int(limit), len(p.PendingProposerSlashingsIzar(ctx, st, false)))
	require.Equal(t, int(limit)+2, len(p.PendingProposerSlashingsIzar(ctx, st, true)))

	slashed, err := st.ValidatorAtIndex(0)
	require.NoError(t, err)
	slashed.Slashed = true
	require.NoError(t, st.UpdateValidatorAtIndex(0, slashed))
	p.included[1] = true

	pending := p.PendingProposerSlashingsIzar(ctx, st, false)
	require.Equal(t, int(limit), len(pending))
	require.Equal(t, primitives.ValidatorIndex(2), pending[0].Header_1.Header.ProposerIndex)
	require.Equal(t, int(limit), len(p.pendingProposerSlashingIzar))
}

func TestPool_MarkIncludedProposerSlashingIzar(t *testing.T) {
	ctx := t.Context()
	key := xmsstest.NewKey(t, 1)
	st := izarPoolState(t, key)
	p := NewPool()
	for _, index := range []primitives.ValidatorIndex{1, 3, 6} {
		require.NoError(t, p.InsertProposerSlashingIzar(ctx, st, signedProposerSlashingIzar(t, st, key, index)))
	}

	p.MarkIncludedProposerSlashingIzar(unsignedProposerSlashingIzar(3))
	require.DeepEqual(t, []primitives.ValidatorIndex{1, 6}, pendingIzarProposers(p))
	p.MarkIncludedProposerSlashingIzar(unsignedProposerSlashingIzar(4))
	require.DeepEqual(t, []primitives.ValidatorIndex{1, 6}, pendingIzarProposers(p))
	require.DeepEqual(t, map[primitives.ValidatorIndex]bool{3: true, 4: true}, p.included)

	err := p.InsertProposerSlashingIzar(ctx, st, signedProposerSlashingIzar(t, st, key, 3))
	require.ErrorContains(t, "validator at index 3 cannot be slashed", err)
}
