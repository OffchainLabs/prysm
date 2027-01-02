package slashings

import (
	"context"
	"fmt"
	"sort"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/blocks"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/monitoring/tracing/trace"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/pkg/errors"
)

func (p *Pool) PendingProposerSlashingsIzar(ctx context.Context, st state.ReadOnlyBeaconState, noLimit bool) []*ethpb.ProposerSlashingIzar {
	p.lock.Lock()
	defer p.lock.Unlock()
	_, span := trace.StartSpan(ctx, "operations.PendingProposerSlashingIzar")
	defer span.End()

	maxSlashings := params.BeaconConfig().MaxProposerSlashings
	if noLimit {
		maxSlashings = uint64(len(p.pendingProposerSlashingIzar))
	}
	pending := make([]*ethpb.ProposerSlashingIzar, 0, maxSlashings)
	for i := 0; i < len(p.pendingProposerSlashingIzar); i++ {
		if uint64(len(pending)) >= maxSlashings {
			break
		}
		slashing := p.pendingProposerSlashingIzar[i]
		valid, err := p.validatorSlashingPreconditionCheck(st, slashing.Header_1.Header.ProposerIndex)
		if err != nil {
			log.WithError(err).Error("Could not validate proposer slashing")
			continue
		}
		if !valid {
			p.pendingProposerSlashingIzar = append(p.pendingProposerSlashingIzar[:i], p.pendingProposerSlashingIzar[i+1:]...)
			i--
			continue
		}
		pending = append(pending, slashing)
	}
	return pending
}

func (p *Pool) InsertProposerSlashingIzar(ctx context.Context, st state.ReadOnlyBeaconState, slashing *ethpb.ProposerSlashingIzar) error {
	p.lock.Lock()
	defer p.lock.Unlock()
	_, span := trace.StartSpan(ctx, "operations.InsertProposerSlashingIzar")
	defer span.End()

	if err := blocks.VerifyProposerSlashingIzar(st, slashing); err != nil {
		return errors.Wrap(err, "could not verify proposer slashing")
	}
	idx := slashing.Header_1.Header.ProposerIndex
	ok, err := p.validatorSlashingPreconditionCheck(st, idx)
	if err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("validator at index %d cannot be slashed", idx)
	}
	found := p.searchProposerSlashingIzar(slashing)
	if found != len(p.pendingProposerSlashingIzar) && p.pendingProposerSlashingIzar[found].Header_1.Header.ProposerIndex == idx {
		return errors.New("slashing object already exists in pending proposer slashings")
	}
	p.pendingProposerSlashingIzar = append(p.pendingProposerSlashingIzar, nil)
	copy(p.pendingProposerSlashingIzar[found+1:], p.pendingProposerSlashingIzar[found:])
	p.pendingProposerSlashingIzar[found] = slashing
	return nil
}

func (p *Pool) MarkIncludedProposerSlashingIzar(slashing *ethpb.ProposerSlashingIzar) {
	p.lock.Lock()
	defer p.lock.Unlock()
	idx := slashing.Header_1.Header.ProposerIndex
	i := p.searchProposerSlashingIzar(slashing)
	if i != len(p.pendingProposerSlashingIzar) && p.pendingProposerSlashingIzar[i].Header_1.Header.ProposerIndex == idx {
		p.pendingProposerSlashingIzar = append(p.pendingProposerSlashingIzar[:i], p.pendingProposerSlashingIzar[i+1:]...)
	}
	p.included[idx] = true
	numProposerSlashingsIncluded.Inc()
}

func (p *Pool) searchProposerSlashingIzar(slashing *ethpb.ProposerSlashingIzar) int {
	return sort.Search(len(p.pendingProposerSlashingIzar), func(i int) bool {
		return p.pendingProposerSlashingIzar[i].Header_1.Header.ProposerIndex >= slashing.Header_1.Header.ProposerIndex
	})
}
