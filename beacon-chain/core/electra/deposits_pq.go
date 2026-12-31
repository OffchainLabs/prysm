package electra

import (
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/helpers"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state/stateutil"
	fieldparams "github.com/OffchainLabs/prysm/v7/config/fieldparams"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/time/slots"
	"github.com/pkg/errors"
)

// Spec: get_validator_from_deposit
func validatorFromDepositPQ(deposit *ethpb.PendingValidatorDeposit) (*ethpb.Validator, uint64) {
	cfg := params.BeaconConfig()
	maximum := deposit.MaxEffectiveBalance
	if maximum < cfg.MinActivationBalance || maximum > cfg.MaxEffectiveBalanceIzar {
		maximum = cfg.MaxEffectiveBalanceIzar
	} else {
		maximum -= maximum % cfg.EffectiveBalanceIncrement
	}
	pubkey := stateutil.PadXMSSPubkey(deposit.Pubkey)
	address := stateutil.ExecutionAddressCredentials(deposit.ExecutionAddress)
	return &ethpb.Validator{
		PublicKey:                  pubkey[:],
		WithdrawalCredentials:      address[:],
		EffectiveBalance:           min(deposit.Amount-deposit.Amount%cfg.EffectiveBalanceIncrement, maximum),
		ActivationEligibilityEpoch: cfg.FarFutureEpoch,
		ActivationEpoch:            cfg.FarFutureEpoch,
		ExitEpoch:                  cfg.FarFutureEpoch,
		WithdrawableEpoch:          cfg.FarFutureEpoch,
	}, maximum
}

// Spec: apply_pending_deposit
func applyPendingDepositPQ(st state.BeaconState, deposit *ethpb.PendingValidatorDeposit) error {
	if index, ok := st.ValidatorIndexByPubkey(stateutil.PadXMSSPubkey(deposit.Pubkey)); ok {
		return helpers.IncreaseBalance(st, index, deposit.Amount)
	}
	val, maxEffectiveBalance := validatorFromDepositPQ(deposit)
	if err := st.AppendValidatorPQ(val, [fieldparams.VRFNodeLength]byte(deposit.VrfRoot), maxEffectiveBalance); err != nil {
		return err
	}
	if err := st.AppendBalance(deposit.Amount); err != nil {
		return err
	}
	if err := st.AppendInactivityScore(0); err != nil {
		return err
	}
	if err := st.AppendPreviousParticipationBits(0); err != nil {
		return err
	}
	return st.AppendCurrentParticipationBits(0)
}

// Spec: process_pending_deposits
func processPendingDepositsPQ(st state.BeaconState) error {
	nextEpoch := slots.ToEpoch(st.Slot()) + 1
	depBalToConsume, err := st.DepositBalanceToConsume()
	if err != nil {
		return errors.Wrap(err, "could not get deposit balance to consume")
	}
	coreBalance, err := helpers.TotalCoreBalance(st)
	if err != nil {
		return errors.Wrap(err, "could not get total core balance")
	}
	availableForProcessing := depBalToConsume + helpers.ActivationChurnLimitForVersion(st.Version(), primitives.Gwei(coreBalance))
	finalizedSlot, err := slots.EpochStart(st.FinalizedCheckpoint().Epoch)
	if err != nil {
		return errors.Wrap(err, "could not get finalized slot")
	}
	pendingDeposits, err := st.PendingValidatorDeposits()
	if err != nil {
		return err
	}
	var (
		processedAmount     uint64
		nextDepositIndex    uint64
		isChurnLimitReached bool
		toPostpone          []*ethpb.PendingValidatorDeposit
	)
	for _, deposit := range pendingDeposits {
		if deposit.Slot > finalizedSlot || nextDepositIndex >= params.BeaconConfig().MaxPendingDepositsPerEpochIzar {
			break
		}
		var isExited, isWithdrawn bool
		if index, found := st.ValidatorIndexByPubkey(stateutil.PadXMSSPubkey(deposit.Pubkey)); found {
			val, err := st.ValidatorAtIndexReadOnly(index)
			if err != nil {
				return errors.Wrap(err, "could not get validator")
			}
			isExited = val.ExitEpoch() < params.BeaconConfig().FarFutureEpoch
			isWithdrawn = val.WithdrawableEpoch() < nextEpoch
		}
		switch {
		case isWithdrawn:
			if err := applyPendingDepositPQ(st, deposit); err != nil {
				return errors.Wrap(err, "could not apply pending deposit")
			}
		case isExited:
			toPostpone = append(toPostpone, deposit)
		default:
			isChurnLimitReached = primitives.Gwei(processedAmount+deposit.Amount) > availableForProcessing
			if isChurnLimitReached {
				break
			}
			processedAmount += deposit.Amount
			if err := applyPendingDepositPQ(st, deposit); err != nil {
				return errors.Wrap(err, "could not apply pending deposit")
			}
		}
		if isChurnLimitReached {
			break
		}
		nextDepositIndex++
	}
	if err := st.SetPendingValidatorDeposits(append(pendingDeposits[nextDepositIndex:], toPostpone...)); err != nil {
		return errors.Wrap(err, "could not set pending validator deposits")
	}
	if isChurnLimitReached {
		return st.SetDepositBalanceToConsume(availableForProcessing - primitives.Gwei(processedAmount))
	}
	return st.SetDepositBalanceToConsume(0)
}
