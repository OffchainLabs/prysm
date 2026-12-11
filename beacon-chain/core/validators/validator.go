// Package validators contains libraries to shuffle validators
// and retrieve active validator indices from a given slot
// or an attestation. It also provides helper functions to locate
// validator based on pubic key.
package validators

import (
	"context"
	"fmt"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/helpers"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/time"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/math"
	"github.com/OffchainLabs/prysm/v7/runtime/version"
	"github.com/OffchainLabs/prysm/v7/time/slots"
	"github.com/pkg/errors"
)

// ExitInfo provides information about validator exits in the state.
type ExitInfo struct {
	HighestExitEpoch   primitives.Epoch
	Churn              uint64
	TotalActiveBalance uint64
}

// ErrValidatorAlreadyExited is an error raised when trying to process an exit of
// an already exited validator
var ErrValidatorAlreadyExited = errors.New("validator already exited")

// ExitInformation returns information about validator exits.
func ExitInformation(s state.BeaconState) *ExitInfo {
	exitInfo := &ExitInfo{}

	farFutureEpoch := params.BeaconConfig().FarFutureEpoch
	currentEpoch := slots.ToEpoch(s.Slot())
	totalActiveBalance := uint64(0)

	for _, val := range s.ValidatorsReadOnlySeq() {
		e := val.ExitEpoch()
		if e != farFutureEpoch {
			if e > exitInfo.HighestExitEpoch {
				exitInfo.HighestExitEpoch = e
				exitInfo.Churn = 1
			} else if e == exitInfo.HighestExitEpoch {
				exitInfo.Churn++
			}
		}

		// Calculate total active balance in the same loop
		if helpers.IsActiveValidatorUsingTrie(val, currentEpoch) {
			totalActiveBalance += val.EffectiveBalance()
		}
	}

	// Apply minimum balance as per spec
	exitInfo.TotalActiveBalance = max(params.BeaconConfig().EffectiveBalanceIncrement, totalActiveBalance)
	return exitInfo
}

// InitiateValidatorExit takes in validator index and updates
// validator with correct voluntary exit parameters.
// Note: preElectraExitInfo is used only before Electra. As of Electra, it can be nil.
//
// Spec pseudocode definition:
//
//	def initiate_validator_exit(state: BeaconState, index: ValidatorIndex) -> None:
//	    """
//	    Initiate the exit of the validator with index ``index``.
//	    """
//	    # Return if validator already initiated exit
//	    validator = state.validators[index]
//	    if validator.exit_epoch != FAR_FUTURE_EPOCH:
//	        return
//
//	    # Compute exit queue epoch [Modified in Electra:EIP7251]
//	    exit_queue_epoch = compute_exit_epoch_and_update_churn(state, validator.effective_balance)
//
//	    # Set validator exit epoch and withdrawable epoch
//	    validator.exit_epoch = exit_queue_epoch
//	    validator.withdrawable_epoch = Epoch(validator.exit_epoch + MIN_VALIDATOR_WITHDRAWABILITY_DELAY)
func InitiateValidatorExit(
	ctx context.Context,
	s state.BeaconState,
	idx primitives.ValidatorIndex,
	preElectraExitInfo *ExitInfo,
) (state.BeaconState, error) {
	validator, err := s.ValidatorAtIndex(idx)
	if err != nil {
		return nil, fmt.Errorf("get validator %d: %w", idx, err)
	}
	if validator.ExitEpoch != params.BeaconConfig().FarFutureEpoch {
		return s, ErrValidatorAlreadyExited
	}
	// Compute exit queue epoch.
	var exitQueueEpoch primitives.Epoch
	if s.Version() < version.Electra {
		if err = initiateValidatorExitPreElectra(ctx, s, preElectraExitInfo); err != nil {
			return nil, fmt.Errorf("compute pre-Electra exit queue epoch: %w", err)
		}
		exitQueueEpoch = preElectraExitInfo.HighestExitEpoch
	} else {
		// [Modified in Electra:EIP7251]
		// exit_queue_epoch = compute_exit_epoch_and_update_churn(state, validator.effective_balance)
		exitQueueEpoch, err = s.ExitEpochAndUpdateChurn(ctx, primitives.Gwei(validator.EffectiveBalance))
		if err != nil {
			return nil, fmt.Errorf("compute exit queue epoch: %w", err)
		}
	}
	validator.ExitEpoch = exitQueueEpoch
	validator.WithdrawableEpoch, err = exitQueueEpoch.SafeAddEpoch(params.BeaconConfig().MinValidatorWithdrawabilityDelay)
	if err != nil {
		return nil, fmt.Errorf("compute withdrawable epoch: %w", err)
	}
	if err := s.UpdateValidatorAtIndex(idx, validator); err != nil {
		return nil, fmt.Errorf("update validator %d: %w", idx, err)
	}
	if s.Version() >= version.Heze {
		if err := s.RemoveValidatorPQRegistration(idx); err != nil {
			return nil, fmt.Errorf("remove pq registration of validator %d: %w", idx, err)
		}
	}
	return s, nil
}

