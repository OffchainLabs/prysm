package pq

import (
	"bytes"
	"errors"
	"fmt"

	"github.com/OffchainLabs/prysm/v7/crypto/hash"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
)

// EIP-8529 (WOOF): the proof of an aggregate is split into chunks, committed to by the root of a Merkle tree over them.
// https://github.com/ethereum/EIPs/pull/12792

const (
	MaxStarkProofSize             = 1 << 20                              // MAX_STARK_PROOF_SIZE: maximum size of a leanVM proof, in bytes.
	TotalProofChunks              = 64                                   // TOTAL_PROOF_CHUNKS
	ProofChunkInclusionProofDepth = 6                                    // PROOF_CHUNK_INCLUSION_PROOF_DEPTH: log2(TotalProofChunks).
	MaxProofChunkSize             = MaxStarkProofSize / TotalProofChunks // MAX_PROOF_CHUNK_SIZE: 16,384 bytes.
	MaxSignedAggregateHeaderSize  = 6683                                 // MAX_SIGNED_AGGREGATE_HEADER_SIZE, for mainnet. It also bounds minimal headers.
)

var (
	// ErrInvalidChunkIndex is returned for a chunk whose index is not below TotalProofChunks.
	ErrInvalidChunkIndex = errors.New("invalid proof chunk index")

	// ErrInvalidChunk is returned for a chunk that is malformed or does not verify against the proof chunks root.
	ErrInvalidChunk = errors.New("invalid proof chunk")

	// ErrProofChunksRootMismatch is returned when reassembled chunks do not match the proof chunks root.
	ErrProofChunksRootMismatch = errors.New("proof does not match proof chunks root")
)

// ComputeProofChunks splits a proof into TotalProofChunks contiguous chunks, without padding.
// The last non-empty chunk can be shorter than the others, and trailing chunks can be empty.
// The chunks alias proof.
//
// Spec: compute_proof_chunks
func ComputeProofChunks(proof []byte) [][]byte {
	chunkSize := (len(proof) + TotalProofChunks - 1) / TotalProofChunks
	chunks := make([][]byte, TotalProofChunks)
	for i := range chunks {
		start := min(i*chunkSize, len(proof))
		end := min(start+chunkSize, len(proof))
		chunks[i] = proof[start:end]
	}

	return chunks
}

// ComputeProofChunksRoot returns the root of the Merkle tree over the chunks of a proof.
//
// Spec: compute_proof_chunks_root
func ComputeProofChunksRoot(proof []byte) [32]byte {
	layers := proofChunkTree(ComputeProofChunks(proof))
	return layers[ProofChunkInclusionProofDepth][0]
}

// ComputeProofChunkMessages splits a proof into chunks, and returns the ProofChunk message of each chunk,
// with its inclusion proof, along with the proof chunks root. The chunks of the messages alias proof.
func ComputeProofChunkMessages(proof []byte) ([]*ethpb.ProofChunk, [32]byte) {
	chunks := ComputeProofChunks(proof)
	layers := proofChunkTree(chunks)

	messages := make([]*ethpb.ProofChunk, TotalProofChunks)
	for i, chunk := range chunks {
		branch := make([][]byte, ProofChunkInclusionProofDepth)
		for depth := range branch {
			sibling := layers[depth][(i>>depth)^1]
			branch[depth] = sibling[:]
		}

		messages[i] = &ethpb.ProofChunk{
			Index:               []byte{byte(i)},
			Chunk:               chunk,
			ChunkInclusionProof: branch,
		}
	}

	return messages, layers[ProofChunkInclusionProofDepth][0]
}

