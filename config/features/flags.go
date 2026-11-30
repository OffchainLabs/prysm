package features

import (
	"time"

	backfill "github.com/OffchainLabs/prysm/v7/cmd/beacon-chain/sync/backfill/flags"
	"github.com/urfave/cli/v2"
)

var (
	// SepoliaTestnet flag for the multiclient Ethereum consensus testnet.
	SepoliaTestnet = &cli.BoolFlag{
		Name:  "sepolia",
		Usage: "Runs Prysm configured for the Sepolia test network.",
	}
	// HoleskyTestnet flag for the multiclient Ethereum consensus testnet.
	HoleskyTestnet = &cli.BoolFlag{
		Name:  "holesky",
		Usage: "Runs Prysm configured for the Holesky test network.",
	}
	// HoodiTestnet flag for ethereum testnet.
	HoodiTestnet = &cli.BoolFlag{
		Name:  "hoodi",
		Usage: "Runs Prysm configured for the Hoodi test network.",
	}
	// Mainnet flag for easier tooling, no-op
	Mainnet = &cli.BoolFlag{
		Value: true,
		Name:  "mainnet",
		Usage: "Runs on Ethereum main network. This is the default and can be omitted.",
	}
	// DevModeFlag enables the development mode flags.
	DevModeFlag = &cli.BoolFlag{
		Name:  "dev",
		Usage: "Enables experimental features still in development. These features may not be stable.",
	}
	saveInvalidBlockTempFlag = &cli.BoolFlag{
		Name:  "save-invalid-block-temp",
		Usage: "Writes invalid blocks to temp directory.",
	}
	saveInvalidBlobTempFlag = &cli.BoolFlag{
		Name:  "save-invalid-blob-temp",
		Usage: "Writes invalid blobs to temp directory.",
	}
	disableGRPCConnectionLogging = &cli.BoolFlag{
		Name: "disable-grpc-connection-logging",
		Usage: `WARNING: The gRPC API will remain the default and fully supported through v8 (expected in 2026) but will be eventually removed in favor of REST API..
		Disables displaying logs for newly connected grpc clients.`,
	}
	disablePeerScorer = &cli.BoolFlag{
		Name:  "disable-peer-scorer",
		Usage: "(Danger): Disables P2P peer scorer. Do NOT use this in production!",
	}
	writeWalletPasswordOnWebOnboarding = &cli.BoolFlag{
		Name: "write-wallet-password-on-web-onboarding",
		Usage: `(Danger): Writes the wallet password to the wallet directory on completing Prysm web onboarding.
	We recommend against this flag unless you are an advanced user.`,
	}
	aggregateFirstInterval = &cli.DurationFlag{
		Name:   "aggregate-first-interval",
		Usage:  "(Advanced): Specifies the first interval in which attestations are aggregated in the slot (typically unnaggregated attestations are aggregated in this interval).",
		Value:  7000 * time.Millisecond,
		Hidden: true,
	}
	aggregateSecondInterval = &cli.DurationFlag{
		Name:   "aggregate-second-interval",
		Usage:  "(Advanced): Specifies the second interval in which attestations are aggregated in the slot.",
		Value:  9500 * time.Millisecond,
		Hidden: true,
	}
	aggregateThirdInterval = &cli.DurationFlag{
		Name:   "aggregate-third-interval",
		Usage:  "(Advanced): Specifies the third interval in which attestations are aggregated in the slot.",
		Value:  11800 * time.Millisecond,
		Hidden: true,
	}
	dynamicKeyReloadDebounceInterval = &cli.DurationFlag{
		Name: "dynamic-key-reload-debounce-interval",
		Usage: `(Advanced): Specifies the time duration the validator waits to reload new keys if they have changed on disk.
	Can be any type of duration such as 1.5s, 1000ms, 1m.`,
		Value: time.Second,
	}
	disableBroadcastSlashingFlag = &cli.BoolFlag{
		Name:  "disable-broadcast-slashings",
		Usage: "Disables broadcasting slashings submitted to the beacon node.",
	}
	disableAttestTimely = &cli.BoolFlag{
		Name:  "disable-attest-timely",
		Usage: "Disable validator attesting timely after current block processes. See #8185 for more details.",
	}
	disableDutyAwareShutdown = &cli.BoolFlag{
		Name:  "disable-duty-aware-shutdown",
		Usage: "Stop the validator client immediately on SIGINT/SIGTERM, instead of waiting for the moment in the slot where a restart would not miss any rewarded duty.",
	}
	enableSlashingProtectionPruning = &cli.BoolFlag{
		Name:  "enable-slashing-protection-history-pruning",
		Usage: "Enables the pruning of the validator client's slashing protection database.",
	}
	EnableMinimalSlashingProtection = &cli.BoolFlag{
		Name:  "enable-minimal-slashing-protection",
		Usage: "(Experimental): Enables the minimal slashing protection. See EIP-3076 for more details.",
	}
	enableDoppelGangerProtection = &cli.BoolFlag{
		Name: "enable-doppelganger",
		Usage: `Enables the validator to perform a doppelganger check.
		This is not a foolproof method to find duplicate instances in the network.
		Your validator will still be vulnerable if it is being run in unsafe configurations.`,
	}
	disableStakinContractCheck = &cli.BoolFlag{
		Name:  "disable-staking-contract-check",
		Usage: "Disables checking of staking contract deposits when proposing blocks, useful for devnets.",
	}
	enableHistoricalSpaceRepresentation = &cli.BoolFlag{
		Name: "enable-historical-state-representation",
		Usage: "Enables the beacon chain to save historical states in a space efficient manner." +
			" (Warning): Once enabled, this feature migrates your database in to a new schema and " +
			"there is no going back. At worst, your entire database might get corrupted.",
	}
	enableStartupOptimistic = &cli.BoolFlag{
		Name:   "startup-optimistic",
		Usage:  "Treats every block as optimistically synced at launch. Use with caution.",
		Value:  false,
		Hidden: true,
	}
	enableFullSSZDataLogging = &cli.BoolFlag{
		Name:  "enable-full-ssz-data-logging",
		Usage: "Enables displaying logs for full ssz data on rejected gossip messages.",
	}
	SaveFullExecutionPayloads = &cli.BoolFlag{
		Name:  "save-full-execution-payloads",
		Usage: "Saves beacon blocks with full execution payloads instead of execution payload headers in the database.",
	}
	EnableBeaconRESTApi = &cli.BoolFlag{
		Name:    "enable-beacon-rest-api",
		Aliases: []string{"enable-rest"},
		Usage:   "(Experimental): Enables the beacon REST API when querying a beacon node. Optional: also enabled implicitly when --beacon-rest-api-provider is set.",
	}
	enableHashtree = &cli.BoolFlag{
		Name:  "enable-hashtree",
		Usage: "(Experimental): Enables the hashtree hashing library.",
	}
	disableVerboseSigVerification = &cli.BoolFlag{
		Name:  "disable-verbose-sig-verification",
		Usage: "Disables identifying invalid signatures if batch verification fails when processing block.",
	}
	enableProposerPreprocessing = &cli.BoolFlag{
		Name:  "enable-proposer-preprocessing",
		Usage: "Enables proposer pre-processing of blocks before proposing.",
		Value: false,
	}
	prepareAllPayloads = &cli.BoolFlag{
		Name:  "prepare-all-payloads",
		Usage: "Informs the engine to prepare all local payloads. Useful for relayers and builders.",
	}
	EnableSegmentedPayloadGossip = &cli.BoolFlag{
		Name: "enable-segmented-payload-gossip",
		Usage: "Publishes execution payload envelopes as authenticated gossip segments on their own topic, " +
			"and reassembles segments received from peers. Experimental: the segment commitment is not yet " +
			"carried in the execution payload bid.",
	}
	SeacastUplinkMbps = &cli.IntFlag{
		Name: "seacast-uplink-mbps",
		Usage: "The node's uplink in Mbps, which sizes the segment topic's send window and push budget. " +
			"Required with --enable-segmented-payload-gossip.",
	}
	SeacastWholeCopies = &cli.BoolFlag{
		Name: "seacast-whole-copies",
		Usage: "Also sends each published execution payload envelope whole, beside its segments, relays a " +
			"reassembled envelope whole once, and rebroadcasts a queued envelope whole. For networks where " +
			"some nodes do not reassemble segments. Without it, a node with the segment path sends envelopes " +
			"as segments only, falling back to the whole envelope when the segments cannot go out. With " +
			"--enable-segmented-aggregate-gossip, the same holds for the PQ aggregates: each is also sent " +
			"whole beside its chunks, and one rebuilt from chunks is relayed whole. " +
			"Requires --enable-segmented-payload-gossip.",
	}
	EnableSegmentedAggregateGossip = &cli.BoolFlag{
		Name: "enable-segmented-aggregate-gossip",
		Usage: "Sends signed PQ aggregates as chunks on their own topic from the PQ fork on, and rebuilds " +
			"aggregates from the chunks received, as pq-silver does. Without --seacast-whole-copies, an " +
			"aggregate sent as chunks is not also sent whole. Requires --enable-segmented-payload-gossip.",
	}
	// SeacastAggregateRule names the rule the aggregates' path holds groups back by: "silver" (the
	// default) or "forward-all", a control that holds none. Hidden: it is for experiments.
	SeacastAggregateRule = &cli.StringFlag{
		Name:   "seacast-aggregate-rule",
		Usage:  "The rule the aggregates' chunk path holds groups back by: silver (default) or forward-all.",
		Hidden: true,
	}
	EnableLightClient = &cli.BoolFlag{
		Name:  "enable-light-client",
		Usage: "Enables the light client support in the beacon node",
	}
	disableResourceManager = &cli.BoolFlag{
		Name:  "disable-resource-manager",
		Usage: "Disables running the libp2p resource manager.",
	}
	// BlobSaveFsync enforces durable filesystem writes for use cases where blob availability is critical.
	BlobSaveFsync = &cli.BoolFlag{
		Name:  "blob-save-fsync",
		Usage: "Forces new blob files to be fysnc'd before continuing, ensuring durable blob writes.",
	}
	// DisableQUIC disables connecting to peers using the QUIC protocol.
	DisableQUIC = &cli.BoolFlag{
		Name:  "disable-quic",
		Usage: "Disables connecting using the QUIC protocol with peers.",
	}
	EnableDiscoveryReboot = &cli.BoolFlag{
		Name:  "enable-discovery-reboot",
		Usage: "Experimental: Enables the discovery listener to rebooted in the event of connectivity issues.",
	}
	enableExperimentalAttestationPool = &cli.BoolFlag{
		Name:  "enable-experimental-attestation-pool",
		Usage: "Enables an experimental attestation pool design.",
	}
	enableFastConfirmation = &cli.BoolFlag{
		Name:  "enable-fast-confirmation",
		Usage: "Enables the fast confirmation rule (FCR) for rapid block confirmation under synchrony assumptions.",
	}
	EnableStateDiff = &cli.BoolFlag{
		Name:  "enable-state-diff",
		Usage: "Enables the state diff feature.",
	}
	EnableArchive = &cli.BoolFlag{
		Name: "enable-archive",
		Usage: `Turns the node into an archive node: backfills blocks down to the archive origin state (see --archive-origin-state, genesis by default)
		and then regenerates every historical state into the state-diff tree. (Implies --` + EnableStateDiff.Name + ` and --` + backfill.EnableExperimentalBackfill.Name + `.)`,
	}
	reorgLatePayloads = &cli.BoolFlag{
		Name:   "reorg-late-payloads",
		Usage:  "Enables reorging late payloads.",
		Value:  false,
		Hidden: true,
	}
	// forceHeadFlag is a flag to force the head of the beacon chain to a specific block.
	forceHeadFlag = &cli.StringFlag{
		Name: "sync-from",
		Usage: "Forces the head of the beacon chain to a specific block root. Values can be 'head' or a block root." +
			" The block root has to be known to the beacon node and correspond to a block newer than the current finalized checkpoint.",
	}
	// blacklistRoots is a flag for blacklisting block roots from gossip and
	// downscore peers that send them.
	blacklistRoots = &cli.StringSliceFlag{
		Name:  "blacklist-roots",
		Usage: "A comma-separatted list of 0x-prefixed hexstrings. Declares blocks with the given blockroots to be invalid. It downscores peers that send these blocks.",
	}

	// DisableDutiesV2 sets the validator client to use the get duties grpc endpoint
	DisableDutiesV2 = &cli.BoolFlag{
		Name:  "disable-duties-v2",
		Usage: "Forces use of get duties endpoint instead of v2.",
	}

	// EnableWebFlag enables controlling the validator client via the Prysm web ui. This is a work in progress.
	EnableWebFlag = &cli.BoolFlag{
		Name:  "web",
		Usage: "(Work in progress): Enables the web portal for the validator client.",
		Value: false,
	}
	// deprecatedDisableLastEpochTargets is a flag to disable processing of attestations for old blocks.
	deprecatedDisableLastEpochTargets = &cli.BoolFlag{
		Name:  "disable-last-epoch-targets",
		Usage: "Deprecated: disables processing of last epoch targets.",
	}
	// ignoreUnviableAttestations flag to skip attestations whose target state is not viable with respect to head (from lagging nodes).
	ignoreUnviableAttestations = &cli.BoolFlag{
		Name:  "ignore-unviable-attestations",
		Usage: "Ignores attestations whose target state is not viable with respect to the current head (avoid expensive state replay from lagging attesters).",
	}
	disableTrackEquivocations = &cli.BoolFlag{
		Name:  "disable-track-equivocations",
		Usage: "Disables recording proposer equivocations observed on gossip into forkchoice.",
	}
	// submitBlacklistedBuilderBids lets a builder broadcast its own bids even while this node's
	// circuit breaker has it blacklisted. Testing only: peers still ignore the bid on gossip.
	submitBlacklistedBuilderBids = &cli.BoolFlag{
		Name:   "submit-blacklisted-builder-bids",
		Usage:  "Skips the builder circuit breaker check when submitting a signed execution payload bid, so a blacklisted builder still broadcasts its bid. For testing only.",
		Hidden: true,
	}
	disableBuilderRelayCircuitBreaker = &cli.BoolFlag{
		Name:  "disable-builder-relay-circuit-breaker",
		Usage: "Stops the builder circuit breaker from tracking which builders each direct connection endpoint serves, so a failing builder no longer bans the endpoints serving it.",
	}
)

