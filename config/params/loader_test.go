package params_test

import (
	"bytes"
	"io"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/OffchainLabs/prysm/v7/build/bazel"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/io/file"
	"github.com/OffchainLabs/prysm/v7/testing/assert"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"gopkg.in/yaml.v2"
)

// Variables defined in the placeholderFields will not be tested in `TestLoadConfigFile`.
// These are variables that we don't use in Prysm. (i.e. future hardfork, light client... etc)
// IMPORTANT: Use one field per line and sort these alphabetically to reduce conflicts.
var placeholderFields = []string{
	"ATTESTATION_DEADLINE",
	"BLOB_SIDECAR_SUBNET_COUNT_FULU",
	"CELLS_PER_EXT_BLOB",
	"EIP6110_FORK_EPOCH",
	"EIP6110_FORK_VERSION",
	"EIP7002_FORK_EPOCH",
	"EIP7002_FORK_VERSION",
	"EIP7732_FORK_EPOCH",
	"EIP7732_FORK_VERSION",
	"EIP7928_FORK_EPOCH",
	"EIP7928_FORK_VERSION",
	"EIP8025_FORK_EPOCH",
	"EIP8025_FORK_VERSION",
	"EIP8198_FORK_EPOCH",
	"EIP8198_FORK_VERSION",
	"EIP8321_FORK_EPOCH",
	"EIP8321_FORK_VERSION",
	"EPOCHS_PER_SHUFFLING_PHASE",
	"FIELD_ELEMENTS_PER_CELL",       // Configured as a constant in config/fieldparams/mainnet.go
	"FIELD_ELEMENTS_PER_EXT_BLOB",   // Configured in proto/ssz_proto_library.bzl
	"INCLUSION_LIST_COMMITTEE_SIZE", // Configured as a constant in config/fieldparams/mainnet.go
	"INCLUSION_LIST_SUBMISSION_DEADLINE",
	"KZG_COMMITMENTS_INCLUSION_PROOF_DEPTH", // Configured in proto/ssz_proto_library.bzl
	"MIN_BLOB_DATA_RETENTION_MS",
	"NUMBER_OF_COLUMNS", // Configured as a constant in config/fieldparams/mainnet.go
	"SLOT_DURATION_MS_EIP8198",
	"TARGET_NUMBER_OF_PEERS",
	"UPDATE_TIMEOUT",
	"WHISK_EPOCHS_PER_SHUFFLING_PHASE",
	"WHISK_FORK_EPOCH",
	"WHISK_FORK_VERSION",
	"WHISK_PROPOSER_SELECTION_GAP",
}

func TestPlaceholderFieldsDistinctSorted(t *testing.T) {
	m := make(map[string]struct{})
	for i := 0; i < len(placeholderFields)-1; i++ {
		if _, ok := m[placeholderFields[i]]; ok {
			t.Fatalf("duplicate placeholder field %s", placeholderFields[i])
		}
		m[placeholderFields[i]] = struct{}{}
	}
	if !sort.StringsAreSorted(placeholderFields) {
		t.Fatal("placeholderFields must be sorted")
	}
}

