package state_native

import (
	"fmt"
	"slices"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/state/state-native/types"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/encoding/ssz"
	"github.com/OffchainLabs/prysm/v7/runtime/version"
)

var (
	phase0Fields = []types.FieldIndex{
		types.GenesisTime,
		types.GenesisValidatorsRoot,
		types.Slot,
		types.Fork,
		types.LatestBlockHeader,
		types.BlockRoots,
		types.StateRoots,
		types.HistoricalRoots,
		types.Eth1Data,
		types.Eth1DataVotes,
		types.Eth1DepositIndex,
		types.Validators,
		types.Balances,
		types.RandaoMixes,
		types.Slashings,
		types.PreviousEpochAttestations,
		types.CurrentEpochAttestations,
		types.JustificationBits,
		types.PreviousJustifiedCheckpoint,
		types.CurrentJustifiedCheckpoint,
		types.FinalizedCheckpoint,
	}

	altairFields = []types.FieldIndex{
		types.GenesisTime,
		types.GenesisValidatorsRoot,
		types.Slot,
		types.Fork,
		types.LatestBlockHeader,
		types.BlockRoots,
		types.StateRoots,
		types.HistoricalRoots,
		types.Eth1Data,
		types.Eth1DataVotes,
		types.Eth1DepositIndex,
		types.Validators,
		types.Balances,
		types.RandaoMixes,
		types.Slashings,
		types.PreviousEpochParticipationBits,
		types.CurrentEpochParticipationBits,
		types.JustificationBits,
		types.PreviousJustifiedCheckpoint,
		types.CurrentJustifiedCheckpoint,
		types.FinalizedCheckpoint,
		types.InactivityScores,
		types.CurrentSyncCommittee,
		types.NextSyncCommittee,
	}

	bellatrixFields = append(altairFields, types.LatestExecutionPayloadHeader)

	withdrawalAndHistoricalSummaryFields = []types.FieldIndex{
		types.NextWithdrawalIndex,
		types.NextWithdrawalValidatorIndex,
		types.HistoricalSummaries,
	}

	capellaFields = slices.Concat(
		altairFields,
		[]types.FieldIndex{types.LatestExecutionPayloadHeaderCapella},
		withdrawalAndHistoricalSummaryFields,
	)

	denebFields = slices.Concat(
		altairFields,
		[]types.FieldIndex{types.LatestExecutionPayloadHeaderDeneb},
		withdrawalAndHistoricalSummaryFields,
	)

	electraAdditionalFields = []types.FieldIndex{
		types.DepositRequestsStartIndex,
		types.DepositBalanceToConsume,
		types.ExitBalanceToConsume,
		types.EarliestExitEpoch,
		types.ConsolidationBalanceToConsume,
		types.EarliestConsolidationEpoch,
		types.PendingDeposits,
		types.PendingPartialWithdrawals,
		types.PendingConsolidations,
	}

	electraFields = slices.Concat(
		denebFields,
		electraAdditionalFields,
	)

	fuluFields = append(
		electraFields,
		types.ProposerLookahead,
	)

	gloasAdditionalFields = []types.FieldIndex{
		types.Builders,
		types.NextWithdrawalBuilderIndex,
		types.ExecutionPayloadAvailability,
		types.BuilderPendingPayments,
		types.BuilderPendingWithdrawals,
		types.LatestExecutionPayloadBid,
		types.PayloadExpectedWithdrawals,
		types.PTCWindow,
	}

	decoupledAdditionalFields = []types.FieldIndex{
		types.Height,
		types.Entry,
		types.TargetParticipation,
		types.Progress,
		types.JustifiedHeight,
		types.Justified,
		types.FinalizedHeight,
		types.Finalized,
		types.PendingFinality,
	}

	gloasProgressiveSchema *ProgressiveStateSchema
	gloasFields            []types.FieldIndex

	pqProgressiveSchema *ProgressiveStateSchema
	pqFields            []types.FieldIndex

	hezeProgressiveSchema *ProgressiveStateSchema
	hezeFields            []types.FieldIndex

	decoupledProgressiveSchema *ProgressiveStateSchema
	decoupledFields            []types.FieldIndex
)

