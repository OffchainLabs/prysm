package gloas

import (
	"bytes"
	"context"
	"encoding/binary"
	"slices"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/helpers"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/pq"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	state_native "github.com/OffchainLabs/prysm/v7/beacon-chain/state/state-native"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state/stateutil"
	fieldparams "github.com/OffchainLabs/prysm/v7/config/fieldparams"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/encoding/bytesutil"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/time/slots"
	"github.com/pkg/errors"
)

// Spec: upgrade_to_izar
func UpgradeToPQ(ctx context.Context, beaconState state.BeaconState) (state.BeaconState, error) {
	pre, err := state_native.ContainerFrom[*ethpb.BeaconStateHeze](beaconState.ToContainer())
	if err != nil {
		return nil, errors.Wrap(err, "could not convert state to Heze protobuf")
	}
	cfg := params.BeaconConfig()
	epoch := slots.ToEpoch(pre.Slot)
	finalizedSlot, err := slots.EpochStart(pre.FinalizedCheckpoint.Epoch)
	if err != nil {
		return nil, err
	}

	validators, legacy := upgradedValidators(pre, finalizedSlot)
	processUpgradeConsolidations(pre, validators, legacy, finalizedSlot, epoch)
	initiateLegacyValidatorExits(pre, validators, legacy, epoch)
	updateUpgradedEffectiveBalances(validators, pre.Balances)

	registeredBuilders := eligibleBuilderPQRegistrations(pre)
	quorum, err := builderQuorumThreshold(ctx, beaconState)
	if err != nil {
		return nil, errors.Wrap(err, "could not compute builder payment quorum")
	}

	window := make([]*ethpb.PTCs, len(pre.PtcWindow))
	for i, ptc := range pre.PtcWindow {
		window[i] = &ethpb.PTCs{ValidatorIndices: ptc.ValidatorIndices[:fieldparams.PTCSizePQ]}
	}

	s := &ethpb.BeaconStatePQ{
		GenesisTime:           pre.GenesisTime,
		GenesisValidatorsRoot: pre.GenesisValidatorsRoot,
		Slot:                  pre.Slot,
		Fork: &ethpb.Fork{
			PreviousVersion: pre.Fork.CurrentVersion,
			CurrentVersion:  cfg.PQForkVersion,
			Epoch:           epoch,
		},
		LatestBlockHeader:             pre.LatestBlockHeader,
		BlockRoots:                    pre.BlockRoots,
		StateRoots:                    pre.StateRoots,
		HistoricalRoots:               pre.HistoricalRoots,
		Validators:                    validators,
		Balances:                      pre.Balances,
		RandaoMixes:                   pre.RandaoMixes,
		Slashings:                     pre.Slashings,
		PreviousEpochParticipation:    pre.PreviousEpochParticipation,
		CurrentEpochParticipation:     pre.CurrentEpochParticipation,
		JustificationBits:             pre.JustificationBits,
		PreviousJustifiedCheckpoint:   pre.PreviousJustifiedCheckpoint,
		CurrentJustifiedCheckpoint:    pre.CurrentJustifiedCheckpoint,
		FinalizedCheckpoint:           pre.FinalizedCheckpoint,
		InactivityScores:              pre.InactivityScores,
		LatestBlockHash:               pre.LatestBlockHash,
		NextWithdrawalIndex:           pre.NextWithdrawalIndex,
		NextWithdrawalValidatorIndex:  pre.NextWithdrawalValidatorIndex,
		HistoricalSummaries:           pre.HistoricalSummaries,
		ExitBalanceToConsume:          pre.ExitBalanceToConsume,
		EarliestExitEpoch:             pre.EarliestExitEpoch,
		ConsolidationBalanceToConsume: pre.ConsolidationBalanceToConsume,
		EarliestConsolidationEpoch:    pre.EarliestConsolidationEpoch,
		// Spec: process_legacy_partial_withdrawals
		PendingPartialWithdrawals: slices.DeleteFunc(pre.PendingPartialWithdrawals, func(w *ethpb.PendingPartialWithdrawal) bool {
			return legacy[w.Index]
		}),
		ProposerLookahead:            pre.ProposerLookahead,
		Builders:                     upgradedBuilders(pre, registeredBuilders, epoch),
		NextWithdrawalBuilderIndex:   pre.NextWithdrawalBuilderIndex,
		ExecutionPayloadAvailability: pre.ExecutionPayloadAvailability,
		BuilderPendingPayments:       upgradedBuilderPendingPayments(pre, registeredBuilders),
		BuilderPendingWithdrawals:    append(upgradedBuilderPendingWithdrawals(pre, registeredBuilders, quorum), legacyDepositRefunds(beaconState, pre)...),
		LatestExecutionPayloadBid:    pre.LatestExecutionPayloadBid,
		PayloadExpectedWithdrawals:   pre.PayloadExpectedWithdrawals,
		PtcWindow:                    ethpb.PTCWindowToPQ(window),
		AttestingSets:                []*ethpb.AttestingSet{{}, {}, {}},
	}
	post, err := state_native.NewUnsafe(s)
	if err != nil {
		return nil, errors.Wrap(err, "could not initialize PQ state")
	}

	if err := pq.InitializeAttestingSets(post); err != nil {
		return nil, errors.Wrap(err, "could not initialize attesting sets")
	}
	lookahead, err := helpers.InitializeProposerLookahead(ctx, post, epoch)
	if err != nil {
		return nil, errors.Wrap(err, "could not compute proposer lookahead")
	}
	if err := post.SetProposerLookahead(lookahead); err != nil {
		return nil, err
	}

	start, err := slots.EpochStart(epoch)
	if err != nil {
		return nil, err
	}
	for offset := uint64(cfg.SlotsPerEpoch); offset < uint64(len(window)); offset++ {
		ptc, err := computePTC(ctx, post, start+primitives.Slot(offset)-cfg.SlotsPerEpoch)
		if err != nil {
			return nil, errors.Wrap(err, "could not compute payload timeliness committee")
		}
		window[offset] = &ethpb.PTCs{ValidatorIndices: ptc}
	}
	if err := post.SetPTCWindow(window); err != nil {
		return nil, err
	}
	return post, nil
}