func assertEqualConfigs(t *testing.T, name string, fields []string, expected, actual *params.BeaconChainConfig) {
	//  Misc params.
	assert.Equal(t, expected.MaxCommitteesPerSlot, actual.MaxCommitteesPerSlot, "%s: MaxCommitteesPerSlot", name)
	assert.Equal(t, expected.TargetCommitteeSize, actual.TargetCommitteeSize, "%s: TargetCommitteeSize", name)
	assert.Equal(t, expected.MaxValidatorsPerCommittee, actual.MaxValidatorsPerCommittee, "%s: MaxValidatorsPerCommittee", name)
	assert.Equal(t, expected.MinPerEpochChurnLimit, actual.MinPerEpochChurnLimit, "%s: MinPerEpochChurnLimit", name)
	assert.Equal(t, expected.ChurnLimitQuotient, actual.ChurnLimitQuotient, "%s: ChurnLimitQuotient", name)
	assert.Equal(t, expected.ShuffleRoundCount, actual.ShuffleRoundCount, "%s: ShuffleRoundCount", name)
	assert.Equal(t, expected.MinGenesisActiveValidatorCount, actual.MinGenesisActiveValidatorCount, "%s: MinGenesisActiveValidatorCount", name)
	assert.Equal(t, expected.MinGenesisTime, actual.MinGenesisTime, "%s: MinGenesisTime", name)
	assert.Equal(t, expected.HysteresisQuotient, actual.HysteresisQuotient, "%s: HysteresisQuotient", name)
	assert.Equal(t, expected.HysteresisDownwardMultiplier, actual.HysteresisDownwardMultiplier, "%s: HysteresisDownwardMultiplier", name)
	assert.Equal(t, expected.HysteresisUpwardMultiplier, actual.HysteresisUpwardMultiplier, "%s: HysteresisUpwardMultiplier", name)
	assert.Equal(t, expected.AttestationDueBPS, actual.AttestationDueBPS, "%s: AttestationDueBPS", name)
	assert.Equal(t, expected.AggregateDueBPS, actual.AggregateDueBPS, "%s: AggregateDueBPS", name)
	assert.Equal(t, expected.ContributionDueBPS, actual.ContributionDueBPS, "%s: ContributionDueBPS", name)
	assert.Equal(t, expected.ProposerReorgCutoffBPS, actual.ProposerReorgCutoffBPS, "%s: ProposerReorgCutoffBPS", name)
	assert.Equal(t, expected.SyncMessageDueBPS, actual.SyncMessageDueBPS, "%s: SyncMessageDueBPS", name)

	// Validator params.
	assert.Equal(t, expected.Eth1FollowDistance, actual.Eth1FollowDistance, "%s: Eth1FollowDistance", name)
	assert.Equal(t, expected.TargetAggregatorsPerCommittee, actual.TargetAggregatorsPerCommittee, "%s: TargetAggregatorsPerCommittee", name)
	assert.Equal(t, expected.RandomSubnetsPerValidator, actual.RandomSubnetsPerValidator, "%s: RandomSubnetsPerValidator", name)
	assert.Equal(t, expected.EpochsPerRandomSubnetSubscription, actual.EpochsPerRandomSubnetSubscription, "%s: EpochsPerRandomSubnetSubscription", name)
	assert.Equal(t, expected.SecondsPerETH1Block, actual.SecondsPerETH1Block, "%s: SecondsPerETH1Block", name)

	// Deposit contract.
	assert.Equal(t, expected.DepositChainID, actual.DepositChainID, "%s: DepositChainID", name)
	assert.Equal(t, expected.DepositNetworkID, actual.DepositNetworkID, "%s: DepositNetworkID", name)
	assert.Equal(t, expected.DepositContractAddress, actual.DepositContractAddress, "%s: DepositContractAddress", name)

	// Gwei values.
	assert.Equal(t, expected.MinDepositAmount, actual.MinDepositAmount, "%s: MinDepositAmount", name)
	assert.Equal(t, expected.MaxEffectiveBalance, actual.MaxEffectiveBalance, "%s: MaxEffectiveBalance", name)
	assert.Equal(t, expected.EjectionBalance, actual.EjectionBalance, "%s: EjectionBalance", name)
	assert.Equal(t, expected.EffectiveBalanceIncrement, actual.EffectiveBalanceIncrement, "%s: EffectiveBalanceIncrement", name)

	// Initial values.
	assert.DeepEqual(t, expected.GenesisForkVersion, actual.GenesisForkVersion, "%s: GenesisForkVersion", name)
	assert.DeepEqual(t, expected.BLSWithdrawalPrefixByte, actual.BLSWithdrawalPrefixByte, "%s: BLSWithdrawalPrefixByte", name)
	assert.DeepEqual(t, expected.BuilderWithdrawalPrefixByte, actual.BuilderWithdrawalPrefixByte, "%s: BuilderWithdrawalPrefixByte", name)
	assert.DeepEqual(t, expected.PayloadBuilderVersion, actual.PayloadBuilderVersion, "%s: PayloadBuilderVersion", name)
	assert.DeepEqual(t, expected.ETH1AddressWithdrawalPrefixByte, actual.ETH1AddressWithdrawalPrefixByte, "%s: ETH1AddressWithdrawalPrefixByte", name)

	// Time parameters.
	assert.Equal(t, expected.GenesisDelay, actual.GenesisDelay, "%s: GenesisDelay", name)
	assert.Equal(t, expected.SecondsPerSlot, actual.SecondsPerSlot, "%s: SecondsPerSlot", name)
	assert.Equal(t, expected.SlotDurationMilliseconds, actual.SlotDurationMilliseconds, "%s: SlotDurationMilliseconds", name)
	assert.Equal(t, expected.MinAttestationInclusionDelay, actual.MinAttestationInclusionDelay, "%s: MinAttestationInclusionDelay", name)
	assert.Equal(t, expected.SlotsPerEpoch, actual.SlotsPerEpoch, "%s: SlotsPerEpoch", name)
	assert.Equal(t, expected.MinSeedLookahead, actual.MinSeedLookahead, "%s: MinSeedLookahead", name)
	assert.Equal(t, expected.MaxSeedLookahead, actual.MaxSeedLookahead, "%s: MaxSeedLookahead", name)
	assert.Equal(t, expected.EpochsPerEth1VotingPeriod, actual.EpochsPerEth1VotingPeriod, "%s: EpochsPerEth1VotingPeriod", name)
	assert.Equal(t, expected.SlotsPerHistoricalRoot, actual.SlotsPerHistoricalRoot, "%s: SlotsPerHistoricalRoot", name)
	assert.Equal(t, expected.MinValidatorWithdrawabilityDelay, actual.MinValidatorWithdrawabilityDelay, "%s: MinValidatorWithdrawabilityDelay", name)
	assert.Equal(t, expected.ShardCommitteePeriod, actual.ShardCommitteePeriod, "%s: ShardCommitteePeriod", name)
	assert.Equal(t, expected.MinEpochsToInactivityPenalty, actual.MinEpochsToInactivityPenalty, "%s: MinEpochsToInactivityPenalty", name)

	// State vector lengths.
	assert.Equal(t, expected.EpochsPerHistoricalVector, actual.EpochsPerHistoricalVector, "%s: EpochsPerHistoricalVector", name)
	assert.Equal(t, expected.EpochsPerSlashingsVector, actual.EpochsPerSlashingsVector, "%s: EpochsPerSlashingsVector", name)
	assert.Equal(t, expected.HistoricalRootsLimit, actual.HistoricalRootsLimit, "%s: HistoricalRootsLimit", name)
	assert.Equal(t, expected.ValidatorRegistryLimit, actual.ValidatorRegistryLimit, "%s: ValidatorRegistryLimit", name)

	// Reward and penalty quotients.
	assert.Equal(t, expected.BaseRewardFactor, actual.BaseRewardFactor, "%s: BaseRewardFactor", name)
	assert.Equal(t, expected.WhistleBlowerRewardQuotient, actual.WhistleBlowerRewardQuotient, "%s: WhistleBlowerRewardQuotient", name)
	assert.Equal(t, expected.ProposerRewardQuotient, actual.ProposerRewardQuotient, "%s: ProposerRewardQuotient", name)
	assert.Equal(t, expected.InactivityPenaltyQuotient, actual.InactivityPenaltyQuotient, "%s: InactivityPenaltyQuotient", name)
	assert.Equal(t, expected.InactivityPenaltyQuotientAltair, actual.InactivityPenaltyQuotientAltair, "%s: InactivityPenaltyQuotientAltair", name)
	assert.Equal(t, expected.MinSlashingPenaltyQuotient, actual.MinSlashingPenaltyQuotient, "%s: MinSlashingPenaltyQuotient", name)
	assert.Equal(t, expected.MinSlashingPenaltyQuotientAltair, actual.MinSlashingPenaltyQuotientAltair, "%s: MinSlashingPenaltyQuotientAltair", name)
	assert.Equal(t, expected.ProportionalSlashingMultiplier, actual.ProportionalSlashingMultiplier, "%s: ProportionalSlashingMultiplier", name)
	assert.Equal(t, expected.ProportionalSlashingMultiplierAltair, actual.ProportionalSlashingMultiplierAltair, "%s: ProportionalSlashingMultiplierAltair", name)

	// Max operations per block.
	assert.Equal(t, expected.MaxProposerSlashings, actual.MaxProposerSlashings, "%s: MaxProposerSlashings", name)
	assert.Equal(t, expected.MaxAttesterSlashings, actual.MaxAttesterSlashings, "%s: MaxAttesterSlashings", name)
	assert.Equal(t, expected.MaxAttesterSlashingsElectra, actual.MaxAttesterSlashingsElectra, "%s: MaxAttesterSlashingsElectra", name)
	assert.Equal(t, expected.MaxAttestations, actual.MaxAttestations, "%s: MaxAttestations", name)
	assert.Equal(t, expected.MaxDeposits, actual.MaxDeposits, "%s: MaxDeposits", name)
	assert.Equal(t, expected.MaxVoluntaryExits, actual.MaxVoluntaryExits, "%s: MaxVoluntaryExits", name)

	// Signature domains.
	assert.Equal(t, expected.DomainBeaconProposer, actual.DomainBeaconProposer, "%s: DomainBeaconProposer", name)
	assert.Equal(t, expected.DomainBeaconAttester, actual.DomainBeaconAttester, "%s: DomainBeaconAttester", name)
	assert.Equal(t, expected.DomainRandao, actual.DomainRandao, "%s: DomainRandao", name)
	assert.Equal(t, expected.DomainDeposit, actual.DomainDeposit, "%s: DomainDeposit", name)
	assert.Equal(t, expected.DomainVoluntaryExit, actual.DomainVoluntaryExit, "%s: DomainVoluntaryExit", name)
	assert.Equal(t, expected.DomainSelectionProof, actual.DomainSelectionProof, "%s: DomainSelectionProof", name)
	assert.Equal(t, expected.DomainAggregateAndProof, actual.DomainAggregateAndProof, "%s: DomainAggregateAndProof", name)
	assert.Equal(t, expected.TerminalTotalDifficulty, actual.TerminalTotalDifficulty, "%s: TerminalTotalDifficulty", name)
	assert.Equal(t, expected.AltairForkEpoch, actual.AltairForkEpoch, "%s: AltairForkEpoch", name)
	assert.Equal(t, expected.BellatrixForkEpoch, actual.BellatrixForkEpoch, "%s: BellatrixForkEpoch", name)
	assert.Equal(t, expected.CapellaForkEpoch, actual.CapellaForkEpoch, "%s: CapellaForkEpoch", name)
	assert.Equal(t, expected.DenebForkEpoch, actual.DenebForkEpoch, "%s: DenebForkEpoch", name)
	assert.Equal(t, expected.ElectraForkEpoch, actual.ElectraForkEpoch, "%s: ElectraForkEpoch", name)
	assert.Equal(t, expected.FuluForkEpoch, actual.FuluForkEpoch, "%s: FuluForkEpoch", name)
	assert.Equal(t, expected.GloasForkEpoch, actual.GloasForkEpoch, "%s: GloasForkEpoch", name)
	assert.Equal(t, expected.HezeForkEpoch, actual.HezeForkEpoch, "%s: HezeForkEpoch", name)
	assert.Equal(t, expected.SqrRootSlotsPerEpoch, actual.SqrRootSlotsPerEpoch, "%s: SqrRootSlotsPerEpoch", name)
	assert.DeepEqual(t, expected.GenesisForkVersion, actual.GenesisForkVersion, "%s: GenesisForkVersion", name)
	assert.DeepEqual(t, expected.AltairForkVersion, actual.AltairForkVersion, "%s: AltairForkVersion", name)
	assert.DeepEqual(t, expected.BellatrixForkVersion, actual.BellatrixForkVersion, "%s: BellatrixForkVersion", name)
	assert.DeepEqual(t, expected.CapellaForkVersion, actual.CapellaForkVersion, "%s: CapellaForkVersion", name)
	assert.DeepEqual(t, expected.DenebForkVersion, actual.DenebForkVersion, "%s: DenebForkVersion", name)
	assert.DeepEqual(t, expected.ElectraForkVersion, actual.ElectraForkVersion, "%s: ElectraForkVersion", name)
	assert.DeepEqual(t, expected.FuluForkVersion, actual.FuluForkVersion, "%s: FuluForkVersion", name)
	assert.DeepEqual(t, expected.GloasForkVersion, actual.GloasForkVersion, "%s: GloasForkVersion", name)
	assert.DeepEqual(t, expected.HezeForkVersion, actual.HezeForkVersion, "%s: HezeForkVersion", name)

	assertYamlFieldsMatch(t, name, fields, expected, actual)
}

