package verification

import (
	"bytes"
	"math"
	"testing"
	"time"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/signing"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/startup"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/blocks"
	"github.com/OffchainLabs/prysm/v7/consensus-types/interfaces"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/crypto/bls"
	enginev1 "github.com/OffchainLabs/prysm/v7/proto/engine/v1"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"github.com/OffchainLabs/prysm/v7/testing/util"
	"github.com/OffchainLabs/prysm/v7/time/slots"
)

func TestBidVerifier_VerifyCurrentOrNextSlot(t *testing.T) {
	currentSlot := primitives.Slot(10)
	clock := testClockAtSlot(t, currentSlot)

	currentBid := testSignedExecutionPayloadBid(t, currentSlot)
	currentWrapped, err := blocks.WrappedROSignedExecutionPayloadBid(currentBid)
	require.NoError(t, err)
	verifier := &BidVerifier{
		sharedResources: &sharedResources{clock: clock},
		results:         newResults(RequireBidCurrentOrNextSlot),
		b:               currentWrapped,
	}
	require.NoError(t, verifier.VerifyCurrentOrNextSlot())

	nextBid := testSignedExecutionPayloadBid(t, currentSlot+1)
	nextWrapped, err := blocks.WrappedROSignedExecutionPayloadBid(nextBid)
	require.NoError(t, err)
	verifier = &BidVerifier{
		sharedResources: &sharedResources{clock: clock},
		results:         newResults(RequireBidCurrentOrNextSlot),
		b:               nextWrapped,
	}
	require.NoError(t, verifier.VerifyCurrentOrNextSlot())

	futureBid := testSignedExecutionPayloadBid(t, currentSlot+2)
	futureWrapped, err := blocks.WrappedROSignedExecutionPayloadBid(futureBid)
	require.NoError(t, err)
	verifier = &BidVerifier{
		sharedResources: &sharedResources{clock: clock},
		results:         newResults(RequireBidCurrentOrNextSlot),
		b:               futureWrapped,
	}
	require.ErrorIs(t, verifier.VerifyCurrentOrNextSlot(), ErrBidSlotNotCurrentOrNext)

	previousBid := testSignedExecutionPayloadBid(t, currentSlot-1)
	previousWrapped, err := blocks.WrappedROSignedExecutionPayloadBid(previousBid)
	require.NoError(t, err)
	verifier = &BidVerifier{
		sharedResources: &sharedResources{clock: clock},
		results:         newResults(RequireBidCurrentOrNextSlot),
		b:               previousWrapped,
	}
	require.ErrorIs(t, verifier.VerifyCurrentOrNextSlot(), ErrBidSlotNotCurrentOrNext)

	// The previous slot is still accepted within MAXIMUM_GOSSIP_CLOCK_DISPARITY of its end.
	genesis := time.Unix(1_700_000_000, 0)
	boundary, err := slots.StartTime(genesis, currentSlot)
	require.NoError(t, err)
	now := boundary.Add(params.BeaconConfig().MaximumGossipClockDisparityDuration() / 2)
	verifier = &BidVerifier{
		sharedResources: &sharedResources{clock: startup.NewClock(genesis, [32]byte{}, startup.WithNower(func() time.Time { return now }))},
		results:         newResults(RequireBidCurrentOrNextSlot),
		b:               previousWrapped,
	}
	require.NoError(t, verifier.VerifyCurrentOrNextSlot())
}

func TestBidVerifier_VerifyAfterPayloadAttestationDue(t *testing.T) {
	genesis := time.Unix(1_700_000_000, 0)
	bidSlot := primitives.Slot(11)
	previousSlotStart, err := slots.StartTime(genesis, bidSlot-1)
	require.NoError(t, err)
	cfg := params.BeaconConfig()
	due := previousSlotStart.Add(cfg.SlotComponentDuration(cfg.PayloadAttestationDueBPS))

	verifierAt := func(t *testing.T, slot primitives.Slot, now time.Time) *BidVerifier {
		wrapped, err := blocks.WrappedROSignedExecutionPayloadBid(testSignedExecutionPayloadBid(t, slot))
		require.NoError(t, err)
		return &BidVerifier{
			sharedResources: &sharedResources{clock: startup.NewClock(genesis, [32]byte{}, startup.WithNower(func() time.Time { return now }))},
			results:         newResults(RequireBidAfterPayloadAttestationDue),
			b:               wrapped,
		}
	}

	require.ErrorIs(t, verifierAt(t, bidSlot, previousSlotStart).VerifyAfterPayloadAttestationDue(), ErrBidBeforePayloadAttestationDue)
	require.ErrorIs(t, verifierAt(t, bidSlot, due.Add(-time.Millisecond)).VerifyAfterPayloadAttestationDue(), ErrBidBeforePayloadAttestationDue)
	require.NoError(t, verifierAt(t, bidSlot, due).VerifyAfterPayloadAttestationDue())
	require.NoError(t, verifierAt(t, bidSlot, due.Add(time.Second)).VerifyAfterPayloadAttestationDue())
	require.ErrorIs(t, verifierAt(t, 0, genesis).VerifyAfterPayloadAttestationDue(), ErrBidBeforePayloadAttestationDue)
	require.NotNil(t, verifierAt(t, 1<<63, due).VerifyAfterPayloadAttestationDue())
	require.NotNil(t, verifierAt(t, math.MaxUint64, due).VerifyAfterPayloadAttestationDue())
}

