package state_native

import (
	"encoding/json"
	"sync"

	"github.com/OffchainLabs/go-bitfield"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state/fieldtrie"
	customtypes "github.com/OffchainLabs/prysm/v7/beacon-chain/state/state-native/custom-types"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state/state-native/types"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state/stateutil"
	fieldparams "github.com/OffchainLabs/prysm/v7/config/fieldparams"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	enginev1 "github.com/OffchainLabs/prysm/v7/proto/engine/v1"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
)

// BeaconState defines a struct containing utilities for the Ethereum Beacon Chain state, defining
// getters and setters for its respective values and helpful functions such as HashTreeRoot().
//
// Note: genesisTime is time.Time.Unix(). i.e. the number of seconds elapsed since January 1, 1970 UTC.
// This is preferred over time.Time in the state to avoid unnecessary conversions and precision issues
// that may break spec compliance. Other areas of Prysm should use time.Time, except when complying
// with spec.
type BeaconState struct {
	version                             int
	genesisTime                         uint64
	genesisValidatorsRoot               [32]byte
	slot                                primitives.Slot
	fork                                *ethpb.Fork
	latestBlockHeader                   *ethpb.BeaconBlockHeader
	blockRootsMultiValue                *MultiValueBlockRoots
	stateRootsMultiValue                *MultiValueStateRoots
	historicalRoots                     customtypes.HistoricalRoots
	eth1Data                            *ethpb.Eth1Data
	eth1DataVotes                       []*ethpb.Eth1Data
	eth1DepositIndex                    uint64
	validatorsMultiValue                *MultiValueValidators
	balancesMultiValue                  *MultiValueBalances
	randaoMixesMultiValue               *MultiValueRandaoMixes
	slashings                           []uint64
	previousEpochAttestations           []*ethpb.PendingAttestation
	currentEpochAttestations            []*ethpb.PendingAttestation
	previousEpochParticipation          []byte
	currentEpochParticipation           []byte
	justificationBits                   bitfield.Bitvector4
	previousJustifiedCheckpoint         *ethpb.Checkpoint
	currentJustifiedCheckpoint          *ethpb.Checkpoint
	finalizedCheckpoint                 *ethpb.Checkpoint
	inactivityScoresMultiValue          *MultiValueInactivityScores
	currentSyncCommittee                *ethpb.SyncCommittee
	nextSyncCommittee                   *ethpb.SyncCommittee
	latestExecutionPayloadHeader        *enginev1.ExecutionPayloadHeader
	latestExecutionPayloadHeaderCapella *enginev1.ExecutionPayloadHeaderCapella
	latestExecutionPayloadHeaderDeneb   *enginev1.ExecutionPayloadHeaderDeneb

	// Capella fields
	nextWithdrawalIndex          uint64
	nextWithdrawalValidatorIndex primitives.ValidatorIndex
	historicalSummaries          []*ethpb.HistoricalSummary

	// Electra fields
	depositRequestsStartIndex     uint64
	depositBalanceToConsume       primitives.Gwei
	exitBalanceToConsume          primitives.Gwei
	earliestExitEpoch             primitives.Epoch
	consolidationBalanceToConsume primitives.Gwei
	earliestConsolidationEpoch    primitives.Epoch
	pendingDeposits               []*ethpb.PendingDeposit           // pending_deposits: List[PendingDeposit, PENDING_DEPOSITS_LIMIT]
	pendingPartialWithdrawals     []*ethpb.PendingPartialWithdrawal // pending_partial_withdrawals: List[PartialWithdrawal, PENDING_PARTIAL_WITHDRAWALS_LIMIT]
	pendingConsolidations         []*ethpb.PendingConsolidation     // pending_consolidations: List[PendingConsolidation, PENDING_CONSOLIDATIONS_LIMIT]
	proposerLookahead             []primitives.ValidatorIndex       // proposer_look_ahead: List[uint64, (MIN_LOOKAHEAD + 1)*SLOTS_PER_EPOCH]

	// Gloas fields
	latestExecutionPayloadBid     *ethpb.ExecutionPayloadBid
	latestExecutionPayloadBidHeze *ethpb.ExecutionPayloadBidHeze
	builders                      []*ethpb.Builder
	builderIdxMap                 map[[fieldparams.BLSPubkeyLength]byte]primitives.BuilderIndex
	nextWithdrawalBuilderIndex    primitives.BuilderIndex
	executionPayloadAvailability  []byte
	builderPendingPayments        []*ethpb.BuilderPendingPayment
	builderPendingWithdrawals     []*ethpb.BuilderPendingWithdrawal
	latestBlockHash               []byte
	payloadExpectedWithdrawals    []*enginev1.Withdrawal
	ptcWindow                     []*ethpb.PTCs
	validatorPreregistrations     []*ethpb.ValidatorPreregistration
	builderPreregistrations       []*ethpb.BuilderPreregistration
	aggregationCommitteeWindow    []*ethpb.AggregationCommittees

	// Decoupled fields
	height              primitives.Height
	entry               *ethpb.CheckpointDecoupled
	targetParticipation bitfield.Bitlist
	progress            bitfield.Bitlist
	justifiedHeight     primitives.Height
	justified           *ethpb.CheckpointDecoupled
	finalizedHeight     primitives.Height
	finalized           *ethpb.CheckpointDecoupled
	pendingFinality     []*ethpb.PendingFinality

	id                    uint64
	lock                  sync.RWMutex
	dirtyFields           map[types.FieldIndex]bool
	dirtyIndices          map[types.FieldIndex][]uint64
	stateFieldLeaves      map[types.FieldIndex]*fieldtrie.FieldTrie
	rebuildTrie           map[types.FieldIndex]bool
	valMapHandler         *stateutil.ValidatorMapHandler
	merkleLayers          [][][]byte
	progressiveMerkleTree *stateutil.ProgressiveTree
	sharedFieldReferences map[types.FieldIndex]*stateutil.Reference
}

