package sync

import (
	"bytes"
	"context"
	"fmt"
	"reflect"
	"testing"
	"time"

	mock "github.com/OffchainLabs/prysm/v7/beacon-chain/blockchain/testing"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/cache"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/feed"
	opfeed "github.com/OffchainLabs/prysm/v7/beacon-chain/core/feed/operation"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/transition"
	dbtest "github.com/OffchainLabs/prysm/v7/beacon-chain/db/testing"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/p2p"
	p2ptest "github.com/OffchainLabs/prysm/v7/beacon-chain/p2p/testing"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/startup"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	mockSync "github.com/OffchainLabs/prysm/v7/beacon-chain/sync/initial-sync/testing"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/verification"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/blocks"
	"github.com/OffchainLabs/prysm/v7/consensus-types/interfaces"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/encoding/bytesutil"
	enginev1 "github.com/OffchainLabs/prysm/v7/proto/engine/v1"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"github.com/OffchainLabs/prysm/v7/testing/util"
	"github.com/OffchainLabs/prysm/v7/time/slots"
	pubsub "github.com/libp2p/go-libp2p-pubsub"
	pb "github.com/libp2p/go-libp2p-pubsub/pb"
	"github.com/pkg/errors"
	"google.golang.org/protobuf/proto"
)

func TestValidateExecutionPayloadBidGossip_InvalidTopic(t *testing.T) {
	ctx := context.Background()
	p := p2ptest.NewTestP2P(t)
	s := &Service{cfg: &config{p2p: p, initialSync: &mockSync.Sync{}}}

	result, err := s.validateExecutionPayloadBidGossip(ctx, "", &pubsub.Message{Message: &pb.Message{}})
	require.ErrorIs(t, p2p.ErrInvalidTopic, err)
	require.Equal(t, pubsub.ValidationReject, result)
}

func TestValidateExecutionPayloadBidGossip_BlockHashEqualsParent(t *testing.T) {
	ctx := context.Background()
	s, _, signedBid := setupExecutionPayloadBidService(t)
	s.newExecutionPayloadBidVerifier = testNewExecutionPayloadBidVerifier(mockExecutionPayloadBidVerifier{})

	signedBid.Message.BlockHash = signedBid.Message.ParentBlockHash
	msg := executionPayloadBidToPubsub(t, s, s.cfg.p2p, signedBid)
	result, err := s.validateExecutionPayloadBidGossip(ctx, "", msg)
	require.ErrorContains(t, "bid block hash equals parent block hash", err)
	require.Equal(t, pubsub.ValidationReject, result)

	require.Equal(t, uint64(0), s.executionPayloadBidCount(executionPayloadBidTupleKey(mustBid(t, signedBid))))
}

func TestValidateExecutionPayloadBidGossip_SameBuilderDifferentParentAccepted(t *testing.T) {
	ctx := context.Background()
	s, msg, signedBid := setupExecutionPayloadBidService(t)
	s.newExecutionPayloadBidVerifier = testNewExecutionPayloadBidVerifier(mockExecutionPayloadBidVerifier{})

	result, err := s.validateExecutionPayloadBidGossip(ctx, "", msg)
	require.NoError(t, err)
	require.Equal(t, pubsub.ValidationAccept, result)

	other := proto.Clone(signedBid).(*ethpb.SignedExecutionPayloadBid)
	other.Message.ParentBlockHash = bytesutil.PadTo([]byte{0x09}, 32)
	msg = executionPayloadBidToPubsub(t, s, s.cfg.p2p, other)
	result, err = s.validateExecutionPayloadBidGossip(ctx, "", msg)
	require.NoError(t, err)
	require.Equal(t, pubsub.ValidationAccept, result)
	require.Equal(t, uint64(1), s.executionPayloadBidCount(executionPayloadBidTupleKey(mustBid(t, signedBid))))
	require.Equal(t, uint64(1), s.executionPayloadBidCount(executionPayloadBidTupleKey(mustBid(t, other))))
}

func TestValidateExecutionPayloadBidGossip_BidLimit(t *testing.T) {
	ctx := context.Background()
	s, _, signedBid := setupExecutionPayloadBidService(t)
	s.newExecutionPayloadBidVerifier = testNewExecutionPayloadBidVerifier(mockExecutionPayloadBidVerifier{})
	key := executionPayloadBidTupleKey(mustBid(t, signedBid))

	// The builder has 2 ETH, so it may send 2 bids for the slot and parent.
	for i, want := range []pubsub.ValidationResult{pubsub.ValidationAccept, pubsub.ValidationAccept, pubsub.ValidationIgnore} {
		bid := proto.Clone(signedBid).(*ethpb.SignedExecutionPayloadBid)
		bid.Message.Value += primitives.Gwei(i)
		result, err := s.validateExecutionPayloadBidGossip(ctx, "", executionPayloadBidToPubsub(t, s, s.cfg.p2p, bid))
		require.NoError(t, err)
		require.Equal(t, want, result)
	}
	require.Equal(t, uint64(2), s.executionPayloadBidCount(key))

	// The limit is checked before the signature, so a past-limit bid is ignored, not rejected.
	s.newExecutionPayloadBidVerifier = testNewExecutionPayloadBidVerifier(mockExecutionPayloadBidVerifier{errSignature: errors.New("sig")})
	bid := proto.Clone(signedBid).(*ethpb.SignedExecutionPayloadBid)
	bid.Message.Value += 10
	result, err := s.validateExecutionPayloadBidGossip(ctx, "", executionPayloadBidToPubsub(t, s, s.cfg.p2p, bid))
	require.NoError(t, err)
	require.Equal(t, pubsub.ValidationIgnore, result)
}

