package eth

import (
	"slices"

	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
)

// Spec: AttestingSet
type AttestingSet struct {
	Epoch               primitives.Epoch
	Core                []primitives.ValidatorIndex `ssz-max:"16384"`
	Orbit               []primitives.ValidatorIndex `ssz-max:"16384"`
	OrbitCandidateCount uint64
}

func (a *AttestingSet) Copy() *AttestingSet {
	if a == nil {
		return nil
	}
	return &AttestingSet{
		Epoch:               a.Epoch,
		Core:                slices.Clone(a.Core),
		Orbit:               slices.Clone(a.Orbit),
		OrbitCandidateCount: a.OrbitCandidateCount,
	}
}

func CopyAttestingSets(sets []*AttestingSet) []*AttestingSet {
	if sets == nil {
		return nil
	}
	cp := make([]*AttestingSet, len(sets))
	for i, s := range sets {
		cp[i] = s.Copy()
	}
	return cp
}

func (st *BeaconStatePQGenesis) ToBeaconStatePQ() *BeaconStatePQ {
	return &BeaconStatePQ{
		GenesisTime:                   st.GenesisTime,
		GenesisValidatorsRoot:         st.GenesisValidatorsRoot,
		Slot:                          st.Slot,
		Fork:                          st.Fork,
		LatestBlockHeader:             st.LatestBlockHeader,
		BlockRoots:                    st.BlockRoots,
		StateRoots:                    st.StateRoots,
		HistoricalRoots:               st.HistoricalRoots,
		Validators:                    st.Validators,
		Balances:                      st.Balances,
		RandaoMixes:                   st.RandaoMixes,
		Slashings:                     st.Slashings,
		PreviousEpochParticipation:    st.PreviousEpochParticipation,
		CurrentEpochParticipation:     st.CurrentEpochParticipation,
		JustificationBits:             st.JustificationBits,
		PreviousJustifiedCheckpoint:   st.PreviousJustifiedCheckpoint,
		CurrentJustifiedCheckpoint:    st.CurrentJustifiedCheckpoint,
		FinalizedCheckpoint:           st.FinalizedCheckpoint,
		InactivityScores:              st.InactivityScores,
		LatestBlockHash:               st.LatestBlockHash,
		NextWithdrawalIndex:           st.NextWithdrawalIndex,
		NextWithdrawalValidatorIndex:  st.NextWithdrawalValidatorIndex,
		HistoricalSummaries:           st.HistoricalSummaries,
		DepositBalanceToConsume:       st.DepositBalanceToConsume,
		ExitBalanceToConsume:          st.ExitBalanceToConsume,
		EarliestExitEpoch:             st.EarliestExitEpoch,
		ConsolidationBalanceToConsume: st.ConsolidationBalanceToConsume,
		EarliestConsolidationEpoch:    st.EarliestConsolidationEpoch,
		PendingDeposits:               st.PendingDeposits,
		PendingPartialWithdrawals:     st.PendingPartialWithdrawals,
		PendingConsolidations:         st.PendingConsolidations,
		ProposerLookahead:             st.ProposerLookahead,
		Builders:                      st.Builders,
		NextWithdrawalBuilderIndex:    st.NextWithdrawalBuilderIndex,
		ExecutionPayloadAvailability:  st.ExecutionPayloadAvailability,
		BuilderPendingPayments:        st.BuilderPendingPayments,
		BuilderPendingWithdrawals:     st.BuilderPendingWithdrawals,
		LatestExecutionPayloadBid:     st.LatestExecutionPayloadBid,
		PayloadExpectedWithdrawals:    st.PayloadExpectedWithdrawals,
		PtcWindow:                     st.PtcWindow,
		ValidatorPreregistrations:     st.ValidatorPreregistrations,
		BuilderPreregistrations:       st.BuilderPreregistrations,
		AttestingSets:                 []*AttestingSet{{}, {}, {}},
	}
}

func PTCWindowToPQ(window []*PTCs) []*PTCsPQ {
	out := make([]*PTCsPQ, len(window))
	for i, ptc := range window {
		if ptc != nil {
			out[i] = &PTCsPQ{ValidatorIndices: ptc.ValidatorIndices}
		}
	}
	return out
}

func PTCWindowFromPQ(window []*PTCsPQ) []*PTCs {
	out := make([]*PTCs, len(window))
	for i, ptc := range window {
		if ptc != nil {
			out[i] = &PTCs{ValidatorIndices: ptc.ValidatorIndices}
		}
	}
	return out
}
