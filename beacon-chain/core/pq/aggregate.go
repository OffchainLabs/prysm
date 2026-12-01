package pq

import (
	"context"
	"slices"
	"time"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/signing"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/validator/db/signingprotection"
	"github.com/pkg/errors"
)

var ErrNotAggregator = errors.New("validator is not in the aggregation committee")

// Spec: is_aggregator
func IsAggregator(st state.ReadOnlyBeaconState, slot primitives.Slot, index primitives.CommitteeIndex, validator primitives.ValidatorIndex) (bool, error) {
	position, err := AggregatorPosition(st, slot, index, validator)
	return position >= 0, err
}

// The position staggers the aggregators of a committee, it is negative for a validator that is not one.
func AggregatorPosition(st state.ReadOnlyBeaconState, slot primitives.Slot, index primitives.CommitteeIndex, validator primitives.ValidatorIndex) (int, error) {
	committee, err := st.AggregationCommittee(slot, index)
	if err != nil {
		return -1, err
	}
	return slices.Index(committee, validator), nil
}

// Spec: validate_beacon_aggregate_and_proof_gossip, the aggregator, signature and proof checks
func VerifyAggregateAndProof(ctx context.Context, st state.ReadOnlyBeaconState, signed *ethpb.SignedAggregateAttestationAndProofPQ) (time.Duration, error) {
	message := signed.Message
	aggregate := message.Aggregate
	data := aggregate.Data
	ok, err := IsAggregator(st, data.Slot, aggregate.GetCommitteeIndex(), message.AggregatorIndex)
	if err != nil {
		return 0, err
	}
	if !ok {
		return 0, ErrNotAggregator
	}
	domain, err := signing.Domain(st.Fork(), data.Target.Epoch, params.BeaconConfig().DomainAggregateAndProof, st.GenesisValidatorsRoot())
	if err != nil {
		return 0, err
	}
	root, err := message.HashTreeRoot()
	if err != nil {
		return 0, err
	}
	pubkey := st.PubkeyAtIndex(message.AggregatorIndex)
	if err := VerifySlotMessage(pubkey[:], signingprotection.AggregateAndProof, data.Slot, root, domain, signed.Signature); err != nil {
		return 0, errors.Wrap(err, "aggregator signature")
	}
	statements, err := AttestationStatements(ctx, st, aggregate)
	if err != nil {
		return 0, err
	}
	// Timed alone so a caller can report the proof verification without the checks above.
	start := time.Now()
	err = verifyProof("aggregate", statements, message.Proof)
	return time.Since(start), err
}