func TestValidateExecutionPayloadBidGossip_BidLimitBelowOneETH(t *testing.T) {
	ctx := context.Background()
	s, msg, signedBid := setupExecutionPayloadBidService(t)
	s.newExecutionPayloadBidVerifier = testNewExecutionPayloadBidVerifier(mockExecutionPayloadBidVerifier{})
	setTestBuilderBalance(t, s, signedBid, params.BeaconConfig().GweiPerEth-1)

	result, err := s.validateExecutionPayloadBidGossip(ctx, "", msg)
	require.NoError(t, err)
	require.Equal(t, pubsub.ValidationIgnore, result)
	require.Equal(t, uint64(0), s.executionPayloadBidCount(executionPayloadBidTupleKey(mustBid(t, signedBid))))
}

func TestValidateExecutionPayloadBidGossip_BidLimitExcludesPendingBalance(t *testing.T) {
	ctx := context.Background()
	s, _, signedBid := setupExecutionPayloadBidService(t)
	s.newExecutionPayloadBidVerifier = testNewExecutionPayloadBidVerifier(mockExecutionPayloadBidVerifier{})
	chain := s.cfg.chain.(*mock.ChainService)
	st := chain.State.Copy()
	require.NoError(t, st.AppendBuilderPendingWithdrawals([]*ethpb.BuilderPendingWithdrawal{{
		FeeRecipient: make([]byte, 20),
		Amount:       primitives.Gwei(params.BeaconConfig().GweiPerEth),
		BuilderIndex: signedBid.Message.BuilderIndex,
	}}))
	require.NoError(t, transition.UpdateNextSlotCache(ctx, chain.Root, st))

	// The builder has 2 ETH with 1 ETH pending withdrawal, so it may send 1 bid.
	for i, want := range []pubsub.ValidationResult{pubsub.ValidationAccept, pubsub.ValidationIgnore} {
		bid := proto.Clone(signedBid).(*ethpb.SignedExecutionPayloadBid)
		bid.Message.Value += primitives.Gwei(i)
		result, err := s.validateExecutionPayloadBidGossip(ctx, "", executionPayloadBidToPubsub(t, s, s.cfg.p2p, bid))
		require.NoError(t, err)
		require.Equal(t, want, result)
	}
}

func TestValidateExecutionPayloadBidGossip_ConcurrentBidsDoNotExceedLimit(t *testing.T) {
	s, _, signedBid := setupExecutionPayloadBidService(t)

	bids := make([]*ethpb.SignedExecutionPayloadBid, 4)
	for i := range bids {
		bids[i] = proto.Clone(signedBid).(*ethpb.SignedExecutionPayloadBid)
		bids[i].Message.Value += primitives.Gwei(i)
	}
	results := validateBidsInOrder(t, s, bids)
	for i, want := range []pubsub.ValidationResult{pubsub.ValidationAccept, pubsub.ValidationAccept, pubsub.ValidationIgnore, pubsub.ValidationIgnore} {
		require.Equal(t, want, results[i])
	}
}

// validateBidsInOrder holds all bids at the signature check, so each passes the early checks, then releases them in order.
func validateBidsInOrder(t *testing.T, s *Service, bids []*ethpb.SignedExecutionPayloadBid) []pubsub.ValidationResult {
	t.Helper()
	arrived := make(chan struct{}, len(bids))
	release := make([]chan struct{}, len(bids))
	done := make([]chan struct{}, len(bids))
	for i := range bids {
		release[i] = make(chan struct{})
		done[i] = make(chan struct{})
	}
	s.newExecutionPayloadBidVerifier = func(b interfaces.ROSignedExecutionPayloadBid, _ []verification.Requirement) verification.ExecutionPayloadBidVerifier {
		i := b.Signature()[0]
		return &mockExecutionPayloadBidVerifier{beforeSignature: func() {
			arrived <- struct{}{}
			<-release[i]
		}}
	}
	results := make([]pubsub.ValidationResult, len(bids))
	for i, bid := range bids {
		bid = proto.Clone(bid).(*ethpb.SignedExecutionPayloadBid)
		bid.Signature[0] = byte(i)
		msg := executionPayloadBidToPubsub(t, s, s.cfg.p2p, bid)
		go func() {
			defer close(done[i])
			results[i], _ = s.validateExecutionPayloadBidGossip(context.Background(), "", msg)
		}()
	}
	for range bids {
		<-arrived
	}
	for i := range bids {
		close(release[i])
		<-done[i]
	}
	return results
}

func TestAcceptExecutionPayloadBid(t *testing.T) {
	s := &Service{
		executionPayloadBidCounts:       newSlotAwareCache(10),
		highestExecutionPayloadBidCache: cache.NewHighestExecutionPayloadBidCache(),
	}
	signedBid := util.GenerateTestSignedExecutionPayloadBid(1)
	withValue := func(v primitives.Gwei) *ethpb.SignedExecutionPayloadBid {
		b := proto.Clone(signedBid).(*ethpb.SignedExecutionPayloadBid)
		b.Message.Value = v
		return b
	}
	accept := func(b *ethpb.SignedExecutionPayloadBid, key string, limit uint64) bool {
		return s.acceptExecutionPayloadBid(b, key, limit)
	}
	key := executionPayloadBidTupleKey(mustBid(t, withValue(0)))

	require.Equal(t, true, accept(withValue(5), key, 2))
	require.Equal(t, false, accept(withValue(5), key, 2))
	require.Equal(t, true, accept(withValue(6), key, 2))
	require.Equal(t, false, accept(withValue(7), key, 2))
	require.Equal(t, uint64(2), s.executionPayloadBidCount(key))
	require.Equal(t, false, accept(withValue(8), "zero", 0))
	require.Equal(t, true, s.isHighestExecutionPayloadBid(mustBid(t, withValue(7))))
	require.Equal(t, false, s.isHighestExecutionPayloadBid(mustBid(t, withValue(6))))
	require.Equal(t, 1, len(s.executionPayloadBidCounts.slotToKeys[1]))
}