func TestModifiedE2E(t *testing.T) {
	c := params.E2ETestConfig().Copy()
	c.DepositContractAddress = "0x4242424242424242424242424242424242424242"
	c.TerminalTotalDifficulty = "0"
	c.AltairForkEpoch = 112
	c.BellatrixForkEpoch = 123
	c.CapellaForkEpoch = 235
	c.DenebForkEpoch = 358
	y := params.ConfigToYaml(c)
	cfg, err := params.UnmarshalConfig(y, nil)
	require.NoError(t, err)
	assertEqualConfigs(t, "modified-e2e", []string{}, c, cfg)
}

func TestLoadConfigFile(t *testing.T) {
	t.Run("mainnet", func(t *testing.T) {
		mn := params.MainnetConfig()
		mainnetPresetsFiles := presetsFilePath(t, "mainnet")
		var err error
		for _, fp := range mainnetPresetsFiles {
			mn, err = params.UnmarshalConfigFile(fp, mn)
			require.NoError(t, err)
		}
		// configs loaded from file get the name 'devnet' unless they specify a specific name in the yaml itself.
		// since these are partial patches for presets, they do not have the config name
		mn.ConfigName = params.MainnetName
		mainnetConfigFile := configFilePath(t, "mainnet")
		mnf, err := params.UnmarshalConfigFile(mainnetConfigFile, nil)
		require.NoError(t, err)
		fields := fieldsFromYamls(t, append(mainnetPresetsFiles, mainnetConfigFile))
		assertEqualConfigs(t, "mainnet", fields, mn, mnf)
	})

	t.Run("minimal", func(t *testing.T) {
		min := params.MinimalSpecConfig().Copy()
		minimalPresetsFiles := presetsFilePath(t, "minimal")
		var err error
		for _, fp := range minimalPresetsFiles {
			min, err = params.UnmarshalConfigFile(fp, min)
			require.NoError(t, err)
		}
		// configs loaded from file get the name 'devnet' unless they specify a specific name in the yaml itself.
		// since these are partial patches for presets, they do not have the config name
		min.ConfigName = params.MinimalName
		minimalConfigFile := configFilePath(t, "minimal")
		minf, err := params.UnmarshalConfigFile(minimalConfigFile, nil)
		require.NoError(t, err)
		fields := fieldsFromYamls(t, append(minimalPresetsFiles, minimalConfigFile))
		assertEqualConfigs(t, "minimal", fields, min, minf)
	})

	t.Run("e2e", func(t *testing.T) {
		e2e, err := params.ByName(params.EndToEndName)
		require.NoError(t, err)
		configFile := "testdata/e2e_config.yaml"
		e2ef, err := params.UnmarshalConfigFile(configFile, nil)
		require.NoError(t, err)
		fields := fieldsFromYamls(t, []string{configFile})
		assertEqualConfigs(t, "e2e", fields, e2e, e2ef)
	})
}

