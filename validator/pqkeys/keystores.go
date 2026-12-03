package pqkeys

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/OffchainLabs/prysm/v7/crypto/pqkeystore"
	"github.com/OffchainLabs/prysm/v7/crypto/pqseed"
	"github.com/sirupsen/logrus"
	"golang.org/x/sync/errgroup"
)

const (
	keystoreExtension      = ".json" // Extension of a keystore file in the keys directory.
	passwordExtension      = ".txt"  // Extension of a password file in the secrets directory.
	keystoreDecryptWorkers = 4       // Keystores decrypted at once. Decrypting a keystore with scrypt takes 256 MiB.
)

// keystoreFile is a keystore of the keys directory, with the path of its password file.
type keystoreFile struct {
	path         string
	passwordPath string
	pubkey       xmssPubkey
	keystore     *pqkeystore.Keystore
}

// LoadKeystores returns the accounts of the ERC-8519 keystores of `keysDir`, decrypted with the passwords of
// `secretsDir`.
//
// The keystore of a validator is the file `0x<XMSS public key>.json` of `keysDir`, and its password the file
// `0x<XMSS public key>.txt` of `secretsDir`. Subdirectories, hidden files and files of other extensions are ignored.
// The path of every keystore must be the path of a validator on the chain of ID `chainID`, if it has one.
func LoadKeystores(ctx context.Context, keysDir, secretsDir string, chainID uint64) ([]Account, error) {
	start := time.Now()

	files, err := listKeystores(keysDir, secretsDir)
	if err != nil {
		return nil, fmt.Errorf("list the keystores of %s: %w", keysDir, err)
	}

	for _, file := range files {
		if err := checkKeystorePath(file.keystore, chainID); err != nil {
			return nil, fmt.Errorf("keystore %s: %w", file.path, err)
		}
	}

	accounts := make([]Account, len(files))
	group, ctx := errgroup.WithContext(ctx)
	group.SetLimit(keystoreDecryptWorkers)
	for i, file := range files {
		group.Go(func() error {
			if err := ctx.Err(); err != nil {
				return err
			}

			account, err := decryptKeystore(file)
			if err != nil {
				return fmt.Errorf("keystore %s: %w", file.path, err)
			}

			accounts[i] = account
			return nil
		})
	}

	if err := group.Wait(); err != nil {
		return nil, fmt.Errorf("decrypt the keystores: %w", err)
	}

	log.WithFields(logrus.Fields{
		"keystores": len(accounts),
		"keysDir":   keysDir,
		"elapsed":   time.Since(start),
	}).Info("Loaded the XMSS keystores")

	return accounts, nil
}

// listKeystores reads the keystores of `keysDir`, and checks that each is named after its public key and has a
// password file in `secretsDir`.
func listKeystores(keysDir, secretsDir string) ([]keystoreFile, error) {
	entries, err := os.ReadDir(keysDir)
	if err != nil {
		return nil, fmt.Errorf("read the directory: %w", err)
	}

	files := make([]keystoreFile, 0, len(entries))
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || strings.HasPrefix(name, ".") || filepath.Ext(name) != keystoreExtension {
			log.WithField("path", filepath.Join(keysDir, name)).Debug("Ignoring a file that is not a keystore")
			continue
		}

		file, err := readKeystore(filepath.Join(keysDir, name), secretsDir)
		if err != nil {
			return nil, fmt.Errorf("keystore %s: %w", name, err)
		}

		files = append(files, file)
	}

	return files, nil
}

// readKeystore reads the keystore at `path`, and checks that it is named after its public key and has a password file
// in `secretsDir`.
func readKeystore(path, secretsDir string) (keystoreFile, error) {
	data, err := os.ReadFile(path) // #nosec G304 -- The keys directory is set by the operator.
	if err != nil {
		return keystoreFile{}, fmt.Errorf("read: %w", err)
	}

	keystore, err := pqkeystore.Parse(data)
	if err != nil {
		return keystoreFile{}, fmt.Errorf("parse: %w", err)
	}

	pubkey, err := keystore.PubkeyBytes()
	if err != nil {
		return keystoreFile{}, fmt.Errorf("public key: %w", err)
	}

	name := "0x" + hex.EncodeToString(pubkey[:])
	if filepath.Base(path) != name+keystoreExtension {
		return keystoreFile{}, fmt.Errorf("the keystore of public key %s must be named %s", name, name+keystoreExtension)
	}

	passwordPath := filepath.Join(secretsDir, name+passwordExtension)
	if _, err := os.Stat(passwordPath); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return keystoreFile{}, fmt.Errorf("no password file %s", passwordPath)
		}

		return keystoreFile{}, fmt.Errorf("password file: %w", err)
	}

	return keystoreFile{path: path, passwordPath: passwordPath, pubkey: pubkey, keystore: keystore}, nil
}

// checkKeystorePath checks that the path of `keystore`, if it has one, is the path of a validator on the chain of ID
// `chainID`.
func checkKeystorePath(keystore *pqkeystore.Keystore, chainID uint64) error {
	if keystore.Path == "" {
		return nil
	}

	path, err := pqseed.ParsePath(keystore.Path)
	if err != nil {
		return fmt.Errorf("parse the path: %w", err)
	}

	if uint64(path.ChainID) != chainID {
		return fmt.Errorf("the path %s is for chain ID %d, not %d", keystore.Path, path.ChainID, chainID)
	}

	if path.Role != pqseed.RoleValidator {
		return fmt.Errorf("the path %s is not the path of a validator", keystore.Path)
	}

	return nil
}

// decryptKeystore decrypts the keystore of `file` with its password, and returns its account.
func decryptKeystore(file keystoreFile) (Account, error) {
	password, err := os.ReadFile(file.passwordPath) // #nosec G304 -- The secrets directory is set by the operator.
	if err != nil {
		return Account{}, fmt.Errorf("read the password file: %w", err)
	}

	accountSeed, err := file.keystore.Decrypt(string(password))
	if err != nil {
		return Account{}, fmt.Errorf("decrypt with the password of %s: %w", file.passwordPath, err)
	}

	return NewAccount(file.pubkey, accountSeed), nil
}
