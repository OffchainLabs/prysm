package blocks_test

import (
	"bytes"
	"testing"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/blocks"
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

func stateWithKeysIzar(t *testing.T, keys ...xmsstest.Key) state.BeaconState {
	st, err := util.NewBeaconStateIzar(util.WithActiveValidatorsIzar(len(keys), 32_000_000_000), func(s *ethpb.BeaconStateIzar) error {
		s.Slot = 9
		for i, key := range keys {
			s.Validators[i].PublicKey = key.Pubkey
		}
		return nil
	})
	require.NoError(t, err)
	return st
}

func signedHeaderIzar(t *testing.T, st state.BeaconState, key xmsstest.Key, header *ethpb.BeaconBlockHeader) *ethpb.SignedBeaconBlockHeaderIzar {
	domain, err := signing.Domain(st.Fork(), slots.ToEpoch(header.Slot), params.BeaconConfig().DomainBeaconProposer, st.GenesisValidatorsRoot())
	require.NoError(t, err)
	signingRoot, err := signing.ComputeSigningRoot(header, domain)
	require.NoError(t, err)
	return &ethpb.SignedBeaconBlockHeaderIzar{Header: header, Signature: key.Sign(t, signingRoot)}
}

func TestVerifyProposerSlashingIzar(t *testing.T) {
	other, proposer := xmsstest.NewKey(t, 1), xmsstest.NewKey(t, 2)
	st := stateWithKeysIzar(t, other, proposer)
	header := func(slot primitives.Slot, index primitives.ValidatorIndex, body byte) *ethpb.BeaconBlockHeader {
		return &ethpb.BeaconBlockHeader{
			Slot:          slot,
			ProposerIndex: index,
			ParentRoot:    make([]byte, fieldparams.RootLength),
			StateRoot:     make([]byte, fieldparams.RootLength),
			BodyRoot:      bytes.Repeat([]byte{body}, fieldparams.RootLength),
		}
	}
	first := signedHeaderIzar(t, st, proposer, header(5, 1, 1))
	second := signedHeaderIzar(t, st, proposer, header(5, 1, 2))

	tests := []struct {
		name     string
		slashing *ethpb.ProposerSlashingIzar
		err      string
	}{
		{name: "two signed headers of one slot", slashing: &ethpb.ProposerSlashingIzar{Header_1: first, Header_2: second}},
		{name: "nil slashing", err: "nil header cannot be verified"},
		{name: "nil header", slashing: &ethpb.ProposerSlashingIzar{Header_1: first}, err: "nil header cannot be verified"},
		{name: "same header", slashing: &ethpb.ProposerSlashingIzar{Header_1: first, Header_2: first}, err: "expected slashing headers to differ"},
		{
			name:     "different slots",
			slashing: &ethpb.ProposerSlashingIzar{Header_1: first, Header_2: signedHeaderIzar(t, st, proposer, header(6, 1, 2))},
			err:      "mismatched header slots",
		},
		{
			name:     "different proposers",
			slashing: &ethpb.ProposerSlashingIzar{Header_1: first, Header_2: signedHeaderIzar(t, st, other, header(5, 0, 2))},
			err:      "mismatched indices",
		},
		{
			name:     "header signed by another key",
			slashing: &ethpb.ProposerSlashingIzar{Header_1: first, Header_2: signedHeaderIzar(t, st, other, header(5, 1, 2))},
			err:      blocks.ErrCouldNotVerifyBlockHeader.Error(),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := blocks.VerifyProposerSlashingIzar(st, tt.slashing)
			if tt.err == "" {
				require.NoError(t, err)
				return
			}
			require.ErrorContains(t, tt.err, err)
		})
	}
}

func TestVerifyIndexedAttestation_Izar(t *testing.T) {
	first, second := xmsstest.NewKey(t, 1), xmsstest.NewKey(t, 2)
	st := stateWithKeysIzar(t, first, second)
	data := &ethpb.AttestationData{
		BeaconBlockRoot: make([]byte, fieldparams.RootLength),
		Source:          &ethpb.Checkpoint{Root: make([]byte, fieldparams.RootLength)},
		Target:          &ethpb.Checkpoint{Root: make([]byte, fieldparams.RootLength)},
	}
	domain, err := signing.Domain(st.Fork(), data.Target.Epoch, params.BeaconConfig().DomainBeaconAttester, st.GenesisValidatorsRoot())
	require.NoError(t, err)
	signingRoot, err := signing.ComputeSigningRoot(data, domain)
	require.NoError(t, err)
	firstSig, secondSig := first.Sign(t, signingRoot), second.Sign(t, signingRoot)

	valid := &ethpb.IndexedAttestationIzar{AttestingIndices: []uint64{0, 1}, Data: data, Signatures: [][]byte{firstSig, secondSig}}
	require.NoError(t, blocks.VerifyIndexedAttestation(t.Context(), st, valid))

	unsorted := &ethpb.IndexedAttestationIzar{AttestingIndices: []uint64{1, 0}, Data: data, Signatures: [][]byte{secondSig, firstSig}}
	require.ErrorContains(t, "attesting indices is not uniquely sorted", blocks.VerifyIndexedAttestation(t.Context(), st, unsorted))

	swapped := &ethpb.IndexedAttestationIzar{AttestingIndices: []uint64{0, 1}, Data: data, Signatures: [][]byte{secondSig, firstSig}}
	require.ErrorContains(t, "attester 0", blocks.VerifyIndexedAttestation(t.Context(), st, swapped))
}