func TestLoadConfigFile_OverwriteCorrectly(t *testing.T) {
	f, err := os.CreateTemp("", "")
	require.NoError(t, err)
	// Set current config to minimal config
	cfg := params.MinimalSpecConfig().Copy()
	params.FillTestVersions(cfg, 128)
	_, err = io.Copy(f, bytes.NewBuffer(params.ConfigToYaml(cfg)))
	require.NoError(t, err)

	// set active config to mainnet, so that we can confirm LoadChainConfigFile overrides it
	mainnet, err := params.ByName(params.MainnetName)
	require.NoError(t, err)
	undo, err := params.SetActiveWithUndo(mainnet)
	require.NoError(t, err)
	defer func() {
		err := undo()
		require.NoError(t, err)
	}()

	// load empty config file, so that it defaults to mainnet values
	require.NoError(t, params.LoadChainConfigFile(f.Name(), nil))
	if params.BeaconConfig().MinGenesisTime != cfg.MinGenesisTime {
		t.Errorf("Expected MinGenesisTime to be set to value written to config: %d found: %d",
			cfg.MinGenesisTime,
			params.BeaconConfig().MinGenesisTime)
	}
	if params.BeaconConfig().SlotsPerEpoch != cfg.SlotsPerEpoch {
		t.Errorf("Expected SlotsPerEpoch to be set to value written to config: %d found: %d",
			cfg.SlotsPerEpoch,
			params.BeaconConfig().SlotsPerEpoch)
	}
	require.Equal(t, params.MinimalName, params.BeaconConfig().ConfigName)
}

