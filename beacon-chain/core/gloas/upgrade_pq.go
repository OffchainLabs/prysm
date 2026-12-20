package gloas

import (
	"cmp"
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

// Spec: upgrade_to_izar then upgrade_to_pq, the devnet runs both as the one Izar fork so no state in between is built
func UpgradeToPQ(ctx context.Context, beaconState state.BeaconState) (state.BeaconState, error) {
	pre, err := state_native.ContainerFrom[*ethpb.BeaconStateHeze](beaconState.ToContainer())
	if err != nil {
		return nil, errors.Wrap(err, "could not convert state to Heze protobuf")
	}
	cfg := params.BeaconConfig()
	epoch := slots.ToEpoch(pre.Slot)

	if err := removeUnfinalizedPQRegistrations(pre); err != nil {
		return nil, err
	}
	legacyKeys := make([]xmssPubkey, len(pre.Validators))
	for i, v := range pre.Validators {
		legacyKeys[i] = helpers.LegacyXMSSPubkey(v.PublicKey)
	}
	registered := validatorPQRegistrations(pre, legacyKeys)
	thresholds := processValidatorPQRegistrations(pre, registered, epoch)
	validators := upgradedValidators(pre, registered, thresholds, legacyKeys, epoch)
	registeredBuilders := builderPQRegistrations(pre)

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
		DepositBalanceToConsume:       pre.DepositBalanceToConsume,
		ExitBalanceToConsume:          pre.ExitBalanceToConsume,
		EarliestExitEpoch:             pre.EarliestExitEpoch,
		ConsolidationBalanceToConsume: pre.ConsolidationBalanceToConsume,
		EarliestConsolidationEpoch:    pre.EarliestConsolidationEpoch,
		PendingDeposits:               upgradedPendingDeposits(beaconState, pre, validators),
		PendingPartialWithdrawals:     pre.PendingPartialWithdrawals,
		PendingConsolidations:         pre.PendingConsolidations,
		ProposerLookahead:             pre.ProposerLookahead,
		Builders:                      upgradedBuilders(pre, registeredBuilders, epoch),
		NextWithdrawalBuilderIndex:    pre.NextWithdrawalBuilderIndex,
		ExecutionPayloadAvailability:  pre.ExecutionPayloadAvailability,
		BuilderPendingPayments:        upgradedBuilderPendingPayments(pre, registeredBuilders),
		BuilderPendingWithdrawals:     upgradedBuilderPendingWithdrawals(pre, registeredBuilders, epoch),
		LatestExecutionPayloadBid:     pre.LatestExecutionPayloadBid,
		PayloadExpectedWithdrawals:    pre.PayloadExpectedWithdrawals,
		PtcWindow:                     ethpb.PTCWindowToPQ(window),
		AttestingSets:                 []*ethpb.AttestingSet{{}, {}, {}},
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

// Spec: remove_unfinalized_pq_registrations
func removeUnfinalizedPQRegistrations(pre *ethpb.BeaconStateHeze) error {
	finalizedSlot, err := slots.EpochStart(pre.FinalizedCheckpoint.Epoch)
	if err != nil {
		return err
	}
	pre.ValidatorPqRegistrations = slices.DeleteFunc(pre.ValidatorPqRegistrations, func(r *ethpb.ValidatorPQRegistration) bool {
		return r.Slot > finalizedSlot
	})
	pre.BuilderPqRegistrations = slices.DeleteFunc(pre.BuilderPqRegistrations, func(r *ethpb.BuilderPQRegistration) bool {
		return r.Slot > finalizedSlot
	})
	return nil
}

// Spec: get_validator_pq_registrations, keyed by validator index as every caller in the spec does
func validatorPQRegistrations(pre *ethpb.BeaconStateHeze, legacyKeys []xmssPubkey) map[primitives.ValidatorIndex]*ethpb.ValidatorPQRegistration {
	legacy := make(map[xmssPubkey]struct{}, len(legacyKeys))
	for _, key := range legacyKeys {
		legacy[key] = struct{}{}
	}
	registered := make(map[primitives.ValidatorIndex]*ethpb.ValidatorPQRegistration)
	for _, r := range pre.ValidatorPqRegistrations {
		if r.TargetIndex != r.ValidatorIndex {
			continue
		}
		if _, ok := legacy[xmssPubkey(r.PqData[:fieldparams.XMSSPubkeyLength])]; ok {
			continue
		}
		registered[r.ValidatorIndex] = r
	}
	return registered
}

// Spec: get_builder_pq_registrations, keyed by BLS pubkey as every caller in the spec does
func builderPQRegistrations(pre *ethpb.BeaconStateHeze) map[[fieldparams.BLSPubkeyLength]byte][]byte {
	legacy := make(map[xmssPubkey]struct{}, len(pre.Builders))
	for _, b := range pre.Builders {
		legacy[helpers.LegacyXMSSPubkey(b.Pubkey)] = struct{}{}
	}
	registered := make(map[[fieldparams.BLSPubkeyLength]byte][]byte)
	for _, r := range pre.BuilderPqRegistrations {
		if _, ok := legacy[xmssPubkey(r.PqData)]; ok {
			continue
		}
		registered[bytesutil.ToBytes48(r.BuilderPubkey)] = r.PqData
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

// Spec: get_consolidation_targets
func consolidationTargets(pre *ethpb.BeaconStateHeze, registered map[primitives.ValidatorIndex]*ethpb.ValidatorPQRegistration, epoch primitives.Epoch) [][2]primitives.ValidatorIndex {
	registrations := slices.Clone(pre.ValidatorPqRegistrations)
	slices.SortStableFunc(registrations, func(a, b *ethpb.ValidatorPQRegistration) int {
		return cmp.Or(cmp.Compare(a.Slot, b.Slot), cmp.Compare(a.ValidatorIndex, b.ValidatorIndex))
	})
	var consolidations [][2]primitives.ValidatorIndex
	for _, r := range registrations {
		if r.TargetIndex == r.ValidatorIndex {
			continue
		}
		if _, ok := registered[r.TargetIndex]; !ok {
			continue
		}
		if pre.Validators[r.ValidatorIndex].ActivationEpoch > epoch {
			continue
		}
		consolidations = append(consolidations, [2]primitives.ValidatorIndex{r.ValidatorIndex, r.TargetIndex})
	}
	for _, pc := range pre.PendingConsolidations {
		if pre.Validators[pc.SourceIndex].Slashed {
			continue
		}
		if _, ok := registered[pc.TargetIndex]; !ok {
			continue
		}
		consolidations = append(consolidations, [2]primitives.ValidatorIndex{pc.SourceIndex, pc.TargetIndex})
	}
	return consolidations
}

// Spec: process_validator_pq_registrations
func processValidatorPQRegistrations(pre *ethpb.BeaconStateHeze, registered map[primitives.ValidatorIndex]*ethpb.ValidatorPQRegistration, epoch primitives.Epoch) map[primitives.ValidatorIndex]uint64 {
	increment := params.BeaconConfig().EffectiveBalanceIncrement
	thresholds := make(map[primitives.ValidatorIndex]uint64, len(registered))
	for idx, r := range registered {
		thresholds[idx] = upgradeSweepThreshold(pre.Validators[idx], r)
	}

	sources := make(map[primitives.ValidatorIndex]struct{})
	targets := make(map[primitives.ValidatorIndex]struct{})
	for _, c := range consolidationTargets(pre, registered, epoch) {
		source, target := c[0], c[1]
		sources[source] = struct{}{}
		if pre.Balances[target] >= thresholds[target] {
			continue
		}
		amount := min(pre.Balances[source], thresholds[target]-pre.Balances[target])
		// Spec: apply_upgrade_consolidation
		pre.Balances[target] += amount
		pre.Balances[source] -= amount
		floored := pre.Balances[source] - pre.Balances[source]%increment
		pre.Validators[source].EffectiveBalance = min(pre.Validators[source].EffectiveBalance, floored)
		targets[target] = struct{}{}
	}

	pre.PendingConsolidations = slices.DeleteFunc(pre.PendingConsolidations, func(pc *ethpb.PendingConsolidation) bool {
		_, ok := sources[pc.SourceIndex]
		return ok
	})
	for target := range targets {
		pre.Validators[target].EffectiveBalance = pre.Balances[target] - pre.Balances[target]%increment
	}
	return thresholds
}

// Spec: compute_validators
func upgradedValidators(
	pre *ethpb.BeaconStateHeze,
	registered map[primitives.ValidatorIndex]*ethpb.ValidatorPQRegistration,
	thresholds map[primitives.ValidatorIndex]uint64,
	legacyKeys []xmssPubkey,
	epoch primitives.Epoch,
) []*ethpb.ValidatorPQ {
	cfg := params.BeaconConfig()
	validators := make([]*ethpb.ValidatorPQ, len(pre.Validators))
	for i, v := range pre.Validators {
		idx := primitives.ValidatorIndex(i)
		post := &ethpb.ValidatorPQ{
			Version:                    []byte{0},
			ExecutionAddress:           make([]byte, fieldparams.FeeRecipientLength),
			EffectiveBalance:           v.EffectiveBalance,
			Slashed:                    v.Slashed,
			ActivationEligibilityEpoch: v.ActivationEligibilityEpoch,
			ActivationEpoch:            v.ActivationEpoch,
			ExitEpoch:                  v.ExitEpoch,
			WithdrawableEpoch:          v.WithdrawableEpoch,
		}
		if r, ok := registered[idx]; ok {
			post.PublicKey = r.PqData[:fieldparams.XMSSPubkeyLength]
			post.VrfRoot = r.PqData[fieldparams.XMSSPubkeyLength:]
			post.MaxEffectiveBalance = thresholds[idx]
		} else {
			vrfRoot := helpers.LegacyVRFRoot(v.PublicKey)
			post.PublicKey = legacyKeys[i][:]
			post.VrfRoot = vrfRoot[:]
			post.MaxEffectiveBalance = hezeMaxEffectiveBalance(v)
			post.ExitEpoch = min(v.ExitEpoch, epoch)
			if !v.Slashed {
				post.WithdrawableEpoch = min(v.WithdrawableEpoch, epoch+cfg.UnregisteredValidatorWithdrawabilityDelay)
			}
		}
		prefix := v.WithdrawalCredentials[0]
		if prefix == cfg.ETH1AddressWithdrawalPrefixByte || prefix == cfg.CompoundingWithdrawalPrefixByte {
			post.ExecutionAddress = v.WithdrawalCredentials[12:]
		}
		validators[i] = post
	}
	return validators
}

// Spec: compute_builders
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
			key := helpers.LegacyXMSSPubkey(b.Pubkey)
			post.Pubkey = key[:]
			post.WithdrawableEpoch = min(b.WithdrawableEpoch, epoch)
		}
		builders[i] = post
	}
	return builders
}

// Spec: compute_pending_deposits
func upgradedPendingDeposits(preState state.ReadOnlyBeaconState, pre *ethpb.BeaconStateHeze, validators []*ethpb.ValidatorPQ) []*ethpb.PendingDeposit {
	deposits := make([]*ethpb.PendingDeposit, 0, len(pre.PendingDeposits))
	for _, d := range pre.PendingDeposits {
		if idx, ok := preState.ValidatorIndexByPubkey(bytesutil.ToBytes48(d.PublicKey)); ok {
			key := stateutil.PadXMSSPubkey(validators[idx].PublicKey)
			deposits = append(deposits, &ethpb.PendingDeposit{
				PublicKey:             key[:],
				WithdrawalCredentials: d.WithdrawalCredentials,
				Amount:                d.Amount,
				Signature:             d.Signature,
				Slot:                  d.Slot,
			})
		} else if helpers.IsLegacyPubkey(d.PublicKey) {
			deposits = append(deposits, d)
		}
	}
	return deposits
}

func isRegisteredBuilderPayment(pre *ethpb.BeaconStateHeze, registered map[[fieldparams.BLSPubkeyLength]byte][]byte, payment *ethpb.BuilderPendingPayment) bool {
	_, ok := registered[bytesutil.ToBytes48(pre.Builders[payment.Withdrawal.BuilderIndex].Pubkey)]
	return ok
}

// Spec: compute_builder_pending_withdrawals
func upgradedBuilderPendingWithdrawals(pre *ethpb.BeaconStateHeze, registered map[[fieldparams.BLSPubkeyLength]byte][]byte, epoch primitives.Epoch) []*ethpb.BuilderPendingWithdrawal {
	cfg := params.BeaconConfig()
	// The consolidations above changed effective balances, so the cached total of the Heze state is stale.
	var total uint64
	for _, v := range pre.Validators {
		if v.ActivationEpoch <= epoch && epoch < v.ExitEpoch {
			total += v.EffectiveBalance
		}
	}
	total = max(total, cfg.EffectiveBalanceIncrement)
	quorum := total / uint64(cfg.SlotsPerEpoch) * cfg.BuilderPaymentThresholdNumerator / cfg.BuilderPaymentThresholdDenominator

	withdrawals := slices.Clone(pre.BuilderPendingWithdrawals)
	for _, payment := range pre.BuilderPendingPayments {
		if payment.Withdrawal.Amount == 0 {
			continue
		}
		if !isRegisteredBuilderPayment(pre, registered, payment) && uint64(payment.Weight) >= quorum {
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
