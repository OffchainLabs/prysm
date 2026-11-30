package segmentgossip_test

import (
	"bytes"
	"testing"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/p2p/internal/segmentgossip"
	"github.com/OffchainLabs/prysm/v7/container/segments"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"github.com/golang/snappy"
)

// A message of the aggregate segment topic is uint16 LE len || attachment || frame (seacast-rs
// attach, split_attached).
func TestAttachAndSplit(t *testing.T) {
	frame := []byte{0xaa, 0xbb, 0xcc}
	plain := segmentgossip.Attach(nil, frame)
	require.DeepEqual(t, []byte{0, 0, 0xaa, 0xbb, 0xcc}, plain)
	att, f, ok := segmentgossip.SplitAttached(plain)
	require.Equal(t, true, ok)
	require.Equal(t, 0, len(att))
	require.DeepEqual(t, frame, f)

	claimed := segmentgossip.Attach([]byte{1, 2}, frame)
	require.DeepEqual(t, []byte{2, 0, 1, 2, 0xaa, 0xbb, 0xcc}, claimed)
	att, f, ok = segmentgossip.SplitAttached(claimed)
	require.Equal(t, true, ok)
	require.DeepEqual(t, []byte{1, 2}, att)
	require.DeepEqual(t, frame, f)

	// The length names 9 bytes, and one follows.
	_, _, ok = segmentgossip.SplitAttached([]byte{9, 0, 1})
	require.Equal(t, false, ok)
	for _, short := range [][]byte{nil, {}, {0}} {
		_, _, ok = segmentgossip.SplitAttached(short)
		require.Equal(t, false, ok)
	}
	// An attachment and no frame splits; the frame's own reader refuses the empty frame.
	att, f, ok = segmentgossip.SplitAttached([]byte{1, 0, 7})
	require.Equal(t, true, ok)
	require.DeepEqual(t, []byte{7}, att)
	require.Equal(t, 0, len(f))
}

// The frame reads back the same with and without an attachment of 300 bytes (seacast-rs
// an_attached_layout_has_no_context).
func TestAttachedFrameIndependentOfAttachment(t *testing.T) {
	v := loadAggregateVectors(t)
	frame := unhex(t, v.Frame0)
	want, _, err := segments.UnmarshalAttached(frame)
	require.NoError(t, err)
	for _, attachment := range [][]byte{nil, bytes.Repeat([]byte{0xee}, 300)} {
		_, f, ok := segmentgossip.SplitAttached(segmentgossip.Attach(attachment, frame))
		require.Equal(t, true, ok)
		got, _, err := segments.UnmarshalAttached(f)
		require.NoError(t, err)
		require.DeepEqual(t, want, got)
	}
}

// V3's two messages of frame 0 are ours: the claimed one splits into the claim and frame 0, the
// plain one into nothing and frame 0, and Attach makes both again.
func TestAttachedMessageVectors(t *testing.T) {
	v := loadAggregateVectors(t)
	frame, claim := unhex(t, v.Frame0), unhex(t, v.Claim)
	claimed, plain := unhex(t, v.Message0Claimed), unhex(t, v.Message0Plain)
	require.DeepEqual(t, claimed, segmentgossip.Attach(claim, frame))
	require.DeepEqual(t, plain, segmentgossip.Attach(nil, frame))
	att, f, ok := segmentgossip.SplitAttached(claimed)
	require.Equal(t, true, ok)
	require.DeepEqual(t, claim, att)
	require.DeepEqual(t, frame, f)
	_, ok = segmentgossip.ReadAggregateClaim(att)
	require.Equal(t, true, ok)
}

// Whether Go's snappy compresses the vectors' input to the bytes Rust's does is recorded, not
// required: the group a Prysm node builds of its own aggregate is then Silver's
// group of the same aggregate, or another one of the same body.
func TestAggregateSnappyAgainstRust(t *testing.T) {
	v := loadAggregateVectors(t)
	ssz, err := vectorAggregate(t, v).MarshalSSZ()
	require.NoError(t, err)
	goBody := snappy.Encode(nil, ssz)
	rust := unhex(t, v.CompressedBody)
	t.Logf("preset %s: Go's snappy gives %d bytes, Rust's %d; equal: %v", v.Preset, len(goBody), len(rust), bytes.Equal(goBody, rust))
	back, err := snappy.Decode(nil, rust)
	require.NoError(t, err)
	require.DeepEqual(t, ssz, back)
}
