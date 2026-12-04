package pq

import (
	"bytes"
	"testing"

	"github.com/OffchainLabs/prysm/v7/crypto/hash"
	"github.com/OffchainLabs/prysm/v7/encoding/ssz"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/testing/require"
)

// testProof returns a deterministic proof of size bytes.
func testProof(size int) []byte {
	proof := make([]byte, size)
	for i := range proof {
		proof[i] = byte(i*7 + i/251)
	}
	return proof
}

// TestComputeProofChunks checks the split of proofs into chunks, against the spec's compute_proof_chunks.
func TestComputeProofChunks(t *testing.T) {
	cases := []struct {
		name      string
		size      int
		chunkSize int
		nonEmpty  int
		lastSize  int
	}{
		{name: "empty proof", size: 0, chunkSize: 0, nonEmpty: 0},
		{name: "one byte", size: 1, chunkSize: 1, nonEmpty: 1, lastSize: 1},
		{name: "one byte per chunk", size: 64, chunkSize: 1, nonEmpty: 64, lastSize: 1},
		{name: "trailing empty chunks", size: 65, chunkSize: 2, nonEmpty: 33, lastSize: 1},
		{name: "EIP example", size: 200000, chunkSize: 3125, nonEmpty: 64, lastSize: 3125},
		{name: "short last chunk", size: 200001, chunkSize: 3126, nonEmpty: 64, lastSize: 200001 - 63*3126},
		{name: "largest proof", size: MaxStarkProofSize, chunkSize: MaxProofChunkSize, nonEmpty: 64, lastSize: MaxProofChunkSize},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			proof := testProof(c.size)
			chunks := ComputeProofChunks(proof)
			require.Equal(t, TotalProofChunks, len(chunks))

			nonEmpty := 0
			for i, chunk := range chunks {
				if len(chunk) == 0 {
					continue
				}
				nonEmpty++
				require.Equal(t, i+1, nonEmpty, "a non-empty chunk follows an empty one")
				if nonEmpty < c.nonEmpty {
					require.Equal(t, c.chunkSize, len(chunk))
				}
			}
			require.Equal(t, c.nonEmpty, nonEmpty)
			if c.nonEmpty > 0 {
				require.Equal(t, c.lastSize, len(chunks[c.nonEmpty-1]))
			}
			require.DeepEqual(t, proof, bytes.Join(chunks, nil))
		})
	}
}

// TestComputeProofChunksRoot checks the proof chunks root against an independent SSZ merkleization.
func TestComputeProofChunksRoot(t *testing.T) {
	t.Run("matches hash_tree_root of the chunk hashes", func(t *testing.T) {
		for _, size := range []int{0, 1, 65, 200000, MaxStarkProofSize} {
			proof := testProof(size)
			leaves := make([][32]byte, 0, TotalProofChunks)
			for _, chunk := range ComputeProofChunks(proof) {
				leaves = append(leaves, hash.Hash(chunk))
			}
			require.Equal(t, ssz.MerkleizeVector(leaves, TotalProofChunks), ComputeProofChunksRoot(proof))
		}
	})

	t.Run("commits to every byte and to the length", func(t *testing.T) {
		proof := testProof(1000)
		root := ComputeProofChunksRoot(proof)

		changed := bytes.Clone(proof)
		changed[999] ^= 1
		require.NotEqual(t, root, ComputeProofChunksRoot(changed))
		require.NotEqual(t, root, ComputeProofChunksRoot(proof[:999]))
	})
}

// TestComputeProofChunkMessages checks the ProofChunk messages built for each chunk of a proof.
func TestComputeProofChunkMessages(t *testing.T) {
	proof := testProof(368640)
	messages, root := ComputeProofChunkMessages(proof)
	require.Equal(t, ComputeProofChunksRoot(proof), root)
	require.Equal(t, TotalProofChunks, len(messages))

	chunks := ComputeProofChunks(proof)
	for i, msg := range messages {
		require.DeepEqual(t, []byte{byte(i)}, msg.Index)
		require.DeepEqual(t, chunks[i], msg.Chunk)
		require.NoError(t, VerifyProofChunk(msg, root))

		// The message round-trips through SSZ.
		enc, err := msg.MarshalSSZ()
		require.NoError(t, err)
		require.Equal(t, 1+4+ProofChunkInclusionProofDepth*32+len(msg.Chunk), len(enc))
		decoded := &ethpb.ProofChunk{}
		require.NoError(t, decoded.UnmarshalSSZ(enc))
		require.NoError(t, VerifyProofChunk(decoded, root))
	}
}

