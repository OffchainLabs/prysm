package izarkeys

import (
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/OffchainLabs/prysm/v7/crypto/xmsskeystore"
)

const (
	keystoreExtension = ".json"
	passwordExtension = ".txt"
)

// One scrypt decryption takes 256 MiB.
var decryptSlots = make(chan struct{}, 4)

// keystoreSources reads the ERC-8519 keystores 0x<XMSS public key>.json of `keysDir`, each with its password in 0x<XMSS public key>.txt of `secretsDir`.
func keystoreSources(keysDir, secretsDir string, chainID uint64, allowPruned bool) ([]source, error) {
	entries, err := os.ReadDir(keysDir)
	if err != nil {
		return nil, fmt.Errorf("read the keys directory: %w", err)
	}

	sources := make([]source, 0, len(entries))
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || strings.HasPrefix(name, ".") || filepath.Ext(name) != keystoreExtension {
			continue
		}
		src, err := keystoreSource(filepath.Join(keysDir, name), secretsDir, chainID, allowPruned)
		if err != nil {
			return nil, fmt.Errorf("keystore %s: %w", name, err)
		}
		sources = append(sources, src)
	}
	if len(sources) == 0 {
		return nil, fmt.Errorf("no keystore in %s", keysDir)
	}
	return sources, nil
}

func keystoreSource(path, secretsDir string, chainID uint64, allowPruned bool) (source, error) {
	data, err := os.ReadFile(path) // #nosec G304 -- Directory from the operator.
	if err != nil {
		return source{}, err
	}
	keystore, err := xmsskeystore.Parse(data)
	if err != nil {
		return source{}, err
	}
	pubkey, err := keystore.PubkeyBytes()
	if err != nil {
		return source{}, err
	}

	name := "0x" + hex.EncodeToString(pubkey[:])
	if filepath.Base(path) != name+keystoreExtension {
		return source{}, fmt.Errorf("must be named %s", name+keystoreExtension)
	}
	if *keystore.Role != xmsskeystore.RoleValidator {
		return source{}, errors.New("not a validator keystore")
	}
	root, err := keystore.VRFRootBytes()
	if err != nil {
		return source{}, err
	}
	account, err := keystoreAccount(keystore.Path, keystore.ChainID)
	if err != nil {
		return source{}, err
	}
	// Spec: ERC-8519 loading steps 2 and 3
	check := func() error {
		if keystore.ChainID != chainID {
			return fmt.Errorf("chain id %d, this network has %d", keystore.ChainID, chainID)
		}
		if keystore.Pruned() && !allowPruned {
			return fmt.Errorf("pruned key with log lifetimes %d and %d, refused without --xmss-allow-pruned-keys", keystore.XMSSLogLifetime, keystore.VRFLogLifetime)
		}
		return nil
	}

	passwordPath := filepath.Join(secretsDir, name+passwordExtension)
	if _, err := os.Stat(passwordPath); err != nil {
		return source{}, fmt.Errorf("password file: %w", err)
	}

	return source{
		name:      name,
		cacheName: name,
		leaves:    lifetimeRange(keystore.XMSSLogLifetime),
		slots:     lifetimeRange(keystore.VRFLogLifetime),
		pubkey:    &pubkey,
		vrfRoot:   &root,
		account:   account,
		cachePath: strings.TrimSuffix(path, keystoreExtension),
		seed: func() ([32]byte, error) {
			password, err := os.ReadFile(passwordPath) // #nosec G304 -- Directory from the operator.
			if err != nil {
				return [32]byte{}, fmt.Errorf("read the password file: %w", err)
			}

			decryptSlots <- struct{}{}
			defer func() { <-decryptSlots }()

			seed, err := keystore.Decrypt(strings.TrimRight(string(password), "\r\n"), check)
			if err != nil {
				return [32]byte{}, fmt.Errorf("decrypt with %s: %w", passwordPath, err)
			}
			return seed, nil
		},
	}, nil
}

// An empty path is allowed, ERC-8519 uses it for a seed that was not derived with ERC-8517.
func keystoreAccount(path string, chainID uint64) (*uint32, error) {
	if path == "" {
		return nil, nil
	}
	want := fmt.Sprintf("m/%d/%d/%d/%d/", purpose, coinType, chainID, validatorRole)
	suffix, ok := strings.CutPrefix(path, want)
	if !ok {
		return nil, fmt.Errorf("path %s is not a validator of chain id %d, want %s<account>/<generation>", path, chainID, want)
	}
	account, generation, ok := strings.Cut(suffix, "/")
	if !ok {
		return nil, errors.New("path " + path + " has no generation")
	}
	if n, err := strconv.ParseUint(generation, 10, 32); err != nil || n >= hardenedOffset {
		return nil, errors.New("path " + path + " has a bad generation")
	}
	n, err := strconv.ParseUint(account, 10, 32)
	if err != nil || n >= hardenedOffset {
		return nil, errors.New("path " + path + " has a bad account")
	}
	index := uint32(n)
	return &index, nil
}
