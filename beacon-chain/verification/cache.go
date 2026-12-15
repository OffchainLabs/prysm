package verification

import (
	"context"
	"fmt"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/helpers"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/signing"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/transition"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	lruwrpr "github.com/OffchainLabs/prysm/v7/cache/lru"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/crypto/bls"
	"github.com/OffchainLabs/prysm/v7/encoding/bytesutil"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/runtime/version"
	"github.com/OffchainLabs/prysm/v7/time/slots"
	lru "github.com/hashicorp/golang-lru"
	"github.com/pkg/errors"
	"github.com/sirupsen/logrus"
)

const (
	defaultSignatureCacheSize        = 256
	defaultInclusionProofCacheSize   = 2
	defaultExpectedProposerCacheSize = 64
)

// validatorAtIndexer defines the method needed to retrieve a validator by its index.
// This interface is satisfied by state.BeaconState, but can also be satisfied by a cache.
type validatorAtIndexer interface {
	ValidatorAtIndex(idx primitives.ValidatorIndex) (*ethpb.Validator, error)
}

// signatureCache represents a type that can perform signature verification and cache the result so that it
// can be used when the same signature is seen in multiple places, like a SignedBeaconBlockHeader
// found in multiple BlobSidecars.
type signatureCache interface {
	// VerifySignature perform signature verification and caches the result.
	VerifySignature(sig signatureData, v validatorAtIndexer) (err error)
	// SignatureVerified accesses the result of a previous signature verification.
	SignatureVerified(sig signatureData) (bool, error)
}

// signatureData represents the set of parameters that together uniquely identify a signature observed on
// a beacon block. This is used as the key for the signature cache.
type signatureData struct {
	Root      [32]byte
	Parent    [32]byte
	Signature [96]byte
	Proposer  primitives.ValidatorIndex
	Slot      primitives.Slot
}

func (d signatureData) concat() string {
	return string(d.Root[:]) + string(d.Signature[:])
}

func (d signatureData) logFields() logrus.Fields {
	return logrus.Fields{
		"root":       bytesutil.ShortRoot(d.Root[:]),
		"parentRoot": bytesutil.ShortRoot(d.Parent[:]),
		"signature":  fmt.Sprintf("%#x", d.Signature),
		"proposer":   d.Proposer,
		"slot":       d.Slot,
	}
}

func newSigCache(vr []byte, size int, gf forkLookup) *sigCache {
	if gf == nil {
		gf = params.Fork
	}
	return &sigCache{Cache: lruwrpr.New(size), valRoot: vr, getFork: gf}
}

type sigCache struct {
	*lru.Cache
	valRoot []byte
	getFork forkLookup
}

type inclusionProofCache struct {
	*lru.Cache
}

func newInclusionProofCache(size int) *inclusionProofCache {
	return &inclusionProofCache{Cache: lruwrpr.New(size)}
}

// expectedProposerKey identifies a slot on a given branch, the expected proposer being fully determined by both.
type expectedProposerKey struct {
	parentRoot [32]byte
	slot       primitives.Slot
}

// VerifySignature verifies the given signature data against the key obtained via validatorAtIndexer.
func (c *sigCache) VerifySignature(sig signatureData, v validatorAtIndexer) (err error) {
	defer func() {
		if err == nil {
			c.Add(sig, true)
		} else {
			log.WithError(err).WithFields(sig.logFields()).Debug("Caching failed signature verification result")
			c.Add(sig, false)
		}
	}()
	e := slots.ToEpoch(sig.Slot)
	fork, err := c.getFork(e)
	if err != nil {
		return err
	}
	domain, err := signing.Domain(fork, e, params.BeaconConfig().DomainBeaconProposer, c.valRoot)
	if err != nil {
		return err
	}
	pv, err := v.ValidatorAtIndex(sig.Proposer)
	if err != nil {
		return err
	}
	pb, err := bls.PublicKeyFromBytes(pv.PublicKey)
	if err != nil {
		return err
	}
	s, err := bls.SignatureFromBytes(sig.Signature[:])
	if err != nil {
		return err
	}
	sr, err := signing.ComputeSigningRootForRoot(sig.Root, domain)
	if err != nil {
		return err
	}
	if !s.Verify(pb, sr[:]) {
		return signing.ErrSigFailedToVerify
	}

	return nil
}

// SignatureVerified checks the signature cache for the given key, and returns a boolean value of true
// if it has been seen before, and an error value indicating whether the signature verification succeeded.
// ie only a result of (true, nil) means a previous signature check passed.
func (c *sigCache) SignatureVerified(sig signatureData) (bool, error) {
	val, seen := c.Get(sig)
	if !seen {
		return false, nil
	}
	verified, ok := val.(bool)
	if !ok {
		log.WithFields(sig.logFields()).Debug("Ignoring invalid value found in signature cache")
		// This shouldn't happen, and if it does, the caller should treat it as a cache miss and run verification
		// again to correctly populate the cache key.
		return false, nil
	}
	if verified {
		return true, nil
	}
	return true, signing.ErrSigFailedToVerify
}

// proposerCache represents a type that can compute the proposer for a given slot + parent root,
// and cache the result so that it can be reused when the same verification needs to be performed
// across multiple values.
type proposerCache interface {
	ComputeProposer(ctx context.Context, slot primitives.Slot, pst state.BeaconState) (primitives.ValidatorIndex, error)
}

func newPropCache() *propCache {
	return &propCache{}
}

type propCache struct {
}

// ComputeProposer takes the state and computes the proposer index at the given slot
func (*propCache) ComputeProposer(ctx context.Context, slot primitives.Slot, pst state.BeaconState) (primitives.ValidatorIndex, error) {
	stateEpoch := slots.ToEpoch(pst.Slot())
	slotEpoch := slots.ToEpoch(slot)
	fulu := pst.Version() >= version.Fulu
	// Post-Fulu the lookahead covers the current and next epoch, so advancing to slotEpoch-1 suffices;
	// pre-Fulu the proposer is sampled from the target epoch's post-transition balances, so advance into slotEpoch.
	if (fulu && slotEpoch > stateEpoch+1) || (!fulu && slotEpoch > stateEpoch) {
		target := slotEpoch
		if fulu && slotEpoch > 0 {
			target = slotEpoch - 1
		}
		start, err := slots.EpochStart(target)
		if err != nil {
			return 0, err
		}
		pst, err = transition.ProcessSlots(ctx, pst, start)
		if err != nil {
			return 0, errors.Wrap(err, "failed to advance state to compute proposer")
		}
	}
	return helpers.BeaconProposerIndexAtSlot(ctx, pst, slot)
}
