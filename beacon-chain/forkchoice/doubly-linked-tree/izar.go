package doublylinkedtree

import (
	"context"

	fieldparams "github.com/OffchainLabs/prysm/v7/config/fieldparams"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/time/slots"
)

func (s *Store) hasIzarBlock() bool {
	return s.highestReceivedNode != nil && slots.ToEpoch(s.highestReceivedNode.slot) >= params.BeaconConfig().IzarForkEpoch
}

// Spec: get_checkpoint_state
func (s *Store) justifiedBalancesEpoch() primitives.Epoch {
	epoch := s.justifiedCheckpoint.Epoch
	// Keyed on the first Izar block, not the clock, so a node syncing to the fork does not advance every justified state to it.
	if fork := params.BeaconConfig().IzarForkEpoch; epoch < fork && s.hasIzarBlock() {
		return fork
	}
	return epoch
}

func (f *ForkChoice) weighVotesByCore(ctx context.Context) error {
	if !f.store.hasIzarBlock() || f.store.coreBalances {
		return nil
	}
	return f.updateJustifiedBalances(ctx, f.store.justifiedCheckpoint.Root)
}

func ptcSize(n *Node) uint64 {
	if slots.ToEpoch(n.slot) >= params.BeaconConfig().IzarForkEpoch {
		return fieldparams.PTCSizeIzar
	}
	return fieldparams.PTCSize
}

// Spec: has_payload_vote_margin
func hasPayloadVoteMargin(n *Node) bool {
	// Izar blocks carry no PTC votes, so the check starts with the last block before the fork.
	if slots.ToEpoch(n.slot+1) < params.BeaconConfig().IzarForkEpoch {
		return true
	}
	threshold := n.payloadAttesters.Count() + ptcSize(n)*params.BeaconConfig().ProposerScoreBoost/100
	return 2*n.payloadAvailabilityVote.Count() > threshold && 2*n.payloadDataAvailabilityVote.Count() > threshold
}
