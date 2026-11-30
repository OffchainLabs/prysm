package segmentgossip_test

import (
	"encoding/hex"
	"testing"

	"github.com/OffchainLabs/go-bitfield"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/p2p/internal/segmentgossip"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/testing/require"
)

// The claim of the vectors' aggregate and its rank key are pq-silver's, byte for byte: 2,799 and
// 266 bytes on minimal, 2,800 and 267 on mainnet.
func TestAggregateClaimVectors(t *testing.T) {
	v := loadAggregateVectors(t)
	wantClaim, wantRank := 2800, 267
	if committeeBitsLen() == 1 {
		wantClaim, wantRank = 2799, 266
	}
	require.Equal(t, wantClaim, v.ClaimLen)
	require.Equal(t, wantRank, v.RankKeyLen)
	require.Equal(t, wantClaim, segmentgossip.AggregateClaimLen())
	require.Equal(t, wantRank, segmentgossip.AggregateRankKeyLen())

	claim, ok := segmentgossip.AggregateClaim(vectorAggregate(t, v))
	require.Equal(t, true, ok)
	require.Equal(t, v.Claim, hex.EncodeToString(claim))
	rank := segmentgossip.AggregateRankKey(claim)
	require.Equal(t, v.RankKey, hex.EncodeToString(rank))
	require.Equal(t, v.Votes, segmentgossip.AggregateVotes(rank))
}

// A received claim is read only at version 1 and the preset's length.
func TestReadAggregateClaim(t *testing.T) {
	v := loadAggregateVectors(t)
	claim := unhex(t, v.Claim)
	got, ok := segmentgossip.ReadAggregateClaim(claim)
	require.Equal(t, true, ok)
	require.DeepEqual(t, claim, got)

	for _, version := range []byte{0, 2, 0xff} {
		other := append([]byte{}, claim...)
		other[0] = version
		_, ok := segmentgossip.ReadAggregateClaim(other)
		require.Equal(t, false, ok, "version %d", version)
	}
	for _, bad := range [][]byte{nil, {}, claim[:len(claim)-1], append(append([]byte{}, claim...), 0)} {
		_, ok := segmentgossip.ReadAggregateClaim(bad)
		require.Equal(t, false, ok, "length %d", len(bad))
	}
}

// vectorClaims are the named claims of the vectors' covers table, by the slot, committee and bits
// each was made with: Silver's test claims (one byte of bits, the delimiter included), ours, one
// of another slot, one of another committee. "bits_zero" has no aggregate: its bits are cleared
// in the rank key.
func vectorClaims(v *aggregateVectors) map[string]struct {
	slot      primitives.Slot
	committee uint64
	bits      bitfield.Bitlist
} {
	type c = struct {
		slot      primitives.Slot
		committee uint64
		bits      bitfield.Bitlist
	}
	slot := primitives.Slot(v.Input.Slot)
	ours, _ := hex.DecodeString(v.Input.AggregationBits)
	return map[string]c{
		"bits_0001":             {slot, v.Input.Committee, bitfield.Bitlist{0b0001}},
		"bits_0011":             {slot, v.Input.Committee, bitfield.Bitlist{0b0011}},
		"bits_0110":             {slot, v.Input.Committee, bitfield.Bitlist{0b0110}},
		"bits_0111":             {slot, v.Input.Committee, bitfield.Bitlist{0b0111}},
		"bits_1001":             {slot, v.Input.Committee, bitfield.Bitlist{0b1001}},
		"bits_1111":             {slot, v.Input.Committee, bitfield.Bitlist{0b1111}},
		"ours":                  {slot, v.Input.Committee, ours},
		"bits_0111_slot_34":     {slot + 1, v.Input.Committee, bitfield.Bitlist{0b0111}},
		"bits_0111_committee_1": {slot, 1, bitfield.Bitlist{0b0111}},
	}
}

