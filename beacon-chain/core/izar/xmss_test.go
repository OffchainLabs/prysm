package izar_test

import (
	"bytes"
	"testing"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/izar"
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

const (
	testSlot     = primitives.Slot(9)
	testProposer = primitives.ValidatorIndex(1)
	testBuilder  = primitives.BuilderIndex(0)
)

func testState(t *testing.T, proposer, builder xmsstest.Key) state.BeaconState {
	validator := func(pubkey []byte) *ethpb.ValidatorIzar {
		return &ethpb.ValidatorIzar{
			Version:             []byte{stateutil.IzarValidatorVersion},
			PublicKey:           pubkey,
			VrfRoot:             make([]byte, fieldparams.VRFNodeLength),
			ExecutionAddress:    make([]byte, fieldparams.FeeRecipientLength),
			MaxEffectiveBalance: 32_000_000_000,
			EffectiveBalance:    32_000_000_000,
			ExitEpoch:           params.BeaconConfig().FarFutureEpoch,
			WithdrawableEpoch:   params.BeaconConfig().FarFutureEpoch,
		}
	}
	st, err := util.NewBeaconStateIzar(func(s *ethpb.BeaconStateIzar) error {
		s.Slot = testSlot
		s.GenesisValidatorsRoot = bytes.Repeat([]byte{0x77}, fieldparams.RootLength)
		s.Fork = &ethpb.Fork{
			PreviousVersion: params.BeaconConfig().HezeForkVersion,
			CurrentVersion:  params.BeaconConfig().IzarForkVersion,
		}
		s.Validators = []*ethpb.ValidatorIzar{
			validator(bytes.Repeat([]byte{0x01}, fieldparams.XMSSPubkeyLength)),
			validator(proposer.Pubkey),
		}
		s.Balances = []uint64{32_000_000_000, 32_000_000_000}
		s.InactivityScores = []uint64{0, 0}
		s.PreviousEpochParticipation = []byte{0, 0}
		s.CurrentEpochParticipation = []byte{0, 0}
		s.Builders = []*ethpb.BuilderIzar{{
			Pubkey:            builder.Pubkey,
			Version:           []byte{params.BeaconConfig().PayloadBuilderVersion},
			ExecutionAddress:  make([]byte, fieldparams.FeeRecipientLength),
			WithdrawableEpoch: params.BeaconConfig().FarFutureEpoch,
		}}
		s.LatestBlockHeader.ProposerIndex = testProposer
		return nil
	})
	require.NoError(t, err)
	return st
}

func testDomain(t *testing.T, st state.ReadOnlyBeaconState, domainType [4]byte) []byte {
	domain, err := signing.Domain(st.Fork(), slots.ToEpoch(testSlot), domainType, st.GenesisValidatorsRoot())
	require.NoError(t, err)
	return domain
}

func flipped(sig []byte) []byte {
	out := bytes.Clone(sig)
	out[len(out)-1] ^= 0x01
	return out
}

func TestVerifySigningRoot(t *testing.T) {
	key := xmsstest.NewKey(t, 1)
	objectRoot := [32]byte{0x42}
	domain := bytes.Repeat([]byte{0x05}, 32)
	signingRoot, err := signing.ComputeSigningRootForRoot(objectRoot, domain)
	require.NoError(t, err)
	sig := key.Sign(t, signingRoot)
	pubkey := stateutil.PadXMSSPubkey(key.Pubkey)

	require.NoError(t, izar.VerifySigningRoot(pubkey, objectRoot, domain, sig))
	require.ErrorIs(t, izar.VerifySigningRoot(pubkey, [32]byte{0x43}, domain, sig), xmss.ErrInvalidSignature)
	require.ErrorIs(t, izar.VerifySigningRoot(pubkey, objectRoot, bytes.Repeat([]byte{0x06}, 32), sig), xmss.ErrInvalidSignature)
}

func TestVerifyBlockSignature(t *testing.T) {
	proposer, builder := xmsstest.NewKey(t, 1), xmsstest.NewKey(t, 2)
	st := testState(t, proposer, builder)

	signed, err := blocks.NewSignedBeaconBlock(util.HydrateSignedBeaconBlockIzar(&ethpb.SignedBeaconBlockIzar{
		Block: &ethpb.BeaconBlockIzar{Slot: testSlot, ProposerIndex: testProposer},
	}))
	require.NoError(t, err)
	require.ErrorIs(t, izar.VerifyBlockSignature(st, signed), xmss.ErrInvalidSignature)

	signingRoot, err := signing.ComputeSigningRoot(signed.Block(), testDomain(t, st, params.BeaconConfig().DomainBeaconProposer))
	require.NoError(t, err)
	sig := proposer.Sign(t, signingRoot)
	signed.SetSignature(sig)
	require.NoError(t, izar.VerifyBlockSignature(st, signed))

	t.Run("signed by another key", func(t *testing.T) {
		signed.SetSignature(builder.Sign(t, signingRoot))
		require.ErrorIs(t, izar.VerifyBlockSignature(st, signed), xmss.ErrInvalidSignature)
	})

	t.Run("signed with another domain", func(t *testing.T) {
		other, err := signing.ComputeSigningRoot(signed.Block(), testDomain(t, st, params.BeaconConfig().DomainBeaconBuilder))
		require.NoError(t, err)
		signed.SetSignature(proposer.Sign(t, other))
		require.ErrorIs(t, izar.VerifyBlockSignature(st, signed), xmss.ErrInvalidSignature)
	})
}

func TestVerifyBlockHeaderSignature(t *testing.T) {
	proposer, builder := xmsstest.NewKey(t, 1), xmsstest.NewKey(t, 2)
	st := testState(t, proposer, builder)

	// The state sits before the fork epoch and the header after it, so only the header's epoch gives the signed domain.
	require.NoError(t, st.SetFork(&ethpb.Fork{
		PreviousVersion: params.BeaconConfig().HezeForkVersion,
		CurrentVersion:  params.BeaconConfig().IzarForkVersion,
		Epoch:           1,
	}))
	headerSlot := testSlot + 2*params.BeaconConfig().SlotsPerEpoch
	header := &ethpb.BeaconBlockHeader{
		Slot:          headerSlot,
		ProposerIndex: testProposer,
		ParentRoot:    make([]byte, fieldparams.RootLength),
		StateRoot:     make([]byte, fieldparams.RootLength),
		BodyRoot:      make([]byte, fieldparams.RootLength),
	}
	domain, err := signing.Domain(st.Fork(), slots.ToEpoch(headerSlot), params.BeaconConfig().DomainBeaconProposer, st.GenesisValidatorsRoot())
	require.NoError(t, err)
	signingRoot, err := signing.ComputeSigningRoot(header, domain)
	require.NoError(t, err)
	sig := proposer.Sign(t, signingRoot)

	require.NoError(t, izar.VerifyBlockHeaderSignature(st, &ethpb.SignedBeaconBlockHeaderIzar{Header: header, Signature: sig}))
	require.ErrorIs(t, izar.VerifyBlockHeaderSignature(st, &ethpb.SignedBeaconBlockHeaderIzar{Header: header, Signature: flipped(sig)}), xmss.ErrInvalidSignature)

	header.ProposerIndex = 0
	require.ErrorIs(t, izar.VerifyBlockHeaderSignature(st, &ethpb.SignedBeaconBlockHeaderIzar{Header: header, Signature: sig}), xmss.ErrInvalidSignature)
}

func TestVerifyExecutionPayloadBidSignature(t *testing.T) {
	proposer, builder := xmsstest.NewKey(t, 1), xmsstest.NewKey(t, 2)
	st := testState(t, proposer, builder)

	bid := util.HydrateExecutionPayloadBid(&ethpb.ExecutionPayloadBid{Slot: testSlot, BuilderIndex: testBuilder, Value: 5})
	signingRoot, err := signing.ComputeSigningRoot(bid, testDomain(t, st, params.BeaconConfig().DomainBeaconBuilder))
	require.NoError(t, err)

	signedBid, err := blocks.WrappedROSignedExecutionPayloadBidIzar(&ethpb.SignedExecutionPayloadBidIzar{Message: bid, Signature: builder.Sign(t, signingRoot)})
	require.NoError(t, err)
	require.NoError(t, izar.VerifyExecutionPayloadBidSignature(st, signedBid))

	t.Run("signed by the proposer", func(t *testing.T) {
		signedBid, err := blocks.WrappedROSignedExecutionPayloadBidIzar(&ethpb.SignedExecutionPayloadBidIzar{Message: bid, Signature: proposer.Sign(t, signingRoot)})
		require.NoError(t, err)
		require.ErrorIs(t, izar.VerifyExecutionPayloadBidSignature(st, signedBid), xmss.ErrInvalidSignature)
	})

	t.Run("unknown builder", func(t *testing.T) {
		unknown := util.HydrateExecutionPayloadBid(&ethpb.ExecutionPayloadBid{Slot: testSlot, BuilderIndex: testBuilder + 1})
		signedBid, err := blocks.WrappedROSignedExecutionPayloadBidIzar(&ethpb.SignedExecutionPayloadBidIzar{Message: unknown, Signature: builder.Sign(t, signingRoot)})
		require.NoError(t, err)
		require.ErrorContains(t, "failed to get builder pubkey", izar.VerifyExecutionPayloadBidSignature(st, signedBid))
	})
}

func TestVerifyExecutionPayloadEnvelopeSignature(t *testing.T) {
	proposer, builder := xmsstest.NewKey(t, 1), xmsstest.NewKey(t, 2)
	st := testState(t, proposer, builder)
	domain := testDomain(t, st, params.BeaconConfig().DomainBeaconBuilder)

	envelope := func(builderIndex primitives.BuilderIndex) *ethpb.ExecutionPayloadEnvelopeIzar {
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
				SlotNumber:    testSlot,
			},
			ExecutionRequests:     &enginev1.ExecutionRequestsIzar{},
			BuilderIndex:          builderIndex,
			BeaconBlockRoot:       make([]byte, fieldparams.RootLength),
			ParentBeaconBlockRoot: make([]byte, fieldparams.RootLength),
		}
	}
	verify := func(t *testing.T, message *ethpb.ExecutionPayloadEnvelopeIzar, key xmsstest.Key) error {
		signingRoot, err := signing.ComputeSigningRoot(message, domain)
		require.NoError(t, err)
		signed, err := blocks.WrappedROSignedExecutionPayloadEnvelope(&ethpb.SignedExecutionPayloadEnvelopeIzar{Message: message, Signature: key.Sign(t, signingRoot)})
		require.NoError(t, err)
		return izar.VerifyExecutionPayloadEnvelopeSignature(st, signed)
	}

	t.Run("builder", func(t *testing.T) {
		require.NoError(t, verify(t, envelope(testBuilder), builder))
		require.ErrorIs(t, verify(t, envelope(testBuilder), proposer), xmss.ErrInvalidSignature)
	})

	t.Run("self build is signed by the proposer of the latest block header", func(t *testing.T) {
		selfBuild := params.BeaconConfig().BuilderIndexSelfBuild
		require.NoError(t, verify(t, envelope(selfBuild), proposer))
		require.ErrorIs(t, verify(t, envelope(selfBuild), builder), xmss.ErrInvalidSignature)
	})

	t.Run("unknown builder", func(t *testing.T) {
		require.ErrorContains(t, "failed to get builder pubkey", verify(t, envelope(testBuilder+1), builder))
	})
}

