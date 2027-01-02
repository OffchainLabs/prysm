// Package izarkeys derives the leanXMSS and VRF keys of the validators of a validator client from a mnemonic or from
// ERC-8519 keystores, as ERC-8517 and the ethPandaOps genesis tool do.
package izarkeys

import (
	"bytes"
	"context"
	"fmt"

	ethxmssvrf "ethereum.github.io/eth-xmss-vrf/go"
	fieldparams "github.com/OffchainLabs/prysm/v7/config/fieldparams"
)

type (
	Pubkey     = [fieldparams.BLSPubkeyLength]byte
	xmssPubkey = [fieldparams.XMSSPubkeyLength]byte
	vrfRoot    = [fieldparams.VRFNodeLength]byte
)

type Keys struct {
	Name    string // "account N" of the mnemonic, or the keystore name.
	XMSS    *ethxmssvrf.XmssSecretKey
	VRF     *ethxmssvrf.VrfSecretKey
	VRFRoot vrfRoot
}

// ClientPubkey is the 48 byte deposit form of an XMSS public key, the zero XMSS_DEPOSIT_PREFIX then the key.
func ClientPubkey(xmss xmssPubkey) Pubkey {
	var pubkey Pubkey
	copy(pubkey[fieldparams.BLSPubkeyLength-fieldparams.XMSSPubkeyLength:], xmss[:])
	return pubkey
}

// source is one validator of the mnemonic or one keystore.
type source struct {
	name      string
	cacheName string
	seed      func() ([32]byte, error)
	leaves    Range       // XMSS leaves, always 0 to 2^b-1.
	slots     Range       // VRF slots.
	pubkey    *xmssPubkey // Public key the keystore names, nil for the mnemonic.
	vrfRoot   *vrfRoot    // VRF root the keystore names, nil for the mnemonic.
	account   *uint32     // ERC-8517 account of the keystore, nil without a path.
	cachePath string      // Keystore path without its extension, the ERC-8519 cache files sit next to it.
}

func (c Config) sources() ([]source, error) {
	if c.KeysDir != "" {
		return keystoreSources(c.KeysDir, c.SecretsDir, c.ChainID, c.AllowPruned)
	}
	if _, err := c.XMSSLeaves.logLifetime(); err != nil {
		return nil, fmt.Errorf("XMSS leaves: %w", err)
	}

	sources := make([]source, 0, uint64(c.Accounts.Last-c.Accounts.First)+1)
	for account := uint64(c.Accounts.First); account <= uint64(c.Accounts.Last); account++ {
		sources = append(sources, source{
			name:      fmt.Sprintf("account %d", account),
			cacheName: fmt.Sprintf("%d-%d", c.ChainID, account),
			seed:      func() ([32]byte, error) { return accountSeed(c.Seed, c.ChainID, account) },
			leaves:    c.XMSSLeaves,
			slots:     c.VRFSlots,
		})
	}
	return sources, nil
}

func (c Config) derive(ctx context.Context, src source) (*Keys, error) {
	keys, err := c.build(ctx, src)
	if err != nil {
		return nil, err
	}
	keys.Name = src.name
	if src.pubkey == nil {
		return keys, nil
	}

	pubkey, err := keys.XMSS.PublicKey()
	if err == nil && xmssPubkey(pubkey) != *src.pubkey {
		err = fmt.Errorf("the key over leaves %s has public key %#x, not the one of the keystore", src.leaves, pubkey)
	}
	if err == nil && keys.VRFRoot != *src.vrfRoot {
		err = fmt.Errorf("the VRF tree over slots %s has root %#x, not the one of the keystore", src.slots, keys.VRFRoot)
	}
	if err != nil {
		closeKeys(keys)
		return nil, err
	}
	return keys, nil
}

func closeKeys(keys *Keys) {
	if err := keys.XMSS.Close(); err != nil {
		log.WithError(err).Debug("Could not close the XMSS key")
	}
	if err := keys.VRF.Close(); err != nil {
		log.WithError(err).Debug("Could not close the VRF key")
	}
}

func (c Config) build(ctx context.Context, src source) (*Keys, error) {
	seed, err := src.seed()
	if err != nil {
		return nil, fmt.Errorf("account seed: %w", err)
	}
	xmssSeed, err := expandSeed(seed, xmssSeedInfo)
	if err != nil {
		return nil, fmt.Errorf("XMSS seed: %w", err)
	}
	vrfSeed, err := expandSeed(seed, vrfSeedInfo)
	if err != nil {
		return nil, fmt.Errorf("VRF seed: %w", err)
	}
	// ERC-8519 requires this check before any tree is built and before any cache is hashed.
	if src.pubkey != nil {
		if p := publicParameter(xmssSeed, src.leaves); !bytes.Equal(p[:], src.pubkey[:len(p)]) {
			return nil, fmt.Errorf("the public parameter %#x of the seed over leaves %s is not the one of the keystore", p, src.leaves)
		}
	}

	cache := c.cache(seed, src.cacheName)
	if keys := cache.read(xmssSeed, vrfSeed, src.leaves, src.slots); keys != nil {
		return keys, nil
	}

	xmss := src.xmssFromFile(xmssSeed)
	if xmss == nil {
		xmss = c.XMSSCache.xmss(ctx, src, xmssSeed)
	}
	if xmss == nil {
		lifetime, err := src.leaves.logLifetime()
		if err != nil {
			return nil, err
		}
		if xmss, err = ethxmssvrf.XmssSecretKeyFromSeed(xmssSeed, lifetime); err != nil {
			return nil, fmt.Errorf("build the XMSS key over leaves %s: %w", src.leaves, err)
		}
	}
	vrf := src.vrfFromFile(vrfSeed)
	if vrf == nil {
		if vrf, err = ethxmssvrf.VrfSecretKeyFromSeed(vrfSeed, src.slots.First, src.slots.Last); err != nil {
			closeKeys(&Keys{XMSS: xmss, VRF: vrf})
			return nil, fmt.Errorf("build the VRF key over slots %s: %w", src.slots, err)
		}
	}
	keys := &Keys{XMSS: xmss, VRF: vrf}
	root, err := vrf.PublicKey()
	if err != nil {
		closeKeys(keys)
		return nil, fmt.Errorf("VRF root: %w", err)
	}
	keys.VRFRoot = vrfRoot(root)

	if err := cache.write(keys, src.leaves, src.slots); err != nil {
		log.WithError(err).WithField("validator", src.name).Warn("Could not cache the XMSS and VRF keys, the next start builds them again")
	}
	return keys, nil
}
