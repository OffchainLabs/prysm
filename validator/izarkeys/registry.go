package izarkeys

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"sync"
	"time"

	"github.com/OffchainLabs/prysm/v7/encoding/bytesutil"
	"github.com/sirupsen/logrus"
	"golang.org/x/sync/errgroup"
)

var (
	ErrUnknownXMSSKey  = errors.New("no local key has this XMSS public key")                   // The registered XMSS key is not a local key.
	ErrVRFRootMismatch = errors.New("the registered VRF root is not the one of the local key") // The registered VRF root is not the local one.
)

type Config struct {
	Seed        []byte // BIP-39 seed of the mnemonic.
	Accounts    Range
	KeysDir     string // ERC-8519 keystores, used in place of the mnemonic when set.
	SecretsDir  string
	ChainID     uint64
	AllowPruned bool  // Keystores with pruned keys load, for development networks.
	XMSSLeaves  Range // Mnemonic only, a keystore names its own lifetimes.
	VRFSlots    Range
	CacheDir    string          // Empty for no cache on disk.
	XMSSCache   *PublishedCache // Nil for none.
}

// Registry holds the keys of the validators, by the 48 byte public key the validator client names them with: the zero
// XMSS_DEPOSIT_PREFIX then the XMSS public key.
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
				closeKeys(keys)
			}
		}
		return err
	}

	for _, keys := range derived {
		xmss, err := keys.XMSS.PublicKey()
		if err != nil {
			return fmt.Errorf("XMSS public key of %s: %w", keys.Name, err)
		}
		pubkey := ClientPubkey(xmssPubkey(xmss))
		r.keys[pubkey] = keys
		r.pubkeys = append(r.pubkeys, pubkey)
	}

	fields := logrus.Fields{
		"count":   len(derived),
		"elapsed": time.Since(start),
	}
	if len(sources) > 0 {
		fields["xmssLeaves"] = sources[0].leaves.String()
		fields["vrfSlots"] = sources[0].slots.String()
	}
	if r.cfg.XMSSCache != nil {
		fields["fromPublishedCache"] = r.cfg.XMSSCache.hits.Load()
	}
	log.WithFields(fields).Info("Loaded XMSS and VRF keys")

	return nil
}

// Keys returns the keys named `pubkey`, the 48 byte form of their XMSS public key.
func (r *Registry) Keys(pubkey Pubkey) (*Keys, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	keys, ok := r.keys[pubkey]
	return keys, ok
}

// Pubkeys returns the 48 byte form of the XMSS public keys of every local key, in account order, or in keystore file
// name order.
func (r *Registry) Pubkeys() []Pubkey {
	r.mu.RLock()
	defer r.mu.RUnlock()

	return append([]Pubkey(nil), r.pubkeys...)
}

// XMSSPubkey returns the XMSS public key of the keys named `pubkey`, if they are local.
func (r *Registry) XMSSPubkey(pubkey Pubkey) (xmssPubkey, bool) {
	if _, ok := r.Keys(pubkey); !ok {
		return xmssPubkey{}, false
	}
	return xmssPubkey(pubkey[len(pubkey)-len(xmssPubkey{}):]), true
}

// Pubkey returns the 48 byte form of the XMSS public key `xmss`, and whether a local key has it.
func (r *Registry) Pubkey(xmss xmssPubkey) (Pubkey, bool) {
	pubkey := ClientPubkey(xmss)
	_, ok := r.Keys(pubkey)
	return pubkey, ok
}

// CheckRegistration returns an error when no local key has the XMSS public key `xmss` and the VRF root `root` of an
// EIP-8483 registration: the validator would then have no key to sign with from the Izar fork on.
func (r *Registry) CheckRegistration(xmss xmssPubkey, root vrfRoot) error {
	keys, ok := r.Keys(ClientPubkey(xmss))
	if !ok {
		return ErrUnknownXMSSKey
	}

	if keys.VRFRoot != root {
		return fmt.Errorf("%w: registered %#x, local %#x", ErrVRFRootMismatch, root, keys.VRFRoot)
	}

	return nil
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
		"state":   bytesutil.ShortRoot(root[:]),
		"derived": bytesutil.ShortRoot(keys.VRFRoot[:]),
	}).Error("VRF root in the state is not the derived one, this validator cannot propose")
}
