package helpers_test

import (
	"testing"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/helpers"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"github.com/ethereum/go-ethereum/common/hexutil"
)

// Test values of the legacy derivations: a BLS public key, and the Keccak-256 hashes of it followed by the XMSS public
// key domain (0x00) and the VRF root domain (0x01), computed with `cast keccak`.
const (
	legacyBLSPubkey  = "0xa99a76ed7796f7be22d5b7e85deeb7c5677e88e511e0b337618f8c4eb61349b4bf2d153f649f7b53359fe8b94a38e44c"
	legacyXMSSPubkey = "0x31cc20cb1b388a95cd2b330a698da6422e07786cfa98ae7221c3c9b384df7fa8"
	legacyVRFRoot    = "0x2c31ddefed6caa267b05bdd4924a14db396edd2c7fd453672454131a86b5907b"
)

func TestIsLegacyPubkey(t *testing.T) {
	t.Run("BLS public key", func(t *testing.T) {
		require.Equal(t, true, helpers.IsLegacyPubkey(hexutil.MustDecode(legacyBLSPubkey)))
	})

	t.Run("padded XMSS public key", func(t *testing.T) {
		pubkey := append(make([]byte, 16), hexutil.MustDecode(legacyXMSSPubkey)...)
		require.Equal(t, false, helpers.IsLegacyPubkey(pubkey))
	})

	t.Run("wrong length", func(t *testing.T) {
		require.Equal(t, true, helpers.IsLegacyPubkey(make([]byte, 32)))
	})
}

func TestDepositPubkeyPQ(t *testing.T) {
	t.Run("legacy public key", func(t *testing.T) {
		pubkey := helpers.DepositPubkeyPQ(hexutil.MustDecode(legacyBLSPubkey))
		require.DeepEqual(t, make([]byte, 16), pubkey[:16])
		require.DeepEqual(t, hexutil.MustDecode(legacyXMSSPubkey), pubkey[16:])
	})

	t.Run("padded XMSS public key", func(t *testing.T) {
		padded := append(make([]byte, 16), hexutil.MustDecode(legacyXMSSPubkey)...)
		pubkey := helpers.DepositPubkeyPQ(padded)
		require.DeepEqual(t, padded, pubkey[:])
	})
}

func TestLegacyVRFRoot(t *testing.T) {
	root := helpers.LegacyVRFRoot(hexutil.MustDecode(legacyBLSPubkey))
	require.DeepEqual(t, hexutil.MustDecode(legacyVRFRoot), root[:])
}
