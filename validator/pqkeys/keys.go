// Package pqkeys loads the post-quantum keys of the leanXMSS validators of a validator client.
//
// Each validator has an ERC-8519 keystore, which holds its account seed. ERC-8517 expands the account seed into the
// seeds of its keys:
//   - the XMSS private key is the leanVM key of the leanXMSS seed, from `leanpq.XmssSecretKeyFromSeed`,
//   - the VRF tree is the full tree of package vrftree, of the VRF seed. Its leaves below 2^20 are derived from the
//     VRF seed, and the branch joining them to the VRF root comes from the VRF state the genesis tool publishes.
//
// The validator client knows a validator by the 48-byte public key of the validator registry: 16 zero bytes, then the
// XMSS public key.
package pqkeys

import (
	"context"
	"fmt"
	"sync"
	"time"

	fieldparams "github.com/OffchainLabs/prysm/v7/config/fieldparams"
	"github.com/OffchainLabs/prysm/v7/crypto/pqseed"
	"github.com/sirupsen/logrus"
	leanpq "leanvm.org/go"
)

type (
	// Account is a validator of the validator client, from its ERC-8519 keystore.
	Account struct {
		Pubkey   xmssPubkey              // XMSS public key, as the keystore gives it.
		XMSSSeed [pqseed.SeedLength]byte // Seed of the XMSS key.
		VRFSeed  [pqseed.SeedLength]byte // Seed of the VRF tree.
	}

	// Keys are the post-quantum keys of a validator, except its VRF tree.
	// The VRF tree needs the VRF root of the validator in the state: the registry builds it once the root is known.
	Keys struct {
		XMSS *leanpq.XmssSecretKey // Signs the messages of the validator.

		cache *xmssDiskCache // Tree cache of XMSS on disk. Nil if there is none.
	}
)

// NewAccount returns the account of XMSS public key `pubkey` and account seed `accountSeed`.
func NewAccount(pubkey xmssPubkey, accountSeed [pqseed.SeedLength]byte) Account {
	return Account{
		Pubkey:   pubkey,
		XMSSSeed: pqseed.XMSSSeed(accountSeed),
		VRFSeed:  pqseed.VRFSeed(accountSeed),
	}
}

// ValidatorPubkey returns the public key the validator client knows the account by.
func (a Account) ValidatorPubkey() validatorPubkey {
	return ValidatorPubkey(a.Pubkey)
}

// ValidatorPubkey returns the public key the validator client knows the validator of XMSS public key `pubkey` by:
// 16 zero bytes, then `pubkey`, as in the validator registry.
func ValidatorPubkey(pubkey xmssPubkey) validatorPubkey {
	validatorKey := validatorPubkey{}
	copy(validatorKey[fieldparams.BLSPubkeyLength-fieldparams.XMSSPubkeyLength:], pubkey[:])

	return validatorKey
}

// PersistXMSS writes the trees of the XMSS key to its tree cache on disk, if it has one and they changed since they
// were last written or read, so that a restart loads them instead of building them.
func (k *Keys) PersistXMSS() error {
	if k.cache == nil {
		return nil
	}

	if err := k.cache.write(k.XMSS); err != nil {
		return fmt.Errorf("write the XMSS tree cache %s: %w", k.cache.path, err)
	}

	return nil
}

// DeriveAll builds the XMSS keys of `accounts`, indexed by XMSS public key. It builds the keys one after the other:
// building a key takes a few CPU seconds, spread over all CPUs. It uses no tree cache: see XMSSLoader.DeriveAll.
func DeriveAll(ctx context.Context, accounts []Account) (map[xmssPubkey]*Keys, error) {
	keysByPubkey := make(map[xmssPubkey]*Keys, len(accounts))
	start := time.Now()

	for _, account := range accounts {
		if _, ok := keysByPubkey[account.Pubkey]; ok {
			continue
		}

		// Building the XMSS key cannot be cancelled. Do not start it if the context is already done.
		if err := ctx.Err(); err != nil {
			closeKeys(keysByPubkey)
			return nil, fmt.Errorf("build the XMSS key of %#x: %w", account.Pubkey, err)
		}

		xmssKey, err := leanpq.XmssSecretKeyFromSeed(account.XMSSSeed)
		if err != nil {
			closeKeys(keysByPubkey)
			return nil, fmt.Errorf("build the XMSS key of %#x: %w", account.Pubkey, err)
		}

		keysByPubkey[account.Pubkey] = &Keys{XMSS: xmssKey}

		log.WithFields(logrus.Fields{
			"derived": len(keysByPubkey),
			"total":   len(accounts),
			"elapsed": time.Since(start),
		}).Debug("Derived post-quantum keys")
	}

	return keysByPubkey, nil
}

