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
	"github.com/pkg/errors"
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

func izarEnvelope(slot primitives.Slot, requests *enginev1.ExecutionRequestsIzar) *ethpb.ExecutionPayloadEnvelopeIzar {
	return &ethpb.ExecutionPayloadEnvelopeIzar{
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
		ExecutionRequests:     requests,
		BeaconBlockRoot:       make([]byte, fieldparams.RootLength),
		ParentBeaconBlockRoot: make([]byte, fieldparams.RootLength),
	}
}

func TestEnvelopeVerifier_VerifySignature_Izar(t *testing.T) {
	proposer, builder := xmsstest.NewKey(t, 1), xmsstest.NewKey(t, 2)
	st, slot := izarSignatureState(t, proposer, builder)
	genesisValidatorsRoot := [32]byte(st.GenesisValidatorsRoot())

	envelope := func(t *testing.T, signer xmsstest.Key) *EnvelopeVerifier {
		message := izarEnvelope(slot, &enginev1.ExecutionRequestsIzar{})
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

func TestProposerPreferencesVerifySignature_Izar(t *testing.T) {
	proposer, other := xmsstest.NewKey(t, 1), xmsstest.NewKey(t, 2)
	st, slot := izarSignatureState(t, proposer, other)
	cfg := params.BeaconConfig()
	preferences := &ethpb.ProposerPreferences{
		DependentRoot:  bytes.Repeat([]byte{0x55}, fieldparams.RootLength),
		ProposalSlot:   slot + cfg.SlotsPerEpoch + 3,
		ValidatorIndex: 2,
		FeeRecipient:   bytes.Repeat([]byte{0x66}, fieldparams.FeeRecipientLength),
		TargetGasLimit: 30_000_000,
	}
	proposalEpoch := slots.ToEpoch(preferences.ProposalSlot)

	sign := func(t *testing.T, signer xmsstest.Key, forkEpoch primitives.Epoch, domainType [4]byte) []byte {
		fork, err := params.Fork(forkEpoch)
		require.NoError(t, err)
		domain, err := signing.Domain(fork, forkEpoch, domainType, st.GenesisValidatorsRoot())
		require.NoError(t, err)
		signingRoot, err := signing.ComputeSigningRoot(preferences, domain)
		require.NoError(t, err)
		return signer.Sign(t, signingRoot)
	}
	verify := func(signed SignedProposerPreferences) (*ProposerPreferencesVerifier, error) {
		v := &ProposerPreferencesVerifier{results: newResults(RequireProposerPreferencesSignatureValid), p: signed}
		return v, v.VerifySignature(st)
	}

	v, err := verify(&ethpb.SignedProposerPreferencesIzar{Message: preferences, Signature: sign(t, proposer, proposalEpoch, cfg.DomainProposerPreferences)})
	require.NoError(t, err)
	require.Equal(t, true, v.results.allSatisfied())

	v, err = verify(&ethpb.SignedProposerPreferencesIzar{Message: preferences, Signature: sign(t, other, proposalEpoch, cfg.DomainProposerPreferences)})
	require.ErrorIs(t, err, xmss.ErrInvalidSignature)
	require.Equal(t, false, v.results.allSatisfied())

	_, err = verify(&ethpb.SignedProposerPreferencesIzar{Message: preferences, Signature: sign(t, proposer, proposalEpoch, cfg.DomainBeaconBuilder)})
	require.ErrorIs(t, err, xmss.ErrInvalidSignature)

	// The domain takes the fork version of the proposal epoch, and epoch 0 is before the upgrade.
	_, err = verify(&ethpb.SignedProposerPreferencesIzar{Message: preferences, Signature: sign(t, proposer, 0, cfg.DomainProposerPreferences)})
	require.ErrorIs(t, err, xmss.ErrInvalidSignature)

	_, err = verify(&ethpb.SignedProposerPreferences{Message: preferences, Signature: make([]byte, fieldparams.BLSSignatureLength)})
	require.NotNil(t, err)
	require.Equal(t, false, errors.Is(err, xmss.ErrInvalidSignature))
}

func TestBidVerifier_Izar(t *testing.T) {
	validator, builder := xmsstest.NewKey(t, 1), xmsstest.NewKey(t, 2)
	st, slot := izarSignatureState(t, validator, builder)
	bid := &ethpb.ExecutionPayloadBid{
		ParentBlockHash:       bytes.Repeat([]byte{0x01}, fieldparams.RootLength),
		ParentBlockRoot:       bytes.Repeat([]byte{0x02}, fieldparams.RootLength),
		BlockHash:             bytes.Repeat([]byte{0x03}, fieldparams.RootLength),
		PrevRandao:            bytes.Repeat([]byte{0x04}, fieldparams.RootLength),
		FeeRecipient:          bytes.Repeat([]byte{0x05}, fieldparams.FeeRecipientLength),
		ExecutionRequestsRoot: make([]byte, fieldparams.RootLength),
		Slot:                  slot,
	}
	domain, err := signing.Domain(st.Fork(), slots.ToEpoch(slot), params.BeaconConfig().DomainBeaconBuilder, st.GenesisValidatorsRoot())
	require.NoError(t, err)
	signingRoot, err := signing.ComputeSigningRoot(bid, domain)
	require.NoError(t, err)

	t.Run("signature", func(t *testing.T) {
		for _, tc := range []struct {
			signer xmsstest.Key
			want   error
		}{{builder, nil}, {validator, xmss.ErrInvalidSignature}} {
			wrapped, err := blocks.WrappedROSignedExecutionPayloadBidIzar(&ethpb.SignedExecutionPayloadBidIzar{Message: bid, Signature: tc.signer.Sign(t, signingRoot)})
			require.NoError(t, err)
			v := &BidVerifier{results: newResults(RequireBidSignatureValid), b: wrapped}
			require.ErrorIs(t, v.VerifySignature(st), tc.want)
			require.Equal(t, tc.want == nil, v.results.allSatisfied())
		}
	})

	t.Run("builder exit compares the prefixed key", func(t *testing.T) {
		wrapped, err := blocks.WrappedROSignedExecutionPayloadBidIzar(&ethpb.SignedExecutionPayloadBidIzar{Message: bid, Signature: make([]byte, fieldparams.XMSSSignatureLength)})
		require.NoError(t, err)
		latest, err := st.LatestExecutionPayloadBid()
		require.NoError(t, err)
		latestHash := latest.BlockHash()
		bid.ParentBlockHash = latestHash[:]
		address := make([]byte, fieldparams.FeeRecipientLength)
		exitOf := func(pubkey []byte) func([32]byte) ([]*enginev1.BuilderExitRequest, error) {
			return func([32]byte) ([]*enginev1.BuilderExitRequest, error) {
				return []*enginev1.BuilderExitRequest{{Pubkey: pubkey, SourceAddress: address}}, nil
			}
		}

		prefixed := append(make([]byte, stateutil.XMSSPubkeyPrefixLength), builder.Pubkey...)
		v := &BidVerifier{results: newResults(RequireBidBuilderNotExiting), b: wrapped}
		require.ErrorIs(t, v.VerifyBuilderNotExiting(st, exitOf(prefixed)), ErrBidBuilderExitedByParent)

		suffixed := append(bytes.Clone(builder.Pubkey), make([]byte, stateutil.XMSSPubkeyPrefixLength)...)
		v = &BidVerifier{results: newResults(RequireBidBuilderNotExiting), b: wrapped}
		require.NoError(t, v.VerifyBuilderNotExiting(st, exitOf(suffixed)))
	})
}

func TestEnvelopeVerifier_VerifyExecutionRequestsLimits_Izar(t *testing.T) {
	cfg := params.BeaconConfig()
	verify := func(t *testing.T, requests *enginev1.ExecutionRequestsIzar) error {
		wrapped, err := blocks.WrappedROSignedExecutionPayloadEnvelope(&ethpb.SignedExecutionPayloadEnvelopeIzar{
			Message:   izarEnvelope(1, requests),
			Signature: make([]byte, fieldparams.XMSSSignatureLength),
		})
		require.NoError(t, err)
		v := &EnvelopeVerifier{results: newResults(RequireExecutionRequestsLimitsValid), e: wrapped}
		return v.VerifyExecutionRequestsLimits()
	}

	deposits := func(n uint64) []*enginev1.BuilderDepositRequestIzar {
		out := make([]*enginev1.BuilderDepositRequestIzar, n)
		for i := range out {
			out[i] = &enginev1.BuilderDepositRequestIzar{}
		}
		return out
	}

	require.NoError(t, verify(t, &enginev1.ExecutionRequestsIzar{
		BuilderExits:    make([]*enginev1.BuilderExitRequest, cfg.MaxBuilderExitRequestsPerPayload),
		BuilderDeposits: deposits(cfg.MaxBuilderDepositRequestsPerPayload),
	}))
	require.ErrorContains(t, "too many builder exit requests", verify(t, &enginev1.ExecutionRequestsIzar{
		BuilderExits: make([]*enginev1.BuilderExitRequest, cfg.MaxBuilderExitRequestsPerPayload+1),
	}))
	require.ErrorContains(t, "too many builder deposit requests", verify(t, &enginev1.ExecutionRequestsIzar{
		BuilderDeposits: deposits(cfg.MaxBuilderDepositRequestsPerPayload + 1),
	}))
}
