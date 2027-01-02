package izar

import (
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/helpers"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state/stateutil"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/time/slots"
	"github.com/pkg/errors"
)

// Spec: get_validator_from_deposit
func validatorFromDeposit(deposit *ethpb.PendingValidatorDeposit) *ethpb.ValidatorIzar {
	cfg := params.BeaconConfig()
	maximum := deposit.MaxEffectiveBalance
	if maximum < cfg.MinActivationBalance || maximum > cfg.MaxEffectiveBalanceIzar {
		maximum = cfg.MaxEffectiveBalanceIzar
	} else {
		maximum -= maximum % cfg.EffectiveBalanceIncrement
	}
	return &ethpb.ValidatorIzar{
		Version:                    []byte{stateutil.IzarValidatorVersion},
		PublicKey:                  deposit.Pubkey,
		VrfRoot:                    deposit.VrfRoot,
		ExecutionAddress:           deposit.ExecutionAddress,
		MaxEffectiveBalance:        maximum,
		EffectiveBalance:           min(deposit.Amount-deposit.Amount%cfg.EffectiveBalanceIncrement, maximum),
		ActivationEligibilityEpoch: cfg.FarFutureEpoch,
		ActivationEpoch:            cfg.FarFutureEpoch,
		ExitEpoch:                  cfg.FarFutureEpoch,
		WithdrawableEpoch:          cfg.FarFutureEpoch,
	}
}

// Spec: apply_pending_deposit
func applyPendingDeposit(st state.BeaconState, deposit *ethpb.PendingValidatorDeposit) error {
	if index, ok := st.ValidatorIndexByPubkey(stateutil.PadXMSSPubkey(deposit.Pubkey)); ok {
		return helpers.IncreaseBalance(st, index, deposit.Amount)
	}
	if err := st.AppendValidatorIzar(validatorFromDeposit(deposit)); err != nil {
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
func ProcessPendingDeposits(st state.BeaconState) error {
	cfg := params.BeaconConfig()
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
		if deposit.Slot > finalizedSlot || nextDepositIndex >= cfg.MaxPendingDepositsPerEpochIzar {
			break
		}
		var isExited, isWithdrawn bool
		if index, found := st.ValidatorIndexByPubkey(stateutil.PadXMSSPubkey(deposit.Pubkey)); found {
			val, err := st.ValidatorAtIndexReadOnly(index)
			if err != nil {
				return errors.Wrap(err, "could not get validator")
			}
			isExited = val.ExitEpoch() < cfg.FarFutureEpoch
			isWithdrawn = val.WithdrawableEpoch() < nextEpoch
		}
		if isExited && !isWithdrawn {
			toPostpone = append(toPostpone, deposit)
			nextDepositIndex++
			continue
		}
		// A deposit to a withdrawn validator never becomes active, so it consumes no churn.
		if !isWithdrawn {
			if primitives.Gwei(processedAmount+deposit.Amount) > availableForProcessing {
				isChurnLimitReached = true
				break
			}
			processedAmount += deposit.Amount
		}
		if err := applyPendingDeposit(st, deposit); err != nil {
			return errors.Wrap(err, "could not apply pending deposit")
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