// closeKeys releases the XMSS keys of `keysByPubkey`.
func closeKeys(keysByPubkey map[xmssPubkey]*Keys) {
	for _, keys := range keysByPubkey {
		keys.XMSS.Close()
	}
}

// DeriveAll builds the XMSS keys of `accounts`, indexed by XMSS public key, as the package-level DeriveAll does, but
// loads the trees of the XMSS keys from the tree caches when
// they have valid ones: well under a millisecond per key, instead of a few CPU seconds.
//
// It reads the tree caches on disk, then the published tree cache for the keys not on disk, each for
// `xmssCacheFetchWorkers` keys at once. It then builds the keys without valid trees one after the other: building a
// key already uses all CPUs.
func (l *XMSSLoader) DeriveAll(ctx context.Context, accounts []Account) (map[xmssPubkey]*Keys, error) {
	type pending struct {
		pubkey xmssPubkey
		seed   [32]byte
		disk   *xmssDiskCache
		key    *leanpq.XmssSecretKey
		from   string // Where the trees were read from. Empty if the key is to build.
	}

	// closePending releases the XMSS keys of `all` already loaded or built, when DeriveAll fails.
	closePending := func(all []*pending) {
		for _, p := range all {
			p.key.Close()
		}
	}

	all := make([]*pending, 0, len(accounts))
	seen := make(map[xmssPubkey]bool, len(accounts))
	for _, account := range accounts {
		if seen[account.Pubkey] {
			continue
		}

		seen[account.Pubkey] = true
		all = append(all, &pending{
			pubkey: account.Pubkey,
			seed:   account.XMSSSeed,
			disk:   l.newDiskCache(account.Pubkey, account.XMSSSeed),
		})
	}

	start := time.Now()

	// First the tree caches on disk.
	forEachParallel(all, func(p *pending) {
		if p.key = l.loadFromDisk(p.pubkey, p.seed, p.disk); p.key != nil {
			p.from = "disk"
		}
	})

	// Then the published tree cache, for the keys not on disk.
	missing := make([]*pending, 0, len(all))
	for _, p := range all {
		if p.key == nil {
			missing = append(missing, p)
		}
	}

	l.sourceDown.Store(false)
	if len(missing) > 0 && l.usesPublished() {
		if published, err := l.publishedKeys(ctx); err != nil {
			log.WithError(err).Warn("Could not use the published XMSS tree cache, building the keys")
		} else {
			forEachParallel(missing, func(p *pending) {
				if p.key = l.loadPublished(ctx, p.pubkey, p.seed, published); p.key != nil {
					p.from = "published"
				}
			})
		}
	}

	counts := make(map[string]int)
	keysByPubkey := make(map[xmssPubkey]*Keys, len(all))
	for _, p := range all {
		if p.key == nil {
			// Building the XMSS key cannot be cancelled. Do not start it if the context is already done.
			if err := ctx.Err(); err != nil {
				closePending(all)
				return nil, fmt.Errorf("build the XMSS key of %#x: %w", p.pubkey, err)
			}

			key, err := leanpq.XmssSecretKeyFromSeed(p.seed)
			if err != nil {
				closePending(all)
				return nil, fmt.Errorf("build the XMSS key of %#x: %w", p.pubkey, err)
			}

			p.key, p.from = key, "seed"
		}

		counts[p.from]++
		keysByPubkey[p.pubkey] = &Keys{XMSS: p.key, cache: p.disk}

		log.WithFields(logrus.Fields{
			"pubkey":  fmt.Sprintf("%#x", p.pubkey),
			"from":    p.from,
			"derived": len(keysByPubkey),
			"total":   len(all),
			"elapsed": time.Since(start),
		}).Debug("Derived post-quantum keys")
	}

	log.WithFields(logrus.Fields{
		"fromDiskCache":      counts["disk"],
		"fromPublishedCache": counts["published"],
		"builtFromSeed":      counts["seed"],
		"elapsed":            time.Since(start),
	}).Info("Loaded the XMSS keys")

	return keysByPubkey, nil
}

// forEachParallel calls `f` on each item of `items`, on `xmssCacheFetchWorkers` items at once, and returns when all
// calls are done.
func forEachParallel[T any](items []T, f func(T)) {
	jobs := make(chan T)
	var wg sync.WaitGroup
	for range min(xmssCacheFetchWorkers, len(items)) {
		wg.Go(func() {
			for item := range jobs {
				f(item)
			}
		})
	}

	for _, item := range items {
		jobs <- item
	}

	close(jobs)
	wg.Wait()
}