// Our claims of the covers table's aggregates are Silver's, and AggregateCovers gives Silver's
// table, row by row; AggregateVotes gives Silver's votes.
func TestAggregateCoversVectors(t *testing.T) {
	v := loadAggregateVectors(t)
	require.Equal(t, 10, len(v.Claims))
	require.Equal(t, 100, len(v.Covers))
	for name, c := range vectorClaims(v) {
		claim, ok := segmentgossip.AggregateClaim(vectorAggregateWith(v, c.slot, c.committee, c.bits))
		require.Equal(t, true, ok, name)
		require.Equal(t, v.Claims[name].RankKey, hex.EncodeToString(segmentgossip.AggregateRankKey(claim)), name)
	}
	for name, c := range v.Claims {
		require.Equal(t, c.Votes, segmentgossip.AggregateVotes(unhex(t, c.RankKey)), name)
	}
	for _, row := range v.Covers {
		held, added := unhex(t, v.Claims[row.Held].RankKey), unhex(t, v.Claims[row.New].RankKey)
		require.Equal(t, row.Covers, segmentgossip.AggregateCovers(held, added), "%s covers %s", row.Held, row.New)
	}
}

// Silver's rule, case by case (pq-silver mod.rs:183-187): the same slot and committee, a new claim
// with a vote, and every new vote held. The delimiter is a vote.
func TestAggregateCovers(t *testing.T) {
	v := loadAggregateVectors(t)
	rank := func(name string) []byte { return unhex(t, v.Claims[name].RankKey) }
	for _, tc := range []struct {
		held, new string
		want      bool
	}{
		{"bits_0111", "bits_0011", true},
		{"bits_0011", "bits_0110", false},
		{"bits_0111", "bits_0111", true},
		{"bits_0011", "bits_0011", true},
		{"bits_0111", "bits_0111_slot_34", false},
		{"bits_0111_slot_34", "bits_0111", false},
		{"bits_0111", "bits_0111_committee_1", false},
		{"bits_0111", "bits_zero", false},
		{"bits_zero", "bits_zero", false},
		{"bits_0111", "bits_1001", false},
		{"bits_1111", "bits_1001", true},
	} {
		require.Equal(t, tc.want, segmentgossip.AggregateCovers(rank(tc.held), rank(tc.new)), "%s covers %s", tc.held, tc.new)
	}
	// Rank keys of another length cover nothing and are covered by nothing.
	short := rank("bits_0111")[:v.RankKeyLen-1]
	require.Equal(t, false, segmentgossip.AggregateCovers(short, rank("bits_0011")))
	require.Equal(t, false, segmentgossip.AggregateCovers(rank("bits_0111"), short))
}

// The delimiter counts as a vote: three votes give 4.
func TestAggregateVotesCountTheDelimiter(t *testing.T) {
	v := loadAggregateVectors(t)
	claim, ok := segmentgossip.AggregateClaim(vectorAggregateWith(v, primitives.Slot(v.Input.Slot), v.Input.Committee, bitfield.Bitlist{0b1111}))
	require.Equal(t, true, ok)
	require.Equal(t, 4, segmentgossip.AggregateVotes(segmentgossip.AggregateRankKey(claim)))
}

// A claim has room for 257 bytes of aggregation bits, delimiter included: 2,048 bits fit, and
// 2,056 bits (258 bytes) give no claim. An aggregate without its parts has none either.
func TestAggregateClaimBitsBound(t *testing.T) {
	v := loadAggregateVectors(t)
	slot := primitives.Slot(v.Input.Slot)
	fits := bitfield.NewBitlist(2048)
	fits.SetBitAt(2047, true)
	require.Equal(t, 257, len(fits))
	claim, ok := segmentgossip.AggregateClaim(vectorAggregateWith(v, slot, v.Input.Committee, fits))
	require.Equal(t, true, ok)
	require.Equal(t, segmentgossip.AggregateClaimLen(), len(claim))

	over := bitfield.NewBitlist(2056)
	over.SetBitAt(0, true)
	require.Equal(t, 258, len(over))
	_, ok = segmentgossip.AggregateClaim(vectorAggregateWith(v, slot, v.Input.Committee, over))
	require.Equal(t, false, ok)

	_, ok = segmentgossip.AggregateClaim(nil)
	require.Equal(t, false, ok)
	agg := vectorAggregate(t, v)
	agg.Message.Aggregate.Data = nil
	_, ok = segmentgossip.AggregateClaim(agg)
	require.Equal(t, false, ok)
	agg = vectorAggregate(t, v)
	agg.Signature = agg.Signature[:2403]
	_, ok = segmentgossip.AggregateClaim(agg)
	require.Equal(t, false, ok)
}
