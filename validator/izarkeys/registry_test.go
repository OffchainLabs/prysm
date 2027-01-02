package izarkeys

import (
	"errors"
	"testing"

	"github.com/OffchainLabs/prysm/v7/testing/require"
)

// testRegistry returns a registry holding the keys of two accounts of a zero seed.
func testRegistry(t *testing.T) *Registry {
	registry := NewRegistry(Config{
		Seed:       make([]byte, 32),
		Accounts:   Range{First: 0, Last: 1},
		ChainID:    1,
		XMSSLeaves: Range{Last: 1},
		VRFSlots:   Range{Last: 1},
	})
	require.NoError(t, registry.Load(t.Context()))
	require.Equal(t, 2, len(registry.Pubkeys()))

	return registry
}

func TestRegistry_CheckRegistration(t *testing.T) {
	registry := testRegistry(t)
	client := registry.Pubkeys()[0]

	xmss, ok := registry.XMSSPubkey(client)
	require.Equal(t, true, ok)

	keys, ok := registry.Keys(client)
	require.Equal(t, true, ok)

	t.Run("local key", func(t *testing.T) {
		require.NoError(t, registry.CheckRegistration(xmss, keys.VRFRoot))
	})

	t.Run("unknown XMSS key", func(t *testing.T) {
		err := registry.CheckRegistration(xmssPubkey{0x01}, keys.VRFRoot)
		require.Equal(t, true, errors.Is(err, ErrUnknownXMSSKey))
	})

	t.Run("VRF root mismatch", func(t *testing.T) {
		err := registry.CheckRegistration(xmss, vrfRoot{0x01})
		require.Equal(t, true, errors.Is(err, ErrVRFRootMismatch))
	})
}
