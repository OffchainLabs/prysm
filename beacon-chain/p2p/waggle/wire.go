package waggle

import (
	"bufio"
	"encoding/binary"
	"errors"
	"fmt"
	"io"

	"google.golang.org/protobuf/encoding/protowire"
)

const (
	fieldTopicID        protowire.Number = 1 // TopicSubscription.topicID
	fieldObjectID       protowire.Number = 2 // ObjectPieces.objectID
	fieldPiecesMetadata protowire.Number = 3 // ObjectPieces.piecesMetadata
	fieldPieces         protowire.Number = 4 // ObjectPieces.pieces
)

var (
	// ErrMessageTooLarge is returned when a frame announces a length above the limit.
	ErrMessageTooLarge = errors.New("waggle message too large")

	// ErrMissingField is returned when a required protobuf field is absent.
	ErrMissingField = errors.New("missing required field")
)

// Message is one ObjectPieces message: the pieces of one object, sent on the stream of a topic.
//
// Waggle does not interpret any of its fields. A nil Metadata or Pieces is absent from the wire,
// while a non-nil empty slice is present and empty: the two are distinct, as in the protobuf schema.
type Message struct {
	ObjectID []byte // objectID, required
	Metadata []byte // piecesMetadata, nil when absent
	Pieces   []byte // pieces, nil when absent
}

// marshalSubscription encodes a TopicSubscription message.
func marshalSubscription(topic string) []byte {
	b := make([]byte, 0, len(topic)+protowire.SizeVarint(uint64(len(topic)))+1)
	b = protowire.AppendTag(b, fieldTopicID, protowire.BytesType)

	return protowire.AppendBytes(b, []byte(topic))
}

// unmarshalSubscription decodes a TopicSubscription message and returns its topic.
func unmarshalSubscription(b []byte) (string, error) {
	topic := []byte(nil)
	if err := walkFields(b, func(num protowire.Number, value []byte) {
		if num == fieldTopicID {
			topic = value
		}
	}); err != nil {
		return "", fmt.Errorf("decode topic subscription: %w", err)
	}

	if topic == nil {
		return "", fmt.Errorf("decode topic subscription: topicID: %w", ErrMissingField)
	}

	return string(topic), nil
}

// marshal encodes the message as an ObjectPieces protobuf message.
func (m *Message) marshal() []byte {
	size := protowire.SizeTag(fieldObjectID) + protowire.SizeBytes(len(m.ObjectID))
	if m.Metadata != nil {
		size += protowire.SizeTag(fieldPiecesMetadata) + protowire.SizeBytes(len(m.Metadata))
	}

	if m.Pieces != nil {
		size += protowire.SizeTag(fieldPieces) + protowire.SizeBytes(len(m.Pieces))
	}

	b := make([]byte, 0, size)
	b = protowire.AppendTag(b, fieldObjectID, protowire.BytesType)
	b = protowire.AppendBytes(b, m.ObjectID)
	if m.Metadata != nil {
		b = protowire.AppendTag(b, fieldPiecesMetadata, protowire.BytesType)
		b = protowire.AppendBytes(b, m.Metadata)
	}

	if m.Pieces != nil {
		b = protowire.AppendTag(b, fieldPieces, protowire.BytesType)
		b = protowire.AppendBytes(b, m.Pieces)
	}

	return b
}

// unmarshalMessage decodes an ObjectPieces protobuf message.
// The returned slices are copies: they do not alias b.
func unmarshalMessage(b []byte) (*Message, error) {
	m := &Message{}
	if err := walkFields(b, func(num protowire.Number, value []byte) {
		switch num {
		case fieldObjectID:
			m.ObjectID = append([]byte{}, value...)
		case fieldPiecesMetadata:
			m.Metadata = append([]byte{}, value...)
		case fieldPieces:
			m.Pieces = append([]byte{}, value...)
		}
	}); err != nil {
		return nil, fmt.Errorf("decode object pieces: %w", err)
	}

	if m.ObjectID == nil {
		return nil, fmt.Errorf("decode object pieces: objectID: %w", ErrMissingField)
	}

	return m, nil
}

// walkFields calls fn with the number and the value of each length-delimited field of the protobuf message b.
// Fields of other wire types are skipped, as protobuf decoders skip unknown fields.
// A non-empty value never aliases a later value, and an empty value is a non-nil empty slice.
func walkFields(b []byte, fn func(num protowire.Number, value []byte)) error {
	for len(b) > 0 {
		num, typ, n := protowire.ConsumeTag(b)
		if n < 0 {
			return fmt.Errorf("consume tag: %w", protowire.ParseError(n))
		}
		b = b[n:]

		if typ != protowire.BytesType {
			n = protowire.ConsumeFieldValue(num, typ, b)
			if n < 0 {
				return fmt.Errorf("skip field %d: %w", num, protowire.ParseError(n))
			}
			b = b[n:]
			continue
		}

		value, n := protowire.ConsumeBytes(b)
		if n < 0 {
			return fmt.Errorf("consume field %d: %w", num, protowire.ParseError(n))
		}

		if value == nil {
			value = []byte{}
		}

		fn(num, value)
		b = b[n:]
	}

	return nil
}

// writeFrame writes body to w, prefixed with its length as an unsigned varint.
func writeFrame(w io.Writer, body []byte) error {
	frame := make([]byte, 0, binary.MaxVarintLen64+len(body))
	frame = binary.AppendUvarint(frame, uint64(len(body)))
	frame = append(frame, body...)
	if _, err := w.Write(frame); err != nil {
		return fmt.Errorf("write frame: %w", err)
	}

	return nil
}

// readFrame reads one frame from r: an unsigned varint length, followed by that many bytes.
// It checks the length against maxSize before it allocates the body.
func readFrame(r *bufio.Reader, maxSize int) ([]byte, error) {
	size, err := binary.ReadUvarint(r)
	if err != nil {
		return nil, fmt.Errorf("read frame length: %w", err)
	}

	if size > uint64(maxSize) {
		return nil, fmt.Errorf("frame of %d bytes, limit %d: %w", size, maxSize, ErrMessageTooLarge)
	}

	body := make([]byte, size)
	if _, err := io.ReadFull(r, body); err != nil {
		return nil, fmt.Errorf("read frame body: %w", err)
	}

	return body, nil
}
