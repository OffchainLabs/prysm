package vrf_test

import (
	"encoding/binary"
	"testing"

	ethxmssvrf "ethereum.github.io/eth-xmss-vrf/go"
	fieldparams "github.com/OffchainLabs/prysm/v7/config/fieldparams"
	"github.com/OffchainLabs/prysm/v7/crypto/vrf"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"golang.org/x/crypto/sha3"
)

const (
	firstSlot = 100
	lastSlot  = 131
)

func testKey(tb testing.TB) (*ethxmssvrf.VrfSecretKey, []byte) {
	key, err := ethxmssvrf.VrfSecretKeyFromSeed(ethxmssvrf.Seed{7}, firstSlot, lastSlot)
	require.NoError(tb, err)
	tb.Cleanup(func() {
		require.NoError(tb, key.Close())
	})
	root, err := key.PublicKey()
	require.NoError(tb, err)
	return key, root[:]
}

func shake256(data ...[]byte) []byte {
	h := sha3.NewShake256()
	for _, d := range data {
		_, _ = h.Write(d)
	}
	out := make([]byte, fieldparams.VRFNodeLength)
	_, _ = h.Read(out)
	return out
}

// Spec: is_valid_vrf_proof, written out to check that the library computes the same root.
func specRoot(slot uint64, proof []byte) []byte {
	node := func(i int) []byte {
		return proof[i*fieldparams.VRFNodeLength : (i+1)*fieldparams.VRFNodeLength]
	}
	value := shake256([]byte("VRF_LEAF"), node(0), binary.LittleEndian.AppendUint64(nil, slot))
	for height := range len(proof)/fieldparams.VRFNodeLength - 1 {
		if slot>>height&1 == 1 {
			value = shake256(node(height+1), value)
		} else {
			value = shake256(value, node(height+1))
		}
	}
	return value
}

func TestLengthsMatchSpec(t *testing.T) {
	require.Equal(t, fieldparams.VRFNodeLength, ethxmssvrf.VrfPublicKeyLen)
	require.Equal(t, fieldparams.VRFNodeLength, ethxmssvrf.VrfOutputLen)
	require.Equal(t, 0, ethxmssvrf.VrfProofLen%fieldparams.VRFNodeLength)
}

func TestVerify(t *testing.T) {
	key, root := testKey(t)

	for _, slot := range []uint32{firstSlot, firstSlot + 5, lastSlot} {
		proof, err := key.Prove(slot)
		require.NoError(t, err)
		require.NoError(t, vrf.Verify(root, uint64(slot), proof[:]))
		require.DeepEqual(t, root, specRoot(uint64(slot), proof[:]))
	}

	proof, err := key.Prove(firstSlot)
	require.NoError(t, err)

	t.Run("other slot", func(t *testing.T) {
		require.ErrorIs(t, vrf.Verify(root, firstSlot+1, proof[:]), vrf.ErrInvalidProof)
	})

	t.Run("slot above 32 bits", func(t *testing.T) {
		require.ErrorIs(t, vrf.Verify(root, 1<<32+firstSlot, proof[:]), vrf.ErrInvalidProof)
	})

	t.Run("other root", func(t *testing.T) {
		other := append([]byte{}, root...)
		other[0] ^= 0x01
		require.ErrorIs(t, vrf.Verify(other, firstSlot, proof[:]), vrf.ErrInvalidProof)
	})

	t.Run("tampered secret", func(t *testing.T) {
		tampered := proof
		tampered[0] ^= 0x01
		require.ErrorIs(t, vrf.Verify(root, firstSlot, tampered[:]), vrf.ErrInvalidProof)
	})

	t.Run("tampered sibling", func(t *testing.T) {
		tampered := proof
		tampered[len(tampered)-1] ^= 0x01
		require.ErrorIs(t, vrf.Verify(root, firstSlot, tampered[:]), vrf.ErrInvalidProof)
	})

	t.Run("wrong lengths", func(t *testing.T) {
		require.ErrorIs(t, vrf.Verify(root[:39], firstSlot, proof[:]), vrf.ErrInvalidProof)
		require.ErrorIs(t, vrf.Verify(root, firstSlot, proof[:len(proof)-1]), vrf.ErrInvalidProof)
	})
}

func BenchmarkVerify(b *testing.B) {
	key, root := testKey(b)
	proof, err := key.Prove(firstSlot)
	require.NoError(b, err)
	b.ReportAllocs()
	for b.Loop() {
		if err := vrf.Verify(root, firstSlot, proof[:]); err != nil {
			b.Fatal(err)
		}
	}
}