func Test_replaceHexStringWithYAMLFormat(t *testing.T) {

	testLines := []struct {
		line   string
		wanted string
	}{
		{
			line:   "ONE_BYTE: 0x41",
			wanted: "ONE_BYTE: 65\n",
		},
		{
			line:   "FOUR_BYTES: 0x41414141",
			wanted: "FOUR_BYTES: \n- 65\n- 65\n- 65\n- 65\n",
		},
		{
			line:   "THREE_BYTES: 0x414141",
			wanted: "THREE_BYTES: \n- 65\n- 65\n- 65\n- 0\n",
		},
		{
			line:   "EIGHT_BYTES: 0x4141414141414141",
			wanted: "EIGHT_BYTES: \n- 65\n- 65\n- 65\n- 65\n- 65\n- 65\n- 65\n- 65\n",
		},
		{
			line: "SIXTEEN_BYTES: 0x41414141414141414141414141414141",
			wanted: "SIXTEEN_BYTES: \n- 65\n- 65\n- 65\n- 65\n- 65\n- 65\n- 65\n- 65\n- 65\n- 65\n- 65\n- 65\n" +
				"- 65\n- 65\n- 65\n- 65\n",
		},
		{
			line: "TWENTY_BYTES: 0x4141414141414141414141414141414141414141",
			wanted: "TWENTY_BYTES: \n- 65\n- 65\n- 65\n- 65\n- 65\n- 65\n- 65\n- 65\n- 65\n- 65\n- 65\n- 65\n" +
				"- 65\n- 65\n- 65\n- 65\n- 65\n- 65\n- 65\n- 65\n",
		},
		{
			line: "THIRTY_TWO_BYTES: 0x4141414141414141414141414141414141414141414141414141414141414141",
			wanted: "THIRTY_TWO_BYTES: \n- 65\n- 65\n- 65\n- 65\n- 65\n- 65\n- 65\n- 65\n- 65\n- 65\n- 65\n" +
				"- 65\n- 65\n- 65\n- 65\n- 65\n- 65\n- 65\n- 65\n- 65\n- 65\n- 65\n- 65\n- 65\n- 65\n- 65\n" +
				"- 65\n- 65\n- 65\n- 65\n- 65\n- 65\n",
		},
		{
			line: "FORTY_EIGHT_BYTES: 0x41414141414141414141414141414141414141414141414141414141414141414141" +
				"4141414141414141414141414141",
			wanted: "FORTY_EIGHT_BYTES: \n- 65\n- 65\n- 65\n- 65\n- 65\n- 65\n- 65\n- 65\n- 65\n- 65\n- 65\n" +
				"- 65\n- 65\n- 65\n- 65\n- 65\n- 65\n- 65\n- 65\n- 65\n- 65\n- 65\n- 65\n- 65\n- 65\n- 65\n" +
				"- 65\n- 65\n- 65\n- 65\n- 65\n- 65\n- 65\n- 65\n- 65\n- 65\n- 65\n- 65\n- 65\n- 65\n- 65\n" +
				"- 65\n- 65\n- 65\n- 65\n- 65\n- 65\n- 65\n",
		},
		{
			line: "NINETY_SIX_BYTES: 0x414141414141414141414141414141414141414141414141414141414141414141414141" +
				"4141414141414141414141414141414141414141414141414141414141414141414141414141414141414141414141" +
				"41414141414141414141414141",
			wanted: "NINETY_SIX_BYTES: \n- 65\n- 65\n- 65\n- 65\n- 65\n- 65\n- 65\n- 65\n- 65\n- 65\n- 65\n" +
				"- 65\n- 65\n- 65\n- 65\n- 65\n- 65\n- 65\n- 65\n- 65\n- 65\n- 65\n- 65\n- 65\n- 65\n- 65\n" +
				"- 65\n- 65\n- 65\n- 65\n- 65\n- 65\n- 65\n- 65\n- 65\n- 65\n- 65\n- 65\n- 65\n- 65\n- 65\n- 65\n- 65\n" +
				"- 65\n- 65\n- 65\n- 65\n- 65\n- 65\n- 65\n- 65\n- 65\n- 65\n- 65\n- 65\n- 65\n- 65\n- 65\n" +
				"- 65\n- 65\n- 65\n- 65\n- 65\n- 65\n- 65\n- 65\n- 65\n- 65\n- 65\n- 65\n- 65\n- 65\n- 65\n- 65\n- 65\n" +
				"- 65\n- 65\n- 65\n- 65\n- 65\n- 65\n- 65\n- 65\n- 65\n- 65\n- 65\n- 65\n- 65\n- 65\n- 65\n" +
				"- 65\n- 65\n- 65\n- 65\n- 65\n- 65\n",
		},
	}
	for _, line := range testLines {
		parts := params.ReplaceHexStringWithYAMLFormat(line.line)
		res := strings.Join(parts, "\n")

		if res != line.wanted {
			t.Errorf("expected conversion to be: %v got: %v", line.wanted, res)
		}
	}
}

