package segmentgossip

import (
	"encoding/binary"
	"math"
)

// A message of the aggregate segment topic, decompressed, is
//
//	uint16 LE length || attachment || frame
//
// as seacast-rs's attach and split_attached write and read it (crates/seacast-gossipsub/src/payload.rs
// at 8bfb7ce645). The frame is the attached layout's (segments.MarshalAttached), and the attachment is
// the aggregator's claim (AggregateClaim) or nothing. The chunk is the frame: its id, and the frame a
// node keeps and rebuilds, are the same with or without the attachment.

// MaxAttachment is the bound on an attachment.
const MaxAttachment = math.MaxUint16

// Attach returns the message of frame with attachment before it. An attachment over MaxAttachment
// bytes has no message; Attach returns nil for it.
func Attach(attachment, frame []byte) []byte {
	if len(attachment) > MaxAttachment {
		return nil
	}
	msg := make([]byte, 0, 2+len(attachment)+len(frame))
	msg = binary.LittleEndian.AppendUint16(msg, uint16(len(attachment)))
	msg = append(msg, attachment...)
	return append(msg, frame...)
}

// SplitAttached returns a message's attachment and frame, which share its bytes. The third result
// is false for a message too short for its length prefix or for the attachment that prefix names.
func SplitAttached(msg []byte) (attachment, frame []byte, ok bool) {
	if len(msg) < 2 {
		return nil, nil, false
	}
	n := int(binary.LittleEndian.Uint16(msg))
	if len(msg)-2 < n {
		return nil, nil, false
	}
	return msg[2 : 2+n], msg[2+n:], true
}