func TestValidateExecutionPayloadBidGossip_ConcurrentSameValueBidsAcceptOne(t *testing.T) {
	s, _, signedBid := setupExecutionPayloadBidService(t)

	bids := []*ethpb.SignedExecutionPayloadBid{signedBid, signedBid, signedBid}
	results := validateBidsInOrder(t, s, bids)
	for i, want := range []pubsub.ValidationResult{pubsub.ValidationAccept, pubsub.ValidationIgnore, pubsub.ValidationIgnore} {
		require.Equal(t, want, results[i])
	}
}

func TestValidateExecutionPayloadBidGossip_ProposerPreferencesUnseen(t *testing.T) {
	ctx := context.Background()
	s, msg, _ := setupExecutionPayloadBidService(t)
	s.proposerPreferencesCache.Clear()
	s.newExecutionPayloadBidVerifier = testNewExecutionPayloadBidVerifier(mockExecutionPayloadBidVerifier{})

	result, err := s.validateExecutionPayloadBidGossip(ctx, "", msg)
	require.NoError(t, err)
	require.Equal(t, pubsub.ValidationIgnore, result)
}

func TestValidateExecutionPayloadBidGossip_InitialSync(t *testing.T) {
	ctx := context.Background()
	p := p2ptest.NewTestP2P(t)
	s := &Service{
		cfg: &config{
			p2p:         p,
			initialSync: &mockSync.Sync{IsSyncing: true},
		},
	}

	result, err := s.validateExecutionPayloadBidGossip(ctx, "", &pubsub.Message{})
	require.NoError(t, err)
	require.Equal(t, pubsub.ValidationIgnore, result)
}

func TestValidateExecutionPayloadBidGossip_ErrorPathsWithMock(t *testing.T) {
	ctx := context.Background()
	tests := []struct {
		name      string
		verifier  mockExecutionPayloadBidVerifier
		result    pubsub.ValidationResult
		wantError bool
	}{
		{
			name:      "slot out of range",
			verifier:  mockExecutionPayloadBidVerifier{errCurrentOrNextSlot: errors.New("wrong slot")},
			result:    pubsub.ValidationIgnore,
			wantError: true,
		},
		{
			name:      "before previous slot payload attestation deadline",
			verifier:  mockExecutionPayloadBidVerifier{errAfterPayloadAttDue: errors.New("too early")},
			result:    pubsub.ValidationIgnore,
			wantError: true,
		},
		{
			name:      "non-zero execution payment",
			verifier:  mockExecutionPayloadBidVerifier{errExecutionPayment: errors.New("non-zero payment")},
			result:    pubsub.ValidationReject,
			wantError: true,
		},
		{
			name:      "fee recipient mismatch",
			verifier:  mockExecutionPayloadBidVerifier{errFeeRecipientMismatch: errors.New("wrong fee recipient")},
			result:    pubsub.ValidationIgnore,
			wantError: true,
		},
		{
			name:      "gas limit incompatible",
			verifier:  mockExecutionPayloadBidVerifier{errGasLimitIncompatible: errors.New("incompatible gas limit")},
			result:    pubsub.ValidationIgnore,
			wantError: true,
		},
		{
			name:      "bid not compatible with head",
			verifier:  mockExecutionPayloadBidVerifier{errBidCompatibleWithHead: errors.New("incompatible branch")},
			result:    pubsub.ValidationIgnore,
			wantError: true,
		},
		{
			name:      "inactive builder",
			verifier:  mockExecutionPayloadBidVerifier{errBuilderActive: errors.New("inactive builder")},
			result:    pubsub.ValidationReject,
			wantError: true,
		},
		{
			name:      "builder wrong version",
			verifier:  mockExecutionPayloadBidVerifier{errBuilderVersion: errors.New("not a payload builder")},
			result:    pubsub.ValidationReject,
			wantError: true,
		},
		{
			name:      "too many blob commitments",
			verifier:  mockExecutionPayloadBidVerifier{errBlobKzgCommitments: errors.New("too many commitments")},
			result:    pubsub.ValidationReject,
			wantError: true,
		},
		{
			name:      "wrong prev randao",
			verifier:  mockExecutionPayloadBidVerifier{errPrevRandao: errors.New("wrong prev randao")},
			result:    pubsub.ValidationReject,
			wantError: true,
		},
		{
			name:      "slot not higher than parent",
			verifier:  mockExecutionPayloadBidVerifier{errSlotHigherThanParent: errors.New("slot not higher than parent")},
			result:    pubsub.ValidationReject,
			wantError: true,
		},
		{
			name:      "parent hash mismatch",
			verifier:  mockExecutionPayloadBidVerifier{errParentBlockHash: errors.New("wrong hash")},
			result:    pubsub.ValidationIgnore,
			wantError: true,
		},
		{
			name:      "builder cannot cover",
			verifier:  mockExecutionPayloadBidVerifier{errBuilderCanCoverBid: errors.New("cannot cover")},
			result:    pubsub.ValidationIgnore,
			wantError: true,
		},
		{
			name:      "builder exited by parent payload",
			verifier:  mockExecutionPayloadBidVerifier{errBuilderNotExiting: errors.New("builder may exit")},
			result:    pubsub.ValidationIgnore,
			wantError: true,
		},
		{
			name:      "invalid signature",
			verifier:  mockExecutionPayloadBidVerifier{errSignature: errors.New("bad signature")},
			result:    pubsub.ValidationReject,
			wantError: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			s, msg, signedBid := setupExecutionPayloadBidService(t)
			s.newExecutionPayloadBidVerifier = testNewExecutionPayloadBidVerifier(tc.verifier)

			result, err := s.validateExecutionPayloadBidGossip(ctx, "", msg)
			if tc.wantError {
				require.NotNil(t, err)
			}
			require.Equal(t, tc.result, result)
			// A failed bid must not be counted, so the builder can re-send it once the condition clears.
			require.Equal(t, uint64(0), s.executionPayloadBidCount(executionPayloadBidTupleKey(mustBid(t, signedBid))))
			_, cached := s.highestExecutionPayloadBidCache.Get(signedBid.Message.Slot, bytesutil.ToBytes32(signedBid.Message.ParentBlockHash), bytesutil.ToBytes32(signedBid.Message.ParentBlockRoot))
			require.Equal(t, false, cached)

			s.newExecutionPayloadBidVerifier = testNewExecutionPayloadBidVerifier(mockExecutionPayloadBidVerifier{})
			result, err = s.validateExecutionPayloadBidGossip(ctx, "", executionPayloadBidToPubsub(t, s, s.cfg.p2p, signedBid))
			require.NoError(t, err)
			require.Equal(t, pubsub.ValidationAccept, result)
		})
	}
}