func initiateValidatorExitPreElectra(ctx context.Context, s state.BeaconState, preElectraExitInfo *ExitInfo) error {
	// Relevant spec code from phase0:
	//
	//	exit_epochs = [v.exit_epoch for v in state.validators if v.exit_epoch != FAR_FUTURE_EPOCH]
	//	exit_queue_epoch = max(exit_epochs + [compute_activation_exit_epoch(get_current_epoch(state))])
	//	exit_queue_churn = len([v for v in state.validators if v.exit_epoch == exit_queue_epoch])
	//	if exit_queue_churn >= get_validator_churn_limit(state):
	//	    exit_queue_epoch += Epoch(1)
	exitableEpoch := helpers.ActivationExitEpoch(time.CurrentEpoch(s))
	if preElectraExitInfo == nil {
		return errors.New("exit info is required to process validator exit")
	}
	if exitableEpoch > preElectraExitInfo.HighestExitEpoch {
		preElectraExitInfo.HighestExitEpoch = exitableEpoch
		preElectraExitInfo.Churn = 0
	}
	activeValidatorCount, err := helpers.ActiveValidatorCount(ctx, s, time.CurrentEpoch(s))
	if err != nil {
		return errors.Wrap(err, "could not get active validator count")
	}
	currentChurn := helpers.ValidatorExitChurnLimit(activeValidatorCount)
	if preElectraExitInfo.Churn >= currentChurn {
		preElectraExitInfo.HighestExitEpoch, err = preElectraExitInfo.HighestExitEpoch.SafeAdd(1)
		if err != nil {
			return fmt.Errorf("increment highest exit epoch: %w", err)
		}
		preElectraExitInfo.Churn = 1
	} else {
		preElectraExitInfo.Churn = preElectraExitInfo.Churn + 1
	}
	return nil
}

