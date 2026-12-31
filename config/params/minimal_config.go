package params

import (
	"math"

	"github.com/OffchainLabs/prysm/v7/encoding/bytesutil"
)

// MinimalSpecConfig retrieves the minimal config used in spec tests.
func MinimalSpecConfig() *BeaconChainConfig {
	minimalConfig := mainnetBeaconConfig.Copy()
	// Misc
	minimalConfig.MaxCommitteesPerSlot = 4
	minimalConfig.TargetCommitteeSize = 4
	minimalConfig.MaxValidatorsPerCommittee = 2048
	minimalConfig.MinPerEpochChurnLimit = 2           // Changed in EIP7514
	minimalConfig.MaxPerEpochActivationChurnLimit = 4 // New in EIP7514
	minimalConfig.ChurnLimitQuotient = 32
	minimalConfig.ShuffleRoundCount = 10
	minimalConfig.MinGenesisActiveValidatorCount = 64
	minimalConfig.MinGenesisTime = 1578009600
	minimalConfig.GenesisDelay = 300 // 5 minutes
	minimalConfig.TargetAggregatorsPerCommittee = 16

	// Gwei values
	minimalConfig.MinDepositAmount = 1e9
	minimalConfig.MaxEffectiveBalance = 32e9
	minimalConfig.EjectionBalance = 16e9
	minimalConfig.EffectiveBalanceIncrement = 1e9

	// Initial values
	minimalConfig.BLSWithdrawalPrefixByte = byte(0)
	minimalConfig.ETH1AddressWithdrawalPrefixByte = byte(1)
	minimalConfig.BuilderWithdrawalPrefixByte = byte(0xB0)

	// Time parameters
	minimalConfig.SecondsPerSlot = 6
	minimalConfig.SlotDurationMilliseconds = 6000
	minimalConfig.AttestationDueBPSGloas = 2500
	minimalConfig.AggregateDueBPSGloas = 5000
	minimalConfig.SyncMessageDueBPSGloas = 2500
	minimalConfig.ContributionDueBPSGloas = 5000
	minimalConfig.PayloadAttestationDueBPS = 7500
	minimalConfig.PayloadDueBPS = 5000
	minimalConfig.EquivocationEarlyDueBPS = 7500
	minimalConfig.MinAttestationInclusionDelay = 1
	minimalConfig.SlotsPerEpoch = 8
	minimalConfig.SqrRootSlotsPerEpoch = 2
	minimalConfig.MinSeedLookahead = 1
	minimalConfig.MaxSeedLookahead = 4
	minimalConfig.EpochsPerEth1VotingPeriod = 4
	minimalConfig.SlotsPerHistoricalRoot = 64
	minimalConfig.MinValidatorWithdrawabilityDelay = 256
	minimalConfig.MinBuilderWithdrawabilityDelay = 2
	minimalConfig.ShardCommitteePeriod = 64
	minimalConfig.MinEpochsToInactivityPenalty = 4
	minimalConfig.Eth1FollowDistance = 16
	minimalConfig.SecondsPerETH1Block = 14

	// State vector lengths
	minimalConfig.EpochsPerHistoricalVector = 64
	minimalConfig.EpochsPerSlashingsVector = 64
	minimalConfig.HistoricalRootsLimit = 16777216
	minimalConfig.ValidatorRegistryLimit = 1099511627776

	// Reward and penalty quotients
	minimalConfig.BaseRewardFactor = 64
	minimalConfig.WhistleBlowerRewardQuotient = 512
	minimalConfig.ProposerRewardQuotient = 8
	minimalConfig.InactivityPenaltyQuotient = 33554432
	minimalConfig.MinSlashingPenaltyQuotient = 64
	minimalConfig.ProportionalSlashingMultiplier = 2

	// Max operations per block
	minimalConfig.MaxProposerSlashings = 16
	minimalConfig.MaxAttesterSlashings = 2
	minimalConfig.MaxAttesterSlashingsElectra = 1
	minimalConfig.MaxAttestations = 128
	minimalConfig.MaxAttestationsElectra = 8
	minimalConfig.MaxDeposits = 16
	minimalConfig.MaxVoluntaryExits = 16
	minimalConfig.MaxWithdrawalsPerPayload = 4
	minimalConfig.MaxBlsToExecutionChanges = 16
	minimalConfig.MaxValidatorsPerWithdrawalsSweep = 16
	minimalConfig.MaxBuildersPerWithdrawalsSweep = 16

	// Signature domains
	minimalConfig.DomainBeaconProposer = bytesutil.ToBytes4(bytesutil.Bytes4(0))
	minimalConfig.DomainBeaconAttester = bytesutil.ToBytes4(bytesutil.Bytes4(1))
	minimalConfig.DomainRandao = bytesutil.ToBytes4(bytesutil.Bytes4(2))
	minimalConfig.DomainDeposit = bytesutil.ToBytes4(bytesutil.Bytes4(3))
	minimalConfig.DomainVoluntaryExit = bytesutil.ToBytes4(bytesutil.Bytes4(4))
	minimalConfig.GenesisForkVersion = []byte{0, 0, 0, 1}

	minimalConfig.DepositContractTreeDepth = 32
	minimalConfig.FarFutureEpoch = math.MaxUint64
	minimalConfig.FarFutureSlot = math.MaxUint64

	minimalConfig.AltairForkVersion = []byte{1, 0, 0, 1} // Highest byte set to 0x01 to avoid collisions with mainnet versioning
	minimalConfig.AltairForkEpoch = math.MaxUint64
	minimalConfig.BellatrixForkVersion = []byte{2, 0, 0, 1}
	minimalConfig.BellatrixForkEpoch = math.MaxUint64
	minimalConfig.CapellaForkVersion = []byte{3, 0, 0, 1}
	minimalConfig.CapellaForkEpoch = math.MaxUint64
	minimalConfig.DenebForkVersion = []byte{4, 0, 0, 1}
	minimalConfig.DenebForkEpoch = math.MaxUint64
	minimalConfig.ElectraForkVersion = []byte{5, 0, 0, 1}
	minimalConfig.ElectraForkEpoch = math.MaxUint64
	minimalConfig.FuluForkVersion = []byte{6, 0, 0, 1}
	minimalConfig.FuluForkEpoch = math.MaxUint64
	minimalConfig.GloasForkVersion = []byte{7, 0, 0, 1}
	minimalConfig.GloasForkEpoch = minimalConfig.FarFutureEpoch
	minimalConfig.PQForkVersion = []byte{9, 0, 0, 1}
	minimalConfig.PQForkEpoch = minimalConfig.FarFutureEpoch
	minimalConfig.MaxAttesterSlashingSizePQ = 2228504
	minimalConfig.MaxOrbitAttestationSignaturesPerBlock = 16
	minimalConfig.MaxAttestationSignaturesPerBlock = 128
	minimalConfig.CoreSize = 224
	minimalConfig.CoreSizeMax = 224
	minimalConfig.CoreSizeCycleEpochs = 1
	minimalConfig.OrbitSize = 32
	minimalConfig.CoreEntryChurnLimitQuotient = 16
	minimalConfig.ActivationChurnLimitQuotientIzar = 8
	minimalConfig.AttesterSlashingsDisabledEpoch = minimalConfig.FarFutureEpoch
	minimalConfig.HezeForkVersion = []byte{8, 0, 0, 1}
	minimalConfig.HezeForkEpoch = minimalConfig.FarFutureEpoch

	minimalConfig.SyncCommitteeSize = 32
	minimalConfig.InactivityScoreBias = 4
	minimalConfig.EpochsPerSyncCommitteePeriod = 8
	minimalConfig.MinEpochsForBlockRequests = 272

	// New Deneb params
	minimalConfig.MaxBlobCommitmentsPerBlock = 4096
	minimalConfig.KzgCommitmentInclusionProofDepth = 17

	// New Electra params
	minimalConfig.MinPerEpochChurnLimitElectra = 64000000000
	minimalConfig.MaxPerEpochActivationExitChurnLimit = 128000000000
	minimalConfig.PendingConsolidationsLimit = 64
	minimalConfig.PendingPartialWithdrawalsLimit = 64
	minimalConfig.MaxPendingPartialsPerWithdrawalsSweep = 2
	minimalConfig.PendingDepositsLimit = 134217728
	minimalConfig.MaxPendingDepositsPerEpoch = 16

	// New Gloas params (EIP-8061)
	minimalConfig.ChurnLimitQuotientGloas = 16
	minimalConfig.ConsolidationChurnLimitQuotient = 32
	minimalConfig.MaxPerEpochActivationChurnLimitGloas = 128000000000

	// Ethereum PoW parameters.
	minimalConfig.DepositChainID = 5   // Chain ID of eth1 goerli.
	minimalConfig.DepositNetworkID = 5 // Network ID of eth1 goerli.
	minimalConfig.DepositContractAddress = "0x1234567890123456789012345678901234567890"
	// 2**256-2**10 for fake minimal network
	minimalConfig.TerminalTotalDifficulty = "115792089237316195423570985008687907853269984665640564039457584007913129638912"

	minimalConfig.ConfigName = MinimalName
	minimalConfig.PresetBase = "minimal"

	minimalConfig.BlobSchedule = make([]BlobScheduleEntry, 0)
	minimalConfig.GasLimitSchedule = make([]GasLimitScheduleEntry, 0)

	minimalConfig.InitializeForkSchedule()
	return minimalConfig
}