func TestBidVerifier_VerifyBuilderActive(t *testing.T) {
	signed := testSignedExecutionPayloadBid(t, 1)
	wrapped, err := blocks.WrappedROSignedExecutionPayloadBid(signed)
	require.NoError(t, err)

	activeState := newBidState(t, 1, func(s *ethpb.BeaconStateGloas) {
		s.Builders = []*ethpb.Builder{{
			Balance:           primitives.Gwei(params.BeaconConfig().MinDepositAmount + 100),
			DepositEpoch:      0,
			WithdrawableEpoch: params.BeaconConfig().FarFutureEpoch,
		}}
		s.FinalizedCheckpoint = &ethpb.Checkpoint{Epoch: 1}
	})
	verifier := &BidVerifier{results: newResults(RequireBidBuilderActive), b: wrapped}
	require.NoError(t, verifier.VerifyBuilderActive(activeState))

	inactiveState := newBidState(t, 1, func(s *ethpb.BeaconStateGloas) {
		s.Builders = []*ethpb.Builder{{
			Balance:           primitives.Gwei(params.BeaconConfig().MinDepositAmount + 100),
			DepositEpoch:      0,
			WithdrawableEpoch: 2,
		}}
		s.FinalizedCheckpoint = &ethpb.Checkpoint{Epoch: 3}
	})
	verifier = &BidVerifier{results: newResults(RequireBidBuilderActive), b: wrapped}
	require.ErrorIs(t, verifier.VerifyBuilderActive(inactiveState), ErrBidBuilderNotActive)
}

func TestBidVerifier_VerifyExecutionPaymentZero(t *testing.T) {
	signed := testSignedExecutionPayloadBid(t, 1)
	wrapped, err := blocks.WrappedROSignedExecutionPayloadBid(signed)
	require.NoError(t, err)

	verifier := &BidVerifier{results: newResults(RequireBidExecutionPaymentZero), b: wrapped}
	require.NoError(t, verifier.VerifyExecutionPaymentZero())

	signed.Message.ExecutionPayment = 100
	wrapped, err = blocks.WrappedROSignedExecutionPayloadBid(signed)
	require.NoError(t, err)
	verifier = &BidVerifier{results: newResults(RequireBidExecutionPaymentZero), b: wrapped}
	require.ErrorIs(t, verifier.VerifyExecutionPaymentZero(), ErrBidExecutionPaymentNonZero)
}

func TestBidVerifier_VerifyFeeRecipientMatches(t *testing.T) {
	signed := testSignedExecutionPayloadBid(t, 1)
	wrapped, err := blocks.WrappedROSignedExecutionPayloadBid(signed)
	require.NoError(t, err)

	verifier := &BidVerifier{results: newResults(RequireBidFeeRecipientMatches), b: wrapped}
	require.NoError(t, verifier.VerifyFeeRecipientMatches(signed.Message.FeeRecipient))

	verifier = &BidVerifier{results: newResults(RequireBidFeeRecipientMatches), b: wrapped}
	require.ErrorIs(t, verifier.VerifyFeeRecipientMatches(bytes.Repeat([]byte{0xff}, 20)), ErrBidFeeRecipientMismatch)
}