// When a bid fails an IGNORE and a REJECT check, the result follows the spec check order.
func TestValidateExecutionPayloadBidGossip_SpecCheckOrder(t *testing.T) {
	ctx := context.Background()
	tests := []struct {
		name     string
		verifier mockExecutionPayloadBidVerifier
		mutate   func(*Service, *ethpb.SignedExecutionPayloadBid)
		result   pubsub.ValidationResult
	}{
		{
			name:     "stale slot before block hash",
			verifier: mockExecutionPayloadBidVerifier{errCurrentOrNextSlot: errors.New("slot")},
			mutate: func(_ *Service, b *ethpb.SignedExecutionPayloadBid) {
				b.Message.BlockHash = b.Message.ParentBlockHash
			},
			result: pubsub.ValidationIgnore,
		},
		{
			name:     "highest value before execution payment",
			verifier: mockExecutionPayloadBidVerifier{errExecutionPayment: errors.New("payment")},
			mutate: func(s *Service, b *ethpb.SignedExecutionPayloadBid) {
				setTestBestBid(t, s, b)
			},
			result: pubsub.ValidationIgnore,
		},
		{
			name:     "blob limit before proposer preferences",
			verifier: mockExecutionPayloadBidVerifier{errBlobKzgCommitments: errors.New("blobs")},
			mutate: func(s *Service, _ *ethpb.SignedExecutionPayloadBid) {
				s.proposerPreferencesCache.Clear()
			},
			result: pubsub.ValidationReject,
		},
		{
			name: "parent slot before fee recipient",
			verifier: mockExecutionPayloadBidVerifier{
				errSlotHigherThanParent: errors.New("parent slot"),
				errFeeRecipientMismatch: errors.New("fee"),
			},
			result: pubsub.ValidationReject,
		},
		{
			name: "gas limit before prev randao",
			verifier: mockExecutionPayloadBidVerifier{
				errGasLimitIncompatible: errors.New("gas"),
				errPrevRandao:           errors.New("randao"),
			},
			result: pubsub.ValidationIgnore,
		},
		{
			name:     "execution payment before proposer preferences",
			verifier: mockExecutionPayloadBidVerifier{errExecutionPayment: errors.New("payment")},
			mutate: func(s *Service, _ *ethpb.SignedExecutionPayloadBid) {
				s.proposerPreferencesCache.Clear()
			},
			result: pubsub.ValidationReject,
		},
		{
			name: "block hash before proposer preferences",
			mutate: func(s *Service, b *ethpb.SignedExecutionPayloadBid) {
				b.Message.BlockHash = b.Message.ParentBlockHash
				s.proposerPreferencesCache.Clear()
			},
			result: pubsub.ValidationReject,
		},
		{
			name:     "unknown parent root before parent slot",
			verifier: mockExecutionPayloadBidVerifier{errSlotHigherThanParent: errors.New("parent slot")},
			mutate: func(s *Service, _ *ethpb.SignedExecutionPayloadBid) {
				s.cfg.chain.(*mock.ChainService).RecentBlockSlotErr = errors.New("unknown parent")
			},
			result: pubsub.ValidationIgnore,
		},
		{
			name:     "parent slot before parent state",
			verifier: mockExecutionPayloadBidVerifier{errSlotHigherThanParent: errors.New("parent slot")},
			mutate: func(_ *Service, _ *ethpb.SignedExecutionPayloadBid) {
				other, err := util.NewBeaconStateGloas()
				require.NoError(t, err)
				require.NoError(t, transition.UpdateNextSlotCache(ctx, bytesutil.PadTo([]byte{0x07}, 32), other))
				require.NoError(t, transition.UpdateNextSlotCache(ctx, bytesutil.PadTo([]byte{0x08}, 32), other))
			},
			result: pubsub.ValidationReject,
		},
		{
			name: "fee recipient before prev randao",
			verifier: mockExecutionPayloadBidVerifier{
				errFeeRecipientMismatch: errors.New("fee"),
				errPrevRandao:           errors.New("randao"),
			},
			result: pubsub.ValidationIgnore,
		},
		{
			name:     "parent gas limit before prev randao",
			verifier: mockExecutionPayloadBidVerifier{errPrevRandao: errors.New("randao")},
			mutate: func(s *Service, _ *ethpb.SignedExecutionPayloadBid) {
				s.cfg.chain.(*mock.ChainService).ForkchoiceGasLimits = nil
			},
			result: pubsub.ValidationIgnore,
		},
		{
			name: "head compatibility before builder active",
			verifier: mockExecutionPayloadBidVerifier{
				errBidCompatibleWithHead: errors.New("head"),
				errBuilderActive:         errors.New("builder"),
			},
			result: pubsub.ValidationIgnore,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			s, _, signedBid := setupExecutionPayloadBidService(t)
			s.newExecutionPayloadBidVerifier = testNewExecutionPayloadBidVerifier(tc.verifier)
			if tc.mutate != nil {
				tc.mutate(s, signedBid)
			}
			result, _ := s.validateExecutionPayloadBidGossip(ctx, "", executionPayloadBidToPubsub(t, s, s.cfg.p2p, signedBid))
			require.Equal(t, tc.result, result)
		})
	}
}

