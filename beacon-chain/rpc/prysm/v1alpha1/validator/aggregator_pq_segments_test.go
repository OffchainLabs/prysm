package validator

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/OffchainLabs/go-bitfield"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/p2p"
	mockp2p "github.com/OffchainLabs/prysm/v7/beacon-chain/p2p/testing"
	"github.com/OffchainLabs/prysm/v7/config/features"
	fieldparams "github.com/OffchainLabs/prysm/v7/config/fieldparams"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/testing/require"
)

// The aggregator's own PQ aggregate on the aggregates' chunk path. The broadcaster decides
// whether the aggregate can go as chunks (no claim, two committees, or a passed group with its
// votes send it whole: p2p's TestBroadcastAggregateSegmentsWhole); this side sends it whole when it
// did not go as chunks, and as chunks only by default, as pq-silver's seacast_segments_only has it.

// chunkTestAggregatePQ is a signed PQ aggregate of one committee.
func chunkTestAggregatePQ() *ethpb.SignedAggregateAttestationAndProofPQ {
	committee := ethpb.NewCommitteeBitsPQ()
	committee.SetBitAt(0, true)
	return &ethpb.SignedAggregateAttestationAndProofPQ{
		Message: &ethpb.AggregateAttestationAndProofPQ{
			AggregatorIndex: 3,
			Aggregate: &ethpb.AttestationPQ{
				AggregationBits: bitfield.Bitlist{0b1111},
				Data: &ethpb.AttestationData{
					Slot:            9,
					BeaconBlockRoot: make([]byte, 32),
					Source:          &ethpb.Checkpoint{Root: make([]byte, 32)},
					Target:          &ethpb.Checkpoint{Root: make([]byte, 32)},
				},
				CommitteeBits: committee,
			},
			Proof: make([]byte, 3000),
		},
		Signature: make([]byte, fieldparams.XMSSSignatureLength),
	}
}

func TestBroadcastAggregatePQ(t *testing.T) {
	signed := chunkTestAggregatePQ()
	cases := []struct {
		name           string
		flags          features.Flags
		chunked        bool
		chunkErr       error
		wantChunkCalls int
		wantWhole      bool
	}{
		{name: "the path off: whole, no chunk", flags: features.Flags{EnableSegmentedPayloadGossip: true},
			wantWhole: true},
		{name: "as chunks: chunks only, by default", flags: features.Flags{EnableSegmentedPayloadGossip: true, EnableSegmentedAggregateGossip: true},
			chunked: true, wantChunkCalls: 1},
		{name: "not as chunks (no claim, two committees, covered): whole", flags: features.Flags{EnableSegmentedPayloadGossip: true, EnableSegmentedAggregateGossip: true},
			chunked: false, wantChunkCalls: 1, wantWhole: true},
		{name: "chunks without peers: whole", flags: features.Flags{EnableSegmentedPayloadGossip: true, EnableSegmentedAggregateGossip: true},
			chunkErr: p2p.ErrSegmentsNoPeers, wantChunkCalls: 1, wantWhole: true},
		{name: "chunks that failed: whole", flags: features.Flags{EnableSegmentedPayloadGossip: true, EnableSegmentedAggregateGossip: true},
			chunkErr: errors.New("boom"), wantChunkCalls: 1, wantWhole: true},
		{name: "as chunks with --seacast-whole-copies: whole as well", flags: features.Flags{EnableSegmentedPayloadGossip: true, EnableSegmentedAggregateGossip: true, SeacastWholeCopies: true},
			chunked: true, wantChunkCalls: 1, wantWhole: true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			flags := c.flags
			reset := features.InitWithReset(&flags)
			defer reset()
			b := &mockp2p.MockBroadcaster{AggregateChunked: c.chunked && c.chunkErr == nil, AggregateSegmentsErr: c.chunkErr}
			require.NoError(t, (&Server{P2P: b}).broadcastAggregatePQ(context.Background(), signed))
			require.Equal(t, c.wantChunkCalls, len(b.BroadcastedAggregates), "chunk calls")
			whole := 0
			for _, m := range b.BroadcastMessages {
				if m == signed {
					whole++
				}
			}
			require.Equal(t, c.wantWhole, whole == 1, fmt.Sprintf("whole copies: %d", whole))
		})
	}
}

// TestBroadcastAggregatePQWholeFails: the whole aggregate's failure is the call's.
func TestBroadcastAggregatePQWholeFails(t *testing.T) {
	reset := features.InitWithReset(&features.Flags{EnableSegmentedPayloadGossip: true})
	defer reset()
	boom := errors.New("boom")
	b := &mockp2p.MockBroadcaster{BroadcastErr: boom}
	require.ErrorIs(t, (&Server{P2P: b}).broadcastAggregatePQ(context.Background(), chunkTestAggregatePQ()), boom)
}
