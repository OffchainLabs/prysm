package local

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/OffchainLabs/prysm/v7/crypto/bls"
	"github.com/OffchainLabs/prysm/v7/encoding/bytesutil"
	"github.com/OffchainLabs/prysm/v7/testing/assert"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	accountsiface "github.com/OffchainLabs/prysm/v7/validator/accounts/iface"
	mock "github.com/OffchainLabs/prysm/v7/validator/accounts/testing"
	"github.com/OffchainLabs/prysm/v7/validator/keymanager"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"github.com/google/uuid"
	logTest "github.com/sirupsen/logrus/hooks/test"
	keystorev4 "github.com/wealdtech/go-eth2-wallet-encryptor-keystorev4"
)

const password = "secretPassw0rd$1999"

func createRandomKeystore(t testing.TB, password string) *keymanager.Keystore {
	encryptor := keystorev4.New()
	id, err := uuid.NewRandom()
	require.NoError(t, err)
	validatingKey, err := bls.RandKey()
	require.NoError(t, err)
	pubKey := validatingKey.PublicKey().Marshal()
	cryptoFields, err := encryptor.Encrypt(validatingKey.Marshal(), password)
	require.NoError(t, err)
	return &keymanager.Keystore{
		Crypto:      cryptoFields,
		Pubkey:      fmt.Sprintf("%x", pubKey),
		ID:          id.String(),
		Version:     encryptor.Version(),
		Description: encryptor.Name(),
	}
}

func TestLocalKeymanager_NoDuplicates(t *testing.T) {
	numKeys := 50
	pubKeys := make([][]byte, numKeys)
	privKeys := make([][]byte, numKeys)
	for i := range numKeys {
		priv, err := bls.RandKey()
		require.NoError(t, err)
		privKeys[i] = priv.Marshal()
		pubKeys[i] = priv.PublicKey().Marshal()
	}
	wallet := &mock.Wallet{
		WalletPassword: "Passwordz0202$",
	}
	dr := &Keymanager{
		wallet: wallet,
	}
	ctx := t.Context()
	_, err := dr.CreateAccountsKeystore(ctx, privKeys, pubKeys)
	require.NoError(t, err)

	// We expect the 50 keys in the account store to match.
	require.NotNil(t, dr.accountsStore)
	require.Equal(t, len(dr.accountsStore.PublicKeys), len(dr.accountsStore.PrivateKeys))
	require.Equal(t, len(dr.accountsStore.PublicKeys), numKeys)
	for i := 0; i < len(dr.accountsStore.PrivateKeys); i++ {
		assert.DeepEqual(t, dr.accountsStore.PrivateKeys[i], privKeys[i])
		assert.DeepEqual(t, dr.accountsStore.PublicKeys[i], pubKeys[i])
	}

	// Re-run the create accounts keystore function with the same pubkeys.
	_, err = dr.CreateAccountsKeystore(ctx, privKeys, pubKeys)
	require.NoError(t, err)

	// We expect nothing to change.
	require.NotNil(t, dr.accountsStore)
	require.Equal(t, len(dr.accountsStore.PublicKeys), len(dr.accountsStore.PrivateKeys))
	require.Equal(t, len(dr.accountsStore.PublicKeys), numKeys)
	for i := 0; i < len(dr.accountsStore.PrivateKeys); i++ {
		assert.DeepEqual(t, dr.accountsStore.PrivateKeys[i], privKeys[i])
		assert.DeepEqual(t, dr.accountsStore.PublicKeys[i], pubKeys[i])
	}

	// Now, we run the function again but with a new priv and pubkey and this
	// time, we do expect a change.
	privKey, err := bls.RandKey()
	require.NoError(t, err)
	privKeys = append(privKeys, privKey.Marshal())
	pubKeys = append(pubKeys, privKey.PublicKey().Marshal())

	_, err = dr.CreateAccountsKeystore(ctx, privKeys, pubKeys)
	require.NoError(t, err)
	require.Equal(t, len(dr.accountsStore.PublicKeys), len(dr.accountsStore.PrivateKeys))

	// We should have 1 more new key in the store.
	require.Equal(t, numKeys+1, len(dr.accountsStore.PrivateKeys))
}