type beaconStateMarshalable struct {
	Version                             int                                     `json:"version" yaml:"version"`
	GenesisTime                         uint64                                  `json:"genesis_time" yaml:"genesis_time"`
	GenesisValidatorsRoot               [32]byte                                `json:"genesis_validators_root" yaml:"genesis_validators_root"`
	Slot                                primitives.Slot                         `json:"slot" yaml:"slot"`
	Fork                                *ethpb.Fork                             `json:"fork" yaml:"fork"`
	LatestBlockHeader                   *ethpb.BeaconBlockHeader                `json:"latest_block_header" yaml:"latest_block_header"`
	BlockRoots                          customtypes.BlockRoots                  `json:"block_roots" yaml:"block_roots"`
	StateRoots                          customtypes.StateRoots                  `json:"state_roots" yaml:"state_roots"`
	HistoricalRoots                     customtypes.HistoricalRoots             `json:"historical_roots" yaml:"historical_roots"`
	Eth1Data                            *ethpb.Eth1Data                         `json:"eth_1_data" yaml:"eth_1_data"`
	Eth1DataVotes                       []*ethpb.Eth1Data                       `json:"eth_1_data_votes" yaml:"eth_1_data_votes"`
	Eth1DepositIndex                    uint64                                  `json:"eth_1_deposit_index" yaml:"eth_1_deposit_index"`
	Validators                          []*ethpb.Validator                      `json:"validators" yaml:"validators"`
	Balances                            []uint64                                `json:"balances" yaml:"balances"`
	RandaoMixes                         customtypes.RandaoMixes                 `json:"randao_mixes" yaml:"randao_mixes"`
	Slashings                           []uint64                                `json:"slashings" yaml:"slashings"`
	PreviousEpochAttestations           []*ethpb.PendingAttestation             `json:"previous_epoch_attestations" yaml:"previous_epoch_attestations"`
	CurrentEpochAttestations            []*ethpb.PendingAttestation             `json:"current_epoch_attestations" yaml:"current_epoch_attestations"`
	PreviousEpochParticipation          []byte                                  `json:"previous_epoch_participation" yaml:"previous_epoch_participation"`
	CurrentEpochParticipation           []byte                                  `json:"current_epoch_participation" yaml:"current_epoch_participation"`
	JustificationBits                   bitfield.Bitvector4                     `json:"justification_bits" yaml:"justification_bits"`
	PreviousJustifiedCheckpoint         *ethpb.Checkpoint                       `json:"previous_justified_checkpoint" yaml:"previous_justified_checkpoint"`
	CurrentJustifiedCheckpoint          *ethpb.Checkpoint                       `json:"current_justified_checkpoint" yaml:"current_justified_checkpoint"`
	FinalizedCheckpoint                 *ethpb.Checkpoint                       `json:"finalized_checkpoint" yaml:"finalized_checkpoint"`
	InactivityScores                    []uint64                                `json:"inactivity_scores" yaml:"inactivity_scores"`
	CurrentSyncCommittee                *ethpb.SyncCommittee                    `json:"current_sync_committee" yaml:"current_sync_committee"`
	NextSyncCommittee                   *ethpb.SyncCommittee                    `json:"next_sync_committee" yaml:"next_sync_committee"`
	LatestExecutionPayloadHeader        *enginev1.ExecutionPayloadHeader        `json:"latest_execution_payload_header" yaml:"latest_execution_payload_header"`
	LatestExecutionPayloadHeaderCapella *enginev1.ExecutionPayloadHeaderCapella `json:"latest_execution_payload_header_capella" yaml:"latest_execution_payload_header_capella"`
	LatestExecutionPayloadHeaderDeneb   *enginev1.ExecutionPayloadHeaderDeneb   `json:"latest_execution_payload_header_deneb" yaml:"latest_execution_payload_header_deneb"`
	NextWithdrawalIndex                 uint64                                  `json:"next_withdrawal_index" yaml:"next_withdrawal_index"`
	NextWithdrawalValidatorIndex        primitives.ValidatorIndex               `json:"next_withdrawal_validator_index" yaml:"next_withdrawal_validator_index"`
	HistoricalSummaries                 []*ethpb.HistoricalSummary              `json:"historical_summaries" yaml:"historical_summaries"`
	DepositRequestsStartIndex           uint64                                  `json:"deposit_requests_start_index" yaml:"deposit_requests_start_index"`
	DepositBalanceToConsume             primitives.Gwei                         `json:"deposit_balance_to_consume" yaml:"deposit_balance_to_consume"`
	ExitBalanceToConsume                primitives.Gwei                         `json:"exit_balance_to_consume" yaml:"exit_balance_to_consume"`
	EarliestExitEpoch                   primitives.Epoch                        `json:"earliest_exit_epoch" yaml:"earliest_exit_epoch"`
	ConsolidationBalanceToConsume       primitives.Gwei                         `json:"consolidation_balance_to_consume" yaml:"consolidation_balance_to_consume"`
	EarliestConsolidationEpoch          primitives.Epoch                        `json:"earliest_consolidation_epoch" yaml:"earliest_consolidation_epoch"`
	PendingDeposits                     []*ethpb.PendingDeposit                 `json:"pending_deposits" yaml:"pending_deposits"`
	PendingPartialWithdrawals           []*ethpb.PendingPartialWithdrawal       `json:"pending_partial_withdrawals" yaml:"pending_partial_withdrawals"`
	PendingConsolidations               []*ethpb.PendingConsolidation           `json:"pending_consolidations" yaml:"pending_consolidations"`
	ProposerLookahead                   []primitives.ValidatorIndex             `json:"proposer_look_ahead" yaml:"proposer_look_ahead"`
	LatestExecutionPayloadBid           *ethpb.ExecutionPayloadBid              `json:"latest_execution_payload_bid" yaml:"latest_execution_payload_bid"`
	LatestExecutionPayloadBidHeze       *ethpb.ExecutionPayloadBidHeze          `json:"latest_execution_payload_bid_heze" yaml:"latest_execution_payload_bid_heze"`
	Builders                            []*ethpb.Builder                        `json:"builders" yaml:"builders"`
	NextWithdrawalBuilderIndex          primitives.BuilderIndex                 `json:"next_withdrawal_builder_index" yaml:"next_withdrawal_builder_index"`
	ExecutionPayloadAvailability        []byte                                  `json:"execution_payload_availability" yaml:"execution_payload_availability"`
	BuilderPendingPayments              []*ethpb.BuilderPendingPayment          `json:"builder_pending_payments" yaml:"builder_pending_payments"`
	BuilderPendingWithdrawals           []*ethpb.BuilderPendingWithdrawal       `json:"builder_pending_withdrawals" yaml:"builder_pending_withdrawals"`
	LatestBlockHash                     []byte                                  `json:"latest_block_hash" yaml:"latest_block_hash"`
	PayloadExpectedWithdrawals          []*enginev1.Withdrawal                  `json:"payload_expected_withdrawals" yaml:"payload_expected_withdrawals"`
	PtcWindow                           []*ethpb.PTCs                           `json:"ptc_window" yaml:"ptc_window"`
	Height                              primitives.Height                       `json:"height" yaml:"height"`
	Entry                               *ethpb.CheckpointDecoupled              `json:"entry" yaml:"entry"`
	TargetParticipation                 bitfield.Bitlist                        `json:"target_participation" yaml:"target_participation"`
	Progress                            bitfield.Bitlist                        `json:"progress" yaml:"progress"`
	JustifiedHeight                     primitives.Height                       `json:"justified_height" yaml:"justified_height"`
	Justified                           *ethpb.CheckpointDecoupled              `json:"justified" yaml:"justified"`
	FinalizedHeight                     primitives.Height                       `json:"finalized_height" yaml:"finalized_height"`
	Finalized                           *ethpb.CheckpointDecoupled              `json:"finalized" yaml:"finalized"`
	PendingFinality                     []*ethpb.PendingFinality                `json:"pending_finality" yaml:"pending_finality"`
}