func TestValidateExecutionPayloadBidGossip_ParentProposerLookahead(t *testing.T) {
	ctx := context.Background()
	slotsPerEpoch := params.BeaconConfig().SlotsPerEpoch
	bidSlot := 2*slotsPerEpoch + 1
	for _, tc := range []struct {
		name       string
		parentSlot primitives.Slot
		verifier   mockExecutionPayloadBidVerifier
		result     pubsub.ValidationResult
	}{
		{name: "parent one epoch back", parentSlot: slotsPerEpoch, result: pubsub.ValidationAccept},
		// The lookahead IGNORE comes before the prev randao REJECT.
		{name: "parent two epochs back", parentSlot: slotsPerEpoch - 1, verifier: mockExecutionPayloadBidVerifier{errPrevRandao: errors.New("randao")}, result: pubsub.ValidationIgnore},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _, signedBid := setupExecutionPayloadBidService(t)
			s.newExecutionPayloadBidVerifier = testNewExecutionPayloadBidVerifier(tc.verifier)
			chain := s.cfg.chain.(*mock.ChainService)
			chain.BlockSlot = tc.parentSlot
			st := chain.State.Copy()
			require.NoError(t, st.SetSlot(bidSlot-1))
			require.NoError(t, transition.UpdateNextSlotCache(ctx, chain.Root, st))
			signedBid.Message.Slot = bidSlot
			require.Equal(t, true, s.proposerPreferencesCache.Add(cache.ProposerPreference{
				DependentRoot:  chain.TargetRoot,
				FeeRecipient:   bytesutil.ToBytes20(signedBid.Message.FeeRecipient),
				TargetGasLimit: signedBid.Message.GasLimit,
			}, bidSlot))

			result, _ := s.validateExecutionPayloadBidGossip(ctx, "", executionPayloadBidToPubsub(t, s, s.cfg.p2p, signedBid))
			require.Equal(t, tc.result, result)
		})
	}
}

func TestValidateExecutionPayloadBidGossip_LowerOrEqualBidIgnored(t *testing.T) {
	ctx := context.Background()
	s, msg, signedBid := setupExecutionPayloadBidService(t)
	s.newExecutionPayloadBidVerifier = testNewExecutionPayloadBidVerifier(mockExecutionPayloadBidVerifier{})

	setTestBestBid(t, s, signedBid)

	var err error
	result, err := s.validateExecutionPayloadBidGossip(ctx, "", msg)
	require.NoError(t, err)
	require.Equal(t, pubsub.ValidationIgnore, result)
	require.Equal(t, uint64(0), s.executionPayloadBidCount(executionPayloadBidTupleKey(mustBid(t, signedBid))))
}

func TestValidateExecutionPayloadBidGossip_LowerBidIgnoredNotCounted(t *testing.T) {
	ctx := context.Background()
	s, msg, signedBid := setupExecutionPayloadBidService(t)
	s.newExecutionPayloadBidVerifier = testNewExecutionPayloadBidVerifier(mockExecutionPayloadBidVerifier{})

	higherBid := proto.Clone(signedBid).(*ethpb.SignedExecutionPayloadBid)
	higherBid.Message.Value = signedBid.Message.Value + 1
	setTestBestBid(t, s, higherBid)

	result, err := s.validateExecutionPayloadBidGossip(ctx, "", msg)
	require.NoError(t, err)
	require.Equal(t, pubsub.ValidationIgnore, result)

	// The ignored lower bid is not counted, so the same bid is accepted
	// once it is the highest again.
	s.highestExecutionPayloadBidCache = cache.NewHighestExecutionPayloadBidCache()
	msg = executionPayloadBidToPubsub(t, s, s.cfg.p2p, signedBid)

	result, err = s.validateExecutionPayloadBidGossip(ctx, "", msg)
	require.NoError(t, err)
	require.Equal(t, pubsub.ValidationAccept, result)
}

func TestValidateExecutionPayloadBidGossip_HigherBidAccepted(t *testing.T) {
	ctx := context.Background()
	s, msg, signedBid := setupExecutionPayloadBidService(t)
	s.newExecutionPayloadBidVerifier = testNewExecutionPayloadBidVerifier(mockExecutionPayloadBidVerifier{})

	wrapped, err := blocks.WrappedROSignedExecutionPayloadBid(signedBid)
	require.NoError(t, err)
	lowerBid := proto.Clone(signedBid).(*ethpb.SignedExecutionPayloadBid)
	lowerBid.Message.Value = wrapped.Bid().Value() - 1
	setTestBestBid(t, s, lowerBid)

	result, err := s.validateExecutionPayloadBidGossip(ctx, "", msg)
	require.NoError(t, err)
	require.Equal(t, pubsub.ValidationAccept, result)
}

func TestValidateExecutionPayloadBidGossip_HappyPath(t *testing.T) {
	ctx := context.Background()
	s, msg, signedBid := setupExecutionPayloadBidService(t)
	s.newExecutionPayloadBidVerifier = testNewExecutionPayloadBidVerifier(mockExecutionPayloadBidVerifier{})

	result, err := s.validateExecutionPayloadBidGossip(ctx, "", msg)
	require.NoError(t, err)
	require.Equal(t, pubsub.ValidationAccept, result)

	require.Equal(t, uint64(1), s.executionPayloadBidCount(executionPayloadBidTupleKey(mustBid(t, signedBid))))
	got, ok := msg.ValidatorData.(*ethpb.SignedExecutionPayloadBid)
	require.Equal(t, true, ok)
	require.DeepEqual(t, signedBid, got)
}