func TestConfigParityYaml(t *testing.T) {
	params.SetupTestConfigCleanup(t)
	testDir := bazel.TestTmpDir()
	yamlDir := filepath.Join(testDir, "config.yaml")

	testCfg := params.E2ETestConfig()
	yamlObj := params.ConfigToYaml(testCfg)
	assert.NoError(t, file.WriteFile(yamlDir, yamlObj))

	require.NoError(t, params.LoadChainConfigFile(yamlDir, params.E2ETestConfig().Copy()))
	assert.DeepEqual(t, params.BeaconConfig(), testCfg)
}

// configFilePath sets the proper config and returns the relevant
// config file path from eth2-spec-tests directory.
func configFilePath(t *testing.T, config string) string {
	fPath, err := bazel.Runfile("external/consensus_spec")
	require.NoError(t, err)
	configFilePath := path.Join(fPath, "configs", config+".yaml")
	return configFilePath
}

// presetsFilePath returns the relevant preset file paths from eth2-spec-tests
// directory. This method returns a preset file path for each hard fork or
// major network upgrade, in order.
func presetsFilePath(t *testing.T, config string) []string {
	fPath, err := bazel.Runfile("external/consensus_spec")
	require.NoError(t, err)

	return []string{
		path.Join(fPath, "presets", config, "phase0.yaml"),
		path.Join(fPath, "presets", config, "altair.yaml"),
		path.Join(fPath, "presets", config, "bellatrix.yaml"),
		path.Join(fPath, "presets", config, "capella.yaml"),
		path.Join(fPath, "presets", config, "deneb.yaml"),
		path.Join(fPath, "presets", config, "electra.yaml"),
		path.Join(fPath, "presets", config, "fulu.yaml"),
	}
}

func fieldsFromYamls(t *testing.T, fps []string) []string {
	var keys []string
	for _, fp := range fps {
		yamlFile, err := os.ReadFile(fp)
		require.NoError(t, err)
		m := make(map[string]any)
		require.NoError(t, yaml.Unmarshal(yamlFile, &m))

		for k := range m {
			if k == "SHARDING_FORK_VERSION" || k == "SHARDING_FORK_EPOCH" {
				continue
			}
			keys = append(keys, k)
		}

		if len(keys) == 0 {
			t.Errorf("No fields loaded from yaml file %s", fp)
		}
	}

	return keys
}

func assertYamlFieldsMatch(t *testing.T, name string, fields []string, c1, c2 *params.BeaconChainConfig) {
	// Ensure all fields from the yaml file exist, were set, and correctly match the expected value.
	ft1 := reflect.TypeFor[params.BeaconChainConfig]()
	for _, field := range fields {
		var found bool
		for i := 0; i < ft1.NumField(); i++ {
			v, ok := ft1.Field(i).Tag.Lookup("yaml")
			if ok && v == field {
				if isPlaceholderField(v) {
					// If you see this error, remove the field from placeholderFields.
					t.Errorf("beacon config has a placeholder field defined, remove %s from the placeholder fields variable", v)
					continue
				}
				found = true
				v1 := reflect.ValueOf(*c1).Field(i).Interface()
				v2 := reflect.ValueOf(*c2).Field(i).Interface()
				if reflect.ValueOf(v1).Kind() == reflect.Slice {
					// A nil slice and an empty yaml list are equivalent configs.
					if reflect.ValueOf(v1).Len() != 0 || reflect.ValueOf(v2).Len() != 0 {
						assert.DeepEqual(t, v1, v2, "%s: %s", name, field)
					}
				} else {
					assert.Equal(t, v1, v2, "%s: %s", name, field)
				}
				break
			}
		}
		if !found && !isPlaceholderField(field) { // Ignore placeholder fields
			t.Errorf("No struct tag found `yaml:%s`", field)
		}
	}
}

func isPlaceholderField(field string) bool {
	return slices.Contains(placeholderFields, field)
}

