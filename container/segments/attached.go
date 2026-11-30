package segments

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
)

// The attached layout is the frame of a body that no block commits to, a signed aggregate's: the
// payload's Chunk (seacast-lite.md §2) without slot and beacon_block_root, as seacast-rs's
// Layout::Attached writes it (crates/seacast-gossipsub/src/payload.rs at 8bfb7ce645).
//
//	 0  group                Bytes32, sha256(0x03 || group_id)
//	32  descriptor           SegmentDescriptor (51 bytes)
//	83  index                uint32
//	87  offset of proof      uint32, = 95
//	91  offset of data       uint32
//	95  proof                List[Bytes32, MaxProofDepth]
//	    data                 ByteList[MaxWireSegmentSize]
//
// The group key binds the descriptor alone, so a body is one group whenever it is sent. On the
// wire an attachment precedes the frame; it is not the chunk's, and neither the frame a node keeps
// nor the chunk's id depends on it.
const (
	attachedGroupAt      = 0
	attachedDescriptorAt = 32
	attachedIndexAt      = attachedDescriptorAt + descriptorFixedLen + digestSize
	attachedProofAtAt    = attachedIndexAt + 4
	attachedDataAtAt     = attachedProofAtAt + 4
	// AttachedFixedLen is the attached frame's fixed part: its fields up to the two offsets.
	AttachedFixedLen = attachedDataAtAt + 4
)

// AttachedGroupKey is the key of the group with id gid in the attached layout: sha256(0x03 || gid),
// with no slot.
func AttachedGroupKey(gid []byte) []byte {
	h := sha256.New()
	h.Write([]byte{groupKeyPrefix})
	h.Write(gid)
	return h.Sum(nil)
}

// WithAttachedKey sets the segments' group key in the attached layout, in place: what a publisher
// adds to the segments Build cut. The slot and block root stay unset.
func WithAttachedKey(segs []*SegmentMessage, h Hasher) error {
	var key []byte
	for _, m := range segs {
		if m == nil || m.Descriptor == nil {
			return fmt.Errorf("%w: nil descriptor", ErrDescriptorMismatch)
		}
		if key == nil {
			key = AttachedGroupKey(m.Descriptor.GroupID(h))
		}
		m.Group = bytes.Clone(key)
	}
	return nil
}

// VerifyAttachedGroupKey checks that the segment's group key is its descriptor's in the attached
// layout.
func (m *SegmentMessage) VerifyAttachedGroupKey(h Hasher) error {
	if m.Descriptor == nil {
		return fmt.Errorf("%w: nil descriptor", ErrDescriptorMismatch)
	}
	if !bytes.Equal(m.Group, AttachedGroupKey(m.Descriptor.GroupID(h))) {
		return fmt.Errorf("%w: the group key is not the descriptor's", ErrGroupKey)
	}
	return nil
}

// MarshalAttached encodes the segment as an attached frame, refusing what the frame cannot carry,
// as ToProto does for the payload's.
func (m *SegmentMessage) MarshalAttached() ([]byte, error) {
	d := m.Descriptor
	if d == nil {
		return nil, fmt.Errorf("%w: nil descriptor", ErrDescriptorMismatch)
	}
	if len(m.Proof) > MaxProofDepth {
		return nil, fmt.Errorf("%w: %d elements", ErrProofCount, len(m.Proof))
	}
	if len(m.Data) > MaxWireSegmentSize {
		return nil, fmt.Errorf("%w: %d bytes", ErrSegmentSize, len(m.Data))
	}
	if len(m.Group) != digestSize {
		return nil, fmt.Errorf("%w: group %d bytes, want %d", ErrWireField, len(m.Group), digestSize)
	}
	if len(d.Root) != digestSize {
		return nil, fmt.Errorf("%w: root has %d bytes, want %d", ErrProofDigestSize, len(d.Root), digestSize)
	}
	dataAt := AttachedFixedLen + digestSize*len(m.Proof)
	frame := make([]byte, 0, dataAt+len(m.Data))
	frame = append(frame, m.Group...)
	frame = append(frame, d.MarshalCanonical()...)
	frame = binary.LittleEndian.AppendUint32(frame, m.Index)
	frame = binary.LittleEndian.AppendUint32(frame, AttachedFixedLen)
	frame = binary.LittleEndian.AppendUint32(frame, uint32(dataAt))
	for _, p := range m.Proof {
		if len(p) != digestSize {
			return nil, fmt.Errorf("%w: %d bytes, want %d", ErrProofDigestSize, len(p), digestSize)
		}
		frame = append(frame, p...)
	}
	return append(frame, m.Data...), nil
}

