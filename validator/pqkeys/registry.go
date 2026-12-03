package pqkeys

import (
	"context"
	"fmt"
	"sync"
	"time"

	fieldparams "github.com/OffchainLabs/prysm/v7/config/fieldparams"
	"github.com/OffchainLabs/prysm/v7/crypto/pqkeystore"
	"github.com/OffchainLabs/prysm/v7/crypto/pqseed"
	"github.com/OffchainLabs/prysm/v7/validator/vrftree"
	"github.com/sirupsen/logrus"
)

type (
	validatorPubkey = [fieldparams.BLSPubkeyLength]byte
	xmssPubkey      = [fieldparams.XMSSPubkeyLength]byte

	// Registry holds the post-quantum keys of the validators of a validator client, indexed by the public key the
	// validator client knows them by: 16 zero bytes, then the XMSS public key. It is safe for concurrent use.
	//
	// The registry builds the XMSS keys when it loads the accounts. It builds the VRF tree of a validator once the
	// validator client sees the VRF root of the validator in the state (`SetVRFRoot`), in the background: the tree
	// needs the record of this root in the VRF state.
	Registry struct {
		ctx    context.Context // Bounds the building of the VRF trees.
		source VRFStateSource  // Nil if the validator client has no VRF state.

		mu        sync.RWMutex
		keys      map[validatorPubkey]*Keys
		vrfSeeds  map[validatorPubkey][pqseed.SeedLength]byte
		vrfStates map[validatorPubkey]*vrfState
		preparing bool // A goroutine builds the pending VRF trees.
		dirty     bool // A VRF root changed since the goroutine took the pending VRF trees.

		deriveKeys func(context.Context, []Account) (map[xmssPubkey]*Keys, error)
		newVRFTree func(context.Context, [pqseed.SeedLength]byte, [32]byte, [vrftree.Depth][32]byte) (*vrftree.Tree, error)
	}

	// vrfState is the VRF tree of a validator, for the VRF root of the validator in the state.
	vrfState struct {
		root   [32]byte
		tree   *vrftree.Tree // Nil until built.
		failed bool          // The tree of this root cannot be built: do not try again.
	}
)

// NewRegistry returns an empty registry. It builds the VRF trees from the VRF state of `source`, which may be nil,
// until `ctx` is done.
func NewRegistry(ctx context.Context, source VRFStateSource) *Registry {
	return &Registry{
		ctx:        ctx,
		source:     source,
		keys:       make(map[validatorPubkey]*Keys),
		vrfSeeds:   make(map[validatorPubkey][pqseed.SeedLength]byte),
		vrfStates:  make(map[validatorPubkey]*vrfState),
		deriveKeys: DeriveAll,
		newVRFTree: vrftree.NewFull,
	}
}

// UseXMSSLoader makes the registry get the XMSS keys from `loader`, which reads their trees from the tree caches
// instead of building them when it can. Call it before Load.
func (r *Registry) UseXMSSLoader(loader *XMSSLoader) {
	r.deriveKeys = loader.DeriveAll
}