func init() {
	var err error
	gloasProgressiveSchema, err = newProgressiveStateFieldsSchema(
		slices.Concat(
			altairFields,
			[]types.FieldIndex{types.LatestBlockHash},
			withdrawalAndHistoricalSummaryFields,
			electraAdditionalFields,
			[]types.FieldIndex{types.ProposerLookahead},
			gloasAdditionalFields,
		),
		nil,
		params.BeaconConfig().BeaconStateGloasFieldCount,
	)
	if err != nil {
		panic(err)
	}
	gloasFields = gloasProgressiveSchema.fields

	// Replace the LatestExecutionPayloadBid field with LatestExecutionPayloadBidHeze for Heze.
	pqAllFields := slices.Concat(gloasFields, []types.FieldIndex{
		types.ValidatorPQRegistrations,
		types.BuilderPQRegistrations,
		types.ValidatorPreregistrations,
		types.BuilderPreregistrations,
		types.AggregationCommitteeWindow,
	})
	pqInactiveFields := []types.FieldIndex{
		types.CurrentSyncCommittee,
		types.NextSyncCommittee,
		types.ValidatorPQRegistrations,
		types.BuilderPQRegistrations,
	}
	pqProgressiveSchema, err = newProgressiveStateFieldsSchema(
		pqAllFields,
		pqInactiveFields,
		params.BeaconConfig().BeaconStatePQFieldCount,
	)
	if err != nil {
		panic(err)
	}
	pqFields = pqProgressiveSchema.fields

	hezeAllFields := slices.Clone(gloasFields)
	hezeAllFields[slices.Index(hezeAllFields, types.LatestExecutionPayloadBid)] = types.LatestExecutionPayloadBidHeze
	hezeProgressiveSchema, err = newProgressiveStateFieldsSchema(
		hezeAllFields,
		nil,
		params.BeaconConfig().BeaconStateHezeFieldCount,
	)
	if err != nil {
		panic(err)
	}
	hezeFields = hezeProgressiveSchema.fields

	decoupledProgressiveSchema, err = newProgressiveStateFieldsSchema(
		slices.Concat(pqAllFields, decoupledAdditionalFields),
		pqInactiveFields,
		params.BeaconConfig().BeaconStateDecoupledFieldCount,
	)
	if err != nil {
		panic(err)
	}
	decoupledFields = decoupledProgressiveSchema.fields
}

func ProgressiveStateSchemaForVersion(v int) (*ProgressiveStateSchema, bool) {
	switch v {
	case version.Gloas:
		return gloasProgressiveSchema, true
	case version.PQ:
		return pqProgressiveSchema, true
	case version.Heze:
		return hezeProgressiveSchema, true
	case version.Decoupled:
		return decoupledProgressiveSchema, true
	default:
		return nil, false
	}
}

type ProgressiveStateSchema struct {
	// activeFields uses stable, append-only field positions and retains false
	// entries for fields removed in later forks.
	activeFields []bool
	// fields and fieldIndex describe the dense, active field roots used by the
	// progressive Merkle tree for this fork.
	fields     []types.FieldIndex
	fieldIndex map[types.FieldIndex]int
	position   map[types.FieldIndex]int
}

func newProgressiveStateFieldsSchema(allFields []types.FieldIndex, inactiveFields []types.FieldIndex, forkFieldCount int) (*ProgressiveStateSchema, error) {
	if len(allFields) == 0 {
		return nil, fmt.Errorf("progressive state schema requires at least one field")
	}
	if len(allFields) > ssz.MaxProgressiveActiveFields {
		return nil, fmt.Errorf("progressive state schema has %d fields, maximum is %d", len(allFields), ssz.MaxProgressiveActiveFields)
	}

	knownFields := make(map[types.FieldIndex]struct{}, len(allFields))
	for _, field := range allFields {
		if _, exists := knownFields[field]; exists {
			return nil, fmt.Errorf("progressive state schema contains duplicate field %s", field.String())
		}
		knownFields[field] = struct{}{}
	}

	inactive := make(map[types.FieldIndex]struct{}, len(inactiveFields))
	for _, field := range inactiveFields {
		if _, exists := knownFields[field]; !exists {
			return nil, fmt.Errorf("inactive field %s is not present in progressive state schema", field.String())
		}
		if _, exists := inactive[field]; exists {
			return nil, fmt.Errorf("progressive state schema contains duplicate inactive field %s", field.String())
		}
		inactive[field] = struct{}{}
	}

	fields := make([]types.FieldIndex, 0, len(allFields)-len(inactiveFields))
	fieldIndex := make(map[types.FieldIndex]int, len(allFields)-len(inactiveFields))
	activeFields := make([]bool, 0, len(allFields))
	position := make(map[types.FieldIndex]int, len(allFields))

	for _, field := range allFields {
		if _, isInactive := inactive[field]; isInactive {
			activeFields = append(activeFields, false)
			continue
		}
		fields = append(fields, field)
		fieldIndex[field] = len(fields) - 1
		position[field] = len(activeFields)
		activeFields = append(activeFields, true)
	}

	if !activeFields[len(activeFields)-1] {
		return nil, fmt.Errorf("progressive state schema active fields must not end with an inactive field")
	}
	if len(fields) != forkFieldCount {
		return nil, fmt.Errorf("fields count does not match expected count: got %d, expected %d", len(fields), forkFieldCount)
	}

	schema := &ProgressiveStateSchema{
		activeFields: activeFields,
		fields:       fields,
		fieldIndex:   fieldIndex,
		position:     position,
	}

	return schema, nil
}

func (s *ProgressiveStateSchema) GetFieldIndex(field types.FieldIndex) (int, bool) {
	index, ok := s.fieldIndex[field]
	return index, ok
}

func (s *ProgressiveStateSchema) Position(field types.FieldIndex) (int, bool) {
	position, ok := s.position[field]
	return position, ok
}

func (s *ProgressiveStateSchema) ActiveFields() []bool {
	return s.activeFields
}

func (s *ProgressiveStateSchema) Fields() []types.FieldIndex {
	return s.fields
}