func TestUnmarshalConfig_SlotDurationReconciliation(t *testing.T) {
	// A config file may set either SECONDS_PER_SLOT or SLOT_DURATION_MS. Whichever it omits keeps
	// the preset base value, so the omitted one has to be derived from the one that is present.
	tests := []struct {
		name         string
		yaml         string
		wantSeconds  uint64
		wantMillis   uint64
		wantErrParts string
	}{
		{
			name:        "only SLOT_DURATION_MS, as written by the ethereum-package",
			yaml:        "PRESET_BASE: 'mainnet'\nSLOT_DURATION_MS: 6000\n",
			wantSeconds: 6,
			wantMillis:  6000,
		},
		{
			name:        "only SECONDS_PER_SLOT",
			yaml:        "PRESET_BASE: 'mainnet'\nSECONDS_PER_SLOT: 6\n",
			wantSeconds: 6,
			wantMillis:  6000,
		},
		{
			name:        "both, consistent",
			yaml:        "PRESET_BASE: 'mainnet'\nSECONDS_PER_SLOT: 6\nSLOT_DURATION_MS: 6000\n",
			wantSeconds: 6,
			wantMillis:  6000,
		},
		{
			name:        "neither, preset defaults kept",
			yaml:        "PRESET_BASE: 'mainnet'\n",
			wantSeconds: 12,
			wantMillis:  12000,
		},
		{
			name:        "non-whole second slot duration",
			yaml:        "PRESET_BASE: 'mainnet'\nSLOT_DURATION_MS: 6500\n",
			wantSeconds: 6,
			wantMillis:  6500,
		},
		{
			name:        "sub-second slot duration",
			yaml:        "PRESET_BASE: 'mainnet'\nSLOT_DURATION_MS: 250\n",
			wantSeconds: 0,
			wantMillis:  250,
		},
		{
			name:         "zero slot duration",
			yaml:         "PRESET_BASE: 'mainnet'\nSLOT_DURATION_MS: 0\n",
			wantErrParts: "slot duration cannot be zero",
		},
		{
			name:         "zero seconds per slot",
			yaml:         "PRESET_BASE: 'mainnet'\nSECONDS_PER_SLOT: 0\n",
			wantErrParts: "slot duration cannot be zero",
		},
		{
			name:         "both, contradictory",
			yaml:         "PRESET_BASE: 'mainnet'\nSECONDS_PER_SLOT: 6\nSLOT_DURATION_MS: 12000\n",
			wantErrParts: "contradictory slot durations",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg, err := params.UnmarshalConfig([]byte(tt.yaml), nil)
			if tt.wantErrParts != "" {
				require.ErrorContains(t, tt.wantErrParts, err)
				return
			}
			require.NoError(t, err)
			require.Equal(t, tt.wantSeconds, cfg.SecondsPerSlot)
			require.Equal(t, tt.wantMillis, cfg.SlotDurationMillis())
			require.Equal(t, time.Duration(tt.wantMillis)*time.Millisecond, cfg.SlotDuration())
		})
	}
}

func TestUnmarshalConfig_CommitteeCountCap(t *testing.T) {
	tests := []struct {
		name         string
		yaml         string
		want         uint64
		wantErrParts string
	}{
		{
			name: "absent, mainnet default",
			yaml: "PRESET_BASE: 'mainnet'\n",
			want: 16,
		},
		{
			name: "absent, minimal default",
			yaml: "PRESET_BASE: 'minimal'\n",
			want: 4,
		},
		{
			name: "lowered",
			yaml: "PRESET_BASE: 'mainnet'\nX_MAX_COMMITTEE_COUNT_PER_SLOT: 3\n",
			want: 3,
		},
		{
			name: "equal to MAX_COMMITTEES_PER_SLOT_PQ",
			yaml: "PRESET_BASE: 'mainnet'\nX_MAX_COMMITTEE_COUNT_PER_SLOT: 16\n",
			want: 16,
		},
		{
			name:         "zero",
			yaml:         "PRESET_BASE: 'mainnet'\nX_MAX_COMMITTEE_COUNT_PER_SLOT: 0\n",
			wantErrParts: "X_MAX_COMMITTEE_COUNT_PER_SLOT is 0",
		},
		{
			name:         "above MAX_COMMITTEES_PER_SLOT_PQ",
			yaml:         "PRESET_BASE: 'mainnet'\nX_MAX_COMMITTEE_COUNT_PER_SLOT: 17\n",
			wantErrParts: "X_MAX_COMMITTEE_COUNT_PER_SLOT is 17",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg, err := params.UnmarshalConfig([]byte(tt.yaml), nil)
			if tt.wantErrParts != "" {
				require.ErrorContains(t, tt.wantErrParts, err)
				return
			}

			require.NoError(t, err)
			require.Equal(t, tt.want, cfg.XMaxCommitteeCountPerSlot)
		})
	}
}