// SlashValidator slashes the malicious validator's balance and awards
// the whistleblower's balance. Note: This implementation does not handle an
// optional whistleblower index. The whistleblower index is always the proposer index.
//
// Spec pseudocode definition:
//
//	def slash_validator(state: BeaconState,
//	                  slashed_index: ValidatorIndex,
//	                  whistleblower_index: ValidatorIndex=None) -> None:
//	  """
//	  Slash the validator with index ``slashed_index``.
//	  """
//	  epoch = get_current_epoch(state)
//	  initiate_validator_exit(state, slashed_index)
//	  validator = state.validators[slashed_index]
//	  validator.slashed = True
//	  validator.withdrawable_epoch = max(validator.withdrawable_epoch, Epoch(epoch + EPOCHS_PER_SLASHINGS_VECTOR))
//	  state.slashings[epoch % EPOCHS_PER_SLASHINGS_VECTOR] += validator.effective_balance
//	  slashing_penalty = validator.effective_balance // MIN_SLASHING_PENALTY_QUOTIENT_EIP7251  # [Modified in EIP7251]
//	  decrease_balance(state, slashed_index, slashing_penalty)
//
//	  # Apply proposer and whistleblower rewards
//	  proposer_index = get_beacon_proposer_index(state)
//	  if whistleblower_index is None:
//	      whistleblower_index = proposer_index
//	  whistleblower_reward = Gwei(
//	       validator.effective_balance // WHISTLEBLOWER_REWARD_QUOTIENT_ELECTRA)  # [Modified in EIP7251]
//	  proposer_reward = Gwei(whistleblower_reward * PROPOSER_WEIGHT // WEIGHT_DENOMINATOR)
//	  increase_balance(state, proposer_index, proposer_reward)
//	  increase_balance(state, whistleblower_index, Gwei(whistleblower_reward - proposer_reward))
func SlashValidator(
	ctx context.Context,
	s state.BeaconState,
	slashedIdx primitives.ValidatorIndex,
	preElectraExitInfo *ExitInfo,
) (state.BeaconState, error) {
	s, err := InitiateValidatorExit(ctx, s, slashedIdx, preElectraExitInfo)
	if err != nil && !errors.Is(err, ErrValidatorAlreadyExited) {
		return nil, errors.Wrapf(err, "could not initiate validator %d exit", slashedIdx)
	}
	currentEpoch := slots.ToEpoch(s.Slot())
	validator, err := s.ValidatorAtIndex(slashedIdx)
	if err != nil {
		return nil, fmt.Errorf("get validator %d: %w", slashedIdx, err)
	}
	validator.Slashed = true
	maxWithdrawableEpoch := max(validator.WithdrawableEpoch, currentEpoch+params.BeaconConfig().EpochsPerSlashingsVector)
	validator.WithdrawableEpoch = maxWithdrawableEpoch

	if err := s.UpdateValidatorAtIndex(slashedIdx, validator); err != nil {
		return nil, fmt.Errorf("update validator %d: %w", slashedIdx, err)
	}

	// The slashing amount is represented by epochs per slashing vector. The validator's effective balance is then applied to that amount.
	slashings := s.Slashings()
	currentSlashing := slashings[currentEpoch%params.BeaconConfig().EpochsPerSlashingsVector]
	if err := s.UpdateSlashingsAtIndex(
		uint64(currentEpoch%params.BeaconConfig().EpochsPerSlashingsVector),
		currentSlashing+validator.EffectiveBalance,
	); err != nil {
		return nil, fmt.Errorf("update slashings: %w", err)
	}

	slashingQuotient, proposerRewardQuotient, whistleblowerRewardQuotient, err := SlashingParamsPerVersion(s.Version())
	if err != nil {
		return nil, errors.Wrap(err, "could not get slashing parameters per version")
	}

	slashingPenalty, err := math.Div64(validator.EffectiveBalance, slashingQuotient)
	if err != nil {
		return nil, errors.Wrap(err, "failed to compute slashing slashingPenalty")
	}
	if err := helpers.DecreaseBalance(s, slashedIdx, slashingPenalty); err != nil {
		return nil, fmt.Errorf("decrease balance of validator %d: %w", slashedIdx, err)
	}

	proposerIdx, err := helpers.BeaconProposerIndex(ctx, s)
	if err != nil {
		return nil, errors.Wrap(err, "could not get proposer idx")
	}
	whistleBlowerIdx := proposerIdx
	whistleblowerReward, err := math.Div64(validator.EffectiveBalance, whistleblowerRewardQuotient)
	if err != nil {
		return nil, errors.Wrap(err, "failed to compute whistleblowerReward")
	}
	proposerReward, err := math.Div64(whistleblowerReward, proposerRewardQuotient)
	if err != nil {
		return nil, errors.Wrap(err, "failed to compute proposer reward")
	}
	if err := helpers.IncreaseBalance(s, proposerIdx, proposerReward); err != nil {
		return nil, fmt.Errorf("increase balance of proposer %d: %w", proposerIdx, err)
	}
	if err := helpers.IncreaseBalance(s, whistleBlowerIdx, whistleblowerReward-proposerReward); err != nil {
		return nil, fmt.Errorf("increase balance of whistleblower %d: %w", whistleBlowerIdx, err)
	}
	if err := s.ClearBuilderPendingPaymentsForProposer(slashedIdx); err != nil {
		return nil, errors.Wrap(err, "could not clear builder pending payments")
	}
	return s, nil
}
