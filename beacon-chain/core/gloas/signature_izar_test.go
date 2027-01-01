package gloas_test

import (
	"bytes"
	"testing"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/gloas"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/signing"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state/stateutil"
	fieldparams "github.com/OffchainLabs/prysm/v7/config/fieldparams"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/blocks"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/crypto/xmss"
	xmsstest "github.com/OffchainLabs/prysm/v7/crypto/xmss/testing"
	enginev1 "github.com/OffchainLabs/prysm/v7/proto/engine/v1"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"github.com/OffchainLabs/prysm/v7/testing/util"
	"github.com/OffchainLabs/prysm/v7/time/slots"
)

const slotIzar = primitives.Slot(9)

func stateWithKeysIzar(t *testing.T, proposer, builder xmsstest.Key) state.BeaconState {
	st, err := util.NewBeaconStateIzar(func(s *ethpb.BeaconStateIzar) error {
		s.Slot = slotIzar
		s.GenesisValidatorsRoot = bytes.Repeat([]byte{0x77}, fieldparams.RootLength)
		s.Validators = []*ethpb.ValidatorIzar{{
			Version:           []byte{stateutil.IzarValidatorVersion},
			PublicKey:         proposer.Pubkey,
			VrfRoot:           make([]byte, fieldparams.VRFNodeLength),
			ExecutionAddress:  make([]byte, fieldparams.FeeRecipientLength),
			ExitEpoch:         params.BeaconConfig().FarFutureEpoch,
			WithdrawableEpoch: params.BeaconConfig().FarFutureEpoch,
		}}
		s.Balances = []uint64{0}
		s.InactivityScores = []uint64{0}
		s.PreviousEpochParticipation = []byte{0}
		s.CurrentEpochParticipation = []byte{0}
		s.Builders = []*ethpb.BuilderIzar{{
			Pubkey:            builder.Pubkey,
			Version:           []byte{params.BeaconConfig().PayloadBuilderVersion},
			ExecutionAddress:  make([]byte, fieldparams.FeeRecipientLength),
			WithdrawableEpoch: params.BeaconConfig().FarFutureEpoch,
		}}
		return nil
	})
	require.NoError(t, err)
	return st
}

func builderDomainIzar(t *testing.T, st state.ReadOnlyBeaconState) []byte {
	domain, err := signing.Domain(st.Fork(), slots.ToEpoch(slotIzar), params.BeaconConfig().DomainBeaconBuilder, st.GenesisValidatorsRoot())
	require.NoError(t, err)
	return domain
}

func TestValidatePayloadBidSignature_Izar(t *testing.T) {
	proposer, builder := xmsstest.NewKey(t, 1), xmsstest.NewKey(t, 2)
	st := stateWithKeysIzar(t, proposer, builder)

	bid := util.HydrateExecutionPayloadBid(&ethpb.ExecutionPayloadBid{Slot: slotIzar, Value: 5})
	signingRoot, err := signing.ComputeSigningRoot(bid, builderDomainIzar(t, st))
	require.NoError(t, err)

	signedBid, err := blocks.WrappedROSignedExecutionPayloadBidIzar(&ethpb.SignedExecutionPayloadBidIzar{Message: bid, Signature: builder.Sign(t, signingRoot)})
	require.NoError(t, err)
	require.NoError(t, gloas.ValidatePayloadBidSignature(st, signedBid))

	signedBid, err = blocks.WrappedROSignedExecutionPayloadBidIzar(&ethpb.SignedExecutionPayloadBidIzar{Message: bid, Signature: proposer.Sign(t, signingRoot)})
	require.NoError(t, err)
	require.ErrorIs(t, gloas.ValidatePayloadBidSignature(st, signedBid), xmss.ErrInvalidSignature)
}

func TestProcessExecutionPayloadBid_SelfBuildSignatureIzar(t *testing.T) {
	proposer, builder := xmsstest.NewKey(t, 1), xmsstest.NewKey(t, 2)

	process := func(t *testing.T, sig []byte) error {
		signed, err := blocks.NewSignedBeaconBlock(util.HydrateSignedBeaconBlockIzar(&ethpb.SignedBeaconBlockIzar{
			Block: &ethpb.BeaconBlockIzar{
				Slot: slotIzar,
				Body: &ethpb.BeaconBlockBodyIzar{
					SignedExecutionPayloadBid: &ethpb.SignedExecutionPayloadBidIzar{
						Message: &ethpb.ExecutionPayloadBid{
							Slot:         slotIzar,
							BuilderIndex: params.BeaconConfig().BuilderIndexSelfBuild,
							BlockHash:    bytes.Repeat([]byte{0x01}, fieldparams.RootLength),
						},
						Signature: sig,
					},
				},
			},
		}))
		require.NoError(t, err)
		return gloas.ProcessExecutionPayloadBid(stateWithKeysIzar(t, proposer, builder), signed.Block())
	}

	require.NoError(t, process(t, make([]byte, fieldparams.XMSSSignatureLength)))

	require.ErrorContains(t, "self-build signature must be empty", process(t, proposer.Sign(t, [32]byte{0x01})))
}

func TestVerifyExecutionPayloadEnvelopeSignature_Izar(t *testing.T) {
	proposer, builder := xmsstest.NewKey(t, 1), xmsstest.NewKey(t, 2)
	st := stateWithKeysIzar(t, proposer, builder)
	domain := builderDomainIzar(t, st)

	verify := func(t *testing.T, builderIndex primitives.BuilderIndex, key xmsstest.Key) error {
		message := &ethpb.ExecutionPayloadEnvelopeIzar{
			Payload: &enginev1.ExecutionPayloadGloas{
				ParentHash:    make([]byte, fieldparams.RootLength),
				FeeRecipient:  make([]byte, fieldparams.FeeRecipientLength),
				StateRoot:     make([]byte, fieldparams.RootLength),
				ReceiptsRoot:  make([]byte, fieldparams.RootLength),
				LogsBloom:     make([]byte, fieldparams.LogsBloomLength),
				PrevRandao:    make([]byte, fieldparams.RootLength),
				BaseFeePerGas: make([]byte, fieldparams.RootLength),
				BlockHash:     make([]byte, fieldparams.RootLength),
				Transactions:  &enginev1.ProgressiveTransactionList{},
				Withdrawals:   []*enginev1.Withdrawal{},
				SlotNumber:    slotIzar,
			},
			ExecutionRequests:     &enginev1.ExecutionRequestsIzar{},
			BuilderIndex:          builderIndex,
			BeaconBlockRoot:       make([]byte, fieldparams.RootLength),
			ParentBeaconBlockRoot: make([]byte, fieldparams.RootLength),
		}
		signingRoot, err := signing.ComputeSigningRoot(message, domain)
		require.NoError(t, err)
		signed, err := blocks.WrappedROSignedExecutionPayloadEnvelope(&ethpb.SignedExecutionPayloadEnvelopeIzar{Message: message, Signature: key.Sign(t, signingRoot)})
		require.NoError(t, err)
		return gloas.VerifyExecutionPayloadEnvelopeSignature(st, signed)
	}

	require.NoError(t, verify(t, 0, builder))
	require.ErrorIs(t, verify(t, 0, proposer), xmss.ErrInvalidSignature)

	selfBuild := params.BeaconConfig().BuilderIndexSelfBuild
	require.NoError(t, verify(t, selfBuild, proposer))
	require.ErrorIs(t, verify(t, selfBuild, builder), xmss.ErrInvalidSignature)
}