func (b *BeaconState) MarshalJSON() ([]byte, error) {
	bRoots := b.blockRootsMultiValue.Value(b)
	sRoots := b.stateRootsMultiValue.Value(b)
	mixes := b.randaoMixesMultiValue.Value(b)
	balances := b.balancesMultiValue.Value(b)
	inactivityScores := b.inactivityScoresMultiValue.Value(b)
	vals := b.validatorsMultiValue.Value(b)

	marshalable := &beaconStateMarshalable{
		Version:                             b.version,
		GenesisTime:                         b.genesisTime,
		GenesisValidatorsRoot:               b.genesisValidatorsRoot,
		Slot:                                b.slot,
		Fork:                                b.fork,
		LatestBlockHeader:                   b.latestBlockHeader,
		BlockRoots:                          bRoots,
		StateRoots:                          sRoots,
		HistoricalRoots:                     b.historicalRoots,
		Eth1Data:                            b.eth1Data,
		Eth1DataVotes:                       b.eth1DataVotes,
		Eth1DepositIndex:                    b.eth1DepositIndex,
		Validators:                          stateutil.CompactValidatorsToProto(vals),
		Balances:                            balances,
		RandaoMixes:                         mixes,
		Slashings:                           b.slashings,
		PreviousEpochAttestations:           b.previousEpochAttestations,
		CurrentEpochAttestations:            b.currentEpochAttestations,
		PreviousEpochParticipation:          b.previousEpochParticipation,
		CurrentEpochParticipation:           b.currentEpochParticipation,
		JustificationBits:                   b.justificationBits,
		PreviousJustifiedCheckpoint:         b.previousJustifiedCheckpoint,
		CurrentJustifiedCheckpoint:          b.currentJustifiedCheckpoint,
		FinalizedCheckpoint:                 b.finalizedCheckpoint,
		InactivityScores:                    inactivityScores,
		CurrentSyncCommittee:                b.currentSyncCommittee,
		NextSyncCommittee:                   b.nextSyncCommittee,
		LatestExecutionPayloadHeader:        b.latestExecutionPayloadHeader,
		LatestExecutionPayloadHeaderCapella: b.latestExecutionPayloadHeaderCapella,
		LatestExecutionPayloadHeaderDeneb:   b.latestExecutionPayloadHeaderDeneb,
		NextWithdrawalIndex:                 b.nextWithdrawalIndex,
		NextWithdrawalValidatorIndex:        b.nextWithdrawalValidatorIndex,
		HistoricalSummaries:                 b.historicalSummaries,
		DepositRequestsStartIndex:           b.depositRequestsStartIndex,
		DepositBalanceToConsume:             b.depositBalanceToConsume,
		ExitBalanceToConsume:                b.exitBalanceToConsume,
		EarliestExitEpoch:                   b.earliestExitEpoch,
		ConsolidationBalanceToConsume:       b.consolidationBalanceToConsume,
		EarliestConsolidationEpoch:          b.earliestConsolidationEpoch,
		PendingDeposits:                     b.pendingDeposits,
		PendingPartialWithdrawals:           b.pendingPartialWithdrawals,
		PendingConsolidations:               b.pendingConsolidations,
		ProposerLookahead:                   b.proposerLookahead,
		LatestExecutionPayloadBid:           b.latestExecutionPayloadBid,
		LatestExecutionPayloadBidHeze:       b.latestExecutionPayloadBidHeze,
		Builders:                            b.builders,
		NextWithdrawalBuilderIndex:          b.nextWithdrawalBuilderIndex,
		ExecutionPayloadAvailability:        b.executionPayloadAvailability,
		BuilderPendingPayments:              b.builderPendingPayments,
		BuilderPendingWithdrawals:           b.builderPendingWithdrawals,
		LatestBlockHash:                     b.latestBlockHash,
		PayloadExpectedWithdrawals:          b.payloadExpectedWithdrawals,
		PtcWindow:                           b.ptcWindow,
		Height:                              b.height,
		Entry:                               b.entry,
		TargetParticipation:                 b.targetParticipation,
		Progress:                            b.progress,
		JustifiedHeight:                     b.justifiedHeight,
		Justified:                           b.justified,
		FinalizedHeight:                     b.finalizedHeight,
		Finalized:                           b.finalized,
		PendingFinality:                     b.pendingFinality,
	}
	return json.Marshal(marshalable)
}
