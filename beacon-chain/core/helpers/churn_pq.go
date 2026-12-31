package helpers

import (
	"context"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/runtime/version"
	"github.com/OffchainLabs/prysm/v7/time/slots"
)

// Spec: get_total_core_balance
func TotalCoreBalance(st state.ReadOnlyBeaconState) (uint64, error) {
	set, err := st.AttestingSet(slots.ToEpoch(st.Slot()))
	if err != nil {
		return 0, err
	}
	return TotalBalance(st, set.Core), nil
}

// From Izar the churn limits derive from the core's stake.
func ChurnBalance(ctx context.Context, st state.ReadOnlyBeaconState) (uint64, error) {
	if st.Version() == version.PQ {
		return TotalCoreBalance(st)
	}
	return TotalActiveBalance(ctx, st)
}

// Spec: get_activation_churn_limit
func activationChurnLimitIzar(coreBalance primitives.Gwei) primitives.Gwei {
	cfg := params.BeaconConfig()
	churn := max(cfg.MinPerEpochChurnLimitElectra, uint64(coreBalance)/cfg.ActivationChurnLimitQuotientIzar)
	return primitives.Gwei(churn - churn%cfg.EffectiveBalanceIncrement)
}

// Spec: get_core_entry_churn_limit
func CoreEntryChurnLimit(coreBalance primitives.Gwei) primitives.Gwei {
	cfg := params.BeaconConfig()
	churn := max(cfg.MinPerEpochChurnLimitElectra, uint64(coreBalance)/cfg.CoreEntryChurnLimitQuotient)
	return primitives.Gwei(churn - churn%cfg.EffectiveBalanceIncrement)
}
