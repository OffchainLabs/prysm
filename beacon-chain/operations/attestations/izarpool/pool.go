// Package izarpool holds Izar single attestations for block proposals and fork choice.
package izarpool

import (
	"slices"
	"sync"

	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
)

type Pool struct {
	mu         sync.RWMutex
	seen       map[primitives.Epoch]map[primitives.ValidatorIndex]struct{}
	pending    []*ethpb.SingleAttestationIzar
	forkchoice []*ethpb.SingleAttestationIzar
}

func New() *Pool {
	return &Pool{seen: make(map[primitives.Epoch]map[primitives.ValidatorIndex]struct{})}
}

// Gossip accepts one attestation per validator and target epoch, so the first one seen is kept.
func (p *Pool) Save(att *ethpb.SingleAttestationIzar) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	epoch := att.Data.Target.Epoch
	attesters, ok := p.seen[epoch]
	if !ok {
		attesters = make(map[primitives.ValidatorIndex]struct{})
		p.seen[epoch] = attesters
	}
	if _, ok := attesters[att.AttesterIndex]; ok {
		return false
	}
	attesters[att.AttesterIndex] = struct{}{}
	p.pending = append(p.pending, att)
	p.forkchoice = append(p.forkchoice, att)
	return true
}

func (p *Pool) Pending() []*ethpb.SingleAttestationIzar {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return slices.Clone(p.pending)
}

func (p *Pool) TakeForkchoice(ready func(*ethpb.SingleAttestationIzar) bool) []*ethpb.SingleAttestationIzar {
	p.mu.Lock()
	defer p.mu.Unlock()
	var taken, kept []*ethpb.SingleAttestationIzar
	for _, att := range p.forkchoice {
		if ready(att) {
			taken = append(taken, att)
		} else {
			kept = append(kept, att)
		}
	}
	p.forkchoice = kept
	return taken
}

func (p *Pool) PruneBefore(epoch primitives.Epoch) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for e := range p.seen {
		if e < epoch {
			delete(p.seen, e)
		}
	}
	expired := func(att *ethpb.SingleAttestationIzar) bool {
		return att.Data.Target.Epoch < epoch
	}
	p.pending = slices.DeleteFunc(p.pending, expired)
	p.forkchoice = slices.DeleteFunc(p.forkchoice, expired)
}