// A blacklisted builder must be ignored before any verification runs, and must not be cached.
func TestValidateExecutionPayloadBidGossip_BlacklistedBuilderIgnored(t *testing.T) {
	ctx := context.Background()
	s, msg, signedBid := setupExecutionPayloadBidService(t)
	s.builderCircuitBreaker = cache.NewBuilderCircuitBreaker()
	// The bid is at slot 1, so the failure has to be charged in epoch 0.
	require.Equal(t, true, s.builderCircuitBreaker.RecordFailure(signedBid.Message.BuilderIndex, [32]byte{0xff}, 0).Blacklisted)
	// Every verifier method would reject if reached.
	s.newExecutionPayloadBidVerifier = testNewExecutionPayloadBidVerifier(mockExecutionPayloadBidVerifier{
		errCurrentOrNextSlot: errors.New("slot"),
		errBuilderActive:     errors.New("builder"),
		errSignature:         errors.New("sig"),
	})

	result, err := s.validateExecutionPayloadBidGossip(ctx, "", msg)
	require.NoError(t, err)
	require.Equal(t, pubsub.ValidationIgnore, result)

	require.Equal(t, uint64(0), s.executionPayloadBidCount(executionPayloadBidTupleKey(mustBid(t, signedBid))))
	_, cached := s.highestExecutionPayloadBidCache.Get(
		signedBid.Message.Slot,
		bytesutil.ToBytes32(signedBid.Message.ParentBlockHash),
		bytesutil.ToBytes32(signedBid.Message.ParentBlockRoot))
	require.Equal(t, false, cached)
}

// A bid from a builder that is not blacklisted is unaffected by the circuit breaker.
func TestValidateExecutionPayloadBidGossip_OtherBuilderNotBlacklisted(t *testing.T) {
	ctx := context.Background()
	s, msg, signedBid := setupExecutionPayloadBidService(t)
	s.builderCircuitBreaker = cache.NewBuilderCircuitBreaker()
	require.Equal(t, true, s.builderCircuitBreaker.RecordFailure(signedBid.Message.BuilderIndex+1, [32]byte{0xff}, 0).Blacklisted)
	s.newExecutionPayloadBidVerifier = testNewExecutionPayloadBidVerifier(mockExecutionPayloadBidVerifier{})

	result, err := s.validateExecutionPayloadBidGossip(ctx, "", msg)
	require.NoError(t, err)
	require.Equal(t, pubsub.ValidationAccept, result)
}

func TestValidateExecutionPayloadBidGossip_NextSlotStateMissIgnored(t *testing.T) {
	ctx := context.Background()
	s, msg, _ := setupExecutionPayloadBidService(t)
	// errPrevRandao would reject if reached, but a next-slot-cache miss for the bid's parent must ignore first.
	s.newExecutionPayloadBidVerifier = testNewExecutionPayloadBidVerifier(mockExecutionPayloadBidVerifier{
		errPrevRandao: errors.New("wrong prev randao"),
	})
	// Evict the bid's parent (0x02) from the next-slot cache.
	other, err := util.NewBeaconStateGloas()
	require.NoError(t, err)
	require.NoError(t, transition.UpdateNextSlotCache(ctx, bytesutil.PadTo([]byte{0x07}, 32), other))
	require.NoError(t, transition.UpdateNextSlotCache(ctx, bytesutil.PadTo([]byte{0x08}, 32), other))

	result, err := s.validateExecutionPayloadBidGossip(ctx, "", msg)
	require.NoError(t, err)
	require.Equal(t, pubsub.ValidationIgnore, result)
}

func TestValidateExecutionPayloadBidGossip_FeeRecipientMismatch(t *testing.T) {
	ctx := context.Background()
	s, msg, _ := setupExecutionPayloadBidService(t)
	s.newExecutionPayloadBidVerifier = testNewExecutionPayloadBidVerifier(
		mockExecutionPayloadBidVerifier{errFeeRecipientMismatch: verification.ErrBidFeeRecipientMismatch},
	)

	result, err := s.validateExecutionPayloadBidGossip(ctx, "", msg)
	require.NotNil(t, err)
	require.Equal(t, pubsub.ValidationIgnore, result)
	require.ErrorIs(t, err, verification.ErrBidFeeRecipientMismatch)
}

func TestValidateExecutionPayloadBidGossip_GasLimitIncompatible(t *testing.T) {
	ctx := context.Background()
	s, msg, _ := setupExecutionPayloadBidService(t)
	s.newExecutionPayloadBidVerifier = testNewExecutionPayloadBidVerifier(
		mockExecutionPayloadBidVerifier{errGasLimitIncompatible: verification.ErrBidGasLimitIncompatible},
	)

	result, err := s.validateExecutionPayloadBidGossip(ctx, "", msg)
	require.NotNil(t, err)
	require.Equal(t, pubsub.ValidationIgnore, result)
	require.ErrorIs(t, err, verification.ErrBidGasLimitIncompatible)
}

func TestExecutionPayloadBidSubscriber_WrongMessage(t *testing.T) {
	s := &Service{}
	err := s.executionPayloadBidSubscriber(context.Background(), &ethpb.BeaconBlock{})
	require.ErrorIs(t, errWrongMessage, err)
}

func TestExecutionPayloadBidSubscriber_HappyPath(t *testing.T) {
	s := &Service{cfg: &config{operationNotifier: &mock.MockOperationNotifier{}}}
	opChannel := make(chan *feed.Event, 1)
	opSub := s.cfg.operationNotifier.OperationFeed().Subscribe(opChannel)
	defer opSub.Unsubscribe()
	signedBid := util.GenerateTestSignedExecutionPayloadBid(1)
	require.NoError(t, s.executionPayloadBidSubscriber(context.Background(), signedBid))
	event := <-opChannel
	require.Equal(t, feed.EventType(opfeed.ExecutionPayloadBidReceived), event.Type)
	data, ok := event.Data.(*opfeed.ExecutionPayloadBidReceivedData)
	require.Equal(t, true, ok)
	require.Equal(t, signedBid, data.Bid)
}