// TestVerifyProofChunk checks that a chunk only verifies at its index, with its bytes, against its root.
func TestVerifyProofChunk(t *testing.T) {
	proof := testProof(200000)
	messages, root := ComputeProofChunkMessages(proof)

	// modified returns a copy of the message of chunk i, changed by f.
	modified := func(i int, f func(c *ethpb.ProofChunk)) *ethpb.ProofChunk {
		c := &ethpb.ProofChunk{
			Index:               bytes.Clone(messages[i].Index),
			Chunk:               bytes.Clone(messages[i].Chunk),
			ChunkInclusionProof: make([][]byte, len(messages[i].ChunkInclusionProof)),
		}
		for j, node := range messages[i].ChunkInclusionProof {
			c.ChunkInclusionProof[j] = bytes.Clone(node)
		}
		f(c)
		return c
	}

	t.Run("valid", func(t *testing.T) {
		for _, msg := range messages {
			require.NoError(t, VerifyProofChunk(msg, root))
		}
	})

	t.Run("index aliased beyond the tree", func(t *testing.T) {
		// The branch of chunk 6 also verifies at 6 + 64 = 70 if the index is not bounded.
		c := modified(6, func(c *ethpb.ProofChunk) { c.Index = []byte{70} })
		require.ErrorIs(t, VerifyProofChunk(c, root), ErrInvalidChunkIndex)
	})

	t.Run("wrong index", func(t *testing.T) {
		c := modified(6, func(c *ethpb.ProofChunk) { c.Index = []byte{7} })
		require.ErrorIs(t, VerifyProofChunk(c, root), ErrInvalidChunk)
	})

	t.Run("changed byte", func(t *testing.T) {
		c := modified(6, func(c *ethpb.ProofChunk) { c.Chunk[0] ^= 1 })
		require.ErrorIs(t, VerifyProofChunk(c, root), ErrInvalidChunk)
	})

	t.Run("changed branch", func(t *testing.T) {
		c := modified(6, func(c *ethpb.ProofChunk) { c.ChunkInclusionProof[5][31] ^= 1 })
		require.ErrorIs(t, VerifyProofChunk(c, root), ErrInvalidChunk)
	})

	t.Run("short branch", func(t *testing.T) {
		c := modified(6, func(c *ethpb.ProofChunk) { c.ChunkInclusionProof = c.ChunkInclusionProof[:5] })
		require.ErrorIs(t, VerifyProofChunk(c, root), ErrInvalidChunk)
	})

	t.Run("short branch node", func(t *testing.T) {
		c := modified(6, func(c *ethpb.ProofChunk) { c.ChunkInclusionProof[2] = c.ChunkInclusionProof[2][:31] })
		require.ErrorIs(t, VerifyProofChunk(c, root), ErrInvalidChunk)
	})

	t.Run("oversized chunk", func(t *testing.T) {
		c := modified(6, func(c *ethpb.ProofChunk) { c.Chunk = make([]byte, MaxProofChunkSize+1) })
		require.ErrorIs(t, VerifyProofChunk(c, root), ErrInvalidChunk)
	})

	t.Run("other root", func(t *testing.T) {
		require.ErrorIs(t, VerifyProofChunk(messages[6], ComputeProofChunksRoot(proof[:1])), ErrInvalidChunk)
	})

	t.Run("nil chunk", func(t *testing.T) {
		require.ErrorIs(t, VerifyProofChunk(nil, root), ErrInvalidChunkIndex)
	})
}

// TestProofChunkIndex checks the bound on chunk indices.
func TestProofChunkIndex(t *testing.T) {
	t.Run("in range", func(t *testing.T) {
		for _, i := range []int{0, 1, 63} {
			index, err := ProofChunkIndex(&ethpb.ProofChunk{Index: []byte{byte(i)}})
			require.NoError(t, err)
			require.Equal(t, i, index)
		}
	})

	t.Run("out of range", func(t *testing.T) {
		for _, i := range []byte{64, 70, 255} {
			_, err := ProofChunkIndex(&ethpb.ProofChunk{Index: []byte{i}})
			require.ErrorIs(t, err, ErrInvalidChunkIndex)
		}
	})

	t.Run("malformed", func(t *testing.T) {
		_, err := ProofChunkIndex(&ethpb.ProofChunk{})
		require.ErrorIs(t, err, ErrInvalidChunkIndex)
		_, err = ProofChunkIndex(&ethpb.ProofChunk{Index: []byte{1, 2}})
		require.ErrorIs(t, err, ErrInvalidChunkIndex)
	})
}

// TestReconstructProof checks the reassembly of a proof from its chunks.
func TestReconstructProof(t *testing.T) {
	t.Run("round trip", func(t *testing.T) {
		for _, size := range []int{0, 1, 65, 200001, MaxStarkProofSize} {
			proof := testProof(size)
			got, err := ReconstructProof(ComputeProofChunks(proof), ComputeProofChunksRoot(proof))
			require.NoError(t, err)
			require.DeepEqual(t, proof, got)
		}
	})

	t.Run("wrong chunk count", func(t *testing.T) {
		proof := testProof(1000)
		_, err := ReconstructProof(ComputeProofChunks(proof)[:63], ComputeProofChunksRoot(proof))
		require.ErrorIs(t, err, ErrInvalidChunk)
	})

	t.Run("other root", func(t *testing.T) {
		proof := testProof(1000)
		_, err := ReconstructProof(ComputeProofChunks(proof), ComputeProofChunksRoot(proof[:999]))
		require.ErrorIs(t, err, ErrProofChunksRootMismatch)
	})

	t.Run("chunks split differently", func(t *testing.T) {
		// An aggregator commits to chunks that concatenate to a valid proof but are not its specified split.
		proof := testProof(1000)
		chunks := ComputeProofChunks(proof)
		odd := make([][]byte, TotalProofChunks)
		copy(odd, chunks)
		odd[0] = chunks[0][:len(chunks[0])-1]
		odd[1] = append(chunks[0][len(chunks[0])-1:len(chunks[0]):len(chunks[0])], chunks[1]...)
		leaves := make([][32]byte, 0, TotalProofChunks)
		for _, chunk := range odd {
			leaves = append(leaves, hash.Hash(chunk))
		}

		_, err := ReconstructProof(odd, ssz.MerkleizeVector(leaves, TotalProofChunks))
		require.ErrorIs(t, err, ErrProofChunksRootMismatch)
	})
}