func TestBidVerifier_VerifyGasLimitTargetCompatible(t *testing.T) {
	signed := testSignedExecutionPayloadBid(t, 1)
	wrapped, err := blocks.WrappedROSignedExecutionPayloadBid(signed)
	require.NoError(t, err)

	// bid.gas_limit is 1 (from testSignedExecutionPayloadBid). With parent=1 the
	// elasticity rule allows only gas_limit=1, so compatible target is 1.
	parentGasLimit := signed.Message.GasLimit

	verifier := &BidVerifier{results: newResults(RequireBidGasLimitCompatible), b: wrapped}
	require.NoError(t, verifier.VerifyGasLimitTargetCompatible(parentGasLimit, signed.Message.GasLimit))

	verifier = &BidVerifier{results: newResults(RequireBidGasLimitCompatible), b: wrapped}
	require.ErrorIs(t, verifier.VerifyGasLimitTargetCompatible(parentGasLimit, signed.Message.GasLimit+1), ErrBidGasLimitIncompatible)
}

func TestBidVerifier_VerifyParentBlockRootSeen(t *testing.T) {
	signed := testSignedExecutionPayloadBid(t, 1)
	wrapped, err := blocks.WrappedROSignedExecutionPayloadBid(signed)
	require.NoError(t, err)

	verifier := &BidVerifier{results: newResults(RequireBidParentBlockRootSeen), b: wrapped}
	require.NoError(t, verifier.VerifyParentBlockRootSeen(func(root [32]byte) bool {
		return root == [32]byte(signed.Message.ParentBlockRoot)
	}))

	verifier = &BidVerifier{results: newResults(RequireBidParentBlockRootSeen), b: wrapped}
	require.ErrorIs(t, verifier.VerifyParentBlockRootSeen(func([32]byte) bool { return false }), ErrBidParentBlockRootNotSeen)
}

func TestBidVerifier_VerifyBidCompatibleWithHead(t *testing.T) {
	signed := testSignedExecutionPayloadBid(t, 1)
	wrapped, err := blocks.WrappedROSignedExecutionPayloadBid(signed)
	require.NoError(t, err)

	verifier := &BidVerifier{results: newResults(RequireBidCompatibleWithHead), b: wrapped}
	require.NoError(t, verifier.VerifyBidCompatibleWithHead(func(bid interfaces.ROExecutionPayloadBid) bool {
		return bid.ParentBlockRoot() == [32]byte(signed.Message.ParentBlockRoot)
	}))

	verifier = &BidVerifier{results: newResults(RequireBidCompatibleWithHead), b: wrapped}
	require.ErrorIs(t, verifier.VerifyBidCompatibleWithHead(func(interfaces.ROExecutionPayloadBid) bool { return false }), ErrBidNotCompatibleWithHead)

	verifier = &BidVerifier{results: newResults(RequireBidCompatibleWithHead), b: wrapped}
	require.ErrorIs(t, verifier.VerifyBidCompatibleWithHead(nil), ErrBidNotCompatibleWithHead)
}

func TestBidVerifier_VerifyBidSlotMatches(t *testing.T) {
	signed := testSignedExecutionPayloadBid(t, 10)
	wrapped, err := blocks.WrappedROSignedExecutionPayloadBid(signed)
	require.NoError(t, err)

	verifier := &BidVerifier{results: newResults(RequireBidSlotMatches), b: wrapped}
	require.NoError(t, verifier.VerifyBidSlotMatches(10))

	verifier = &BidVerifier{results: newResults(RequireBidSlotMatches), b: wrapped}
	require.ErrorIs(t, verifier.VerifyBidSlotMatches(9), ErrBidSlotMismatch)

	verifier = &BidVerifier{results: newResults(RequireBidSlotMatches), b: wrapped}
	require.ErrorIs(t, verifier.VerifyBidSlotMatches(11), ErrBidSlotMismatch)
}

func TestBidVerifier_VerifyBidSlotHigherThanParent(t *testing.T) {
	signed := testSignedExecutionPayloadBid(t, 10)
	wrapped, err := blocks.WrappedROSignedExecutionPayloadBid(signed)
	require.NoError(t, err)

	verifier := &BidVerifier{results: newResults(RequireBidSlotHigherThanParent), b: wrapped}
	require.NoError(t, verifier.VerifyBidSlotHigherThanParent(9))

	verifier = &BidVerifier{results: newResults(RequireBidSlotHigherThanParent), b: wrapped}
	require.ErrorIs(t, verifier.VerifyBidSlotHigherThanParent(10), ErrBidSlotNotHigherThanParent)

	verifier = &BidVerifier{results: newResults(RequireBidSlotHigherThanParent), b: wrapped}
	require.ErrorIs(t, verifier.VerifyBidSlotHigherThanParent(11), ErrBidSlotNotHigherThanParent)
}