// TestProposerDependentRoot_DelegatesToForkchoice asserts that the helper
// queries the chain's DependentRootForEpoch at epoch-1 anchored to
// parentBlockRoot, and returns whatever root forkchoice gives back.
func TestProposerDependentRoot_DelegatesToForkchoice(t *testing.T) {
	parentRoot := [32]byte{0xaa}
	expectedDepRoot := [32]byte{0xbb}
	bidSlot := 2*params.BeaconConfig().SlotsPerEpoch + 6
	expectedEpoch := slots.ToEpoch(bidSlot).Sub(1)

	var gotRoot [32]byte
	var gotEpoch primitives.Epoch
	chainService := &mock.ChainService{
		DependentRootCB: func(root [32]byte, epoch primitives.Epoch) ([32]byte, error) {
			gotRoot = root
			gotEpoch = epoch
			return expectedDepRoot, nil
		},
	}
	s := &Service{cfg: &config{chain: chainService}}

	got, err := s.proposerDependentRoot(parentRoot, bidSlot)
	require.NoError(t, err)
	require.Equal(t, expectedDepRoot, got)
	require.Equal(t, parentRoot, gotRoot)
	require.Equal(t, expectedEpoch, gotEpoch)
}

// TestProposerDependentRoot_UnderflowClampsToZero asserts that proposal epochs
// below 2 query DependentRootForEpoch at epoch 0 (which the chain maps to the
// origin block root) rather than underflowing epoch-1.
func TestProposerDependentRoot_UnderflowClampsToZero(t *testing.T) {
	parentRoot := [32]byte{0xaa}
	originRoot := [32]byte{0xcc}

	for _, slot := range []primitives.Slot{0, 1, params.BeaconConfig().SlotsPerEpoch + 1} {
		t.Run(fmt.Sprintf("slot %d", slot), func(t *testing.T) {
			var gotEpoch primitives.Epoch
			chainService := &mock.ChainService{
				DependentRootCB: func(_ [32]byte, epoch primitives.Epoch) ([32]byte, error) {
					gotEpoch = epoch
					return originRoot, nil
				},
			}
			s := &Service{cfg: &config{chain: chainService}}

			got, err := s.proposerDependentRoot(parentRoot, slot)
			require.NoError(t, err)
			require.Equal(t, originRoot, got)
			require.Equal(t, primitives.Epoch(0), gotEpoch)
		})
	}
}

func TestExecutionPayloadBidSubscriber_NilMessage(t *testing.T) {
	s := &Service{
		highestExecutionPayloadBidCache: cache.NewHighestExecutionPayloadBidCache(),
	}
	err := s.executionPayloadBidSubscriber(context.Background(), &ethpb.SignedExecutionPayloadBid{})
	require.ErrorIs(t, errNilMessage, err)
}

type mockExecutionPayloadBidVerifier struct {
	errCurrentOrNextSlot     error
	errAfterPayloadAttDue    error
	errSlotMatches           error
	errBuilderActive         error
	errBuilderVersion        error
	errExecutionPayment      error
	errFeeRecipientMismatch  error
	errBlobKzgCommitments    error
	errPrevRandao            error
	errGasLimitIncompatible  error
	errParentBlockRootSeen   error
	errBidCompatibleWithHead error
	errSlotHigherThanParent  error
	errParentBlockHash       error
	errBuilderCanCoverBid    error
	errBuilderNotExiting     error
	errSignature             error
	beforeSignature          func()
}

var _ verification.ExecutionPayloadBidVerifier = &mockExecutionPayloadBidVerifier{}

func (m *mockExecutionPayloadBidVerifier) VerifyCurrentOrNextSlot() error {
	return m.errCurrentOrNextSlot
}

func (m *mockExecutionPayloadBidVerifier) VerifyAfterPayloadAttestationDue() error {
	return m.errAfterPayloadAttDue
}

func (m *mockExecutionPayloadBidVerifier) VerifyBidSlotMatches(primitives.Slot) error {
	return m.errSlotMatches
}

func (m *mockExecutionPayloadBidVerifier) VerifyBuilderActive(state.ReadOnlyBeaconState) error {
	return m.errBuilderActive
}

func (m *mockExecutionPayloadBidVerifier) VerifyBuilderVersion(state.ReadOnlyBeaconState) error {
	return m.errBuilderVersion
}

func (m *mockExecutionPayloadBidVerifier) VerifyExecutionPaymentZero() error {
	return m.errExecutionPayment
}

func (m *mockExecutionPayloadBidVerifier) VerifyFeeRecipientMatches([]byte) error {
	return m.errFeeRecipientMismatch
}

func (m *mockExecutionPayloadBidVerifier) VerifyBlobKzgCommitmentsLimit() error {
	return m.errBlobKzgCommitments
}

func (m *mockExecutionPayloadBidVerifier) VerifyPrevRandao(state.ReadOnlyBeaconState) error {
	return m.errPrevRandao
}

func (m *mockExecutionPayloadBidVerifier) VerifyGasLimitTargetCompatible(uint64, uint64) error {
	return m.errGasLimitIncompatible
}

func (m *mockExecutionPayloadBidVerifier) VerifyParentBlockRootSeen(func([32]byte) bool) error {
	return m.errParentBlockRootSeen
}

func (m *mockExecutionPayloadBidVerifier) VerifyBidCompatibleWithHead(func(interfaces.ROExecutionPayloadBid) bool) error {
	return m.errBidCompatibleWithHead
}

func (m *mockExecutionPayloadBidVerifier) VerifyBidSlotHigherThanParent(primitives.Slot) error {
	return m.errSlotHigherThanParent
}

func (m *mockExecutionPayloadBidVerifier) VerifyParentBlockHash(func([32]byte, [32]byte) bool) error {
	return m.errParentBlockHash
}

