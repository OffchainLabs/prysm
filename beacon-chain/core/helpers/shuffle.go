package helpers

import (
	"encoding/binary"
	"fmt"

	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/crypto/hash"
	"github.com/OffchainLabs/prysm/v7/encoding/bytesutil"
)

const seedSize = int8(32)
const roundSize = int8(1)
const positionWindowSize = int8(4)
const pivotViewSize = seedSize + roundSize
const totalSize = seedSize + roundSize + positionWindowSize

var maxShuffleListSize uint64 = 1 << 40

// ShuffledIndex returns `p(index)` in a pseudorandom permutation `p` of `0...list_size - 1` with “seed“ as entropy.
// We utilize 'swap or not' shuffling in this implementation; we are allocating the memory with the seed that stays
// constant between iterations instead of reallocating it each iteration as in the spec. This implementation is based
// on the original implementation from protolambda, https://github.com/protolambda/eth2-shuffle
func ShuffledIndex(index primitives.ValidatorIndex, indexCount uint64, seed [32]byte) (primitives.ValidatorIndex, error) {
	return ComputeShuffledIndex(index, indexCount, seed, true /* shuffle */)
}

// UnShuffledIndex returns the inverse of ShuffledIndex. This implementation is based
// on the original implementation from protolambda, https://github.com/protolambda/eth2-shuffle
func UnShuffledIndex(index primitives.ValidatorIndex, indexCount uint64, seed [32]byte) (primitives.ValidatorIndex, error) {
	return ComputeShuffledIndex(index, indexCount, seed, false /* un-shuffle */)
}

// ComputeShuffledIndex returns the shuffled validator index corresponding to seed and index count.
// Spec pseudocode definition:
//
//	def compute_shuffled_index(index: uint64, index_count: uint64, seed: Bytes32) -> uint64:
//	 """
//	 Return the shuffled index corresponding to ``seed`` (and ``index_count``).
//	 """
//	 assert index < index_count
//
//	 # Swap or not (https://link.springer.com/content/pdf/10.1007%2F978-3-642-32009-5_1.pdf)
//	 # See the 'generalized domain' algorithm on page 3
//	 for current_round in range(SHUFFLE_ROUND_COUNT):
//	     pivot = bytes_to_uint64(hash(seed + uint_to_bytes(uint8(current_round)))[0:8]) % index_count
//	     flip = (pivot + index_count - index) % index_count
//	     position = max(index, flip)
//	     source = hash(
//	         seed
//	         + uint_to_bytes(uint8(current_round))
//	         + uint_to_bytes(uint32(position // 256))
//	     )
//	     byte = uint8(source[(position % 256) // 8])
//	     bit = (byte >> (position % 8)) % 2
//	     index = flip if bit else index
//
//	 return index
func ComputeShuffledIndex(index primitives.ValidatorIndex, indexCount uint64, seed [32]byte, shuffle bool) (primitives.ValidatorIndex, error) {
	if params.BeaconConfig().ShuffleRoundCount == 0 {
		return index, nil
	}
	if uint64(index) >= indexCount {
		return 0, fmt.Errorf("input index %d out of bounds: %d",
			index, indexCount)
	}
	if indexCount > maxShuffleListSize {
		return 0, fmt.Errorf("list size %d out of bounds",
			indexCount)
	}
	rounds := uint8(params.BeaconConfig().ShuffleRoundCount)
	round := uint8(0)
	if !shuffle {
		// Starting last round and iterating through the rounds in reverse, un-swaps everything,
		// effectively un-shuffling the list.
		round = rounds - 1
	}
	buf := make([]byte, totalSize)
	posBuffer := make([]byte, 8)
	hashfunc := hash.CustomSHA256Hasher()

	// Seed is always the first 32 bytes of the hash input, we never have to change this part of the buffer.
	copy(buf[:32], seed[:])
	for {
		buf[seedSize] = round
		h := hashfunc(buf[:pivotViewSize])
		hash8 := h[:8]
		hash8Int := bytesutil.FromBytes8(hash8)
		pivot := hash8Int % indexCount
		flip := (pivot + indexCount - uint64(index)) % indexCount
		// Consider every pair only once by picking the highest pair index to retrieve randomness.
		position := max(flip, uint64(index))
		// Add position except its last byte to []buf for randomness,
		// it will be used later to select a bit from the resulting hash.
		binary.LittleEndian.PutUint64(posBuffer[:8], position>>8)
		copy(buf[pivotViewSize:], posBuffer[:4])
		source := hashfunc(buf)
		// Effectively keep the first 5 bits of the byte value of the position,
		// and use it to retrieve one of the 32 (= 2^5) bytes of the hash.
		byteV := source[(position&0xff)>>3]
		// Using the last 3 bits of the position-byte, determine which bit to get from the hash-byte (note: 8 bits = 2^3)
		bitV := (byteV >> (position & 0x7)) & 0x1
		// index = flip if bit else index
		if bitV == 1 {
			index = primitives.ValidatorIndex(flip)
		}
		if shuffle {
			round++
			if round == rounds {
				break
			}
		} else {
			if round == 0 {
				break
			}
			round--
		}
	}
	return index, nil
}

