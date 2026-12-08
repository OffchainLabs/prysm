package pq

import (
	"encoding/binary"
	"testing"

	"github.com/OffchainLabs/prysm/v7/testing/require"
	leanpq "leanvm.org/go"
)

func TestVerifyXMSS(t *testing.T) {
	const leafIndex = uint32(70_000)

	key, err := leanpq.XmssSecretKeyFromSeed([32]byte{0x01})
	require.NoError(t, err)
	defer key.Close()

	pubkey, err := key.PublicKey()
	require.NoError(t, err)

	message := [32]byte{0x02}
	signature, err := key.Sign(message, leafIndex)
	require.NoError(t, err)

	t.Run("valid", func(t *testing.T) {
		require.NoError(t, VerifyXMSS(pubkey[:], leafIndex, message, signature[:]))
	})

	t.Run("state pubkey of 48 bytes", func(t *testing.T) {
		padded := append(make([]byte, 16), pubkey[:]...)
		require.NoError(t, VerifyXMSS(padded, leafIndex, message, signature[:]))
	})

	t.Run("other leaf", func(t *testing.T) {
		require.ErrorIs(t, VerifyXMSS(pubkey[:], leafIndex+1, message, signature[:]), ErrInvalidXMSSSignature)
	})

	t.Run("signature claiming another leaf", func(t *testing.T) {
		tampered := signature
		binary.LittleEndian.PutUint32(tampered[:4], leafIndex+1)
		require.ErrorIs(t, VerifyXMSS(pubkey[:], leafIndex+1, message, tampered[:]), ErrInvalidXMSSSignature)
	})

	t.Run("other message", func(t *testing.T) {
		require.ErrorIs(t, VerifyXMSS(pubkey[:], leafIndex, [32]byte{0x03}, signature[:]), ErrInvalidXMSSSignature)
	})

	t.Run("short signature", func(t *testing.T) {
		require.ErrorIs(t, VerifyXMSS(pubkey[:], leafIndex, message, signature[:100]), ErrInvalidXMSSSignature)
	})

	t.Run("short public key", func(t *testing.T) {
		require.ErrorIs(t, VerifyXMSS(pubkey[:31], leafIndex, message, signature[:]), ErrInvalidXMSSSignature)
	})
}
