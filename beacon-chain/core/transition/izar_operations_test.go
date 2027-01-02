package transition_test

import (
	"bytes"
	"testing"

	"github.com/OffchainLabs/go-bitfield"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/transition"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	fieldparams "github.com/OffchainLabs/prysm/v7/config/fieldparams"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/blocks"
	"github.com/OffchainLabs/prysm/v7/consensus-types/interfaces"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/encoding/bytesutil"
	enginev1 "github.com/OffchainLabs/prysm/v7/proto/engine/v1"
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

func izarRequestState(t *testing.T) state.BeaconState {
	params.SetupTestConfigCleanup(t)
	cfg := params.BeaconConfig().Copy()
	cfg.IzarForkEpoch = 0
	cfg.ShardCommitteePeriod = 0
	cfg.ConsolidationChurnLimitQuotient = 1
	params.OverrideBeaconConfig(cfg)

	st, err := util.NewBeaconStateIzar(util.WithActiveValidatorsIzar(4, cfg.MinActivationBalance), func(s *ethpb.BeaconStateIzar) error {
		for i, v := range s.Validators {
			v.PublicKey = bytesutil.PadTo([]byte{byte(i + 1)}, fieldparams.XMSSPubkeyLength)
			s.AttestingSets[0].Core = append(s.AttestingSets[0].Core, primitives.ValidatorIndex(i))
		}
		return nil
	})
	require.NoError(t, err)
	return st
}

func TestApplyParentExecutionPayload_Izar(t *testing.T) {
	st := izarRequestState(t)
	cfg := params.BeaconConfig()
	exiting, source, target := st.PubkeyAtIndex(0), st.PubkeyAtIndex(1), st.PubkeyAtIndex(2)
	address := bytes.Repeat([]byte{0xaa}, fieldparams.FeeRecipientLength)
	credentials := append([]byte{cfg.ETH1AddressWithdrawalPrefixByte}, make([]byte, 11)...)
	credentials = append(credentials, address...)
	legacyDeposit := &enginev1.DepositRequest{
		Pubkey:                make([]byte, fieldparams.BLSPubkeyLength),
		WithdrawalCredentials: credentials,
		Amount:                cfg.MinActivationBalance,
		Signature:             make([]byte, fieldparams.BLSSignatureLength),
	}

	require.NoError(t, transition.ApplyParentExecutionPayload(t.Context(), st, &enginev1.ExecutionRequestsIzar{
		Deposits: []*enginev1.DepositRequest{legacyDeposit},
		Withdrawals: []*enginev1.WithdrawalRequest{{
			SourceAddress:   make([]byte, fieldparams.FeeRecipientLength),
			ValidatorPubkey: exiting[:],
			Amount:          cfg.FullExitRequestAmount,
		}},
		Consolidations: []*enginev1.ConsolidationRequest{{
			SourceAddress: make([]byte, fieldparams.FeeRecipientLength),
			SourcePubkey:  source[:],
			TargetPubkey:  target[:],
		}},
		ValidatorDeposits: []*enginev1.ValidatorDepositRequest{{
			Pubkey:              bytes.Repeat([]byte{9}, fieldparams.XMSSPubkeyLength),
			VrfRoot:             make([]byte, fieldparams.VRFNodeLength),
			ExecutionAddress:    address,
			MaxEffectiveBalance: cfg.MinActivationBalance,
			Amount:              cfg.MinActivationBalance,
		}},
	}))

	val, err := st.ValidatorAtIndexReadOnly(0)
	require.NoError(t, err)
	require.NotEqual(t, cfg.FarFutureEpoch, val.ExitEpoch())
	consolidations, err := st.NumPendingConsolidations()
	require.NoError(t, err)
	require.Equal(t, uint64(1), consolidations)
	deposits, err := st.PendingValidatorDeposits()
	require.NoError(t, err)
	require.Equal(t, 1, len(deposits))
	refunds, err := st.BuilderPendingWithdrawals()
	require.NoError(t, err)
	require.Equal(t, 1, len(refunds))
	require.Equal(t, primitives.BuilderIndexDepositRefund, refunds[0].BuilderIndex)
	require.DeepEqual(t, address, refunds[0].FeeRecipient)

	for _, requests := range []interfaces.ExecutionRequests{
		&enginev1.ExecutionRequestsHeze{Deposits: []*enginev1.DepositRequest{legacyDeposit}},
		&enginev1.ExecutionRequestsGloas{Deposits: []*enginev1.DepositRequest{legacyDeposit}},
	} {
		require.NoError(t, transition.ApplyParentExecutionPayload(t.Context(), st, requests))
	}
	refunds, err = st.BuilderPendingWithdrawals()
	require.NoError(t, err)
	require.Equal(t, 3, len(refunds))

	tooMany := &enginev1.ExecutionRequestsIzar{ValidatorDeposits: make([]*enginev1.ValidatorDepositRequest, cfg.MaxValidatorDepositRequestsPerPayload+1)}
	require.ErrorContains(t, "too many validator deposit requests", transition.ApplyParentExecutionPayload(t.Context(), st, tooMany))
	require.ErrorContains(t, "nil execution requests", transition.ApplyParentExecutionPayload(t.Context(), st, (*enginev1.ExecutionRequestsIzar)(nil)))

	hezeState, err := util.NewBeaconStateHeze()
	require.NoError(t, err)
	require.ErrorContains(t, "cannot be applied to a heze state", transition.ApplyParentExecutionPayload(t.Context(), hezeState, &enginev1.ExecutionRequestsIzar{}))
}

func TestProcessParentExecutionPayload_Izar_RequestsRoot(t *testing.T) {
	st := izarRequestState(t)
	signed, err := blocks.NewSignedBeaconBlock(util.HydrateSignedBeaconBlockIzar(&ethpb.SignedBeaconBlockIzar{}))
	require.NoError(t, err)
	require.ErrorContains(t, "parent execution requests root mismatch", transition.ProcessParentExecutionPayload(t.Context(), st, signed.Block()))
}