// Load builds the keys of `accounts`, and adds them to the registry. It checks that the XMSS key of each account has
// the public key its keystore gives. It skips the accounts already in the registry: building an XMSS key takes a few
// CPU seconds.
func (r *Registry) Load(ctx context.Context, accounts []Account) error {
	missing := make([]Account, 0, len(accounts))
	for _, account := range accounts {
		if _, ok := r.Keys(account.ValidatorPubkey()); !ok {
			missing = append(missing, account)
		}
	}

	if len(missing) == 0 {
		return nil
	}

	start := time.Now()

	keysByXMSS, err := r.deriveKeys(ctx, missing)
	if err != nil {
		return fmt.Errorf("derive keys: %w", err)
	}

	for _, account := range missing {
		keys, ok := keysByXMSS[account.Pubkey]
		if !ok {
			closeKeys(keysByXMSS)
			return fmt.Errorf("no XMSS key built for %#x", account.Pubkey)
		}

		pubkey, err := keys.XMSS.PublicKey()
		if err != nil {
			closeKeys(keysByXMSS)
			return fmt.Errorf("XMSS public key of %#x: %w", account.Pubkey, err)
		}

		if pubkey != account.Pubkey {
			closeKeys(keysByXMSS)
			return fmt.Errorf("%w: the keystore gives %#x, the seed gives %#x", pqkeystore.ErrPubkeyMismatch, account.Pubkey, pubkey)
		}
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	for _, account := range missing {
		r.keys[account.ValidatorPubkey()] = keysByXMSS[account.Pubkey]
		r.vrfSeeds[account.ValidatorPubkey()] = account.VRFSeed
	}

	log.WithFields(logrus.Fields{
		"derived": len(keysByXMSS),
		"total":   len(r.keys),
		"elapsed": time.Since(start),
	}).Info("Derived post-quantum keys")

	return nil
}

// Keys returns the keys of the validator of public key `pubkey`.
func (r *Registry) Keys(pubkey validatorPubkey) (*Keys, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	keys, ok := r.keys[pubkey]
	return keys, ok
}

// Pubkeys returns the public keys of the validators of the registry.
func (r *Registry) Pubkeys() []validatorPubkey {
	r.mu.RLock()
	defer r.mu.RUnlock()

	pubkeys := make([]validatorPubkey, 0, len(r.keys))
	for pubkey := range r.keys {
		pubkeys = append(pubkeys, pubkey)
	}

	return pubkeys
}

// ValidatorPubkey returns the public key of the validator of XMSS public key `pubkey`: 16 zero bytes, then `pubkey`.
// It returns false if the validator is not in the registry.
func (r *Registry) ValidatorPubkey(pubkey xmssPubkey) (validatorPubkey, bool) {
	validatorKey := ValidatorPubkey(pubkey)
	if _, ok := r.Keys(validatorKey); !ok {
		return validatorPubkey{}, false
	}

	return validatorKey, true
}

// XMSSPubkey returns the XMSS public key of the validator of public key `pubkey`.
func (r *Registry) XMSSPubkey(pubkey validatorPubkey) (xmssPubkey, bool) {
	if _, ok := r.Keys(pubkey); !ok {
		return xmssPubkey{}, false
	}

	return xmssPubkey(pubkey[fieldparams.BLSPubkeyLength-fieldparams.XMSSPubkeyLength:]), true
}

// VRF returns the VRF tree of the validator of public key `pubkey`, for the last VRF root set for it.
// It returns false until the tree is built.
func (r *Registry) VRF(pubkey validatorPubkey) (*vrftree.Tree, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	state, ok := r.vrfStates[pubkey]
	if !ok || state.tree == nil {
		return nil, false
	}

	return state.tree, true
}

// SetVRFRoot sets `root` as the VRF root of the validator of public key `pubkey`, as the state gives it.
// If the VRF tree of this root is not built yet, it builds it in the background. It is cheap otherwise.
func (r *Registry) SetVRFRoot(pubkey validatorPubkey, root [32]byte) {
	if r.setVRFRoot(pubkey, root) {
		go r.prepareVRF(r.ctx)
	}
}

// setVRFRoot sets `root` as the VRF root of the validator of public key `pubkey`.
// It returns true if the caller must start building the pending VRF trees.
func (r *Registry) setVRFRoot(pubkey validatorPubkey, root [32]byte) bool {
	r.mu.Lock()
	defer r.mu.Unlock()

	if _, ok := r.keys[pubkey]; !ok {
		return false
	}

	state, ok := r.vrfStates[pubkey]
	if ok && state.root == root && (state.tree != nil || state.failed) {
		return false
	}

	if !ok || state.root != root {
		if ok {
			log.WithFields(logrus.Fields{
				"pubkey":   fmt.Sprintf("%#x", pubkey),
				"previous": fmt.Sprintf("%#x", state.root),
				"vrfRoot":  fmt.Sprintf("%#x", root),
			}).Warn("The VRF root of the validator changed")
		}

		r.vrfStates[pubkey] = &vrfState{root: root}
	}

	if r.preparing {
		r.dirty = true
		return false
	}

	r.preparing = true
	return true
}

// prepareVRF builds the pending VRF trees. It stops once a pass over them leaves no root it can build now.
// A tree that failed because the VRF state could not be read is built again at the next `SetVRFRoot` of its validator.
func (r *Registry) prepareVRF(ctx context.Context) {
	for attempted := false; ; attempted = true {
		r.mu.Lock()
		pending := r.pendingVRF()
		if len(pending) == 0 || (attempted && !r.dirty) {
			r.preparing = false
			r.mu.Unlock()
			return
		}

		r.dirty = false
		r.mu.Unlock()

		r.buildVRF(ctx, pending)
	}
}

// pendingVRF returns the VRF roots, by public key, whose tree is still to build. The caller holds the lock.
func (r *Registry) pendingVRF() map[validatorPubkey][32]byte {
	pending := make(map[validatorPubkey][32]byte)
	for pubkey, state := range r.vrfStates {
		if state.tree == nil && !state.failed {
			pending[pubkey] = state.root
		}
	}

	return pending
}

// buildVRF builds the VRF trees of the roots of `pending`, by public key, from their records in the VRF state.
func (r *Registry) buildVRF(ctx context.Context, pending map[validatorPubkey][32]byte) {
	if r.source == nil {
		log.WithField("count", len(pending)).Warn(
			"Without a VRF state, the validator client cannot build the VRF trees of its validators: they cannot propose",
		)

		for pubkey, root := range pending {
			r.storeVRF(pubkey, root, nil)
		}

		return
	}

	start := time.Now()

	roots := make(map[[32]byte]bool, len(pending))
	for _, root := range pending {
		roots[root] = true
	}

	records, err := r.source.Records(ctx, roots)
	if err != nil {
		log.WithError(err).Error("Could not read the VRF state")
		return
	}

	built := 0
	for pubkey, root := range pending {
		if ctx.Err() != nil {
			return
		}

		logger := log.WithFields(logrus.Fields{
			"pubkey":  fmt.Sprintf("%#x", pubkey),
			"vrfRoot": fmt.Sprintf("%#x", root),
		})

		record, ok := records[root]
		if !ok {
			logger.Error("The VRF state has no record for the VRF root of the validator: it cannot propose")
			r.storeVRF(pubkey, root, nil)
			continue
		}

		r.mu.RLock()
		seed := r.vrfSeeds[pubkey]
		r.mu.RUnlock()

		tree, err := r.newVRFTree(ctx, seed, root, record.Branch)
		if err != nil {
			if ctx.Err() != nil {
				return
			}

			logger.WithError(err).Error("The VRF state does not match the keys of the validator: it cannot propose")
			r.storeVRF(pubkey, root, nil)
			continue
		}

		r.storeVRF(pubkey, root, tree)
		built++
	}

	log.WithFields(logrus.Fields{
		"built":   built,
		"pending": len(pending),
		"elapsed": time.Since(start),
	}).Info("Built VRF trees")
}

// storeVRF stores `tree`, the VRF tree of `root`, for the validator of public key `pubkey`.
// A nil `tree` means the tree of this root cannot be built. It does nothing if the VRF root of the validator changed.
func (r *Registry) storeVRF(pubkey validatorPubkey, root [32]byte, tree *vrftree.Tree) {
	r.mu.Lock()
	defer r.mu.Unlock()

	state, ok := r.vrfStates[pubkey]
	if !ok || state.root != root {
		return
	}

	state.tree = tree
	state.failed = tree == nil
}