func TestLocalKeymanager_ImportKeystores(t *testing.T) {
	hook := logTest.NewGlobal()
	ctx := t.Context()
	// Setup the keymanager.
	wallet := &mock.Wallet{
		Files:          make(map[string]map[string][]byte),
		WalletPassword: password,
	}
	dr := &Keymanager{
		wallet:        wallet,
		accountsStore: &accountStore{},
	}

	t.Run("same password used to decrypt all keystores", func(t *testing.T) {
		numKeystores := 5
		keystores := make([]*keymanager.Keystore, numKeystores)
		passwords := make([]string, numKeystores)
		for i := range numKeystores {
			keystores[i] = createRandomKeystore(t, password)
			passwords[i] = password
		}
		statuses, err := dr.ImportKeystores(
			ctx,
			keystores,
			passwords,
		)
		require.NoError(t, err)
		require.Equal(t, numKeystores, len(statuses))
		for _, status := range statuses {
			require.Equal(t, keymanager.StatusImported, status.Status)
		}
		require.LogsContain(t, hook, "Successfully imported validator key(s)")
	})
	t.Run("each imported keystore with a different password succeeds", func(t *testing.T) {
		numKeystores := 5
		keystores := make([]*keymanager.Keystore, numKeystores)
		passwords := make([]string, numKeystores)
		for i := range numKeystores {
			pass := password + strconv.Itoa(i)
			keystores[i] = createRandomKeystore(t, pass)
			passwords[i] = pass
		}
		statuses, err := dr.ImportKeystores(
			ctx,
			keystores,
			passwords,
		)
		require.NoError(t, err)
		require.Equal(t, numKeystores, len(statuses))
		for _, status := range statuses {
			require.Equal(t, keymanager.StatusImported, status.Status)
		}
		require.LogsContain(t, hook, "Successfully imported validator key(s)")
	})
	t.Run("some succeed, some fail to decrypt, some duplicated", func(t *testing.T) {
		keystores := make([]*keymanager.Keystore, 0)
		passwords := make([]string, 0)

		// First keystore is normal.
		keystore1 := createRandomKeystore(t, password)
		keystores = append(keystores, keystore1)
		passwords = append(passwords, password)

		// Second keystore is a duplicate of the first.
		keystores = append(keystores, keystore1)
		passwords = append(passwords, password)

		// Third keystore has a wrong password.
		keystore3 := createRandomKeystore(t, password)
		keystores = append(keystores, keystore3)
		passwords = append(passwords, "foobar")

		statuses, err := dr.ImportKeystores(
			ctx,
			keystores,
			passwords,
		)
		require.NoError(t, err)
		require.Equal(t, len(keystores), len(statuses))
		require.Equal(
			t,
			keymanager.StatusImported,
			statuses[0].Status,
		)
		require.Equal(
			t,
			keymanager.StatusDuplicate,
			statuses[1].Status,
		)
		require.Equal(
			t,
			keymanager.StatusError,
			statuses[2].Status,
		)
		require.Equal(
			t,
			fmt.Sprintf("incorrect password for key 0x%s", keystores[2].Pubkey),
			statuses[2].Message,
		)
		b, err := hexutil.Decode("0x" + keystore1.Pubkey)
		require.NoError(t, err)
		require.LogsContain(t, hook, fmt.Sprintf("%#x", bytesutil.Trunc(b)))
		require.LogsContain(t, hook, "Successfully imported validator key(s)")
	})
	t.Run("All fail or duplicated", func(t *testing.T) {
		// First keystore is normal.
		keystore1 := createRandomKeystore(t, password)
		// First Import successfully
		statuses, err := dr.ImportKeystores(
			ctx,
			[]*keymanager.Keystore{keystore1},
			[]string{password},
		)
		require.NoError(t, err)
		require.Equal(t, len(statuses), 1)

		keystores := make([]*keymanager.Keystore, 0)
		passwords := make([]string, 0)
		// Second keystore is a duplicate of the first.
		keystores = append(keystores, keystore1)
		passwords = append(passwords, password)

		// Third keystore has a wrong password.
		keystore3 := createRandomKeystore(t, password)
		keystores = append(keystores, keystore3)
		passwords = append(passwords, "foobar")

		statuses, err = dr.ImportKeystores(
			ctx,
			keystores,
			passwords,
		)
		require.NoError(t, err)
		require.Equal(t, len(keystores), len(statuses))
		require.Equal(
			t,
			keymanager.StatusDuplicate,
			statuses[0].Status,
		)
		require.Equal(
			t,
			keymanager.StatusError,
			statuses[1].Status,
		)
		require.Equal(
			t,
			fmt.Sprintf("incorrect password for key 0x%s", keystores[1].Pubkey),
			statuses[1].Message,
		)
		require.LogsContain(t, hook, "No keys were imported")
	})
	t.Run("file write fails during import", func(t *testing.T) {
		wallet.HasWriteFileError = true
		copyStore := dr.accountsStore.Copy()
		keystore1 := createRandomKeystore(t, password)
		statuses, err := dr.ImportKeystores(
			ctx,
			[]*keymanager.Keystore{keystore1},
			[]string{password},
		)
		require.ErrorContains(t, "could not write keystore file for accounts", err)
		require.Equal(t, len(statuses), 0)
		// local copy did not update due to bad file write
		require.DeepEqual(t, dr.accountsStore, copyStore)
	})
}