func TestBidVerifier_VerifyParentBlockHash(t *testing.T) {
	signed := testSignedExecutionPayloadBid(t, 1)
	wrapped, err := blocks.WrappedROSignedExecutionPayloadBid(signed)
	require.NoError(t, err)

	wantHash := [32]byte(signed.Message.ParentBlockHash)
	wantRoot := [32]byte(signed.Message.ParentBlockRoot)
	verifier := &BidVerifier{results: newResults(RequireBidParentBlockHashValid), b: wrapped}
	require.NoError(t, verifier.VerifyParentBlockHash(func(root, hash [32]byte) bool {
		return root == wantRoot && hash == wantHash
	}))

	verifier = &BidVerifier{results: newResults(RequireBidParentBlockHashValid), b: wrapped}
	require.ErrorIs(t, verifier.VerifyParentBlockHash(func([32]byte, [32]byte) bool {
		return false
	}), ErrBidParentBlockHashMismatch)
}

func TestBidVerifier_VerifyBuilderCanCoverBid(t *testing.T) {
	signed := testSignedExecutionPayloadBid(t, 1)
	wrapped, err := blocks.WrappedROSignedExecutionPayloadBid(signed)
	require.NoError(t, err)

	coverState := newBidState(t, 1, func(s *ethpb.BeaconStateGloas) {
		s.Builders = []*ethpb.Builder{{
			Balance:           primitives.Gwei(params.BeaconConfig().MinDepositAmount + uint64(signed.Message.Value) + 100),
			DepositEpoch:      0,
			WithdrawableEpoch: params.BeaconConfig().FarFutureEpoch,
		}}
		s.FinalizedCheckpoint = &ethpb.Checkpoint{Epoch: 1}
	})
	verifier := &BidVerifier{results: newResults(RequireBidBuilderCanCover), b: wrapped}
	require.NoError(t, verifier.VerifyBuilderCanCoverBid(coverState))

	insufficientState := newBidState(t, 1, func(s *ethpb.BeaconStateGloas) {
		s.Builders = []*ethpb.Builder{{
			Balance:           primitives.Gwei(params.BeaconConfig().MinDepositAmount + uint64(signed.Message.Value) - 1),
			DepositEpoch:      0,
			WithdrawableEpoch: params.BeaconConfig().FarFutureEpoch,
		}}
		s.FinalizedCheckpoint = &ethpb.Checkpoint{Epoch: 1}
	})
	verifier = &BidVerifier{results: newResults(RequireBidBuilderCanCover), b: wrapped}
	require.ErrorIs(t, verifier.VerifyBuilderCanCoverBid(insufficientState), ErrBidBuilderCannotCover)
}

func TestBidVerifier_VerifyBuilderNotExiting(t *testing.T) {
	signed := testSignedExecutionPayloadBid(t, 1)
	wrapped, err := blocks.WrappedROSignedExecutionPayloadBid(signed)
	require.NoError(t, err)

	builderPubkey := bytes.Repeat([]byte{0x07}, 48)
	builderAddress := bytes.Repeat([]byte{0x08}, 20)
	newState := func(latestBlockHash []byte) state.BeaconState {
		return newBidState(t, 1, func(s *ethpb.BeaconStateGloas) {
			s.Builders = []*ethpb.Builder{{
				Pubkey:            builderPubkey,
				ExecutionAddress:  builderAddress,
				WithdrawableEpoch: params.BeaconConfig().FarFutureEpoch,
			}}
			s.LatestExecutionPayloadBid.BlockHash = latestBlockHash
		})
	}
	matchingExit := func([32]byte) ([]*enginev1.BuilderExitRequest, error) {
		return []*enginev1.BuilderExitRequest{{Pubkey: builderPubkey, SourceAddress: builderAddress}}, nil
	}

	// The bid builds on the parent's revealed payload and the parent exits the builder.
	verifier := &BidVerifier{results: newResults(RequireBidBuilderNotExiting), b: wrapped}
	require.ErrorIs(t, verifier.VerifyBuilderNotExiting(newState(signed.Message.ParentBlockHash), matchingExit), ErrBidBuilderExitedByParent)

	// The exit is for a different source address.
	verifier = &BidVerifier{results: newResults(RequireBidBuilderNotExiting), b: wrapped}
	require.NoError(t, verifier.VerifyBuilderNotExiting(newState(signed.Message.ParentBlockHash), func([32]byte) ([]*enginev1.BuilderExitRequest, error) {
		return []*enginev1.BuilderExitRequest{{Pubkey: builderPubkey, SourceAddress: bytes.Repeat([]byte{0x09}, 20)}}, nil
	}))

	// The bid builds on the parent's empty payload, so the exits are never consulted.
	verifier = &BidVerifier{results: newResults(RequireBidBuilderNotExiting), b: wrapped}
	require.NoError(t, verifier.VerifyBuilderNotExiting(newState(bytes.Repeat([]byte{0x0a}, 32)), func([32]byte) ([]*enginev1.BuilderExitRequest, error) {
		t.Fatal("exits should not be fetched for an empty parent payload")
		return nil, nil
	}))
}

