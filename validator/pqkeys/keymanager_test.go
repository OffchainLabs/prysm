package pqkeys

import (
	"testing"

	fieldparams "github.com/OffchainLabs/prysm/v7/config/fieldparams"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"github.com/OffchainLabs/prysm/v7/validator/keymanager"
)

func TestKeymanager(t *testing.T) {
	account := vectorAccount()
	km := NewKeymanager([]Account{account})

	t.Run("accounts", func(t *testing.T) {
		require.DeepEqual(t, []Account{account}, km.Accounts())
	})

	t.Run("public keys", func(t *testing.T) {
		pubkeys, err := km.FetchValidatingPublicKeys(t.Context())
		require.NoError(t, err)
		require.DeepEqual(t, [][fieldparams.BLSPubkeyLength]byte{account.ValidatorPubkey()}, pubkeys)
	})

	t.Run("no BLS signature", func(t *testing.T) {
		_, err := km.Sign(t.Context(), nil)
		require.ErrorIs(t, err, errNoBLSKeys)
	})

	t.Run("no keystore extraction", func(t *testing.T) {
		_, err := km.ExtractKeystores(t.Context(), nil, "")
		require.ErrorIs(t, err, errNoBLSKeys)
	})

	t.Run("no keystore deletion", func(t *testing.T) {
		_, err := km.DeleteKeystores(t.Context(), nil)
		require.ErrorContains(t, "cannot delete keystores", err)
	})

	t.Run("no account listing", func(t *testing.T) {
		err := km.ListKeymanagerAccounts(t.Context(), keymanager.ListKeymanagerAccountConfig{})
		require.ErrorContains(t, "cannot list accounts", err)
	})

	t.Run("account changes", func(t *testing.T) {
		subscription := km.SubscribeAccountChanges(make(chan [][fieldparams.BLSPubkeyLength]byte))
		subscription.Unsubscribe()
	})
}