func TestVerifyPayloadAttestationMessageSignature(t *testing.T) {
	attester, other := xmsstest.NewKey(t, 1), xmsstest.NewKey(t, 2)
	st := testState(t, attester, other)

	message := func(t *testing.T, st state.ReadOnlyBeaconState, index primitives.ValidatorIndex, slot primitives.Slot, domainType [4]byte, key xmsstest.Key) payloadattestation.ROMessage {
		data := &ethpb.PayloadAttestationData{BeaconBlockRoot: bytes.Repeat([]byte{0x33}, fieldparams.RootLength), Slot: slot, PayloadPresent: true}
		domain, err := signing.Domain(st.Fork(), slots.ToEpoch(slot), domainType, st.GenesisValidatorsRoot())
		require.NoError(t, err)
		signingRoot, err := signing.ComputeSigningRoot(data, domain)
		require.NoError(t, err)
		msg, err := payloadattestation.NewReadOnlyIzar(&ethpb.PayloadAttestationMessageIzar{ValidatorIndex: index, Data: data, Signature: key.Sign(t, signingRoot)})
		require.NoError(t, err)
		return msg
	}
	ptcDomain := params.BeaconConfig().DomainPTCAttester

	t.Run("signed by the payload attester", func(t *testing.T) {
		require.NoError(t, izar.VerifyPayloadAttestationMessageSignature(st, message(t, st, testProposer, testSlot, ptcDomain, attester)))
	})

	t.Run("signed by another key", func(t *testing.T) {
		err := izar.VerifyPayloadAttestationMessageSignature(st, message(t, st, testProposer, testSlot, ptcDomain, other))
		require.ErrorIs(t, err, xmss.ErrInvalidSignature)
	})

	t.Run("signed over another domain", func(t *testing.T) {
		err := izar.VerifyPayloadAttestationMessageSignature(st, message(t, st, testProposer, testSlot, params.BeaconConfig().DomainBeaconAttester, attester))
		require.ErrorIs(t, err, xmss.ErrInvalidSignature)
	})

	t.Run("unknown validator", func(t *testing.T) {
		err := izar.VerifyPayloadAttestationMessageSignature(st, message(t, st, 2, testSlot, ptcDomain, attester))
		require.ErrorContains(t, "payload attester 2 is not a validator", err)
	})

	t.Run("the domain is the one of the epoch of the message slot", func(t *testing.T) {
		upgrading := st.Copy()
		require.NoError(t, upgrading.SetFork(&ethpb.Fork{
			PreviousVersion: params.BeaconConfig().HezeForkVersion,
			CurrentVersion:  params.BeaconConfig().IzarForkVersion,
			Epoch:           1,
		}))
		require.Equal(t, primitives.Epoch(0), slots.ToEpoch(upgrading.Slot()))
		msg := message(t, upgrading, testProposer, params.BeaconConfig().SlotsPerEpoch, ptcDomain, attester)
		require.NoError(t, izar.VerifyPayloadAttestationMessageSignature(upgrading, msg))
	})
}