// Spec: get_eligible_builder_pq_registrations, keyed by BLS pubkey as every caller in the spec does
func eligibleBuilderPQRegistrations(pre *ethpb.BeaconStateHeze) map[[fieldparams.BLSPubkeyLength]byte][]byte {
	far := params.BeaconConfig().FarFutureEpoch
	notExiting := make(map[[fieldparams.BLSPubkeyLength]byte]struct{}, len(pre.Builders))
	for _, b := range pre.Builders {
		if b.WithdrawableEpoch == far {
			notExiting[bytesutil.ToBytes48(b.Pubkey)] = struct{}{}
		}
	}
	registered := make(map[[fieldparams.BLSPubkeyLength]byte][]byte)
	for _, r := range pre.BuilderPqRegistrations {
		key := bytesutil.ToBytes48(r.BuilderPubkey)
		if _, ok := notExiting[key]; ok {
			registered[key] = r.PqData
		}
	}
	return registered
}

// Spec: get_max_effective_balance at Heze
func hezeMaxEffectiveBalance(v *ethpb.Validator) uint64 {
	cfg := params.BeaconConfig()
	if v.WithdrawalCredentials[0] == cfg.CompoundingWithdrawalPrefixByte {
		return cfg.MaxEffectiveBalanceElectra
	}
	return cfg.MinActivationBalance
}

// Spec: get_upgrade_sweep_threshold
func upgradeSweepThreshold(v *ethpb.Validator, r *ethpb.ValidatorPQRegistration) uint64 {
	cfg := params.BeaconConfig()
	threshold := uint64(binary.LittleEndian.Uint16(r.SweepThreshold)) * cfg.EffectiveBalanceIncrement
	if threshold < cfg.MinActivationBalance || threshold > cfg.MaxEffectiveBalanceIzar {
		threshold = hezeMaxEffectiveBalance(v)
	}
	return max(threshold, v.EffectiveBalance)
}

