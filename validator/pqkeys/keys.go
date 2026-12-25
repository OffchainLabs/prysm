// Package pqkeys derives the leanXMSS and VRF keys of the validators of a validator client from a mnemonic or from
// ERC-8519 keystores, as ERC-8517 and the ethPandaOps genesis tool do.
package pqkeys

import (
	"context"
	"fmt"

	fieldparams "github.com/OffchainLabs/prysm/v7/config/fieldparams"
	leanpq "leanvm.org/go"
)

type (
	Pubkey     = [fieldparams.BLSPubkeyLength]byte
	xmssPubkey = [fieldparams.XMSSPubkeyLength]byte
	vrfRoot    = [fieldparams.VRFNodeLength]byte
)

type Keys struct {
	Name    string // "account N" of the mnemonic, or the keystore name.
	XMSS    *leanpq.XmssSecretKey
	VRF     *leanpq.VrfKey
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
	pubkey    *xmssPubkey // Public key the keystore names, nil for the mnemonic.
	account   *uint32     // ERC-8517 account of the keystore, nil without a path.
}

func (c Config) sources() ([]source, error) {
	if c.KeysDir != "" {
		return keystoreSources(c.KeysDir, c.SecretsDir, c.ChainID)
	}

	sources := make([]source, 0, uint64(c.Accounts.Last-c.Accounts.First)+1)
	for account := uint64(c.Accounts.First); account <= uint64(c.Accounts.Last); account++ {
		sources = append(sources, source{
			name:      fmt.Sprintf("account %d", account),
			cacheName: fmt.Sprintf("%d-%d", c.ChainID, account),
			seed:      func() ([32]byte, error) { return accountSeed(c.Seed, c.ChainID, account) },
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
	if err == nil && pubkey != *src.pubkey {
		err = fmt.Errorf("the key over leaves %s has public key %#x, not the one of the keystore, check --xmss-leaves", c.XMSSLeaves, pubkey)
	}
	if err != nil {
		keys.XMSS.Close()
		keys.VRF.Close()
		return nil, err
	}
	return keys, nil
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

	cache := c.cache(seed, src.cacheName)
	if keys := cache.read(xmssSeed, vrfSeed, c.XMSSLeaves, c.VRFSlots); keys != nil {
		return keys, nil
	}

	xmss := c.XMSSCache.xmss(ctx, src, xmssSeed, c.XMSSLeaves)
	if xmss == nil {
		if xmss, err = buildXMSS(xmssSeed, c.XMSSLeaves); err != nil {
			return nil, fmt.Errorf("build the XMSS key over leaves %s: %w", c.XMSSLeaves, err)
		}
	}
	vrf, err := buildVRF(vrfSeed, c.VRFSlots)
	if err != nil {
		xmss.Close()
		return nil, fmt.Errorf("build the VRF key over slots %s: %w", c.VRFSlots, err)
	}
	root, err := vrf.Root()
	if err != nil {
		xmss.Close()
		vrf.Close()
		return nil, fmt.Errorf("VRF root: %w", err)
	}

	keys := &Keys{XMSS: xmss, VRF: vrf, VRFRoot: root}
	if err := cache.write(keys, c.XMSSLeaves, c.VRFSlots); err != nil {
		log.WithError(err).WithField("validator", src.name).Warn("Could not cache the post-quantum keys, the next start builds them again")
	}
	return keys, nil
}

func buildXMSS(seed [32]byte, leaves Range) (*leanpq.XmssSecretKey, error) {
	if leaves == FullRange {
		return leanpq.XmssSecretKeyFromSeed(seed)
	}
	return leanpq.XmssSecretKeyFromSeedPruned(seed, leaves.First, leaves.Last)
}

func buildVRF(seed [32]byte, slots Range) (*leanpq.VrfKey, error) {
	if slots == FullRange {
		return leanpq.VrfKeyFromSeed(seed)
	}
	return leanpq.VrfKeyFromSeedPruned(seed, slots.First, slots.Last)
}
