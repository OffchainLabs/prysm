package segmentgossip_test

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"testing"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/p2p/internal/segmentgossip"
	"github.com/OffchainLabs/prysm/v7/container/segments"
	"github.com/OffchainLabs/prysm/v7/testing/require"
)

// vectorFrames are V2's frames: the vectors' compressed body cut as pq-silver cuts it, each checked
// against the vectors' sha256 of the frame.
func vectorFrames(t *testing.T, v *aggregateVectors) [][]byte {
	t.Helper()
	body := unhex(t, v.CompressedBody)
	h, err := segments.HasherByID(segments.HashSHA256)
	require.NoError(t, err)
	k := (v.InputSSZLen + 16<<10 - 1) / (16 << 10)
	segs, err := segments.Build(body, segments.Layout{SegmentSize: (len(body) + k - 1) / k, Hasher: h, Encoding: segments.EncodingSnappy, Parity: k})
	require.NoError(t, err)
	require.NoError(t, segments.WithAttachedKey(segs, h))
	require.Equal(t, len(v.FrameSha256), len(segs))
	frames := make([][]byte, len(segs))
	for i, m := range segs {
		frames[i], err = m.MarshalAttached()
		require.NoError(t, err)
		sum := sha256.Sum256(frames[i])
		require.Equal(t, v.FrameSha256[i], hex.EncodeToString(sum[:]), "frame %d", i)
	}
	return frames
}

// spec20 is the Altair content id of data on topic: the first 20 bytes of
// sha256([1,0,0,0] || uint64_le(len(topic)) || topic || data).
func spec20(topic string, data []byte) string {
	h := sha256.New()
	h.Write([]byte{1, 0, 0, 0})
	h.Write(binary.LittleEndian.AppendUint64(nil, uint64(len(topic))))
	h.Write([]byte(topic))
	h.Write(data)
	return string(h.Sum(nil)[:20])
}

// V3's id comes out for both messages of frame 0, the claimed and the plain, and every frame's id is
// the vectors': group key, index, then the content id of the frame.
func TestAggregateMessageIDVectors(t *testing.T) {
	v := loadAggregateVectors(t)
	frame0 := unhex(t, v.Frame0)
	for _, msg := range [][]byte{unhex(t, v.Message0Claimed), unhex(t, v.Message0Plain)} {
		id, ok := segmentgossip.AggregateMessageID(v.Topic, msg)
		require.Equal(t, true, ok)
		require.Equal(t, segmentgossip.MessageIDLen, len(id))
		require.Equal(t, v.MessageID0, hex.EncodeToString([]byte(id)))
		require.Equal(t, string(frame0[:32]), id[:32])
	}
	claim := unhex(t, v.Claim)
	for i, frame := range vectorFrames(t, v) {
		for _, attachment := range [][]byte{nil, claim} {
			id, ok := segmentgossip.AggregateMessageID(v.Topic, segmentgossip.Attach(attachment, frame))
			require.Equal(t, true, ok)
			require.Equal(t, v.MessageIDs[i], hex.EncodeToString([]byte(id)), "frame %d, attachment of %d bytes", i, len(attachment))
		}
	}
}

// The content id hashes the frame, not the decompressed message: V3's content id is the frame's,
// and the claimed message's own hash is another.
func TestAggregateMessageIDHashesTheFrame(t *testing.T) {
	v := loadAggregateVectors(t)
	frame0, claimed := unhex(t, v.Frame0), unhex(t, v.Message0Claimed)
	id, ok := segmentgossip.AggregateMessageID(v.Topic, claimed)
	require.Equal(t, true, ok)
	require.Equal(t, v.ContentID0, hex.EncodeToString([]byte(id[segmentgossip.ClaimLen:])))
	require.Equal(t, spec20(v.Topic, frame0), id[segmentgossip.ClaimLen:])
	require.NotEqual(t, spec20(v.Topic, claimed), id[segmentgossip.ClaimLen:])
	require.NotEqual(t, spec20(v.Topic, unhex(t, v.Message0Plain)), id[segmentgossip.ClaimLen:])
}

// A message that does not split, or whose frame is not an attached frame, has no structured id:
// the caller falls back to the content id over the whole decompressed body, as the payload's does.
func TestAggregateMessageIDFallback(t *testing.T) {
	v := loadAggregateVectors(t)
	frame0, claim := unhex(t, v.Frame0), unhex(t, v.Claim)
	payloadShaped := append([]byte{}, frame0...)
	binary.LittleEndian.PutUint32(payloadShaped[87:91], 135)
	for name, msg := range map[string][]byte{
		"empty":                        nil,
		"one byte":                     {0},
		"length past the end":          {9, 0, 1},
		"claim and a short frame":      segmentgossip.Attach(claim, frame0[:94]),
		"claim and no frame":           segmentgossip.Attach(claim, nil),
		"a frame without its prefix":   frame0,
		"a proof offset other than 95": segmentgossip.Attach(nil, payloadShaped),
	} {
		_, ok := segmentgossip.AggregateMessageID(v.Topic, msg)
		require.Equal(t, false, ok, name)
	}
}
