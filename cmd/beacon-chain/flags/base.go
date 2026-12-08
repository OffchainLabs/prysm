// Package flags defines beacon-node specific runtime flags for
// setting important values such as ports, eth1 endpoints, and more.
package flags

import (
	"fmt"
	"strings"

	"github.com/OffchainLabs/prysm/v7/cmd"
	"github.com/OffchainLabs/prysm/v7/config/features"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/urfave/cli/v2"
)

var (
	DefaultWebDomains        = []string{"http://localhost:4200", "http://127.0.0.1:4200", "http://0.0.0.0:4200"}
	DefaultHTTPServerDomains = []string{"http://localhost:7500", "http://127.0.0.1:7500", "http://0.0.0.0:7500"}
	DefaultHTTPCorsDomains   = func() []string {
		s := []string{"http://localhost:3000", "http://0.0.0.0:3000", "http://127.0.0.1:3000"}
		s = append(s, DefaultWebDomains...)
		s = append(s, DefaultHTTPServerDomains...)
		return s
	}()
)

var (
	// MevRelayEndpoint provides an HTTP access endpoint to a MEV builder network.
	MevRelayEndpoint = &cli.StringFlag{
		Name:  "http-mev-relay",
		Usage: "A MEV builder relay string http endpoint, this will be used to interact MEV builder network using API defined in: https://ethereum.github.io/builder-specs/#/Builder",
		Value: "",
	}

	// DisableBuilderSSZ turns off SSZ encoding for Builder APIs, falling back to JSON.
	DisableBuilderSSZ = &cli.BoolFlag{
		Name:  "disable-builder-ssz",
		Usage: "Disables SSZ encoding for Builder API requests and responses, using JSON instead.",
	}

	// PostponeShutdownForProposals delays a graceful shutdown while a connected
	// validator client still has an imminent block-proposal duty.
	PostponeShutdownForProposals = &cli.BoolFlag{
		Name: "postpone-shutdown-for-proposals",
		Usage: "On a graceful shutdown signal (SIGINT/SIGTERM, e.g. Ctrl-C on Linux), postpone shutdown if a connected " +
			"validator client must propose a block in the next 2 epochs. Send the signal again to force the node to stop immediately.",
	}

	MaxBuilderConsecutiveMissedSlots = &cli.IntFlag{
		Name:        "max-builder-consecutive-missed-slots",
		Usage:       "Number of consecutive skip slot to fallback from using relay/builder to local execution engine for block construction",
		DefaultText: fmt.Sprintf("%d", params.BeaconConfig().MaxBuilderConsecutiveMissedSlots),
	}
	MaxBuilderEpochMissedSlots = &cli.IntFlag{
		Name:        "max-builder-epoch-missed-slots",
		Usage:       "Number of total skip slot to fallback from using relay/builder to local execution engine for block construction in last epoch rolling window",
		DefaultText: fmt.Sprintf("%d", params.BeaconConfig().MaxBuilderEpochMissedSlots),
	}
	// LocalBlockValueBoost sets a percentage boost for local block construction while using a custom builder.
	LocalBlockValueBoost = &cli.Uint64Flag{
		Name: "local-block-value-boost",
		Usage: "A percentage boost for local block construction as a Uint64. This is used to prioritize local block construction over relay/builder block construction" +
			"Boost is an additional percentage to multiple local block value. Use builder block if: builder_bid_value * 100 > local_block_value * (local-block-value-boost + 100)",
		Value: 10,
	}
	// MinBuilderBid sets an absolute value for the builder bid that this
	// node will accept without reverting to local building
	MinBuilderBid = &cli.Uint64Flag{
		Name: "min-builder-bid",
		Usage: "An absolute value in Gwei that the builder bid has to have in order for this beacon node to use the builder's block. Anything less than this value" +
			" and the beacon will revert to local building.",
		Value: 0,
	}
	// MinBuilderDiff sets an absolute value for the difference between the
	// builder's bid and the local block value that this node will accept
	// without reverting to local building
	MinBuilderDiff = &cli.Uint64Flag{
		Name:  "min-builder-to-local-difference",
		Usage: "Minimum amount in Gwei by which the builder bid must exceed the local block value for the beacon node to use the builder's block. Otherwise, it builds locally.",
		Value: 0,
	}
	// BuilderHeaderTimeout bounds how long the beacon node waits for a builder relay `getHeader` response
	// before giving up and using the locally built block.
	BuilderHeaderTimeout = &cli.DurationFlag{
		Name:  "builder-header-timeout",
		Usage: "Timeout to use when fetching a block header from the builder API, as a duration (e.g. 1s, 2s, 2500ms). Must be greater than 0. Only effective up to the Fulu fork.",
		Value: params.BeaconConfig().BuilderHeaderTimeout,
	}
	// BuilderAllowedFailures and the flags below tune the Gloas builder circuit breaker, which bans
	// builders that win an auction and then fail to reveal the payload.
	BuilderAllowedFailures = &cli.Uint64Flag{
		Name:  "builder-allowed-failures",
		Usage: "Number of payload delivery failures a builder is allowed before this node blacklists it.",
		Value: params.BeaconConfig().BuilderAllowedFailures,
	}
	BuilderCriticalFailures = &cli.Uint64Flag{
		Name:  "builder-critical-failures",
		Usage: "Failure count at which a builder earns the longer blacklist set by --builder-critical-blacklist-period.",
		Value: params.BeaconConfig().BuilderCriticalFailures,
	}
	BuilderBlacklistPeriod = &cli.Uint64Flag{
		Name:  "builder-blacklist-period",
		Usage: "Number of epochs a builder stays blacklisted on its first offense. Must be greater than 0.",
		Value: uint64(params.BeaconConfig().BuilderBlacklistPeriod),
	}
	BuilderCriticalBlacklistPeriod = &cli.Uint64Flag{
		Name:  "builder-critical-blacklist-period",
		Usage: "Number of epochs a builder stays blacklisted once it reaches --builder-critical-failures.",
		Value: uint64(params.BeaconConfig().BuilderCriticalBlacklistPeriod),
	}
	BuilderRelayBlacklistPeriod = &cli.Uint64Flag{
		Name:  "builder-relay-blacklist-period",
		Usage: "Maximum number of epochs a direct connection endpoint stays banned for serving a builder that failed to reveal a payload. Never exceeds the offending builder's own blacklist.",
		Value: uint64(params.BeaconConfig().BuilderRelayBlacklistPeriod),
	}
	BuilderFailureBackOffPeriod = &cli.Uint64Flag{
		Name:  "builder-failure-backoff-period",
		Usage: "Number of epochs without a failure after which a builder's failure counter resets to zero.",
		Value: uint64(params.BeaconConfig().BuilderFailureBackOffPeriod),
	}
	BuilderCriticalFailedBuilders = &cli.Uint64Flag{
		Name:  "builder-critical-failed-builders",
		Usage: "Number of concurrently blacklisted builders that forces this node to fall back to self-building. Must be greater than 0.",
		Value: params.BeaconConfig().BuilderCriticalFailedBuilders,
	}
	// BuilderBidTimeout bounds how long the beacon node waits for builder relays to return
	// execution payload bids before giving up and using the P2P bid or a self-built payload.
	BuilderBidTimeout = &cli.DurationFlag{
		Name:  "builder-bid-timeout",
		Usage: "Timeout to use when fetching execution payload bids from the builder API, as a duration (e.g. 600ms, 1s). Must be greater than 0. Only effective from the Gloas fork onward.",
		Value: params.BeaconConfig().BuilderBidTimeout,
	}
	// ExecutionEngineEndpoint provides an HTTP access endpoint to connect to an execution client on the execution layer
	ExecutionEngineEndpoint = &cli.StringFlag{
		Name:  "execution-endpoint",
		Usage: "An execution client http endpoint. Can contain auth header as well in the format",
		Value: "http://localhost:8551",
	}
	// ExecutionEngineHeaders defines a list of HTTP headers to send with all execution client requests.
	ExecutionEngineHeaders = &cli.StringFlag{
		Name: "execution-headers",
		Usage: "A comma separated list of key value pairs to pass as HTTP headers for all execution " +
			"client calls. Example: --execution-headers=key1=value1,key2=value2",
	}
	// ExecutionJWTSecretFlag provides a path to a file containing a hex-encoded string representing a 32 byte secret
	// used to authenticate with an execution node via HTTP. This is required if using an HTTP connection, otherwise all requests
	// to execution nodes for consensus-related calls will fail. This is not required if using an IPC connection.
	ExecutionJWTSecretFlag = &cli.StringFlag{
		Name: "jwt-secret",
		Usage: "REQUIRED if connecting to an execution node via HTTP. Provides a path to a file containing " +
			"a hex-encoded string representing a 32 byte secret used for authentication with an execution node via " +
			"HTTP. If this is not set, all requests to execution nodes via HTTP for consensus-related calls will " +
			"fail, which will prevent your validators from performing their duties. " +
			"This is not required if using an IPC connection.",
		Value: "",
	}
	// JwtId is the id field of the JWT claims. The consensus layer client MAY use this to communicate a unique identifier for the individual consensus layer client
	JwtId = &cli.StringFlag{
		Name:  "jwt-id",
		Usage: "JWT claims id. Could be used to identify the client",
	}
	// DepositContractFlag defines a flag for the deposit contract address.
	DepositContractFlag = &cli.StringFlag{
		Name:  "deposit-contract",
		Usage: "Deposit contract address. Beacon chain node will listen logs coming from the deposit contract to determine when validator is eligible to participate.",
		Value: params.BeaconConfig().DepositContractAddress,
	}
	// RPCHost defines the host on which the RPC server should listen.
	RPCHost = &cli.StringFlag{
		Name:  "rpc-host",
		Usage: "Host on which the RPC server should listen",
		Value: "127.0.0.1",
	}
	// RPCPort defines a beacon node RPC port to open.
	RPCPort = &cli.IntFlag{
		Name:  "rpc-port",
		Usage: "RPC port exposed by a beacon node",
		Value: 4000,
	}
	// MonitoringPortFlag defines the http port used to serve prometheus metrics.
	MonitoringPortFlag = &cli.IntFlag{
		Name:  "monitoring-port",
		Usage: "Port used to listening and respond metrics for Prometheus.",
		Value: 8080,
	}
	// CertFlag defines a flag for the node's TLS certificate.
	CertFlag = &cli.StringFlag{
		Name:  "tls-cert",
		Usage: "Certificate for secure gRPC. Pass this and the tls-key flag in order to use gRPC securely.",
	}
	// KeyFlag defines a flag for the node's TLS key.
	KeyFlag = &cli.StringFlag{
		Name:  "tls-key",
		Usage: "Key for secure gRPC. Pass this and the tls-cert flag in order to use gRPC securely.",
	}
	// HTTPServerHost specifies a HTTP server host for the validator client.
	HTTPServerHost = &cli.StringFlag{
		Name:    "http-host",
		Usage:   "Host on which the HTTP server runs on.",
		Value:   "127.0.0.1",
		Aliases: []string{"grpc-gateway-host"},
	}
	// HTTPServerPort enables a REST server port to be exposed for the validator client.
	HTTPServerPort = &cli.IntFlag{
		Name:    "http-port",
		Usage:   "Port on which the HTTP server runs on.",
		Value:   3500,
		Aliases: []string{"grpc-gateway-port"},
	}
	// HTTPServerCorsDomain serves preflight requests when serving HTTP.
	HTTPServerCorsDomain = &cli.StringFlag{
		Name:    "http-cors-domain",
		Usage:   "Comma separated list of domains from which to accept cross origin requests.",
		Value:   strings.Join(DefaultHTTPCorsDomains, ", "),
		Aliases: []string{"grpc-gateway-corsdomain"},
	}

	// MinSyncPeers specifies the required number of successful peer handshakes in order
	// to start syncing with external peers.
	MinSyncPeers = &cli.IntFlag{
		Name:  "min-sync-peers",
		Usage: "The required number of valid peers to connect with before syncing.",
		Value: 3,
	}
	// ContractDeploymentBlock is the block in which the eth1 deposit contract was deployed.
	ContractDeploymentBlock = &cli.IntFlag{
		Name:  "contract-deployment-block",
		Usage: "The eth1 block in which the deposit contract was deployed.",
		Value: 11184524,
	}
	// SetGCPercent is the percentage of current live allocations at which the garbage collector is to run.
	SetGCPercent = &cli.IntFlag{
		Name:  "gc-percent",
		Usage: "The percentage of freshly allocated data to live data on which the gc will be run again.",
		Value: 100,
	}
	// SlotsPerArchivedPoint specifies the number of slots between the archived points, to save beacon state in the cold
	// section of beaconDB.
	SlotsPerArchivedPoint = &cli.IntFlag{
		Name:  "slots-per-archive-point",
		Usage: "The slot durations of when an archived state gets saved in the beaconDB.",
		Value: 2048,
	}
	// BlockBatchLimit specifies the requested block batch size.
	BlockBatchLimit = &cli.IntFlag{
		Name:  "block-batch-limit",
		Usage: "The amount of blocks the local peer is bounded to request and respond to in a batch. Maximum 128",
		Value: 64,
	}
	// BlockBatchLimitBurstFactor specifies the factor by which block batch size may increase.
	BlockBatchLimitBurstFactor = &cli.IntFlag{
		Name:  "block-batch-limit-burst-factor",
		Usage: "The factor by which block batch limit may increase on burst.",
		Value: 2,
	}
	// BlobBatchLimit specifies the requested blob batch size.
	BlobBatchLimit = &cli.IntFlag{
		Name:  "blob-batch-limit",
		Usage: "The amount of blobs the local peer is bounded to request and respond to in a batch.",
		Value: 384,
	}
	// BlobBatchLimitBurstFactor specifies the factor by which blob batch size may increase.
	BlobBatchLimitBurstFactor = &cli.IntFlag{
		Name:  "blob-batch-limit-burst-factor",
		Usage: "The factor by which blob batch limit may increase on burst.",
		Value: 3,
	}
	// DataColumnBatchLimit specifies the requested data column batch size.
	DataColumnBatchLimit = &cli.IntFlag{
		Name:  "data-column-batch-limit",
		Usage: "The amount of data columns the local peer is bounded to request and respond to in a batch.",
		Value: 4096,
	}
	// DataColumnBatchLimitBurstFactor specifies the factor by which data column batch size may increase.
	DataColumnBatchLimitBurstFactor = &cli.IntFlag{
		Name:  "data-column-batch-limit-burst-factor",
		Usage: "The factor by which data column batch limit may increase on burst.",
		Value: 4,
	}
	// DisableDebugRPCEndpoints disables the debug Beacon API namespace.
	DisableDebugRPCEndpoints = &cli.BoolFlag{
		Name:  "disable-debug-rpc-endpoints",
		Usage: "Disables the debug Beacon API namespace.",
	}
	// SubscribeToAllSubnets defines a flag to specify whether to subscribe to all possible attestation/sync subnets or not.
	SubscribeToAllSubnets = &cli.BoolFlag{
		Name:  "subscribe-all-subnets",
		Usage: "Subscribe to all possible attestation and sync subnets.",
	}
	// HistoricalSlasherNode is a set of beacon node flags required for performing historical detection with a slasher.
	HistoricalSlasherNode = &cli.BoolFlag{
		Name:  "historical-slasher-node",
		Usage: "Enables required flags for serving historical data to a slasher client. Results in additional storage usage",
	}
	// ChainID defines a flag to set the chain id. If none is set, it derives this value from NetworkConfig
	ChainID = &cli.Uint64Flag{
		Name:  "chain-id",
		Usage: "Sets the chain id of the beacon chain",
	}
	// NetworkID defines a flag to set the network id. If none is set, it derives this value from NetworkConfig
	NetworkID = &cli.Uint64Flag{
		Name:  "network-id",
		Usage: "Sets the network id of the beacon chain.",
	}
	// EngineEndpointTimeoutSeconds defines the seconds to wait before timing out engine endpoints with execution payload execution semantics (newPayload, forkchoiceUpdated).
	// If this flag is not used then default will be used as defined here:
	// https://github.com/ethereum/execution-apis/blob/main/src/engine/specification.md#core
	EngineEndpointTimeoutSeconds = &cli.Uint64Flag{
		Name:  "engine-endpoint-timeout-seconds",
		Usage: "Sets the execution engine timeout (seconds) for execution payload semantics (forkchoiceUpdated, newPayload)",
	}
	// Eth1HeaderReqLimit defines a flag to set the maximum number of headers that a deposit log query can fetch. If none is set, 1000 will be the limit.
	Eth1HeaderReqLimit = &cli.Uint64Flag{
		Name:  "eth1-header-req-limit",
		Usage: "Sets the maximum number of headers that a deposit log query can fetch.",
		Value: uint64(1000),
	}

	// WeakSubjectivityCheckpoint defines the weak subjectivity checkpoint the node must sync through to defend against long range attacks.
	WeakSubjectivityCheckpoint = &cli.StringFlag{
		Name: "weak-subjectivity-checkpoint",
		Usage: "Input in `block_root:epoch_number` format." +
			" This guarantees that syncing leads to the given Weak Subjectivity Checkpoint along the canonical chain. " +
			"If such a sync is not possible, the node will treat it as a critical and irrecoverable failure",
		Value: "",
	}
	// MinPeersPerSubnet defines a flag to set the minimum number of peers that a node will attempt to peer with for a subnet.
	MinPeersPerSubnet = &cli.Uint64Flag{
		Name:  "minimum-peers-per-subnet",
		Usage: "Sets the minimum number of peers that a node will attempt to peer with that are subscribed to a subnet.",
		Value: 6,
	}
	// MaxConcurrentDials defines a flag to set the maximum number of peers that a node will attempt to dial with from discovery.
	MaxConcurrentDials = &cli.Uint64Flag{
		Name: "max-concurrent-dials",
		Usage: "Sets the maximum number of peers that a node will attempt to dial with from discovery. By default we will dials as " +
			"many peers as possible.",
	}
	// SuggestedFeeRecipient specifies the fee recipient for the transaction fees.
	SuggestedFeeRecipient = &cli.StringFlag{
		Name:  "suggested-fee-recipient",
		Usage: "Post bellatrix, this address will receive the transaction fees produced by any blocks from this node. Default to junk whilst bellatrix is in development state. Validator client can override this value through the preparebeaconproposer api.",
		Value: params.BeaconConfig().EthBurnAddressHex,
	}
	// TerminalTotalDifficultyOverride specifies the total difficulty to manual overrides the `TERMINAL_TOTAL_DIFFICULTY` parameter.
	TerminalTotalDifficultyOverride = &cli.StringFlag{
		Name: "terminal-total-difficulty-override",
		Usage: "Sets the total difficulty to manual overrides the default TERMINAL_TOTAL_DIFFICULTY value. " +
			"WARNING: This flag should be used only if you have a clear understanding that community has decided to override the terminal difficulty. " +
			"Incorrect usage will result in your node experience consensus failure.",
	}
	// TerminalBlockHashOverride specifies the terminal block hash to manual overrides the `TERMINAL_BLOCK_HASH` parameter.
	TerminalBlockHashOverride = &cli.StringFlag{
		Name: "terminal-block-hash-override",
		Usage: "Sets the block hash to manual overrides the default TERMINAL_BLOCK_HASH value. " +
			"WARNING: This flag should be used only if you have a clear understanding that community has decided to override the terminal block hash. " +
			"Incorrect usage will result in your node experience consensus failure.",
	}
	// TerminalBlockHashActivationEpochOverride specifies the terminal block hash epoch to manual overrides the `TERMINAL_BLOCK_HASH_ACTIVATION_EPOCH` parameter.
	TerminalBlockHashActivationEpochOverride = &cli.Uint64Flag{
		Name: "terminal-block-hash-epoch-override",
		Usage: "Sets the block hash epoch to manual overrides the default TERMINAL_BLOCK_HASH_ACTIVATION_EPOCH value. " +
			"WARNING: This flag should be used only if you have a clear understanding that community has decided to override the terminal block hash activation epoch. " +
			"Incorrect usage will result in your node experience consensus failure.",
	}
	PQProverThreads = &cli.IntFlag{
		Name:  "pq-prover-threads",
		Usage: "Threads of the leanVM prover that builds attestation proofs on a PQ network. Zero means one per physical core.",
	}
	PQMeasurement = &cli.BoolFlag{
		Name:  "pq-measurement",
		Usage: "Runs PQ timing experiments on a beacon node with no validators. It joins every attestation subnet, proves one committee and merges one block proof every three slots from live gossip, and never publishes the result.",
	}
	PQTimingOutput = &cli.StringFlag{
		Name:  "pq-timing-output",
		Usage: "Directory for local PQ timing events, one folder per run. With --pq-measurement it defaults to pq-timing under the data directory.",
	}
	TelemetryEvents = &cli.StringFlag{
		Name: "telemetry-events",
		Usage: "Comma-separated measurement event families to export as OpenTelemetry log records, without spaces. pq, cl, cl-ptc and cl-attestation are defined. " +
			"The exporter is configured with the standard OTEL_EXPORTER_OTLP_LOGS_* variables, over grpc by default or http/protobuf, " +
			"and OTEL_RESOURCE_ATTRIBUTES must set eth.node.id.",
	}
	TelemetryPTCSlots = &cli.StringFlag{
		Name:  "telemetry-ptc-slots",
		Usage: "Comma-separated zero-based slot positions in the epoch whose PTC votes the cl-ptc telemetry profile measures, for example 6,10,18,26. Every slot is measured when the flag is not set. Needs cl-ptc in --telemetry-events.",
	}
	TelemetryAttestationSlots = &cli.StringFlag{
		Name:  "telemetry-attestation-slots",
		Usage: "Comma-separated zero-based slot positions in the epoch whose individual attestations the cl-attestation telemetry profile measures, for example 4,8,16,24. Every slot is measured when the flag is not set. Needs cl-attestation in --telemetry-events.",
	}
	// SlasherDirFlag defines a path on disk where the slasher database is stored.
	SlasherDirFlag = &cli.StringFlag{
		Name:  "slasher-datadir",
		Usage: "Directory for the slasher database",
		Value: cmd.DefaultDataDir(),
	}
	// SlasherFlag defines a flag to enable the beacon chain slasher.
	SlasherFlag = &cli.BoolFlag{
		Name:  "slasher",
		Usage: "Enables a slasher in the beacon node for detecting slashable offenses.",
	}
	// BeaconDBPruning enables the pruning of beacon db.
	BeaconDBPruning = &cli.BoolFlag{
		Name: "beacon-db-pruning",
		Usage: "Enables pruning of beacon db beyond MIN_EPOCHS_FOR_BLOCK_REQUESTS duration. This is an opt-in feature," +
			" and should only be enabled if operators doesn't require historical data.",
	}
	// PrunerRetentionEpochs defines the retention period for the pruner service in terms of epochs.
	PrunerRetentionEpochs = &cli.Uint64Flag{
		Name: "pruner-retention-epochs",
		Usage: "Specifies the retention period for the pruner service in terms of epochs. " +
			"If this value is less than MIN_EPOCHS_FOR_BLOCK_REQUESTS, it will be ignored.",
	}
	// Supernode custodies all data.
	Supernode = &cli.BoolFlag{
		Name:    "supernode",
		Aliases: []string{"subscribe-all-data-subnets"},
		Usage:   "Custodies all data. Cannot be used with --semi-supernode.",
	}
	// SemiSupernode custodies just enough data to serve the blobs and blob sidecars beacon API.
	SemiSupernode = &cli.BoolFlag{
		Name:  "semi-supernode",
		Usage: "Custodies just enough data to serve the blobs and blob sidecars beacon API. Cannot be used with --supernode.",
	}
	// BatchVerifierLimit sets the maximum number of signatures to batch verify at once.
	BatchVerifierLimit = &cli.IntFlag{
		Name:  "batch-verifier-limit",
		Usage: "Maximum number of signatures to batch verify at once for beacon attestation p2p gossip.",
		Value: 1000,
	}
	// StateDiffExponents defines the state diff tree hierarchy levels.
	StateDiffExponents = &cli.IntSliceFlag{
		Name:  "state-diff-exponents",
		Usage: "A comma-separated list of exponents (of 2) in decreasing order, defining the state diff hierarchy levels. The last exponent must be greater than or equal to 5.",
		Value: cli.NewIntSlice(21, 18, 16, 13, 11, 9, 5),
	}
	// ArchiveOriginState points at an ssz-serialized beacon state to anchor the archive at.
	ArchiveOriginState = &cli.PathFlag{
		Name: "archive-origin-state",
		Usage: "Path to an ssz-encoded beacon state at an epoch boundary slot, used as the oldest state an " +
			"archive node will hold. Defaults to the genesis state. Requires --" + features.EnableArchive.Name + ".",
	}
	// DisableEphemeralLogFile disables the size-capped debug log file.
	DisableEphemeralLogFile = &cli.BoolFlag{
		Name:  "disable-ephemeral-log-file",
		Usage: "Disables the debug log file written to <datadir>/logs. This file is rotated at 250 MB with one backup kept, so it holds at most ~500 MB of the most recent logs.",
		Value: false,
	}
	// DisableGetBlobsV2 disables the engine_getBlobsV2 usage.
	DisableGetBlobsV2 = &cli.BoolFlag{
		Name:   "disable-get-blobs-v2",
		Usage:  "Disables the engine_getBlobsV2 usage.",
		Hidden: true,
	}
	// DisablePartialDataColumns turns off cell-level dissemination for PeerDAS data columns, falling back to full column gossip.
	DisablePartialDataColumns = &cli.BoolFlag{
		Name:  "disable-partial-data-columns",
		Usage: "Disables cell-level dissemination for PeerDAS data columns, falling back to full column gossip.",
		Value: true,
	}
	// DisableGraffitiClientAppend disables appending consensus and execution client version info to the block graffiti.
	DisableGraffitiClientAppend = &cli.BoolFlag{
		Name:  "disable-graffiti-client-append",
		Usage: "Disables appending consensus and execution client version information to the block graffiti",
	}
)
