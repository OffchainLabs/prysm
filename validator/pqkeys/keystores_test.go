package pqkeys

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/OffchainLabs/prysm/v7/crypto/pqkeystore"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"github.com/ethereum/go-ethereum/common/hexutil"
)

const (
	testKeystorePassword = "test password" // Password of the test keystore.
	testChainID          = 1               // Chain ID of the path of the test keystore.
)

func TestLoadKeystores(t *testing.T) {
	// Building the keystore builds the XMSS key: do it once.
	keystore, err := pqkeystore.New([32]byte(hexutil.MustDecode(vectorAccountSeed)), testKeystorePassword, "m/5326/3600/1/0/0", pqkeystore.PBKDF2)
	require.NoError(t, err)

	encoded, err := json.Marshal(keystore)
	require.NoError(t, err)

	keystoreName := vectorXMSSPubkey + keystoreExtension
	passwordName := vectorXMSSPubkey + passwordExtension

	// setup returns a keys directory holding the test keystore with `field` set to `value`, if `field` is not empty,
	// and a secrets directory holding its password.
	setup := func(t *testing.T, field string, value any) (string, string) {
		keysDir, secretsDir := t.TempDir(), t.TempDir()

		content := encoded
		if field != "" {
			fields := make(map[string]any)
			require.NoError(t, json.Unmarshal(encoded, &fields))
			fields[field] = value

			content, err = json.Marshal(fields)
			require.NoError(t, err)
		}

		require.NoError(t, os.WriteFile(filepath.Join(keysDir, keystoreName), content, 0o600))
		require.NoError(t, os.WriteFile(filepath.Join(secretsDir, passwordName), []byte(testKeystorePassword+"\n"), 0o600))

		return keysDir, secretsDir
	}

	t.Run("loads the keystores", func(t *testing.T) {
		keysDir, secretsDir := setup(t, "", nil)

		// Ignored: a subdirectory, a hidden file and a file of another extension.
		require.NoError(t, os.Mkdir(filepath.Join(keysDir, "0x01.json"), 0o700))
		require.NoError(t, os.WriteFile(filepath.Join(keysDir, ".hidden.json"), []byte("not json"), 0o600))
		require.NoError(t, os.WriteFile(filepath.Join(keysDir, "README.md"), []byte("not json"), 0o600))

		accounts, err := LoadKeystores(t.Context(), keysDir, secretsDir, testChainID)
		require.NoError(t, err)
		require.DeepEqual(t, []Account{vectorAccount()}, accounts)
	})

	t.Run("no path", func(t *testing.T) {
		keysDir, secretsDir := setup(t, "path", "")

		accounts, err := LoadKeystores(t.Context(), keysDir, secretsDir, testChainID)
		require.NoError(t, err)
		require.Equal(t, 1, len(accounts))
	})

	t.Run("other chain", func(t *testing.T) {
		keysDir, secretsDir := setup(t, "", nil)

		_, err := LoadKeystores(t.Context(), keysDir, secretsDir, 3151908)
		require.ErrorContains(t, "is for chain ID 1, not 3151908", err)
	})

	t.Run("builder", func(t *testing.T) {
		keysDir, secretsDir := setup(t, "path", "m/5326/3600/1/1/0")

		_, err := LoadKeystores(t.Context(), keysDir, secretsDir, testChainID)
		require.ErrorContains(t, "is not the path of a validator", err)
	})

	t.Run("not named after its public key", func(t *testing.T) {
		keysDir, secretsDir := setup(t, "", nil)
		require.NoError(t, os.Rename(filepath.Join(keysDir, keystoreName), filepath.Join(keysDir, "keystore-0.json")))

		_, err := LoadKeystores(t.Context(), keysDir, secretsDir, testChainID)
		require.ErrorContains(t, "must be named "+keystoreName, err)
	})

	t.Run("not a post-quantum keystore", func(t *testing.T) {
		keysDir, secretsDir := setup(t, "version", 4)

		_, err := LoadKeystores(t.Context(), keysDir, secretsDir, testChainID)
		require.ErrorIs(t, err, pqkeystore.ErrNotPQKeystore)
	})

	t.Run("no password file", func(t *testing.T) {
		keysDir, secretsDir := setup(t, "", nil)
		require.NoError(t, os.Remove(filepath.Join(secretsDir, passwordName)))

		_, err := LoadKeystores(t.Context(), keysDir, secretsDir, testChainID)
		require.ErrorContains(t, "no password file "+filepath.Join(secretsDir, passwordName), err)
	})

	t.Run("wrong password", func(t *testing.T) {
		keysDir, secretsDir := setup(t, "", nil)
		require.NoError(t, os.WriteFile(filepath.Join(secretsDir, passwordName), []byte("wrong"), 0o600))

		_, err := LoadKeystores(t.Context(), keysDir, secretsDir, testChainID)
		require.ErrorIs(t, err, pqkeystore.ErrInvalidPassword)
	})

	t.Run("no keys directory", func(t *testing.T) {
		_, err := LoadKeystores(t.Context(), filepath.Join(t.TempDir(), "missing"), t.TempDir(), testChainID)
		require.ErrorIs(t, err, os.ErrNotExist)
	})
}