// Spec: upgrade_validators_to_izar, the second result is is_legacy_validator for each index
func upgradedValidators(pre *ethpb.BeaconStateHeze, finalizedSlot primitives.Slot) ([]*ethpb.ValidatorPQ, []bool) {
	cfg := params.BeaconConfig()
	validators := make([]*ethpb.ValidatorPQ, len(pre.Validators))
	legacy := make([]bool, len(pre.Validators))
	for i, v := range pre.Validators {
		post := &ethpb.ValidatorPQ{
			Version:                    []byte{stateutil.BLSValidatorVersion},
			PublicKey:                  v.PublicKey[:fieldparams.XMSSPubkeyLength],
			VrfRoot:                    make([]byte, fieldparams.VRFNodeLength),
			ExecutionAddress:           make([]byte, fieldparams.FeeRecipientLength),
			MaxEffectiveBalance:        hezeMaxEffectiveBalance(v),
			EffectiveBalance:           v.EffectiveBalance,
			Slashed:                    v.Slashed,
			ActivationEligibilityEpoch: v.ActivationEligibilityEpoch,
			ActivationEpoch:            v.ActivationEpoch,
			ExitEpoch:                  v.ExitEpoch,
			WithdrawableEpoch:          v.WithdrawableEpoch,
		}
		switch v.WithdrawalCredentials[0] {
		case cfg.CompoundingWithdrawalPrefixByte:
			post.Version = []byte{stateutil.CompoundingValidatorVersion}
			post.ExecutionAddress = v.WithdrawalCredentials[12:]
		case cfg.ETH1AddressWithdrawalPrefixByte:
			post.Version = []byte{stateutil.ETH1ValidatorVersion}
			post.ExecutionAddress = v.WithdrawalCredentials[12:]
		}
		validators[i] = post
		legacy[i] = true
	}
	for _, r := range pre.ValidatorPqRegistrations {
		if r.Slot > finalizedSlot || r.ValidatorIndex != r.TargetIndex {
			continue
		}
		v := validators[r.ValidatorIndex]
		pubkey := r.PqData[:fieldparams.XMSSPubkeyLength]
		legacy[r.ValidatorIndex] = bytes.Equal(pubkey, pre.Validators[r.ValidatorIndex].PublicKey[:fieldparams.XMSSPubkeyLength])
		v.Version = []byte{stateutil.PQValidatorVersion}
		v.PublicKey = pubkey
		v.VrfRoot = r.PqData[fieldparams.XMSSPubkeyLength:]
		v.MaxEffectiveBalance = upgradeSweepThreshold(pre.Validators[r.ValidatorIndex], r)
	}
	return validators, legacy
}

// Spec: process_consolidations, balances move in place because the post state takes over the pre state's list
func processUpgradeConsolidations(pre *ethpb.BeaconStateHeze, validators []*ethpb.ValidatorPQ, legacy []bool, finalizedSlot primitives.Slot, epoch primitives.Epoch) {
	far := params.BeaconConfig().FarFutureEpoch
	consolidations := make([][2]primitives.ValidatorIndex, 0, len(pre.PendingConsolidations))
	for _, pc := range pre.PendingConsolidations {
		consolidations = append(consolidations, [2]primitives.ValidatorIndex{pc.SourceIndex, pc.TargetIndex})
	}
	for _, r := range pre.ValidatorPqRegistrations {
		if r.Slot > finalizedSlot || r.ValidatorIndex == r.TargetIndex || pre.Validators[r.ValidatorIndex].ExitEpoch != far {
			continue
		}
		consolidations = append(consolidations, [2]primitives.ValidatorIndex{r.ValidatorIndex, r.TargetIndex})
	}
	// Spec: get_pending_balance_to_withdraw at Heze
	locked := make(map[primitives.ValidatorIndex]uint64, len(pre.PendingPartialWithdrawals))
	for _, w := range pre.PendingPartialWithdrawals {
		locked[w.Index] += w.Amount
	}
	balances := pre.Balances
	for _, c := range consolidations {
		source, target := c[0], c[1]
		// Spec: is_valid_consolidation
		if validators[source].ActivationEpoch > epoch || validators[source].Slashed || validators[target].ExitEpoch != far || legacy[target] {
			continue
		}
		// Spec: apply_consolidation
		var capacity, unlocked uint64
		if validators[target].MaxEffectiveBalance > balances[target] {
			capacity = validators[target].MaxEffectiveBalance - balances[target]
		}
		if balances[source] > locked[source] {
			unlocked = balances[source] - locked[source]
		}
		amount := min(capacity, unlocked)
		balances[source] -= amount
		balances[target] += amount
	}
}

// Spec: initiate_legacy_validator_exits
func initiateLegacyValidatorExits(pre *ethpb.BeaconStateHeze, validators []*ethpb.ValidatorPQ, legacy []bool, epoch primitives.Epoch) {
	cfg := params.BeaconConfig()
	withdrawable := epoch + cfg.UnregisteredValidatorWithdrawabilityDelay
	for i, v := range pre.Validators {
		if !legacy[i] || v.Slashed || v.WithdrawableEpoch < epoch {
			continue
		}
		post := validators[i]
		if v.ExitEpoch == cfg.FarFutureEpoch {
			post.WithdrawableEpoch = withdrawable
		} else {
			post.WithdrawableEpoch = max(v.WithdrawableEpoch, withdrawable)
		}
		post.ExitEpoch = min(v.ExitEpoch, epoch)
	}
}

