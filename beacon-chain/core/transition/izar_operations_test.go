package transition_test

import (
	"testing"

	"github.com/OffchainLabs/go-bitfield"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/transition"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/blocks"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"github.com/OffchainLabs/prysm/v7/testing/util"
)

func TestVerifyOperationLengths_Izar_Attestations(t *testing.T) {
	st, err := util.NewBeaconStateIzar()
	require.NoError(t, err)
	cfg := params.BeaconConfig()

	attestations := func(count int, signatures uint64) []*ethpb.AttestationIzar {
		bits := bitfield.NewBitlist(signatures)
		for i := range signatures {
			bits.SetBitAt(i, true)
		}
		atts := make([]*ethpb.AttestationIzar, count)
		for i := range atts {
			atts[i] = &ethpb.AttestationIzar{AggregationBits: bits}
		}
		return atts
	}
	verify := func(atts []*ethpb.AttestationIzar) error {
		blk := util.HydrateSignedBeaconBlockIzar(&ethpb.SignedBeaconBlockIzar{})
		blk.Block.Body.Attestations = atts
		signed, err := blocks.NewSignedBeaconBlock(blk)
		require.NoError(t, err)
		_, err = transition.VerifyOperationLengths(t.Context(), st, signed.Block())
		return err
	}

	require.ErrorContains(t, "number of attestations", verify(attestations(int(cfg.MaxAttestationsIzar)+1, 1)))
	require.ErrorContains(t, "attestation signatures, the limit is", verify(attestations(int(cfg.MaxAttestationsIzar), cfg.MaxAttestationSignaturesPerBlock/cfg.MaxAttestationsIzar+1)))
}

func TestVerifyOperationLengths_Izar_ProposerSlashings(t *testing.T) {
	st, err := util.NewBeaconStateIzar()
	require.NoError(t, err)

	blk := util.HydrateSignedBeaconBlockIzar(&ethpb.SignedBeaconBlockIzar{})
	blk.Block.Body.ProposerSlashings = make([]*ethpb.ProposerSlashingIzar, params.BeaconConfig().MaxProposerSlashings+1)
	for i := range blk.Block.Body.ProposerSlashings {
		blk.Block.Body.ProposerSlashings[i] = &ethpb.ProposerSlashingIzar{}
	}
	signed, err := blocks.NewSignedBeaconBlock(blk)
	require.NoError(t, err)
	_, err = transition.VerifyOperationLengths(t.Context(), st, signed.Block())
	require.ErrorContains(t, "number of proposer slashings", err)
}
