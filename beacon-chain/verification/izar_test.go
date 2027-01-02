package verification

import (
	"bytes"
	"testing"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/signing"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state/stateutil"
	fieldparams "github.com/OffchainLabs/prysm/v7/config/fieldparams"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/blocks"
	payloadattestation "github.com/OffchainLabs/prysm/v7/consensus-types/payload-attestation"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/crypto/xmss"
	xmsstest "github.com/OffchainLabs/prysm/v7/crypto/xmss/testing"
	enginev1 "github.com/OffchainLabs/prysm/v7/proto/engine/v1"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"github.com/OffchainLabs/prysm/v7/testing/util"
	"github.com/OffchainLabs/prysm/v7/time/slots"
)

// Izar starts at epoch 1, every validator holds the validator key and builder 0 the builder key.
func izarSignatureState(t *testing.T, validator, builder xmsstest.Key) (state.BeaconState, primitives.Slot) {
	params.SetupTestConfigCleanup(t)
	cfg := params.BeaconConfig().Copy()
	cfg.FuluForkEpoch = 0
	cfg.GloasForkEpoch = 0
	cfg.HezeForkEpoch = 0
	cfg.IzarForkEpoch = 1
	params.OverrideBeaconConfig(cfg)
	params.BeaconConfig().InitializeForkSchedule()

	slot, err := slots.EpochStart(cfg.IzarForkEpoch)
	require.NoError(t, err)
	st, err := util.NewBeaconStateIzar(util.WithActiveValidatorsIzar(4, 32_000_000_000), func(s *ethpb.BeaconStateIzar) error {
		s.Slot = slot
		s.GenesisValidatorsRoot = bytes.Repeat([]byte{0x77}, fieldparams.RootLength)
		s.Fork = &ethpb.Fork{PreviousVersion: cfg.HezeForkVersion, CurrentVersion: cfg.IzarForkVersion, Epoch: cfg.IzarForkEpoch}
		for _, v := range s.Validators {
			v.PublicKey = validator.Pubkey
		}
		s.Builders = []*ethpb.BuilderIzar{{
			Pubkey:            builder.Pubkey,
			Version:           []byte{cfg.PayloadBuilderVersion},
			ExecutionAddress:  make([]byte, fieldparams.FeeRecipientLength),
			WithdrawableEpoch: cfg.FarFutureEpoch,
		}}
		return nil
	})
	require.NoError(t, err)
	return st, slot
}

func TestPayloadAttestationVerifySignature_Izar(t *testing.T) {
	attester, other := xmsstest.NewKey(t, 1), xmsstest.NewKey(t, 2)
	st, slot := izarSignatureState(t, attester, other)

	verify := func(t *testing.T, signer xmsstest.Key) (*PayloadAttMsgVerifier, error) {
		data := &ethpb.PayloadAttestationData{BeaconBlockRoot: bytes.Repeat([]byte{0x44}, fieldparams.RootLength), Slot: slot, PayloadPresent: true}
		domain, err := signing.Domain(st.Fork(), slots.ToEpoch(slot), params.BeaconConfig().DomainPTCAttester, st.GenesisValidatorsRoot())
		require.NoError(t, err)
		signingRoot, err := signing.ComputeSigningRoot(data, domain)
		require.NoError(t, err)
		pa, err := payloadattestation.NewReadOnlyIzar(&ethpb.PayloadAttestationMessageIzar{ValidatorIndex: 2, Data: data, Signature: signer.Sign(t, signingRoot)})
		require.NoError(t, err)
		v := &PayloadAttMsgVerifier{results: newResults(RequireSignatureValid), pa: pa}
		return v, v.VerifySignature(st)
	}

	v, err := verify(t, attester)
	require.NoError(t, err)
	require.Equal(t, true, v.results.allSatisfied())

	v, err = verify(t, other)
	require.ErrorIs(t, err, xmss.ErrInvalidSignature)
	require.Equal(t, false, v.results.allSatisfied())
}

func TestEnvelopeVerifier_VerifySignature_Izar(t *testing.T) {
	proposer, builder := xmsstest.NewKey(t, 1), xmsstest.NewKey(t, 2)
	st, slot := izarSignatureState(t, proposer, builder)
	genesisValidatorsRoot := [32]byte(st.GenesisValidatorsRoot())

	envelope := func(t *testing.T, signer xmsstest.Key) *EnvelopeVerifier {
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
				SlotNumber:    slot,
			},
			ExecutionRequests:     &enginev1.ExecutionRequestsIzar{},
			BeaconBlockRoot:       make([]byte, fieldparams.RootLength),
			ParentBeaconBlockRoot: make([]byte, fieldparams.RootLength),
		}
		domain, err := signing.Domain(st.Fork(), slots.ToEpoch(slot), params.BeaconConfig().DomainBeaconBuilder, st.GenesisValidatorsRoot())
		require.NoError(t, err)
		signingRoot, err := signing.ComputeSigningRoot(message, domain)
		require.NoError(t, err)
		wrapped, err := blocks.WrappedROSignedExecutionPayloadEnvelope(&ethpb.SignedExecutionPayloadEnvelopeIzar{Message: message, Signature: signer.Sign(t, signingRoot)})
		require.NoError(t, err)
		return &EnvelopeVerifier{results: newResults(RequireBuilderSignatureValid), e: wrapped}
	}

	t.Run("with the key of the signer", func(t *testing.T) {
		v := envelope(t, builder)
		require.NoError(t, v.VerifySignatureWithPubkey(stateutil.PadXMSSPubkey(builder.Pubkey), genesisValidatorsRoot))
		require.Equal(t, true, v.results.allSatisfied())
	})

	t.Run("with another key", func(t *testing.T) {
		v := envelope(t, builder)
		require.ErrorIs(t, v.VerifySignatureWithPubkey(stateutil.PadXMSSPubkey(proposer.Pubkey), genesisValidatorsRoot), xmss.ErrInvalidSignature)
		require.Equal(t, false, v.results.allSatisfied())
	})

	t.Run("with another genesis validators root", func(t *testing.T) {
		require.ErrorIs(t, envelope(t, builder).VerifySignatureWithPubkey(stateutil.PadXMSSPubkey(builder.Pubkey), [32]byte{}), xmss.ErrInvalidSignature)
	})

	t.Run("with the builder of the state", func(t *testing.T) {
		require.NoError(t, envelope(t, builder).VerifySignature(t.Context(), st))
		require.ErrorIs(t, envelope(t, proposer).VerifySignature(t.Context(), st), xmss.ErrInvalidSignature)
	})
}
