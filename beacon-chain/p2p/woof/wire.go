package woof

import (
	"errors"
	"fmt"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/pq"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/golang/snappy"
	wagglepb "github.com/sukunrt/go-waggle/pb"
	"google.golang.org/protobuf/proto"
)

const (
	aggregateIDSize     = 48                                                                                       // Size of an SSZ serialized AggregateID.
	proofChunkFixedSize = 1 + 4 + pq.ProofChunkInclusionProofDepth*32                                              // Size of a ProofChunk without its chunk.
	maxPieceLength      = 4 + 4 + 4 + pq.MaxSignedAggregateHeaderSize + proofChunkFixedSize + pq.MaxProofChunkSize // max_piece_length: 23,276 bytes.
)

// MaxMessageSize is the maximum size of a Waggle message on the topic, framing included.
// go-waggle accepts messages up to 10 MiB: decodeMessage rejects the larger ones of the topic.
//
// Spec: max_compressed_len(max_piece_length) + 1024
var MaxMessageSize = snappy.MaxEncodedLen(maxPieceLength) + 1024

// message is a decoded Waggle message of the topic.
type message struct {
	key      aggregateKey              // Serialized AggregateID, the key of the aggregate.
	id       *ethpb.AggregateID        // Decoded AggregateID.
	metadata *ethpb.ProofChunkMetadata // ProofChunkMetadata, nil if absent.
	piece    *ethpb.AggregatePiece     // AggregatePiece, nil if absent.
}

// decodeMessage decodes msg. Errors wrap ErrReject: the message is malformed.
func decodeMessage(msg *wagglepb.ObjectPieces) (*message, error) {
	if size := proto.Size(msg); size > MaxMessageSize {
		return nil, fmt.Errorf("%w: message of %d bytes, max %d", ErrReject, size, MaxMessageSize)
	}

	if len(msg.ObjectID) != aggregateIDSize {
		return nil, fmt.Errorf("%w: object ID of %d bytes, want %d", ErrReject, len(msg.ObjectID), aggregateIDSize)
	}

	id := &ethpb.AggregateID{}
	if err := id.UnmarshalSSZ(msg.ObjectID); err != nil {
		return nil, fmt.Errorf("%w: aggregate ID: %w", ErrReject, err)
	}

	decoded := &message{key: aggregateKey(msg.ObjectID), id: id}
	if msg.PiecesMetadata != nil {
		decoded.metadata = &ethpb.ProofChunkMetadata{}
		if err := decoded.metadata.UnmarshalSSZ(msg.PiecesMetadata); err != nil {
			return nil, fmt.Errorf("%w: proof chunk metadata: %w", ErrReject, err)
		}
	}

	if msg.Pieces != nil {
		piece, err := decodePiece(msg.Pieces)
		if err != nil {
			return nil, err
		}

		decoded.piece = piece
	}

	return decoded, nil
}

// decodePiece decompresses and decodes an AggregatePiece.
// It checks the uncompressed length in the Snappy header before decompressing.
func decodePiece(compressed []byte) (*ethpb.AggregatePiece, error) {
	length, err := snappy.DecodedLen(compressed)
	if err != nil {
		return nil, fmt.Errorf("%w: snappy header: %w", ErrReject, err)
	}

	if length > maxPieceLength {
		return nil, fmt.Errorf("%w: piece of %d bytes, limit %d", ErrReject, length, maxPieceLength)
	}

	if len(compressed) > snappy.MaxEncodedLen(length) {
		return nil, fmt.Errorf("%w: %d compressed bytes for a piece of %d bytes", ErrReject, len(compressed), length)
	}

	raw, err := snappy.Decode(nil, compressed)
	if err != nil {
		return nil, fmt.Errorf("%w: snappy: %w", ErrReject, err)
	}

	piece := &ethpb.AggregatePiece{}
	if err := piece.UnmarshalSSZ(raw); err != nil {
		return nil, fmt.Errorf("%w: aggregate piece: %w", ErrReject, err)
	}

	if piece.Chunk == nil {
		return nil, fmt.Errorf("%w: aggregate piece without a chunk", ErrReject)
	}

	return piece, nil
}

// encodeMessage encodes a message about the aggregate of key. metadata and piece are left out when nil.
func encodeMessage(key aggregateKey, metadata *ethpb.ProofChunkMetadata, piece *ethpb.AggregatePiece) (*wagglepb.ObjectPieces, error) {
	if metadata == nil && piece == nil {
		return nil, errors.New("message without metadata nor piece")
	}

	msg := &wagglepb.ObjectPieces{ObjectID: key[:]}
	if metadata != nil {
		raw, err := metadata.MarshalSSZ()
		if err != nil {
			return nil, fmt.Errorf("proof chunk metadata: %w", err)
		}

		msg.PiecesMetadata = raw
	}

	if piece != nil {
		raw, err := piece.MarshalSSZ()
		if err != nil {
			return nil, fmt.Errorf("aggregate piece: %w", err)
		}

		msg.Pieces = snappy.Encode(nil, raw)
	}

	return msg, nil
}