func (m *mockExecutionPayloadBidVerifier) VerifyBuilderCanCoverBid(state.ReadOnlyBeaconState) error {
	return m.errBuilderCanCoverBid
}

func (m *mockExecutionPayloadBidVerifier) VerifyBuilderNotExiting(state.ReadOnlyBeaconState, func([32]byte) ([]*enginev1.BuilderExitRequest, error)) error {
	return m.errBuilderNotExiting
}

func (m *mockExecutionPayloadBidVerifier) VerifySignature(state.ReadOnlyBeaconState) error {
	if m.beforeSignature != nil {
		m.beforeSignature()
	}
	return m.errSignature
}

func (*mockExecutionPayloadBidVerifier) SatisfyRequirement(verification.Requirement) {}

func testNewExecutionPayloadBidVerifier(m mockExecutionPayloadBidVerifier) verification.NewExecutionPayloadBidVerifier {
	return func(interfaces.ROSignedExecutionPayloadBid, []verification.Requirement) verification.ExecutionPayloadBidVerifier {
		clone := m
		return &clone
	}
}

func setupExecutionPayloadBidService(t *testing.T) (*Service, *pubsub.Message, *ethpb.SignedExecutionPayloadBid) {
	t.Helper()

	params.SetupTestConfigCleanup(t)
	cfg := params.BeaconConfig().Copy()
	cfg.FuluForkEpoch = 0
	cfg.GloasForkEpoch = 0
	params.OverrideBeaconConfig(cfg)

	db := dbtest.SetupDB(t)
	p := p2ptest.NewTestP2P(t)

	// The bid is at slot 1 (epoch 0); the mock chain maps that to its TargetRoot
	// via DependentRootForEpoch, so the proposer preference is keyed on it below.
	genesisRoot := [32]byte{0x01}

	state, err := util.NewBeaconStateGloas()
	require.NoError(t, err)
	signedBid := util.GenerateTestSignedExecutionPayloadBid(1)
	signedBid.Message.BuilderIndex = 1
	require.NoError(t, state.SetBuilders([]*ethpb.Builder{testBuilder(2 * params.BeaconConfig().GweiPerEth), testBuilder(2 * params.BeaconConfig().GweiPerEth)}))
	chainService := &mock.ChainService{
		Genesis:    time.Now(),
		State:      state,
		TargetRoot: genesisRoot,
		Root:       bytesutil.PadTo([]byte{0x02}, 32),
		ForkchoiceRoots: map[[32]byte]bool{
			[32]byte{0x02}: true,
		},
		ForkchoiceBlockHashes: map[[32]byte][32]byte{[32]byte{0x02}: [32]byte{0x01}},
		ForkchoiceGasLimits:   map[[32]byte]uint64{[32]byte{0x02}: 1},
	}
	require.NoError(t, transition.UpdateNextSlotCache(context.Background(), chainService.Root, state))
	s := &Service{
		executionPayloadBidCounts:       newSlotAwareCache(10),
		highestExecutionPayloadBidCache: cache.NewHighestExecutionPayloadBidCache(),
		proposerPreferencesCache:        cache.NewProposerPreferencesCache(),
		cfg: &config{
			p2p:         p,
			initialSync: &mockSync.Sync{},
			chain:       chainService,
			beaconDB:    db,
			clock:       startup.NewClock(chainService.Genesis, chainService.ValidatorsRoot),
		},
	}
	// The Gloas test state has a zero-filled proposer lookahead, so the
	// proposer for any slot is validator index 0.
	require.Equal(t, true, s.proposerPreferencesCache.Add(cache.ProposerPreference{
		DependentRoot:  genesisRoot,
		ValidatorIndex: 0,
		FeeRecipient:   bytesutil.ToBytes20(signedBid.Message.FeeRecipient),
		TargetGasLimit: signedBid.Message.GasLimit,
	}, signedBid.Message.Slot))
	msg := executionPayloadBidToPubsub(t, s, p, signedBid)
	return s, msg, signedBid
}

func testBuilder(balance uint64) *ethpb.Builder {
	return &ethpb.Builder{
		Pubkey:           make([]byte, 48),
		Version:          []byte{0},
		ExecutionAddress: make([]byte, 20),
		Balance:          primitives.Gwei(balance),
	}
}

func setTestBestBid(t *testing.T, s *Service, signedBid *ethpb.SignedExecutionPayloadBid) {
	t.Helper()
	s.highestExecutionPayloadBidCache.SetIfHigher(signedBid)
}

func setTestBuilderBalance(t *testing.T, s *Service, signedBid *ethpb.SignedExecutionPayloadBid, balance uint64) {
	t.Helper()
	chain := s.cfg.chain.(*mock.ChainService)
	st := chain.State.Copy()
	require.NoError(t, st.UpdateBuilderAtIndex(signedBid.Message.BuilderIndex, testBuilder(balance)))
	require.NoError(t, transition.UpdateNextSlotCache(context.Background(), chain.Root, st))
}

func executionPayloadBidToPubsub(t *testing.T, s *Service, p p2p.P2P, bid *ethpb.SignedExecutionPayloadBid) *pubsub.Message {
	t.Helper()

	buf := new(bytes.Buffer)
	_, err := p.Encoding().EncodeGossip(buf, bid)
	require.NoError(t, err)

	topic := p2p.GossipTypeMapping[reflect.TypeFor[*ethpb.SignedExecutionPayloadBid]()]
	digest := s.currentForkDigest()
	topic = s.addDigestToTopic(topic, digest)

	return &pubsub.Message{
		Message: &pb.Message{
			Data:  buf.Bytes(),
			Topic: &topic,
		},
	}
}

func mustBid(t *testing.T, signedBid *ethpb.SignedExecutionPayloadBid) interfaces.ROExecutionPayloadBid {
	t.Helper()

	wrapped, err := blocks.WrappedROSignedExecutionPayloadBid(signedBid)
	require.NoError(t, err)
	return wrapped.Bid()
}
