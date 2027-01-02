package testing

import (
	"testing"

	ethxmssvrf "ethereum.github.io/eth-xmss-vrf/go"
	"github.com/OffchainLabs/prysm/v7/testing/require"
)

// A lifetime of 2^3 leaves keeps key generation fast.
const logLifetime = 3

type Key struct {
	secret *ethxmssvrf.XmssSecretKey
	Pubkey []byte
}

func NewKey(tb testing.TB, seed byte) Key {
	secret, err := ethxmssvrf.XmssSecretKeyFromSeed(ethxmssvrf.Seed{seed}, logLifetime)
	require.NoError(tb, err)
	tb.Cleanup(func() {
		require.NoError(tb, secret.Close())
	})
	pubkey, err := secret.PublicKey()
	require.NoError(tb, err)
	return Key{secret: secret, Pubkey: pubkey[:]}
}

// Verification does not track leaf use, so tests sign every root with leaf 0.
func (k Key) Sign(tb testing.TB, signingRoot [32]byte) []byte {
	var message ethxmssvrf.XmssMessage
	copy(message[:], signingRoot[:])
	sig, err := k.secret.Sign(message, 0)
	require.NoError(tb, err)
	return sig[:]
}
