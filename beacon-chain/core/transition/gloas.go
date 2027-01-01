package transition

import (
	"context"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/altair"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/blocks"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/electra"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/epoch/precompute"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/gloas"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/heze"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/izar"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	"github.com/OffchainLabs/prysm/v7/consensus-types/interfaces"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/monitoring/tracing/trace"
	enginev1 "github.com/OffchainLabs/prysm/v7/proto/engine/v1"
	"github.com/OffchainLabs/prysm/v7/runtime/version"
	"github.com/pkg/errors"
)

// ProcessOperations
//
// Spec definition:
//
//	<spec fn="process_operations" fork="gloas" hash="d3a6e772">
//	def process_operations(
//	    state: BeaconState,
//	    body: BeaconBlockBody,
//	    # [New in Gloas:EIP7732]
//	    parent_slot: Slot,
//	) -> None:
//	    # [Modified in Gloas:EIP7732]
//	    def for_ops(operations: Sequence[Any], fn: Callable[..., None], *args: Any) -> None:
//	        for operation in operations:
//	            fn(state, operation, *args)
//
//	    # [Modified in Gloas:EIP7732]
//	    for_ops(body.proposer_slashings, process_proposer_slashing)
//	    for_ops(body.attester_slashings, process_attester_slashing)
//	    # [Modified in Gloas:EIP7732]
//	    for_ops(body.attestations, process_attestation, parent_slot)
//	    for_ops(body.voluntary_exits, process_voluntary_exit)
//	    for_ops(body.bls_to_execution_changes, process_bls_to_execution_change)
//	    # [Modified in Gloas:EIP7732]
//	    # Removed `process_deposit_request`
//	    # [Modified in Gloas:EIP7732]
//	    # Removed `process_withdrawal_request`
//	    # [Modified in Gloas:EIP7732]
//	    # Removed `process_consolidation_request`
//	    # [New in Gloas:EIP7732]
//	    for_ops(body.payload_attestations, process_payload_attestation)
//	</spec>
func gloasOperations(ctx context.Context, st state.BeaconState, block interfaces.ReadOnlyBeaconBlock, parentSlot primitives.Slot) (state.BeaconState, error) {
	ctx, span := trace.StartSpan(ctx, "core.state.gloasOperations")
	defer span.End()

	var err error

	bb := block.Body()
	if st.Version() >= version.Izar {
		slashings, err := bb.ProposerSlashingsIzar()
		if err != nil {
			return nil, errors.Wrap(ErrProcessProposerSlashingsFailed, err.Error())
		}
		st, err = blocks.ProcessProposerSlashingsIzar(ctx, st, slashings)
		if err != nil {
			return nil, errors.Wrap(ErrProcessProposerSlashingsFailed, err.Error())
		}
	} else {
		st, err = blocks.ProcessProposerSlashings(ctx, st, bb.ProposerSlashings(), nil /* post-Electra */)
		if err != nil {
			return nil, errors.Wrap(ErrProcessProposerSlashingsFailed, err.Error())
		}
	}
	st, err = blocks.ProcessAttesterSlashings(ctx, st, bb.AttesterSlashings(), nil /* post-Electra */)
	if err != nil {
		return nil, errors.Wrap(ErrProcessAttesterSlashingsFailed, err.Error())
	}
	st, err = altair.ProcessAttestationsNoVerifySignatureWithParentSlot(ctx, st, block, parentSlot)
	if err != nil {
		return nil, errors.Wrap(ErrProcessAttestationsFailed, err.Error())
	}
	if st.Version() >= version.Izar {
		if err := izar.VerifyOrbitAttestationSignatureCount(ctx, st, bb.Attestations()); err != nil {
			return nil, errors.Wrap(ErrProcessAttestationsFailed, err.Error())
		}
		// Spec: process_operations, the Izar block body carries none of the operations below.
		return st, nil
	}
	if _, err := electra.ProcessDeposits(ctx, st, bb.Deposits()); err != nil {
		return nil, errors.Wrap(ErrProcessDepositsFailed, err.Error())
	}
	st, err = blocks.ProcessVoluntaryExits(ctx, st, bb.VoluntaryExits(), nil /* post-Electra */)
	if err != nil {
		return nil, errors.Wrap(ErrProcessVoluntaryExitsFailed, err.Error())
	}
	st, err = blocks.ProcessBLSToExecutionChanges(st, block)
	if err != nil {
		return nil, errors.Wrap(ErrProcessBLSChangesFailed, err.Error())
	}
	if err := gloas.ProcessPayloadAttestations(ctx, st, bb); err != nil {
		return nil, errors.Wrap(ErrProcessPayloadAttestationsFailed, err.Error())
	}

	return st, nil
}

