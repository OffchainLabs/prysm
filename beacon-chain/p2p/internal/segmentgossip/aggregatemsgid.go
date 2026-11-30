package segmentgossip

import (
	"crypto/sha256"
	"encoding/binary"

	"github.com/OffchainLabs/prysm/v7/config/params"
)

// Byte layout of the attached frame (segments.MarshalAttached), as far as the id reads it: the group
// key at its head, the index, and the proof's offset word, which is the fixed part's length.
const (
	attachedIndexAt   = 83
	attachedProofAtAt = 87
	attachedFixedLen  = 95
)

// AggregateMessageID returns the id of a message on the aggregate segment topic, topic being the
// full topic string and decoded the message's snappy-decoded data: the chunk's group key (32) ||
// index (4) || content id (20), as pq-silver f06eaec1c2 computes it (seacast-rs message_id_of and
// chunk_id at 8bfb7ce645). The content id is the Altair one of the frame alone,
//
//	sha256(MESSAGE_DOMAIN_VALID_SNAPPY || uint64_le(len(topic)) || topic || frame)[:20],
//
// so a chunk's message with its claim and without has one id. The second result is false when the
// data does not split into an attachment and a frame, or the frame is not an attached frame by its
// length and proof offset; the caller then keeps the content id of the whole data, as the payload's
// segment topic does.
func AggregateMessageID(topic string, decoded []byte) (string, bool) {
	_, frame, ok := SplitAttached(decoded)
	if !ok || len(frame) < attachedFixedLen ||
		binary.LittleEndian.Uint32(frame[attachedProofAtAt:attachedProofAtAt+4]) != attachedFixedLen {
		return "", false
	}
	h := sha256.New()
	h.Write(params.BeaconConfig().MessageDomainValidSnappy[:])
	h.Write(binary.LittleEndian.AppendUint64(nil, uint64(len(topic))))
	h.Write([]byte(topic))
	h.Write(frame)
	id := make([]byte, 0, MessageIDLen)
	id = append(id, frame[:32]...)
	id = append(id, frame[attachedIndexAt:attachedIndexAt+4]...)
	id = append(id, h.Sum(nil)[:contentIDLen]...)
	return string(id), true
}
