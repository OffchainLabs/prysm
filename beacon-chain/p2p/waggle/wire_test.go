package waggle

import (
	"bufio"
	"bytes"
	"io"
	"testing"

	"github.com/OffchainLabs/prysm/v7/testing/require"
	"google.golang.org/protobuf/encoding/protowire"
)

// TestMarshal checks the encoding of ObjectPieces messages, byte for byte and through a round trip.
func TestMarshal(t *testing.T) {
	t.Run("golden encoding", func(t *testing.T) {
		msg := &Message{ObjectID: []byte("a"), Metadata: []byte("b"), Pieces: []byte("cd")}
		require.DeepEqual(t, []byte{0x12, 0x01, 'a', 0x1a, 0x01, 'b', 0x22, 0x02, 'c', 'd'}, msg.marshal())
	})

	t.Run("absent fields are omitted", func(t *testing.T) {
		msg := &Message{ObjectID: []byte("a")}
		require.DeepEqual(t, []byte{0x12, 0x01, 'a'}, msg.marshal())
	})

	t.Run("empty fields are present", func(t *testing.T) {
		msg := &Message{ObjectID: []byte{}, Metadata: []byte{}, Pieces: []byte{}}
		require.DeepEqual(t, []byte{0x12, 0x00, 0x1a, 0x00, 0x22, 0x00}, msg.marshal())
	})

	t.Run("round trip", func(t *testing.T) {
		cases := []*Message{
			{ObjectID: []byte{1, 2, 3}, Metadata: []byte{4}, Pieces: bytes.Repeat([]byte{5}, 300)},
			{ObjectID: []byte{1}},
			{ObjectID: []byte{1}, Pieces: []byte{}},
			{ObjectID: []byte{}, Metadata: []byte{}},
		}
		for _, want := range cases {
			got, err := unmarshalMessage(want.marshal())
			require.NoError(t, err)
			require.DeepEqual(t, want, got)
			require.Equal(t, want.Metadata == nil, got.Metadata == nil)
			require.Equal(t, want.Pieces == nil, got.Pieces == nil)
		}
	})
}

// TestUnmarshalMessage checks the decoding of ObjectPieces messages that do not come from marshal.
func TestUnmarshalMessage(t *testing.T) {
	t.Run("missing object ID", func(t *testing.T) {
		_, err := unmarshalMessage([]byte{0x1a, 0x01, 'b'})
		require.ErrorIs(t, err, ErrMissingField)
	})

	t.Run("unknown fields are skipped", func(t *testing.T) {
		b := protowire.AppendTag(nil, 9, protowire.VarintType)
		b = protowire.AppendVarint(b, 1234)
		b = protowire.AppendTag(b, 10, protowire.BytesType)
		b = protowire.AppendBytes(b, []byte("x"))
		b = append(b, (&Message{ObjectID: []byte("a"), Pieces: []byte("p")}).marshal()...)
		b = protowire.AppendTag(b, 11, protowire.Fixed32Type)
		b = protowire.AppendFixed32(b, 7)

		got, err := unmarshalMessage(b)
		require.NoError(t, err)
		require.DeepEqual(t, &Message{ObjectID: []byte("a"), Pieces: []byte("p")}, got)
	})

	t.Run("last occurrence wins", func(t *testing.T) {
		b := append((&Message{ObjectID: []byte("a")}).marshal(), (&Message{ObjectID: []byte("b")}).marshal()...)
		got, err := unmarshalMessage(b)
		require.NoError(t, err)
		require.DeepEqual(t, []byte("b"), got.ObjectID)
	})

	t.Run("truncated", func(t *testing.T) {
		b := (&Message{ObjectID: []byte("abc")}).marshal()
		_, err := unmarshalMessage(b[:len(b)-1])
		require.NotNil(t, err)
	})

	t.Run("does not alias the input", func(t *testing.T) {
		b := (&Message{ObjectID: []byte("a"), Pieces: []byte("p")}).marshal()
		got, err := unmarshalMessage(b)
		require.NoError(t, err)
		for i := range b {
			b[i] = 0
		}
		require.DeepEqual(t, []byte("p"), got.Pieces)
	})
}

// TestUnmarshalSubscription checks the decoding of TopicSubscription messages.
func TestUnmarshalSubscription(t *testing.T) {
	t.Run("golden encoding", func(t *testing.T) {
		require.DeepEqual(t, []byte{0x0a, 0x01, 't'}, marshalSubscription("t"))
	})

	t.Run("round trip", func(t *testing.T) {
		topic, err := unmarshalSubscription(marshalSubscription("/eth2/00000000/beacon_aggregate_and_proof/ssz_snappy"))
		require.NoError(t, err)
		require.Equal(t, "/eth2/00000000/beacon_aggregate_and_proof/ssz_snappy", topic)
	})

	t.Run("binary topic", func(t *testing.T) {
		topic, err := unmarshalSubscription(marshalSubscription("\x00\xff"))
		require.NoError(t, err)
		require.Equal(t, "\x00\xff", topic)
	})

	t.Run("missing topic", func(t *testing.T) {
		_, err := unmarshalSubscription([]byte{})
		require.ErrorIs(t, err, ErrMissingField)
	})
}

// TestReadFrame checks the varint length framing.
func TestReadFrame(t *testing.T) {
	t.Run("round trip with a multi-byte length", func(t *testing.T) {
		body := bytes.Repeat([]byte{7}, 300)
		buf := &bytes.Buffer{}
		require.NoError(t, writeFrame(buf, body))
		require.DeepEqual(t, []byte{0xac, 0x02}, buf.Bytes()[:2])

		got, err := readFrame(bufio.NewReader(buf), 300)
		require.NoError(t, err)
		require.DeepEqual(t, body, got)
	})

	t.Run("consecutive frames", func(t *testing.T) {
		buf := &bytes.Buffer{}
		require.NoError(t, writeFrame(buf, []byte("one")))
		require.NoError(t, writeFrame(buf, []byte{}))
		require.NoError(t, writeFrame(buf, []byte("three")))

		r := bufio.NewReader(buf)
		for _, want := range [][]byte{[]byte("one"), {}, []byte("three")} {
			got, err := readFrame(r, 10)
			require.NoError(t, err)
			require.DeepEqual(t, want, got)
		}
		_, err := readFrame(r, 10)
		require.ErrorIs(t, err, io.EOF)
	})

	t.Run("too large", func(t *testing.T) {
		buf := &bytes.Buffer{}
		require.NoError(t, writeFrame(buf, make([]byte, 11)))
		_, err := readFrame(bufio.NewReader(buf), 10)
		require.ErrorIs(t, err, ErrMessageTooLarge)
	})

	t.Run("huge length is refused before allocating", func(t *testing.T) {
		_, err := readFrame(bufio.NewReader(bytes.NewReader([]byte{0xff, 0xff, 0xff, 0xff, 0x0f})), 1<<16)
		require.ErrorIs(t, err, ErrMessageTooLarge)
	})

	t.Run("truncated body", func(t *testing.T) {
		_, err := readFrame(bufio.NewReader(bytes.NewReader([]byte{0x05, 'a', 'b'})), 10)
		require.ErrorIs(t, err, io.ErrUnexpectedEOF)
	})
}
