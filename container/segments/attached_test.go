package segments

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"testing"

	"github.com/OffchainLabs/prysm/v7/testing/require"
)

// attachedGroup cuts msg as a coded group with the attached layout's key set.
func attachedGroup(t *testing.T, msg []byte) []*SegmentMessage {
	t.Helper()
	h, err := HasherByID(HashSHA256)
	require.NoError(t, err)
	segs, err := Build(msg, Layout{SegmentSize: 100, Hasher: h, Encoding: EncodingSnappy, Parity: 3})
	require.NoError(t, err)
	require.NoError(t, WithAttachedKey(segs, h))
	return segs
}

// The attached layout's group key is sha256(0x03 || group_id), with no slot (seacast-rs
// Layout::Attached.group_key).
func TestAttachedGroupKey(t *testing.T) {
	gid := bytes.Repeat([]byte{0x5a}, 32)
	want := sha256.Sum256(append([]byte{0x03}, gid...))
	require.DeepEqual(t, want[:], AttachedGroupKey(gid))

	segs := attachedGroup(t, bytes.Repeat([]byte{7, 8, 9}, 100))
	h, err := HasherByID(HashSHA256)
	require.NoError(t, err)
	for _, m := range segs {
		require.DeepEqual(t, AttachedGroupKey(m.Descriptor.GroupID(h)), m.Group)
		require.NoError(t, m.VerifyAttachedGroupKey(h))
	}
	m := segs[0]
	m.Group = bytes.Clone(m.Group)
	m.Group[0] ^= 1
	require.ErrorIs(t, m.VerifyAttachedGroupKey(h), ErrGroupKey)
}

// An attached frame is the payload's Chunk without slot and beacon_block_root: the group key, the
// 51-byte descriptor, the index, then the offsets of the proof (95) and of the data.
func TestAttachedFrameLayout(t *testing.T) {
	segs := attachedGroup(t, bytes.Repeat([]byte{1, 2, 3, 4, 5}, 90))
	require.Equal(t, 95, AttachedFixedLen)
	for _, m := range segs {
		frame, err := m.MarshalAttached()
		require.NoError(t, err)
		require.DeepEqual(t, m.Group, frame[:32])
		require.DeepEqual(t, m.Descriptor.MarshalCanonical(), frame[32:83])
		require.Equal(t, m.Index, binary.LittleEndian.Uint32(frame[83:87]))
		require.Equal(t, uint32(95), binary.LittleEndian.Uint32(frame[87:91]))
		dataAt := 95 + 32*len(m.Proof)
		require.Equal(t, uint32(dataAt), binary.LittleEndian.Uint32(frame[91:95]))
		for i, p := range m.Proof {
			require.DeepEqual(t, p, frame[95+32*i:95+32*(i+1)])
		}
		require.DeepEqual(t, m.Data, frame[dataAt:])

		back, h, err := UnmarshalAttached(frame)
		require.NoError(t, err)
		require.Equal(t, HashSHA256, h.ID())
		require.DeepEqual(t, m.Group, back.Group)
		require.DeepEqual(t, m.Descriptor, back.Descriptor)
		require.Equal(t, m.Index, back.Index)
		require.DeepEqual(t, m.Proof, back.Proof)
		require.DeepEqual(t, m.Data, back.Data)
		require.NoError(t, back.Verify(h))
		require.NoError(t, back.VerifyAttachedGroupKey(h))
	}
}

// UnmarshalAttached refuses what is not an attached frame, as seacast-rs Layout::split does: too
// short, a proof offset other than 95, a data offset before it or inside a digest, more than 14
// digests, data over MaxWireSegmentSize; and, as FromProto does, an unknown hash id.
func TestUnmarshalAttachedRefuses(t *testing.T) {
	segs := attachedGroup(t, bytes.Repeat([]byte{9, 8, 7}, 150))
	frame, err := segs[1].MarshalAttached()
	require.NoError(t, err)
	_, _, err = UnmarshalAttached(frame)
	require.NoError(t, err)
	require.NotEqual(t, 0, len(segs[1].Proof))

	put32 := func(b []byte, at int, v uint32) []byte {
		out := bytes.Clone(b)
		binary.LittleEndian.PutUint32(out[at:at+4], v)
		return out
	}
	dataAt := binary.LittleEndian.Uint32(frame[91:95])
	hashID := bytes.Clone(frame)
	hashID[33] = 0x7f
	for name, bad := range map[string][]byte{
		"empty":                    nil,
		"short":                    frame[:94],
		"proof offset 96":          put32(frame, 87, 96),
		"proof offset 135":         put32(frame, 87, 135),
		"data offset before 95":    put32(frame, 91, 94),
		"data offset in a digest":  put32(frame, 91, dataAt-1),
		"data offset past the end": put32(frame, 91, uint32(len(frame)+1)),
		"unknown hash id":          hashID,
	} {
		_, _, err := UnmarshalAttached(bad)
		require.NotNil(t, err, name)
	}

	deep := &SegmentMessage{Group: segs[1].Group, Descriptor: segs[1].Descriptor, Index: 1, Data: []byte{1}}
	for range MaxProofDepth + 1 {
		deep.Proof = append(deep.Proof, bytes.Repeat([]byte{1}, 32))
	}
	_, err = deep.MarshalAttached()
	require.ErrorIs(t, err, ErrProofCount)
	deep.Proof = deep.Proof[:MaxProofDepth]
	ok, err := deep.MarshalAttached()
	require.NoError(t, err)
	tooDeep := append(put32(ok[:95], 91, uint32(95+32*(MaxProofDepth+1))), ok[95:95+32*MaxProofDepth]...)
	tooDeep = append(tooDeep, bytes.Repeat([]byte{2}, 32)...)
	tooDeep = append(tooDeep, 1)
	_, _, err = UnmarshalAttached(tooDeep)
	require.ErrorIs(t, err, ErrProofCount)

	big := &SegmentMessage{Group: segs[1].Group, Descriptor: segs[1].Descriptor, Index: 1, Data: make([]byte, MaxWireSegmentSize+1)}
	_, err = big.MarshalAttached()
	require.ErrorIs(t, err, ErrSegmentSize)
	big.Data = big.Data[:MaxWireSegmentSize]
	okBig, err := big.MarshalAttached()
	require.NoError(t, err)
	_, _, err = UnmarshalAttached(append(okBig, 0))
	require.ErrorIs(t, err, ErrSegmentSize)
}
