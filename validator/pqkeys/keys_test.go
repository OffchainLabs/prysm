package pqkeys

import (
	"context"
	"testing"

	"github.com/OffchainLabs/prysm/v7/crypto/pqseed"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"github.com/OffchainLabs/prysm/v7/validator/vrftree"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"github.com/tyler-smith/go-bip39"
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
	t.Run("ERC test vector", func(t *testing.T) {
		account := vectorAccount()
		require.Equal(t, xmssPubkey(hexutil.MustDecode(vectorXMSSPubkey)), account.Pubkey)
		require.Equal(t, [32]byte(hexutil.MustDecode(vectorXMSSSeed)), account.XMSSSeed)
		require.NotEqual(t, account.XMSSSeed, account.VRFSeed)
	})

	t.Run("VRF roots of the pq-devnet-2 check values", func(t *testing.T) {
		// The VRF roots of accounts 0 to 2 of the default ethereum-package mnemonic on chain 3151908, and the records of
		// these accounts in the VRF state of the Kurtosis keys: bytes 0 to 3,083 of
		// https://pq-keys.ethpandaops.io/public/v2/kurtosis/1000/04b1a557269e5e1b-3151908-validator.vrf.
		const (
			mnemonic = "giant issue aisle success illegal bike spike question tent bar rely arctic volcano long crawl hungry vocal artwork sniff fantasy very lucky have athlete"
			chainID  = 3151908
		)

		roots := []string{
			"0x6f3f2b849d7f825151764bf862b1b132b80cd2b6e38b7024002c1a23aeb4c9d6",
			"0x57f59083c25b4e982c4641a897472105cac37f1b2ac6dc3445e17ae707a7353a",
			"0x89cbdd7f34df8b93e3465ed1ac91795303b98351f9fdfed34b7abef2e9fe51c5",
		}

		source, err := NewVRFStateSource("testdata/kurtosis_vrf_0-2.bin")
		require.NoError(t, err)

		wanted := make(map[[32]byte]bool, len(roots))
		for _, root := range roots {
			wanted[[32]byte(hexutil.MustDecode(root))] = true
		}

		records, err := source.Records(t.Context(), wanted)
		require.NoError(t, err)
		require.Equal(t, len(roots), len(records))

		seed := bip39.NewSeed(mnemonic, "")
		for i, root := range roots {
			path := pqseed.AccountPath{ChainID: chainID, Role: pqseed.RoleValidator, Account: uint32(i)}
			accountSeed, err := pqseed.AccountSeed(seed, path)
			require.NoError(t, err)

			// The public key plays no part in the VRF tree.
			account := NewAccount(xmssPubkey{}, accountSeed)
			record := records[[32]byte(hexutil.MustDecode(root))]

			tree, err := vrftree.NewFull(t.Context(), account.VRFSeed, record.Root, record.Branch)
			require.NoError(t, err)
			require.Equal(t, record.Root, tree.Root())
		}
	})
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
