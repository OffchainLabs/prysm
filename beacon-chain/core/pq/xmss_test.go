package pq

import (
	"encoding/binary"
	"testing"

	"github.com/OffchainLabs/prysm/v7/testing/require"
	leanpq "leanvm.org/go"
)

func TestVerifyXMSS(t *testing.T) {
	const leafIndex = uint32(700)

	key, err := leanpq.XmssSecretKeyFromSeedPruned([32]byte{0x01}, 0, 1023)
	require.NoError(t, err)
	defer key.Close()

	pubkey, err := key.PublicKey()
	require.NoError(t, err)

	message := [32]byte{0x02}
	var padded [40]byte
	copy(padded[:], message[:])
	signature, err := key.Sign(padded, leafIndex)
	require.NoError(t, err)

	t.Run("valid", func(t *testing.T) {
		require.NoError(t, VerifyXMSS(pubkey[:], message, signature[:]))
	})

	t.Run("state pubkey of 48 bytes", func(t *testing.T) {
		statePubkey := append(make([]byte, 8), pubkey[:]...)
		require.NoError(t, VerifyXMSS(statePubkey, message, signature[:]))
	})

	t.Run("signature claiming another leaf", func(t *testing.T) {
		tampered := signature
		binary.LittleEndian.PutUint32(tampered[:4], leafIndex+1)
		require.ErrorIs(t, VerifyXMSS(pubkey[:], message, tampered[:]), ErrInvalidXMSSSignature)
	})

	t.Run("other message", func(t *testing.T) {
		require.ErrorIs(t, VerifyXMSS(pubkey[:], [32]byte{0x03}, signature[:]), ErrInvalidXMSSSignature)
	})

	t.Run("short signature", func(t *testing.T) {
		require.ErrorIs(t, VerifyXMSS(pubkey[:], message, signature[:100]), ErrInvalidXMSSSignature)
	})

	t.Run("short public key", func(t *testing.T) {
		require.ErrorIs(t, VerifyXMSS(pubkey[:31], message, signature[:]), ErrInvalidXMSSSignature)
	})
}