// processEpochGloas describes the per epoch operations that are performed on the beacon state.
// It's optimized by pre computing validator attested info and epoch total/attested balances upfront.
//
// Spec definition:
//
//	<spec fn="process_epoch" fork="gloas" hash="24b959ba">
//	def process_epoch(state: BeaconState) -> None:
//	    process_justification_and_finalization(state)
//	    process_inactivity_updates(state)
//	    process_rewards_and_penalties(state)
//	    process_registry_updates(state)
//	    process_slashings(state)
//	    process_eth1_data_reset(state)
//	    # [Modified in Gloas:EIP8061]
//	    process_pending_deposits(state)
//	    process_pending_consolidations(state)
//	    # [New in Gloas:EIP7732]
//	    process_builder_pending_payments(state)
//	    process_effective_balance_updates(state)
//	    process_slashings_reset(state)
//	    process_randao_mixes_reset(state)
//	    process_historical_summaries_update(state)
//	    process_participation_flag_updates(state)
//	    process_sync_committee_updates(state)
//	    process_proposer_lookahead(state)
//	    # [New in Gloas:EIP7732]
//	    process_ptc_window(state)
//	</spec>
func processEpochGloas(ctx context.Context, state state.BeaconState) error {
	_, span := trace.StartSpan(ctx, "gloas.ProcessEpoch")
	defer span.End()

	if state == nil || state.IsNil() {
		return errors.New("nil state")
	}
	vp, bp, err := electra.InitializePrecomputeValidators(ctx, state)
	if err != nil {
		return err
	}
	vp, bp, err = electra.ProcessEpochParticipation(ctx, state, bp, vp)
	if err != nil {
		return err
	}
	state, err = precompute.ProcessJustificationAndFinalizationPreCompute(state, bp)
	if err != nil {
		return errors.Wrap(err, "could not process justification")
	}
	state, vp, err = electra.ProcessInactivityScores(ctx, state, vp)
	if err != nil {
		return errors.Wrap(err, "could not process inactivity updates")
	}
	state, err = electra.ProcessRewardsAndPenaltiesPrecompute(state, bp, vp)
	if err != nil {
		return errors.Wrap(err, "could not process rewards and penalties")
	}
	if err := electra.ProcessRegistryUpdates(ctx, state); err != nil {
		return errors.Wrap(err, "could not process registry updates")
	}
	if err := electra.ProcessSlashings(ctx, state); err != nil {
		return err
	}
	// Heze removes process_eth1_data_reset from process_epoch (EIP-8015).
	if state.Version() < version.Heze {
		state, err = electra.ProcessEth1DataReset(state)
		if err != nil {
			return err
		}
	}
	if state.Version() >= version.Izar {
		err = izar.ProcessPendingDeposits(state)
	} else {
		err = electra.ProcessPendingDeposits(ctx, state, primitives.Gwei(bp.ActiveCurrentEpoch))
	}
	if err != nil {
		return err
	}
	if err = electra.ProcessPendingConsolidations(ctx, state); err != nil {
		return err
	}
	if err = gloas.ProcessBuilderPendingPayments(ctx, state); err != nil {
		return err
	}
	if err = electra.ProcessEffectiveBalanceUpdates(state); err != nil {
		return err
	}
	state, err = electra.ProcessSlashingsReset(state)
	if err != nil {
		return err
	}
	state, err = electra.ProcessRandaoMixesReset(state)
	if err != nil {
		return err
	}
	state, err = electra.ProcessHistoricalDataUpdate(state)
	if err != nil {
		return err
	}
	state, err = electra.ProcessParticipationFlagUpdates(state)
	if err != nil {
		return err
	}
	if state.Version() < version.Izar {
		if _, err = electra.ProcessSyncCommitteeUpdates(ctx, state); err != nil {
			return err
		}
	}
	if err := gloas.ProcessProposerLookahead(ctx, state); err != nil {
		return err
	}
	if state.Version() >= version.Izar {
		if err := izar.ProcessAttestingSetUpdate(state); err != nil {
			return errors.Wrap(err, "could not process attesting set update")
		}
	}
	return gloas.ProcessPTCWindow(ctx, state)
}

func ProcessParentExecutionPayload(ctx context.Context, st state.BeaconState, blk interfaces.ReadOnlyBeaconBlock) error {
	if st.Version() >= version.Izar {
		return gloas.ProcessParentExecutionPayloadIzar(ctx, st, blk)
	}
	if st.Version() >= version.Heze {
		return heze.ProcessParentExecutionPayload(ctx, st, blk)
	}
	return gloas.ProcessParentExecutionPayload(ctx, st, blk)
}

// ApplyParentExecutionPayload applies the execution requests of the parent's payload to st
// as the fork of st does. A Heze state can build on a Gloas payload, whose requests carry
// no PQ registrations.
func ApplyParentExecutionPayload(ctx context.Context, st state.BeaconState, requests interfaces.ExecutionRequests) error {
	switch r := requests.(type) {
	case *enginev1.ExecutionRequestsGloas:
		if r == nil {
			return errors.New("nil execution requests")
		}
		if st.Version() >= version.Izar {
			return gloas.ApplyParentExecutionPayloadIzar(ctx, st, enginev1.ExecutionRequestsIzarFromHeze(r.Heze()))
		}
		if st.Version() >= version.Heze {
			return heze.ApplyParentExecutionPayload(ctx, st, r.Heze())
		}
		return gloas.ApplyParentExecutionPayload(ctx, st, r)
	case *enginev1.ExecutionRequestsHeze:
		if st.Version() < version.Heze {
			return errors.Errorf("heze execution requests cannot be applied to a %s state", version.String(st.Version()))
		}
		if st.Version() >= version.Izar {
			return gloas.ApplyParentExecutionPayloadIzar(ctx, st, enginev1.ExecutionRequestsIzarFromHeze(r))
		}
		return heze.ApplyParentExecutionPayload(ctx, st, r)
	case *enginev1.ExecutionRequestsIzar:
		if st.Version() < version.Izar {
			return errors.Errorf("izar execution requests cannot be applied to a %s state", version.String(st.Version()))
		}
		return gloas.ApplyParentExecutionPayloadIzar(ctx, st, r)
	default:
		return errors.Errorf("unsupported execution requests type %T", requests)
	}
}