// ShuffleList returns list of shuffled indexes in a pseudorandom permutation `p` of `0...list_size - 1` with “seed“ as entropy.
// We utilize 'swap or not' shuffling in this implementation; we are allocating the memory with the seed that stays
// constant between iterations instead of reallocating it each iteration as in the spec. This implementation is based
// on the original implementation from protolambda, https://github.com/protolambda/eth2-shuffle
//
//	improvements:
//	 - seed is always the first 32 bytes of the hash input, we just copy it into the buffer one time.
//	 - add round byte to seed and hash that part of the buffer.
//	 - split up each round in two:
//	  1. Handle the part from 0 (incl) to pivot (incl). This is mirrored around (pivot / 2).
//	  2. Handle the part from pivot (excl) to N (excl). This is mirrored around ((pivot / 2) + (size/2)).
//	 - hash source every 256 iterations.
//	 - swap 8 pairs at a time, using one source byte.
//	 - we start at the mirror point, and work out to the edges.
//	   this makes us process each pair exactly once (instead of unnecessarily twice, like in the spec).
func ShuffleList(input []primitives.ValidatorIndex, seed [32]byte) ([]primitives.ValidatorIndex, error) {
	return innerShuffleList(input, seed, shuffleRoundCount(), true /* shuffle */)
}

// UnshuffleList un-shuffles the list by running backwards through the round count.
func UnshuffleList(input []primitives.ValidatorIndex, seed [32]byte) ([]primitives.ValidatorIndex, error) {
	return innerShuffleList(input, seed, shuffleRoundCount(), false /* un-shuffle */)
}

// shuffleRoundCount returns the number of shuffling rounds of the active config.
func shuffleRoundCount() uint8 {
	return uint8(params.BeaconConfig().ShuffleRoundCount)
}

// shuffles or unshuffles, shuffle=false to un-shuffle.
func innerShuffleList(input []primitives.ValidatorIndex, seed [32]byte, rounds uint8, shuffle bool) ([]primitives.ValidatorIndex, error) {
	if len(input) <= 1 {
		return input, nil
	}
	if uint64(len(input)) > maxShuffleListSize {
		return nil, fmt.Errorf("list size %d out of bounds",
			len(input))
	}
	if rounds == 0 {
		return input, nil
	}
	hashfunc := hash.CustomSHA256Hasher()
	buf := make([]byte, totalSize)
	copy(buf, seed[:])
	for r := range rounds {
		if shuffle {
			buf[seedSize] = r
		} else {
			buf[seedSize] = rounds - 1 - r
		}

		ph := hashfunc(buf[:pivotViewSize])
		pivot := int(binary.LittleEndian.Uint64(ph[:8]) % uint64(len(input)))

		// The two sides of the pivot each mirror onto themselves.
		shuffleRange(input, 0, pivot+1, buf, hashfunc)
		shuffleRange(input, pivot+1, len(input), buf, hashfunc)
	}
	return input, nil
}

// shuffleRange runs one round on input[start:end], where each index is paired with its mirror image in the range.
// buf must already hold the seed and the round.
func shuffleRange(input []primitives.ValidatorIndex, start, end int, buf []byte, hashfunc func([]byte) [32]byte) {
	// Work out from the middle. The next pair is always (i-1, j).
	half := (end - start) / 2
	i, j := start+half, end-half

	for j < end {
		// One hash covers 256 values of j.
		binary.LittleEndian.PutUint32(buf[pivotViewSize:], uint32(j>>8))
		source := hashfunc(buf)
		stop := j + min(256-(j&255), end-j)

		// Head: until j is a multiple of 8.
		for ; j < stop && j&7 != 0; j++ {
			i--
			if source[(j&255)>>3]&(1<<(j&7)) != 0 {
				input[i], input[j] = input[j], input[i]
			}
		}

		// Main: eight pairs per hash byte. Bit k decides whether to swap a[7-k] and b[k].
		for ; j <= stop-8; j += 8 {
			i -= 8
			a, b := input[i:i+8], input[j:j+8]
			v := source[(j&255)>>3]
			swapTwo(a[6:], b, v)
			swapTwo(a[4:], b[2:], v>>2)
			swapTwo(a[2:], b[4:], v>>4)
			swapTwo(a, b[6:], v>>6)
		}

		// Tail: fewer than eight pairs left.
		for ; j < stop; j++ {
			i--
			if source[(j&255)>>3]&(1<<(j&7)) != 0 {
				input[i], input[j] = input[j], input[i]
			}
		}
	}
}

// swapTwo swaps
// - a[1] with b[0] if bit 0 of bits is set
// - a[0] with b[1] if bit 1 is set.
//
// Swapping two pairs per call is measurably faster than one on both amd64 and arm64.
func swapTwo(a, b []primitives.ValidatorIndex, bits byte) {
	// Swapping locals instead of slice elements lets the compiler avoid a branch on each random bit.
	a0, a1, b0, b1 := a[0], a[1], b[0], b[1]

	// Inner pair.
	if bits&0b01 != 0 {
		a1, b0 = b0, a1
	}

	// Outer pair.
	if bits&0b10 != 0 {
		a0, b1 = b1, a0
	}

	// Always write all four values, so that no branch depends on bits.
	a[0], a[1], b[0], b[1] = a0, a1, b0, b1
}