func TestBidVerifier_VerifySignature(t *testing.T) {
	sk, err := bls.RandKey()
	require.NoError(t, err)
	builderPubkey := sk.PublicKey().Marshal()
	signed := testSignedExecutionPayloadBid(t, 4)
	signed.Message.BuilderIndex = 0
	st := newBidState(t, 4, func(s *ethpb.BeaconStateGloas) {
		s.Builders = []*ethpb.Builder{{
			Pubkey:            builderPubkey,
			Balance:           primitives.Gwei(params.BeaconConfig().MinDepositAmount + 100),
			DepositEpoch:      0,
			WithdrawableEpoch: params.BeaconConfig().FarFutureEpoch,
		}}
		s.FinalizedCheckpoint = &ethpb.Checkpoint{Epoch: 1}
	})

	sig := signBidForState(t, sk, signed.Message, st)
	signed.Signature = sig[:]
	wrapped, err := blocks.WrappedROSignedExecutionPayloadBid(signed)
	require.NoError(t, err)

	verifier := &BidVerifier{results: newResults(RequireBidSignatureValid), b: wrapped}
	require.NoError(t, verifier.VerifySignature(st))

	badKey, err := bls.RandKey()
	require.NoError(t, err)
	badSig := signBidForState(t, badKey, signed.Message, st)
	signed.Signature = badSig[:]
	wrapped, err = blocks.WrappedROSignedExecutionPayloadBid(signed)
	require.NoError(t, err)
	verifier = &BidVerifier{results: newResults(RequireBidSignatureValid), b: wrapped}
	require.ErrorIs(t, verifier.VerifySignature(st), signing.ErrSigFailedToVerify)
}

func TestBidVerifier_VerifyBuilderVersion(t *testing.T) {
	signed := testSignedExecutionPayloadBid(t, 1)
	wrapped, err := blocks.WrappedROSignedExecutionPayloadBid(signed)
	require.NoError(t, err)

	payloadBuilder := newBidState(t, 1, func(s *ethpb.BeaconStateGloas) {
		s.Builders = []*ethpb.Builder{{Version: []byte{0}, WithdrawableEpoch: params.BeaconConfig().FarFutureEpoch}}
	})
	verifier := &BidVerifier{results: newResults(RequireBidBuilderVersionValid), b: wrapped}
	require.NoError(t, verifier.VerifyBuilderVersion(payloadBuilder))

	nonPayloadBuilder := newBidState(t, 1, func(s *ethpb.BeaconStateGloas) {
		s.Builders = []*ethpb.Builder{{Version: []byte{params.BeaconConfig().BuilderWithdrawalPrefixByte}, WithdrawableEpoch: params.BeaconConfig().FarFutureEpoch}}
	})
	verifier = &BidVerifier{results: newResults(RequireBidBuilderVersionValid), b: wrapped}
	require.ErrorIs(t, verifier.VerifyBuilderVersion(nonPayloadBuilder), ErrBidBuilderVersionInvalid)
}