func TestLocalKeymanager_ImportKeystores_ChecksSecretKey(t *testing.T) {
	newKeymanager := func() *Keymanager {
		return &Keymanager{
			wallet:        &mock.Wallet{Files: make(map[string]map[string][]byte), WalletPassword: password},
			accountsStore: &accountStore{},
		}
	}

	t.Run("pubkey field of another key", func(t *testing.T) {
		km := newKeymanager()
		keystore := createRandomKeystore(t, password)
		keystore.Pubkey = createRandomKeystore(t, password).Pubkey
		statuses, err := km.ImportKeystores(t.Context(), []*keymanager.Keystore{keystore}, []string{password})
		require.NoError(t, err)
		require.Equal(t, keymanager.StatusError, statuses[0].Status)
		require.StringContains(t, "does not match", statuses[0].Message)
		require.Equal(t, 0, len(km.accountsStore.PublicKeys))
	})

	t.Run("invalid secret key", func(t *testing.T) {
		km := newKeymanager()
		keystore := createRandomKeystore(t, password)
		cryptoFields, err := keystorev4.New().Encrypt(make([]byte, 32), password)
		require.NoError(t, err)
		keystore.Crypto = cryptoFields
		statuses, err := km.ImportKeystores(t.Context(), []*keymanager.Keystore{keystore}, []string{password})
		require.NoError(t, err)
		require.Equal(t, keymanager.StatusError, statuses[0].Status)
		require.Equal(t, 0, len(km.accountsStore.PublicKeys))
	})
}

// fsWallet is a minimal wallet backed by real files so the keystore file watcher runs.
type fsWallet struct {
	dir      string
	password string
}

func (w *fsWallet) AccountsDir() string { return w.dir }
func (w *fsWallet) Dir() string         { return w.dir }
func (w *fsWallet) Password() string    { return w.password }

func (w *fsWallet) ReadFileAtPath(_ context.Context, pathName, fileName string) ([]byte, error) {
	b, err := os.ReadFile(filepath.Join(w.dir, pathName, fileName))
	if os.IsNotExist(err) {
		return nil, errors.New("no files found")
	}
	return b, err
}

func (w *fsWallet) WriteFileAtPath(_ context.Context, pathName, fileName string, data []byte) (bool, error) {
	fp := filepath.Join(w.dir, pathName, fileName)
	if err := os.MkdirAll(filepath.Dir(fp), 0700); err != nil {
		return false, err
	}
	_, statErr := os.Stat(fp)
	if err := os.WriteFile(fp, data, 0600); err != nil {
		return false, err
	}
	return statErr == nil, nil
}

func (*fsWallet) InitializeKeymanager(context.Context, accountsiface.InitKeymanagerConfig) (keymanager.IKeymanager, error) {
	return nil, nil
}

func (*fsWallet) KeymanagerKind() keymanager.Kind { return keymanager.Local }

