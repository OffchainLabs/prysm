package segmentgossip

import (
	"encoding/binary"
	"math/bits"

	fieldparams "github.com/OffchainLabs/prysm/v7/config/fieldparams"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
)

// An aggregate's claim, as pq-silver f06eaec1c2 makes and reads it (crates/gossip/src/handler/seacast/mod.rs:84-187):
// what an aggregate's chunks carry beside the frame, to a peer not known to have it.
//
//	version            uint8, = 1
//	aggregator_index   uint64
//	data               AttestationData (128 bytes)
//	committee_bits     Bitvector[MAX_COMMITTEES_PER_SLOT_PQ]
//	aggregation_bits   the bitlist of one committee with its delimiter, zero padded to 257 bytes
//	signature          the aggregate's own XMSS signature
//
// It is 2,799 bytes on the minimal preset (1 byte of committee bits) and 2,800 on mainnet (2). It
// is not part of a chunk, and nothing in it is verified: it is its sender's word until the group
// decodes, as the group's rank is.
//
// The claim's rank key is slot || committee_bits || aggregation_bits, and it orders the aggregates
// of a slot and committee (AggregateCovers).
const (
	aggregateClaimVersion = 1
	// aggregateClaimBits is the room for aggregation_bits: one committee's bitlist with its
	// delimiter, MAX_VALIDATORS_PER_COMMITTEE / 8 + 1 bytes.
	aggregateClaimBits = 2048/8 + 1
	aggregateDataLen   = 128
	aggregateClaimData = 1 + 8
	aggregateClaimComm = aggregateClaimData + aggregateDataLen
)

// committeeBitsLen is the preset's width of committee_bits.
func committeeBitsLen() int { return len(ethpb.NewCommitteeBitsPQ()) }

// AggregateClaimLen is the length of an aggregate's claim on the preset the node is built for.
func AggregateClaimLen() int {
	return aggregateClaimComm + committeeBitsLen() + aggregateClaimBits + fieldparams.XMSSSignatureLength
}

// AggregateRankKeyLen is the length of a claim's rank key on the preset the node is built for.
func AggregateRankKeyLen() int { return 8 + committeeBitsLen() + aggregateClaimBits }

// aggregateVotesAt is where the aggregation bits start in a rank key.
func aggregateVotesAt() int { return 8 + committeeBitsLen() }

// AggregateClaim returns the claim of a signed aggregate. The second result is false for an
// aggregate that has none: one whose aggregation bits are longer than 257 bytes, which a claim has
// no room for, or one missing a part. Such an aggregate goes whole.
func AggregateClaim(signed *ethpb.SignedAggregateAttestationAndProofPQ) ([]byte, bool) {
	if signed == nil || signed.Message == nil || signed.Message.Aggregate == nil || signed.Message.Aggregate.Data == nil {
		return nil, false
	}
	agg := signed.Message.Aggregate
	committee := []byte(agg.CommitteeBits)
	aggBits := []byte(agg.AggregationBits)
	if len(committee) != committeeBitsLen() || len(aggBits) > aggregateClaimBits ||
		len(signed.Signature) != fieldparams.XMSSSignatureLength {
		return nil, false
	}
	data, err := agg.Data.MarshalSSZ()
	if err != nil || len(data) != aggregateDataLen {
		return nil, false
	}
	claim := make([]byte, AggregateClaimLen())
	claim[0] = aggregateClaimVersion
	binary.LittleEndian.PutUint64(claim[1:aggregateClaimData], uint64(signed.Message.AggregatorIndex))
	copy(claim[aggregateClaimData:aggregateClaimComm], data)
	at := aggregateClaimComm
	at += copy(claim[at:], committee)
	copy(claim[at:at+aggregateClaimBits], aggBits)
	copy(claim[at+aggregateClaimBits:], signed.Signature)
	return claim, true
}

// ReadAggregateClaim returns a received attachment as a claim: one of version 1 and the preset's
// length. The second result is false for anything else, which a node reads as no claim.
func ReadAggregateClaim(attachment []byte) ([]byte, bool) {
	if len(attachment) != AggregateClaimLen() || attachment[0] != aggregateClaimVersion {
		return nil, false
	}
	return attachment, true
}

// AggregateRankKey returns the rank key of a claim of the preset's length: the slot, the first
// field of AttestationData, then the committee and aggregation bits.
func AggregateRankKey(claim []byte) []byte {
	cb := committeeBitsLen()
	key := make([]byte, 0, AggregateRankKeyLen())
	key = append(key, claim[aggregateClaimData:aggregateClaimData+8]...)
	return append(key, claim[aggregateClaimComm:aggregateClaimComm+cb+aggregateClaimBits]...)
}

// AggregateCovers reports whether the aggregate of the rank key held has every vote of the
// aggregate of the rank key added, on the same slot and committee (pq-silver mod.rs:183-187). The
// new key must have a vote, and the bitlist's delimiter counts as one. Keys not of the preset's
// length cover nothing.
func AggregateCovers(held, added []byte) bool {
	n, at := AggregateRankKeyLen(), aggregateVotesAt()
	if len(held) != n || len(added) != n || string(held[:at]) != string(added[:at]) {
		return false
	}
	voted := false
	for i := at; i < n; i++ {
		if added[i]&^held[i] != 0 {
			return false
		}
		voted = voted || added[i] != 0
	}
	return voted
}

// AggregateVotes counts the set bits of a rank key's aggregation bits, the delimiter among them,
// as pq-silver's votes() does (store.rs:213-215).
func AggregateVotes(rankKey []byte) int {
	at := aggregateVotesAt()
	if len(rankKey) < at {
		return 0
	}
	n := 0
	for _, b := range rankKey[at:] {
		n += bits.OnesCount8(b)
	}
	return n
}