func TestBidVerifier_VerifyBlobKzgCommitmentsLimit(t *testing.T) {
	maxBlobs := params.BeaconConfig().MaxBlobsPerBlockAtEpoch(slots.ToEpoch(1))
	commitments := func(n int) [][]byte {
		c := make([][]byte, n)
		for i := range c {
			c[i] = bytes.Repeat([]byte{0x01}, 48)
		}
		return c
	}

	atLimit := testSignedExecutionPayloadBid(t, 1)
	atLimit.Message.BlobKzgCommitments = commitments(maxBlobs)
	wrapped, err := blocks.WrappedROSignedExecutionPayloadBid(atLimit)
	require.NoError(t, err)
	verifier := &BidVerifier{results: newResults(RequireBidBlobKzgCommitmentsLimit), b: wrapped}
	require.NoError(t, verifier.VerifyBlobKzgCommitmentsLimit())

	overLimit := testSignedExecutionPayloadBid(t, 1)
	overLimit.Message.BlobKzgCommitments = commitments(maxBlobs + 1)
	wrapped, err = blocks.WrappedROSignedExecutionPayloadBid(overLimit)
	require.NoError(t, err)
	verifier = &BidVerifier{results: newResults(RequireBidBlobKzgCommitmentsLimit), b: wrapped}
	require.ErrorIs(t, verifier.VerifyBlobKzgCommitmentsLimit(), ErrBidTooManyBlobKzgCommitments)
}

func TestBidVerifier_VerifyPrevRandao(t *testing.T) {
	signed := testSignedExecutionPayloadBid(t, 1)
	wrapped, err := blocks.WrappedROSignedExecutionPayloadBid(signed)
	require.NoError(t, err)

	matching := newBidState(t, 1, func(s *ethpb.BeaconStateGloas) {
		s.RandaoMixes[0] = bytes.Repeat([]byte{0x04}, 32)
	})
	verifier := &BidVerifier{results: newResults(RequireBidPrevRandaoValid), b: wrapped}
	require.NoError(t, verifier.VerifyPrevRandao(matching))

	mismatching := newBidState(t, 1, func(s *ethpb.BeaconStateGloas) {
		s.RandaoMixes[0] = bytes.Repeat([]byte{0x09}, 32)
	})
	verifier = &BidVerifier{results: newResults(RequireBidPrevRandaoValid), b: wrapped}
	require.ErrorIs(t, verifier.VerifyPrevRandao(mismatching), ErrBidPrevRandaoMismatch)
}

func testSignedExecutionPayloadBid(t *testing.T, slot primitives.Slot) *ethpb.SignedExecutionPayloadBid {
	t.Helper()

	return &ethpb.SignedExecutionPayloadBid{
		Message: &ethpb.ExecutionPayloadBid{
			Slot:                  slot,
			BuilderIndex:          0,
			ParentBlockHash:       bytes.Repeat([]byte{0x01}, 32),
			ParentBlockRoot:       bytes.Repeat([]byte{0x02}, 32),
			BlockHash:             bytes.Repeat([]byte{0x03}, 32),
			PrevRandao:            bytes.Repeat([]byte{0x04}, 32),
			FeeRecipient:          bytes.Repeat([]byte{0x05}, 20),
			GasLimit:              30_000_000,
			Value:                 100,
			ExecutionPayment:      0,
			ExecutionRequestsRoot: make([]byte, 32),
		},
		Signature: bytes.Repeat([]byte{0x06}, 96),
	}
}

func newBidState(t *testing.T, slot primitives.Slot, mutate func(*ethpb.BeaconStateGloas)) state.BeaconState {
	t.Helper()

	genesisRoot := bytes.Repeat([]byte{0x11}, 32)
	st, err := util.NewBeaconStateGloas(func(s *ethpb.BeaconStateGloas) error {
		s.Slot = slot
		s.GenesisValidatorsRoot = genesisRoot
		if mutate != nil {
			mutate(s)
		}
		return nil
	})
	require.NoError(t, err)
	return st
}

func signBidForState(t *testing.T, sk bls.SecretKey, bid *ethpb.ExecutionPayloadBid, st state.ReadOnlyBeaconState) [96]byte {
	t.Helper()

	epoch := slots.ToEpoch(bid.Slot)
	domain, err := signing.Domain(st.Fork(), epoch, params.BeaconConfig().DomainBeaconBuilder, st.GenesisValidatorsRoot())
	require.NoError(t, err)
	root, err := signing.ComputeSigningRoot(bid, domain)
	require.NoError(t, err)
	return [96]byte(sk.Sign(root[:]).Marshal())
}

func testClockAtSlot(t *testing.T, slot primitives.Slot) *startup.Clock {
	t.Helper()

	secondsPerSlot := time.Duration(params.BeaconConfig().SecondsPerSlot) * time.Second
	genesis := time.Now().Add(-time.Duration(slot)*secondsPerSlot - secondsPerSlot/2)
	return startup.NewClock(genesis, [32]byte{})
}
