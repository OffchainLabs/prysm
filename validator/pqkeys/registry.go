package pqkeys

import (
	"context"
	"fmt"
	"runtime"
	"sync"
	"time"

	"github.com/sirupsen/logrus"
	"golang.org/x/sync/errgroup"
)

type Config struct {
	Seed       []byte // BIP-39 seed of the mnemonic.
	Accounts   Range
	KeysDir    string // ERC-8519 keystores, used in place of the mnemonic when set.
	SecretsDir string
	ChainID    uint64
	XMSSLeaves Range
	VRFSlots   Range
	CacheDir   string          // Empty for no cache on disk.
	XMSSCache  *PublishedCache // Nil for none.
}

// Registry holds the keys of the validators, by the 48 byte public key the validator client names them with.
type Registry struct {
	cfg Config

	mu      sync.RWMutex
	keys    map[Pubkey]*Keys
	pubkeys []Pubkey
	warned  map[Pubkey]bool
}

func NewRegistry(cfg Config) *Registry {
	return &Registry{cfg: cfg, keys: make(map[Pubkey]*Keys), warned: make(map[Pubkey]bool)}
}

// Load derives the keys of every account once. A later call does nothing.
func (r *Registry) Load(ctx context.Context) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	if len(r.pubkeys) > 0 {
		return nil
	}

	start := time.Now()
	sources, err := r.cfg.sources()
	if err != nil {
		return err
	}
	derived := make([]*Keys, len(sources))

	// A key build runs on one thread and cannot be stopped.
	group, ctx := errgroup.WithContext(ctx)
	group.SetLimit(runtime.GOMAXPROCS(0))
	for i, src := range sources {
		group.Go(func() error {
			if err := ctx.Err(); err != nil {
				return err
			}
			keys, err := r.cfg.derive(ctx, src)
			if err != nil {
				return fmt.Errorf("%s: %w", src.name, err)
			}
			derived[i] = keys
			return nil
		})
	}
	if err := group.Wait(); err != nil {
		for _, keys := range derived {
			if keys != nil {
				keys.XMSS.Close()
				keys.VRF.Close()
			}
		}
		return err
	}

	for _, keys := range derived {
		xmss, err := keys.XMSS.PublicKey()
		if err != nil {
			return fmt.Errorf("XMSS public key of %s: %w", keys.Name, err)
		}
		pubkey := ClientPubkey(xmss)
		r.keys[pubkey] = keys
		r.pubkeys = append(r.pubkeys, pubkey)
	}

	fields := logrus.Fields{
		"count":      len(derived),
		"xmssLeaves": r.cfg.XMSSLeaves.String(),
		"vrfSlots":   r.cfg.VRFSlots.String(),
		"elapsed":    time.Since(start),
	}
	if r.cfg.XMSSCache != nil {
		fields["fromPublishedCache"] = r.cfg.XMSSCache.hits.Load()
	}
	log.WithFields(fields).Info("Loaded post-quantum keys")

	return nil
}

func (r *Registry) Keys(pubkey Pubkey) (*Keys, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	keys, ok := r.keys[pubkey]
	return keys, ok
}

// Pubkeys returns the public keys in account order, or in keystore file name order.
func (r *Registry) Pubkeys() []Pubkey {
	r.mu.RLock()
	defer r.mu.RUnlock()

	return append([]Pubkey(nil), r.pubkeys...)
}

func (r *Registry) XMSSPubkey(pubkey Pubkey) (xmssPubkey, bool) {
	if _, ok := r.Keys(pubkey); !ok {
		return xmssPubkey{}, false
	}
	return xmssPubkey(pubkey[len(pubkey)-len(xmssPubkey{}):]), true
}

func (r *Registry) Pubkey(xmss xmssPubkey) (Pubkey, bool) {
	pubkey := ClientPubkey(xmss)
	_, ok := r.Keys(pubkey)
	return pubkey, ok
}

// CheckVRFRoot warns once when the state holds another VRF root than the derived one, since every block would be invalid.
func (r *Registry) CheckVRFRoot(pubkey Pubkey, root vrfRoot) {
	r.mu.Lock()
	defer r.mu.Unlock()

	keys, ok := r.keys[pubkey]
	if !ok || keys.VRFRoot == root || r.warned[pubkey] {
		return
	}
	r.warned[pubkey] = true
	log.WithFields(logrus.Fields{
		"pubkey":  fmt.Sprintf("%#x", pubkey),
		"name":    keys.Name,
		"state":   fmt.Sprintf("%#x", root),
		"derived": fmt.Sprintf("%#x", keys.VRFRoot),
	}).Error("VRF root in the state is not the derived one, check --vrf-slots, this validator cannot propose")
}
