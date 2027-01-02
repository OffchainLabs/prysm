package electra

import (
	"fmt"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/epoch/precompute"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
)

// ProcessEffectiveBalanceUpdates processes effective balance updates during epoch processing.
//
// Spec pseudocode definition:
//
//	def process_effective_balance_updates(state: BeaconState) -> None:
//	    # Update effective balances with hysteresis
//	    for index, validator in enumerate(state.validators):
//	        balance = state.balances[index]
//	        HYSTERESIS_INCREMENT = uint64(EFFECTIVE_BALANCE_INCREMENT // HYSTERESIS_QUOTIENT)
//	        DOWNWARD_THRESHOLD = HYSTERESIS_INCREMENT * HYSTERESIS_DOWNWARD_MULTIPLIER
//	        UPWARD_THRESHOLD = HYSTERESIS_INCREMENT * HYSTERESIS_UPWARD_MULTIPLIER
//	        EFFECTIVE_BALANCE_LIMIT = (
//	            MAX_EFFECTIVE_BALANCE_EIP7251 if has_compounding_withdrawal_credential(validator)
//	            else MIN_ACTIVATION_BALANCE
//	        )
//
//	        if (
//	            balance + DOWNWARD_THRESHOLD < validator.effective_balance
//	            or validator.effective_balance + UPWARD_THRESHOLD < balance
//	        ):
//	            validator.effective_balance = min(balance - balance % EFFECTIVE_BALANCE_INCREMENT, EFFECTIVE_BALANCE_LIMIT)
func ProcessEffectiveBalanceUpdates(st state.BeaconState, vp []precompute.Validator) error {
	effBalanceInc := params.BeaconConfig().EffectiveBalanceIncrement
	hysteresisInc := effBalanceInc / params.BeaconConfig().HysteresisQuotient
	downwardThreshold := hysteresisInc * params.BeaconConfig().HysteresisDownwardMultiplier
	upwardThreshold := hysteresisInc * params.BeaconConfig().HysteresisUpwardMultiplier

	bals := st.Balances()

	// A frozen validator has a zero effective balance, so a zero balance crosses neither threshold.
	keep := func(idx primitives.ValidatorIndex) bool {
		return uint64(idx) >= uint64(len(vp)) || !vp[idx].IsFrozen || uint64(idx) >= uint64(len(bals)) || bals[idx] != 0
	}

	type update struct {
		idx              primitives.ValidatorIndex
		effectiveBalance uint64
	}
	var updates []update

	// Update effective balances with hysteresis.
	for idx, val := range st.ValidatorsReadOnlySeqWhere(keep) {
		if uint64(idx) >= uint64(len(bals)) {
			return fmt.Errorf("validator index exceeds validator length in state %d >= %d", idx, len(bals))
		}
		balance := bals[idx]

		effectiveBalanceLimit := params.BeaconConfig().MinActivationBalance
		if val.HasCompoundingWithdrawalCredentials() {
			effectiveBalanceLimit = params.BeaconConfig().MaxEffectiveBalanceElectra
		}

		if balance+downwardThreshold < val.EffectiveBalance() || val.EffectiveBalance()+upwardThreshold < balance {
			effectiveBal := min(balance-balance%effBalanceInc, effectiveBalanceLimit)
			if effectiveBal != val.EffectiveBalance() {
				updates = append(updates, update{idx: idx, effectiveBalance: effectiveBal})
			}
		}
	}

	for _, u := range updates {
		v, err := st.ValidatorAtIndex(u.idx)
		if err != nil {
			return fmt.Errorf("get validator %d: %w", u.idx, err)
		}
		v.EffectiveBalance = u.effectiveBalance
		if err := st.UpdateValidatorAtIndex(u.idx, v); err != nil {
			return fmt.Errorf("update validator %d: %w", u.idx, err)
		}
	}

	return nil
}