// Spec: process_effective_balance_updates at Izar
func updateUpgradedEffectiveBalances(validators []*ethpb.ValidatorPQ, balances []uint64) {
	cfg := params.BeaconConfig()
	hysteresis := cfg.EffectiveBalanceIncrement / cfg.HysteresisQuotient
	downward := hysteresis * cfg.HysteresisDownwardMultiplier
	upward := hysteresis * cfg.HysteresisUpwardMultiplier
	for i, v := range validators {
		balance := balances[i]
		if balance+downward < v.EffectiveBalance || v.EffectiveBalance+upward < balance {
			v.EffectiveBalance = min(balance-balance%cfg.EffectiveBalanceIncrement, v.MaxEffectiveBalance)
		}
	}
}

// Spec: upgrade_builders_to_izar
func upgradedBuilders(pre *ethpb.BeaconStateHeze, registered map[[fieldparams.BLSPubkeyLength]byte][]byte, epoch primitives.Epoch) []*ethpb.BuilderPQ {
	builders := make([]*ethpb.BuilderPQ, len(pre.Builders))
	for i, b := range pre.Builders {
		post := &ethpb.BuilderPQ{
			Version:           b.Version,
			ExecutionAddress:  b.ExecutionAddress,
			Balance:           b.Balance,
			DepositEpoch:      b.DepositEpoch,
			WithdrawableEpoch: b.WithdrawableEpoch,
		}
		if key, ok := registered[bytesutil.ToBytes48(b.Pubkey)]; ok {
			post.Pubkey = key
		} else {
			post.Pubkey = b.Pubkey[:fieldparams.XMSSPubkeyLength]
			post.WithdrawableEpoch = min(b.WithdrawableEpoch, epoch)
		}
		builders[i] = post
	}
	return builders
}

// Spec: process_legacy_deposits
func legacyDepositRefunds(preState state.ReadOnlyBeaconState, pre *ethpb.BeaconStateHeze) []*ethpb.BuilderPendingWithdrawal {
	cfg := params.BeaconConfig()
	var refunds []*ethpb.BuilderPendingWithdrawal
	for _, d := range pre.PendingDeposits {
		credentials := d.WithdrawalCredentials
		if idx, ok := preState.ValidatorIndexByPubkey(bytesutil.ToBytes48(d.PublicKey)); ok {
			owner := pre.Validators[idx].WithdrawalCredentials
			if owner[0] == cfg.ETH1AddressWithdrawalPrefixByte || owner[0] == cfg.CompoundingWithdrawalPrefixByte {
				credentials = owner
			}
		}
		// Spec: queue_legacy_deposit_refund
		switch credentials[0] {
		case cfg.ETH1AddressWithdrawalPrefixByte, cfg.CompoundingWithdrawalPrefixByte, cfg.BuilderWithdrawalPrefixByte:
			refunds = append(refunds, &ethpb.BuilderPendingWithdrawal{
				BuilderIndex: primitives.BuilderIndexDepositRefund,
				FeeRecipient: bytes.Clone(credentials[12:]),
				Amount:       primitives.Gwei(d.Amount),
			})
		}
	}
	return refunds
}

func isRegisteredBuilderPayment(pre *ethpb.BeaconStateHeze, registered map[[fieldparams.BLSPubkeyLength]byte][]byte, payment *ethpb.BuilderPendingPayment) bool {
	_, ok := registered[bytesutil.ToBytes48(pre.Builders[payment.Withdrawal.BuilderIndex].Pubkey)]
	return ok
}

// Spec: compute_builder_pending_withdrawals
func upgradedBuilderPendingWithdrawals(pre *ethpb.BeaconStateHeze, registered map[[fieldparams.BLSPubkeyLength]byte][]byte, quorum primitives.Gwei) []*ethpb.BuilderPendingWithdrawal {
	withdrawals := slices.Clone(pre.BuilderPendingWithdrawals)
	for _, payment := range pre.BuilderPendingPayments {
		if payment.Withdrawal.Amount == 0 {
			continue
		}
		if !isRegisteredBuilderPayment(pre, registered, payment) && payment.Weight >= quorum {
			withdrawals = append(withdrawals, payment.Withdrawal)
		}
	}
	return withdrawals
}

// Spec: compute_builder_pending_payments
func upgradedBuilderPendingPayments(pre *ethpb.BeaconStateHeze, registered map[[fieldparams.BLSPubkeyLength]byte][]byte) []*ethpb.BuilderPendingPayment {
	payments := make([]*ethpb.BuilderPendingPayment, len(pre.BuilderPendingPayments))
	for i, payment := range pre.BuilderPendingPayments {
		if payment.Withdrawal.Amount == 0 || isRegisteredBuilderPayment(pre, registered, payment) {
			payments[i] = payment
			continue
		}
		payments[i] = &ethpb.BuilderPendingPayment{
			Withdrawal: &ethpb.BuilderPendingWithdrawal{FeeRecipient: make([]byte, fieldparams.FeeRecipientLength)},
		}
	}
	return payments
}