// UnmarshalAttached reads an attached frame and returns the hasher its descriptor names. It refuses
// what seacast-rs's Layout::split refuses (a frame shorter than its fixed part, a proof offset other
// than AttachedFixedLen, a data offset that is not past whole digests, more than MaxProofDepth
// digests, data over MaxWireSegmentSize) and, as FromProto does, an unknown hash id. The slot and
// block root are left unset: the frame has none.
func UnmarshalAttached(frame []byte) (*SegmentMessage, Hasher, error) {
	if len(frame) < AttachedFixedLen {
		return nil, nil, fmt.Errorf("%w: frame of %d bytes, fixed part %d", ErrWireField, len(frame), AttachedFixedLen)
	}
	proofAt := binary.LittleEndian.Uint32(frame[attachedProofAtAt:])
	dataAt := uint64(binary.LittleEndian.Uint32(frame[attachedDataAtAt:]))
	if proofAt != AttachedFixedLen {
		return nil, nil, fmt.Errorf("%w: proof offset %d, want %d", ErrWireField, proofAt, AttachedFixedLen)
	}
	if dataAt < AttachedFixedLen || dataAt > uint64(len(frame)) || (dataAt-AttachedFixedLen)%digestSize != 0 {
		return nil, nil, fmt.Errorf("%w: data offset %d in a frame of %d bytes", ErrWireField, dataAt, len(frame))
	}
	digests := int(dataAt-AttachedFixedLen) / digestSize
	if digests > MaxProofDepth {
		return nil, nil, fmt.Errorf("%w: %d, max %d", ErrProofCount, digests, MaxProofDepth)
	}
	data := frame[dataAt:]
	if len(data) > MaxWireSegmentSize {
		return nil, nil, fmt.Errorf("%w: %d bytes", ErrSegmentSize, len(data))
	}
	desc := frame[attachedDescriptorAt:attachedIndexAt]
	h, err := HasherByID(HashID(desc[1]))
	if err != nil {
		return nil, nil, err
	}
	if h.Size() != digestSize {
		return nil, nil, fmt.Errorf("%w: hash of %d bytes, want %d", ErrDescriptorMismatch, h.Size(), digestSize)
	}
	proof := make([][]byte, digests)
	for i := range proof {
		at := AttachedFixedLen + i*digestSize
		proof[i] = bytes.Clone(frame[at : at+digestSize])
	}
	return &SegmentMessage{
		Group: bytes.Clone(frame[attachedGroupAt:attachedDescriptorAt]),
		Descriptor: &Descriptor{
			Version:     desc[0],
			HashID:      HashID(desc[1]),
			Encoding:    Encoding(desc[2]),
			Count:       binary.LittleEndian.Uint32(desc[3:7]),
			SegmentSize: binary.LittleEndian.Uint32(desc[7:11]),
			TotalLength: binary.LittleEndian.Uint64(desc[11:19]),
			Root:        bytes.Clone(desc[descriptorFixedLen:]),
		},
		Index: binary.LittleEndian.Uint32(frame[attachedIndexAt:]),
		Proof: proof,
		Data:  bytes.Clone(data),
	}, h, nil
}