// devModeFlags holds list of flags that are set when development mode is on.
var devModeFlags = []cli.Flag{
	backfill.EnableExperimentalBackfill,
}

// ValidatorFlags contains a list of all the feature flags that apply to the validator client.
var ValidatorFlags = append(deprecatedFlags, []cli.Flag{
	writeWalletPasswordOnWebOnboarding,
	HoleskyTestnet,
	SepoliaTestnet,
	HoodiTestnet,
	Mainnet,
	dynamicKeyReloadDebounceInterval,
	disableAttestTimely,
	disableDutyAwareShutdown,
	enableSlashingProtectionPruning,
	EnableMinimalSlashingProtection,
	enableDoppelGangerProtection,
	EnableBeaconRESTApi,
	DisableDutiesV2,
	EnableWebFlag,
}...)

// E2EValidatorFlags contains a list of the validator feature flags to be tested in E2E.
var E2EValidatorFlags = []string{
	"--enable-doppelganger",
}

// BeaconChainFlags contains a list of all the feature flags that apply to the beacon-chain client.
var BeaconChainFlags = combinedFlags([]cli.Flag{
	DevModeFlag,
	saveInvalidBlockTempFlag,
	saveInvalidBlobTempFlag,
	disableGRPCConnectionLogging,
	HoleskyTestnet,
	SepoliaTestnet,
	HoodiTestnet,
	Mainnet,
	disablePeerScorer,
	disableBroadcastSlashingFlag,
	disableStakinContractCheck,
	SaveFullExecutionPayloads,
	enableStartupOptimistic,
	ignoreUnviableAttestations,
	disableTrackEquivocations,
	enableFullSSZDataLogging,
	disableVerboseSigVerification,
	enableProposerPreprocessing,
	prepareAllPayloads,
	aggregateFirstInterval,
	aggregateSecondInterval,
	aggregateThirdInterval,
	disableResourceManager,
	EnableLightClient,
	EnableSegmentedPayloadGossip,
	SeacastUplinkMbps,
	SeacastWholeCopies,
	EnableSegmentedAggregateGossip,
	SeacastAggregateRule,
	BlobSaveFsync,
	DisableQUIC,
	EnableDiscoveryReboot,
	enableExperimentalAttestationPool,
	enableFastConfirmation,
	EnableStateDiff,
	EnableArchive,
	reorgLatePayloads,
	forceHeadFlag,
	blacklistRoots,
	enableHashtree,
	submitBlacklistedBuilderBids,
	disableBuilderRelayCircuitBreaker,
}, deprecatedBeaconFlags, deprecatedFlags, upcomingDeprecation)

func combinedFlags(flags ...[]cli.Flag) []cli.Flag {
	if len(flags) == 0 {
		return []cli.Flag{}
	}
	collected := flags[0]
	for _, f := range flags[1:] {
		collected = append(collected, f...)
	}
	return collected
}

// E2EBeaconChainFlags contains a list of the beacon chain feature flags to be tested in E2E.
var E2EBeaconChainFlags = []string{
	"--dev",
}

// NetworkFlags contains a list of network flags.
var NetworkFlags = []cli.Flag{
	Mainnet,
	SepoliaTestnet,
	HoleskyTestnet,
	HoodiTestnet,
}