// VerifyProofChunk checks that a chunk is well-formed, and that its inclusion proof is valid against proofChunksRoot.
//
// Spec: the chunk index check, and verify_proof_chunk_inclusion_proof
func VerifyProofChunk(chunk *ethpb.ProofChunk, proofChunksRoot [32]byte) error {
	index, err := ProofChunkIndex(chunk)
	if err != nil {
		return fmt.Errorf("verify proof chunk: %w", err)
	}

	if len(chunk.Chunk) > MaxProofChunkSize {
		return fmt.Errorf("chunk %d of %d bytes, limit %d: %w", index, len(chunk.Chunk), MaxProofChunkSize, ErrInvalidChunk)
	}

	if len(chunk.ChunkInclusionProof) != ProofChunkInclusionProofDepth {
		return fmt.Errorf("chunk %d with an inclusion proof of %d nodes: %w", index, len(chunk.ChunkInclusionProof), ErrInvalidChunk)
	}

	node := hash.Hash(chunk.Chunk)
	for depth, sibling := range chunk.ChunkInclusionProof {
		if len(sibling) != 32 {
			return fmt.Errorf("chunk %d with an inclusion proof node of %d bytes: %w", index, len(sibling), ErrInvalidChunk)
		}

		if (index>>depth)&1 == 1 {
			node = hash.Hash(append(append(make([]byte, 0, 64), sibling...), node[:]...))
			continue
		}

		node = hash.Hash(append(append(make([]byte, 0, 64), node[:]...), sibling...))
	}

	if node != proofChunksRoot {
		return fmt.Errorf("chunk %d does not verify against the proof chunks root: %w", index, ErrInvalidChunk)
	}

	return nil
}

// ProofChunkIndex returns the index of a chunk, checked to be below TotalProofChunks.
// The check is load-bearing: the inclusion proof only covers the low ProofChunkInclusionProofDepth bits of the index.
// Without it, a chunk would also verify at its index plus any multiple of TotalProofChunks.
func ProofChunkIndex(chunk *ethpb.ProofChunk) (int, error) {
	if chunk == nil || len(chunk.Index) != 1 {
		return 0, fmt.Errorf("malformed chunk index: %w", ErrInvalidChunkIndex)
	}

	index := int(chunk.Index[0])
	if index >= TotalProofChunks {
		return 0, fmt.Errorf("chunk index %d, limit %d: %w", index, TotalProofChunks, ErrInvalidChunkIndex)
	}

	return index, nil
}

// ReconstructProof concatenates the chunks of a proof in index order,
// and checks that the result splits back into the same chunks, which match proofChunksRoot.
// The check rejects chunks that the aggregator did not split as ComputeProofChunks does.
func ReconstructProof(chunks [][]byte, proofChunksRoot [32]byte) ([]byte, error) {
	if len(chunks) != TotalProofChunks {
		return nil, fmt.Errorf("reconstruct proof from %d chunks, want %d: %w", len(chunks), TotalProofChunks, ErrInvalidChunk)
	}

	size := 0
	for _, chunk := range chunks {
		size += len(chunk)
	}

	if size > MaxStarkProofSize {
		return nil, fmt.Errorf("reconstructed proof of %d bytes, limit %d: %w", size, MaxStarkProofSize, ErrInvalidChunk)
	}

	proof := make([]byte, 0, size)
	for _, chunk := range chunks {
		proof = append(proof, chunk...)
	}

	for i, chunk := range ComputeProofChunks(proof) {
		if !bytes.Equal(chunk, chunks[i]) {
			return nil, fmt.Errorf("chunk %d has %d bytes, the split gives %d: %w", i, len(chunks[i]), len(chunk), ErrProofChunksRootMismatch)
		}
	}

	if root := ComputeProofChunksRoot(proof); root != proofChunksRoot {
		return nil, ErrProofChunksRootMismatch
	}

	return proof, nil
}

// proofChunkTree returns the layers of the Merkle tree over chunks, from the leaves to the root.
// Layer 0 holds the hashes of the chunks. Layer ProofChunkInclusionProofDepth holds the root alone.
//
// Spec: hash_tree_root(Vector[Bytes32, TOTAL_PROOF_CHUNKS]([hash(chunk) for chunk in chunks]))
func proofChunkTree(chunks [][]byte) [][][32]byte {
	layers := make([][][32]byte, ProofChunkInclusionProofDepth+1)
	layers[0] = make([][32]byte, TotalProofChunks)
	for i, chunk := range chunks {
		layers[0][i] = hash.Hash(chunk)
	}

	for depth := 1; depth <= ProofChunkInclusionProofDepth; depth++ {
		below := layers[depth-1]
		layers[depth] = make([][32]byte, len(below)/2)
		for i := range layers[depth] {
			layers[depth][i] = hash.Hash(append(append(make([]byte, 0, 64), below[2*i][:]...), below[2*i+1][:]...))
		}
	}

	return layers
}
