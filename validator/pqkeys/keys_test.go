package pqkeys

import (
	"context"
	"testing"

	"github.com/OffchainLabs/prysm/v7/testing/require"
	"github.com/ethereum/go-ethereum/common/hexutil"
)

// Test vector of ERC-8517 and ERC-8519: the validator of account 0 on chain 1.
const (
	vectorAccountSeed = "0x78897286a417216b2c8fed7023496767bff03e25ce194c3c8123ab1a93feaed1"
	vectorXMSSPubkey  = "0x9023e9124c4c6a0af5f47af8c4d042dcb93c2341654d727c3d8ec48199d05b04"
	vectorXMSSSeed    = "0xaa81fb7ad2abaadad451a643181480e0c96b3edbfd71a09aea5fe5032072227e"
)

// vectorAccount returns the account of the test vector.
func vectorAccount() Account {
	return NewAccount(xmssPubkey(hexutil.MustDecode(vectorXMSSPubkey)), [32]byte(hexutil.MustDecode(vectorAccountSeed)))
}

// requireVectorKeys checks that `keys` are the keys of the test vector.
func requireVectorKeys(t *testing.T, keys *Keys) {
	require.DeepEqual(t, hexutil.MustDecode(vectorXMSSPubkey), xmssPubkeyBytes(t, keys.XMSS))
}

func TestNewAccount(t *testing.T) {
	account := vectorAccount()
	require.Equal(t, xmssPubkey(hexutil.MustDecode(vectorXMSSPubkey)), account.Pubkey)
	require.Equal(t, [32]byte(hexutil.MustDecode(vectorXMSSSeed)), account.XMSSSeed)
	require.NotEqual(t, account.XMSSSeed, account.VRFSeed)
}

func TestValidatorPubkey(t *testing.T) {
	pubkey := ValidatorPubkey(xmssPubkey(hexutil.MustDecode(vectorXMSSPubkey)))
	require.DeepEqual(t, make([]byte, 16), pubkey[:16])
	require.DeepEqual(t, hexutil.MustDecode(vectorXMSSPubkey), pubkey[16:])
	require.Equal(t, pubkey, vectorAccount().ValidatorPubkey())
}

func TestDeriveAll(t *testing.T) {
	t.Run("cancelled context", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		cancel()

		_, err := DeriveAll(ctx, []Account{vectorAccount()})
		require.ErrorIs(t, err, context.Canceled)
	})

	t.Run("no account", func(t *testing.T) {
		keysByPubkey, err := DeriveAll(t.Context(), nil)
		require.NoError(t, err)
		require.Equal(t, 0, len(keysByPubkey))
	})

	t.Run("indexes by public key and skips duplicates", func(t *testing.T) {
		account := vectorAccount()

		keysByPubkey, err := DeriveAll(t.Context(), []Account{account, account})
		require.NoError(t, err)
		require.Equal(t, 1, len(keysByPubkey))

		keys, ok := keysByPubkey[account.Pubkey]
		require.Equal(t, true, ok)
		requireVectorKeys(t, keys)
	})
}