func TestLocalKeymanager_ImportKeypairs(t *testing.T) {
	t.Run("sequential imports with active file watcher", func(t *testing.T) {
		ResetCaches()
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		km, err := NewKeymanager(ctx, &SetupConfig{Wallet: &fsWallet{dir: t.TempDir(), password: password}})
		require.NoError(t, err)

		// Each import rewrites the keystore file, which the watcher reloads concurrently.
		numKeys := 5
		for range numKeys {
			priv, err := bls.RandKey()
			require.NoError(t, err)
			require.NoError(t, km.ImportKeypairs(ctx, [][]byte{priv.Marshal()}, [][]byte{priv.PublicKey().Marshal()}))
			time.Sleep(10 * time.Millisecond)
		}
		keys, err := km.FetchValidatingPublicKeys(ctx)
		require.NoError(t, err)
		require.Equal(t, numKeys, len(keys))
	})
	t.Run("imports race concurrent keystore file reloads", func(t *testing.T) {
		ResetCaches()
		ctx := t.Context()
		w := &fsWallet{dir: t.TempDir(), password: password}
		km, err := NewKeymanager(ctx, &SetupConfig{Wallet: w})
		require.NoError(t, err)
		seed, err := bls.RandKey()
		require.NoError(t, err)
		require.NoError(t, km.ImportKeypairs(ctx, [][]byte{seed.Marshal()}, [][]byte{seed.PublicKey().Marshal()}))

		accountsFile := filepath.Join(w.dir, AccountsPath, AccountsKeystoreFileName)
		done := make(chan struct{})
		go func() {
			defer close(done)
			for range 3 {
				km.reloadAccountsFromKeystoreFile(accountsFile)
			}
		}()
		for range 3 {
			priv, err := bls.RandKey()
			require.NoError(t, err)
			require.NoError(t, km.ImportKeypairs(ctx, [][]byte{priv.Marshal()}, [][]byte{priv.PublicKey().Marshal()}))
		}
		<-done

		keys, err := km.FetchValidatingPublicKeys(ctx)
		require.NoError(t, err)
		require.Equal(t, 4, len(keys))
	})
}

// The password "Müller" is prepared as EIP-2335 requires: NFKD form, then control codes removed,
// then UTF-8. The keystore was built from that prepared password with the EIP-2335 PBKDF2 test
// vector parameters, so the combining diaeresis of the NFKD form must stay in the password.
func TestLocalKeymanager_ImportKeystores_NFKDPassword(t *testing.T) {
	const keystoreJSON = `{
		"crypto": {
			"kdf": {
				"function": "pbkdf2",
				"params": {
					"dklen": 32,
					"c": 262144,
					"prf": "hmac-sha256",
					"salt": "d4e56740f876aef8c010b86a40d5f56745a118d0906a34e69aec8c0db1cb8fa3"
				},
				"message": ""
			},
			"checksum": {
				"function": "sha256",
				"params": {},
				"message": "02975847288e56cd4ffd142293c847aa6afbf1ab91a4f547c680349e3b1ba486"
			},
			"cipher": {
				"function": "aes-128-ctr",
				"params": {
					"iv": "264daa3f303d7259501c93d997d84fe6"
				},
				"message": "fdf96b11f40709acb6d7cfa86070b37ed5e4be745945de986090abe4b3f4febf"
			}
		},
		"description": "",
		"pubkey": "9612d7a727c9d0a22e185a1c768478dfe919cada9266988cb32359c11f2b7b27f4ae4040902382ae2910c15e2b420d07",
		"path": "m/12381/60/0/0",
		"uuid": "64625def-3331-4eea-ab6f-782f3ed16a83",
		"version": 4
	}`
	keystore := &keymanager.Keystore{}
	require.NoError(t, json.Unmarshal([]byte(keystoreJSON), keystore))
	dr := &Keymanager{}
	privKeyBytes, _, _, err := dr.attemptDecryptKeystore(keystorev4.New(), keystore, "Müller")
	require.NoError(t, err)
	assert.Equal(t, "0x000000000019d6689c085ae165831e934ff763ae46a2a6c172b3f1b60a8ce26f", hexutil.Encode(privKeyBytes))
}