func TestUnmarshalConfig_CommitteeCounts(t *testing.T) {
	tests := []struct {
		name         string
		yaml         string
		want         []uint64
		wantErrParts string
	}{
		{
			name: "absent",
			yaml: "PRESET_BASE: 'mainnet'\n",
		},
		{
			name: "empty",
			yaml: "PRESET_BASE: 'mainnet'\nX_COMMITTEE_COUNTS: []\n",
		},
		{
			name: "inline list, order kept",
			yaml: "PRESET_BASE: 'mainnet'\nPQ_FORK_EPOCH: 0\nX_COMMITTEE_COUNTS: [16, 1, 8, 2, 4]\n",
			want: []uint64{16, 1, 8, 2, 4},
		},
		{
			name: "block list",
			yaml: "PRESET_BASE: 'mainnet'\nPQ_FORK_EPOCH: 0\nX_COMMITTEE_COUNTS:\n  - 2\n  - 1\n",
			want: []uint64{2, 1},
		},
		{
			name: "one entry",
			yaml: "PRESET_BASE: 'mainnet'\nPQ_FORK_EPOCH: 0\nX_COMMITTEE_COUNTS: [1]\n",
			want: []uint64{1},
		},
		{
			name:         "not a power of two",
			yaml:         "PRESET_BASE: 'mainnet'\nPQ_FORK_EPOCH: 0\nX_COMMITTEE_COUNTS: [16, 3]\n",
			wantErrParts: "X_COMMITTEE_COUNTS[1] is 3: it must be a power of two",
		},
		{
			name:         "zero",
			yaml:         "PRESET_BASE: 'mainnet'\nPQ_FORK_EPOCH: 0\nX_COMMITTEE_COUNTS: [0]\n",
			wantErrParts: "X_COMMITTEE_COUNTS[0] is 0: it must be a power of two",
		},
		{
			name:         "above X_MAX_COMMITTEE_COUNT_PER_SLOT",
			yaml:         "PRESET_BASE: 'mainnet'\nPQ_FORK_EPOCH: 0\nX_MAX_COMMITTEE_COUNT_PER_SLOT: 8\nX_COMMITTEE_COUNTS: [16, 8]\n",
			wantErrParts: "X_COMMITTEE_COUNTS[0] is 16: it must be at most X_MAX_COMMITTEE_COUNT_PER_SLOT (8)",
		},
		{
			name:         "duplicate",
			yaml:         "PRESET_BASE: 'mainnet'\nPQ_FORK_EPOCH: 0\nX_COMMITTEE_COUNTS: [2, 1, 2]\n",
			wantErrParts: "X_COMMITTEE_COUNTS[2] is 2: the entries must be distinct",
		},
		{
			name:         "PQ fork after genesis",
			yaml:         "PRESET_BASE: 'mainnet'\nPQ_FORK_EPOCH: 1\nX_COMMITTEE_COUNTS: [2, 1]\n",
			wantErrParts: "X_COMMITTEE_COUNTS is set: PQ_FORK_EPOCH (1) must be GENESIS_EPOCH (0)",
		},
		{
			name: "empty, PQ fork after genesis",
			yaml: "PRESET_BASE: 'mainnet'\nPQ_FORK_EPOCH: 1\nX_COMMITTEE_COUNTS: []\n",
		},
		{
			name:         "negative",
			yaml:         "PRESET_BASE: 'mainnet'\nPQ_FORK_EPOCH: 0\nX_COMMITTEE_COUNTS: [16, -1]\n",
			wantErrParts: "X_COMMITTEE_COUNTS must be a list of unsigned integers",
		},
		{
			name:         "not an integer",
			yaml:         "PRESET_BASE: 'mainnet'\nPQ_FORK_EPOCH: 0\nX_COMMITTEE_COUNTS: [16, \"8\"]\n",
			wantErrParts: "X_COMMITTEE_COUNTS must be a list of unsigned integers",
		},
		{
			name:         "not a list",
			yaml:         "PRESET_BASE: 'mainnet'\nPQ_FORK_EPOCH: 0\nX_COMMITTEE_COUNTS: 16\n",
			wantErrParts: "X_COMMITTEE_COUNTS must be a list of unsigned integers",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg, err := params.UnmarshalConfig([]byte(tt.yaml), nil)
			if tt.wantErrParts != "" {
				require.ErrorContains(t, tt.wantErrParts, err)
				return
			}

			require.NoError(t, err)
			require.Equal(t, len(tt.want), len(cfg.XCommitteeCounts))
			for i := range tt.want {
				require.Equal(t, tt.want[i], cfg.XCommitteeCounts[i])
			}
		})
	}
}

func TestConfigToYaml_CommitteeCounts(t *testing.T) {
	tests := []struct {
		name   string
		counts []uint64
		line   string
	}{
		{
			name: "empty",
			line: "X_COMMITTEE_COUNTS: []",
		},
		{
			name:   "rotation",
			counts: []uint64{16, 8, 4, 2, 1},
			line:   "X_COMMITTEE_COUNTS: [16, 8, 4, 2, 1]",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := params.MainnetConfig().Copy()
			cfg.PQForkEpoch = cfg.GenesisEpoch
			cfg.XCommitteeCounts = tt.counts

			yaml := string(params.ConfigToYaml(cfg))
			require.StringContains(t, tt.line, yaml)

			got, err := params.UnmarshalConfig([]byte(yaml), nil)
			require.NoError(t, err)
			require.Equal(t, len(tt.counts), len(got.XCommitteeCounts))
			for i := range tt.counts {
				require.Equal(t, tt.counts[i], got.XCommitteeCounts[i])
			}
		})
	}
}

func TestConfigToYaml_SlotDuration(t *testing.T) {
	t.Run("whole seconds emit both keys and round-trip", func(t *testing.T) {
		cfg := params.MainnetConfig().Copy()
		cfg.SlotDurationMilliseconds = 6000
		cfg.SecondsPerSlot = 6

		yaml := string(params.ConfigToYaml(cfg))
		require.StringContains(t, "SLOT_DURATION_MS: 6000", yaml)
		require.StringContains(t, "SECONDS_PER_SLOT: 6", yaml)

		got, err := params.UnmarshalConfig([]byte(yaml), nil)
		require.NoError(t, err)
		require.Equal(t, uint64(6000), got.SlotDurationMillis())
	})

	t.Run("sub-second omits the legacy key so the output still round-trips", func(t *testing.T) {
		cfg := params.MainnetConfig().Copy()
		cfg.SlotDurationMilliseconds = 500
		cfg.SecondsPerSlot = 0

		yaml := string(params.ConfigToYaml(cfg))
		require.StringContains(t, "SLOT_DURATION_MS: 500", yaml)
		require.Equal(t, false, strings.Contains(yaml, "SECONDS_PER_SLOT:"))

		got, err := params.UnmarshalConfig([]byte(yaml), nil)
		require.NoError(t, err)
		require.Equal(t, uint64(500), got.SlotDurationMillis())
		require.Equal(t, 500*time.Millisecond, got.SlotDuration())
	})
}
