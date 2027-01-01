//go:build !fake_crypto

package xmss_test

import (
	"bytes"
	"testing"

	ethxmssvrf "ethereum.github.io/eth-xmss-vrf/go"
	fieldparams "github.com/OffchainLabs/prysm/v7/config/fieldparams"
	"github.com/OffchainLabs/prysm/v7/crypto/xmss"
	"github.com/OffchainLabs/prysm/v7/testing/require"
)

// A lifetime of 2^3 leaves keeps key generation fast.
const testLogLifetime = 3

func signedRoot(tb testing.TB, leaf uint32) (pubkey []byte, root [32]byte, sig []byte) {
	key, err := ethxmssvrf.XmssSecretKeyFromSeed(ethxmssvrf.Seed{7}, testLogLifetime)
	require.NoError(tb, err)
	defer func() {
		require.NoError(tb, key.Close())
	}()
	pk, err := key.PublicKey()
	require.NoError(tb, err)

	root = [32]byte(bytes.Repeat([]byte{0x42}, 32))
	var message ethxmssvrf.XmssMessage
	copy(message[:], root[:])
	signature, err := key.Sign(message, leaf)
	require.NoError(tb, err)
	return pk[:], root, signature[:]
}

func TestLengthsMatchSpec(t *testing.T) {
	require.Equal(t, fieldparams.XMSSPubkeyLength, ethxmssvrf.XmssPublicKeyLen)
	require.Equal(t, fieldparams.XMSSSignatureLength, ethxmssvrf.XmssSignatureLen)
}

func TestVerify(t *testing.T) {
	pubkey, root, sig := signedRoot(t, 0)
	require.NoError(t, xmss.Verify(pubkey, root, sig))

	t.Run("other leaf of the same key", func(t *testing.T) {
		pubkey, root, sig := signedRoot(t, 5)
		require.NoError(t, xmss.Verify(pubkey, root, sig))
	})

	t.Run("other root", func(t *testing.T) {
		other := root
		other[0]++
		require.ErrorIs(t, xmss.Verify(pubkey, other, sig), xmss.ErrInvalidSignature)
	})

	t.Run("other public key", func(t *testing.T) {
		other := bytes.Clone(pubkey)
		other[len(other)-1]++
		require.ErrorIs(t, xmss.Verify(other, root, sig), xmss.ErrInvalidSignature)
	})

	t.Run("tampered signature", func(t *testing.T) {
		other := bytes.Clone(sig)
		other[len(other)-1]++
		require.ErrorIs(t, xmss.Verify(pubkey, root, other), xmss.ErrInvalidSignature)
	})

	t.Run("public key length", func(t *testing.T) {
		padded := append(make([]byte, 8), pubkey...)
		require.ErrorIs(t, xmss.Verify(padded, root, sig), xmss.ErrInvalidSignature)
		require.ErrorIs(t, xmss.Verify(nil, root, sig), xmss.ErrInvalidSignature)
	})

	t.Run("signature length", func(t *testing.T) {
		require.ErrorIs(t, xmss.Verify(pubkey, root, sig[:fieldparams.BLSSignatureLength]), xmss.ErrInvalidSignature)
		require.ErrorIs(t, xmss.Verify(pubkey, root, append(bytes.Clone(sig), 0)), xmss.ErrInvalidSignature)
	})
}

func BenchmarkVerify(b *testing.B) {
	pubkey, root, sig := signedRoot(b, 0)
	b.ReportAllocs()
	for b.Loop() {
		if err := xmss.Verify(pubkey, root, sig); err != nil {
			b.Fatal(err)
		}
	}
}
