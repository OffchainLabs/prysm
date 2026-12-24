//go:build ((linux && amd64) || (linux && arm64) || (darwin && amd64) || (darwin && arm64) || (windows && amd64)) && !blst_disabled

package blst

import (
	"fmt"
	"runtime"
	"sync"
	"sync/atomic"

	fieldparams "github.com/OffchainLabs/prysm/v7/config/fieldparams"
	"github.com/OffchainLabs/prysm/v7/crypto/bls/common"
	"github.com/pkg/errors"
	"golang.org/x/sync/errgroup"
)

const minParallelPubkeys = 32 // Below this number of uncached keys, starting goroutines is not worth it.

var pubkeyCache = &pubkeyCacheMap{
	items: make(map[[fieldparams.BLSPubkeyLength]byte]common.PublicKey),
}

type pubkeyCacheMap struct {
	mu    sync.RWMutex
	items map[[fieldparams.BLSPubkeyLength]byte]common.PublicKey
}

func (c *pubkeyCacheMap) pubkey(key [fieldparams.BLSPubkeyLength]byte) (common.PublicKey, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()

	v, ok := c.items[key]
	return v, ok
}

func (c *pubkeyCacheMap) setPubkey(key [fieldparams.BLSPubkeyLength]byte, value common.PublicKey) {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.items[key] = value
}

// PublicKey used in the BLS signature scheme.
type PublicKey struct {
	p *blstPublicKey
}

// PublicKeyFromBytes creates a BLS public key from a  BigEndian byte slice.
func PublicKeyFromBytes(pubKey []byte) (common.PublicKey, error) {
	return publicKeyFromBytes(pubKey, true)
}

func publicKeyFromBytes(pubKey []byte, cacheCopy bool) (common.PublicKey, error) {
	if len(pubKey) != fieldparams.BLSPubkeyLength {
		return nil, fmt.Errorf("public key must be %d bytes", fieldparams.BLSPubkeyLength)
	}
	newKey := (*[fieldparams.BLSPubkeyLength]byte)(pubKey)
	if cv, ok := pubkeyCache.pubkey(*newKey); ok {
		if cacheCopy {
			return cv.Copy(), nil
		}
		return cv, nil
	}
	// Subgroup check NOT done when decompressing pubkey.
	p := new(blstPublicKey).Uncompress(pubKey)
	if p == nil {
		return nil, errors.New("could not unmarshal bytes into public key")
	}
	// Subgroup and infinity check
	if !p.KeyValidate() {
		// NOTE: the error is not quite accurate since it includes group check
		return nil, common.ErrInfinitePubKey
	}
	pubKeyObj := &PublicKey{p: p}
	copiedKey := pubKeyObj.Copy()
	pubkeyCache.setPubkey(*newKey, copiedKey)
	return pubKeyObj, nil
}

// publicKeysFromBytes returns the decompressed and validated points of the raw public keys, in the same order.
// The returned points are shared with the cache and must not be mutated.
func publicKeysFromBytes(pubs [][]byte) ([]*blstPublicKey, error) {
	points := make([]*blstPublicKey, len(pubs))

	// Resolve the cached keys first. This is the only step once the cache is warm.
	var missing []int
	for i, pub := range pubs {
		if len(pub) == fieldparams.BLSPubkeyLength {
			if key, ok := pubkeyCache.pubkey([fieldparams.BLSPubkeyLength]byte(pub)); ok {
				points[i] = key.(*PublicKey).p
				continue
			}
		}

		missing = append(missing, i)
	}

	// load decompresses, validates and caches a single key.
	load := func(i int) error {
		key, err := publicKeyFromBytes(pubs[i], false)
		if err != nil {
			return fmt.Errorf("public key from bytes: %w", err)
		}

		points[i] = key.(*PublicKey).p
		return nil
	}

	if len(missing) < minParallelPubkeys {
		for _, i := range missing {
			if err := load(i); err != nil {
				return nil, fmt.Errorf("load public key at position %d: %w", i, err)
			}
		}

		return points, nil
	}

	var (
		g      errgroup.Group
		next   atomic.Int64
		failed atomic.Bool
	)

	for range min(runtime.GOMAXPROCS(0), len(missing)) {
		g.Go(func() error {
			for !failed.Load() {
				n := int(next.Add(1)) - 1
				if n >= len(missing) {
					return nil
				}

				if err := load(missing[n]); err != nil {
					failed.Store(true)
					return fmt.Errorf("load public key at position %d: %w", missing[n], err)
				}
			}

			return nil
		})
	}

	if err := g.Wait(); err != nil {
		return nil, fmt.Errorf("wait for workers: %w", err)
	}

	return points, nil
}

// AggregatePublicKeys aggregates the provided raw public keys into a single key.
func AggregatePublicKeys(pubs [][]byte) (common.PublicKey, error) {
	if len(pubs) == 0 {
		return nil, errors.New("nil or empty public keys")
	}
	mulP1, err := publicKeysFromBytes(pubs)
	if err != nil {
		return nil, fmt.Errorf("public keys from bytes: %w", err)
	}
	agg := new(blstAggregatePublicKey)
	// No group check needed here since it is done in PublicKeyFromBytes
	// Note the checks could be moved from PublicKeyFromBytes into Aggregate
	// and take advantage of multi-threading.
	agg.Aggregate(mulP1, false)
	return &PublicKey{p: agg.ToAffine()}, nil
}

// Marshal a public key into a LittleEndian byte slice.
func (p *PublicKey) Marshal() []byte {
	return p.p.Compress()
}

// Copy the public key to a new pointer reference.
func (p *PublicKey) Copy() common.PublicKey {
	np := *p.p
	return &PublicKey{p: &np}
}

// IsInfinite checks if the public key is infinite.
func (p *PublicKey) IsInfinite() bool {
	zeroKey := new(blstPublicKey)
	return p.p.Equals(zeroKey)
}

// Equals checks if the provided public key is equal to
// the current one.
func (p *PublicKey) Equals(p2 common.PublicKey) bool {
	return p.p.Equals(p2.(*PublicKey).p)
}

// Aggregate two public keys.
func (p *PublicKey) Aggregate(p2 common.PublicKey) common.PublicKey {
	agg := new(blstAggregatePublicKey)
	// No group check here since it is checked at decompression time
	agg.Add(p.p, false)
	agg.Add(p2.(*PublicKey).p, false)
	p.p = agg.ToAffine()

	return p
}

// AggregateMultiplePubkeys aggregates the provided decompressed keys into a single key.
func AggregateMultiplePubkeys(pubkeys []common.PublicKey) common.PublicKey {
	mulP1 := make([]*blstPublicKey, 0, len(pubkeys))
	for _, pubkey := range pubkeys {
		mulP1 = append(mulP1, pubkey.(*PublicKey).p)
	}
	agg := new(blstAggregatePublicKey)
	// No group check needed here since it is done in PublicKeyFromBytes
	// Note the checks could be moved from PublicKeyFromBytes into Aggregate
	// and take advantage of multi-threading.
	agg.Aggregate(mulP1, false)
	return &PublicKey{p: agg.ToAffine()}
}

// SubtractPublicKey returns p - sub as a new key. It undoes the aggregation of sub into p.
func SubtractPublicKey(p, sub common.PublicKey) common.PublicKey {
	var acc blstPoint
	acc.FromAffine(p.(*PublicKey).p)
	acc.SubAssign(sub.(*PublicKey).p)
	return &PublicKey{p: acc.ToAffine()}
}
