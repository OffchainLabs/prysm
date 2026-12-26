// Package beacon-chain defines the entire runtime of an Ethereum beacon node.
package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	runtimeDebug "runtime/debug"
	"strings"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/builder"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/node"
	"github.com/OffchainLabs/prysm/v7/cmd"
	blockchaincmd "github.com/OffchainLabs/prysm/v7/cmd/beacon-chain/blockchain"
	das "github.com/OffchainLabs/prysm/v7/cmd/beacon-chain/das"
	dasFlags "github.com/OffchainLabs/prysm/v7/cmd/beacon-chain/das/flags"
	dbcommands "github.com/OffchainLabs/prysm/v7/cmd/beacon-chain/db"
	"github.com/OffchainLabs/prysm/v7/cmd/beacon-chain/execution"
	"github.com/OffchainLabs/prysm/v7/cmd/beacon-chain/flags"
	"github.com/OffchainLabs/prysm/v7/cmd/beacon-chain/genesis"
	jwtcommands "github.com/OffchainLabs/prysm/v7/cmd/beacon-chain/jwt"
	"github.com/OffchainLabs/prysm/v7/cmd/beacon-chain/storage"
	backfill "github.com/OffchainLabs/prysm/v7/cmd/beacon-chain/sync/backfill"
	bflags "github.com/OffchainLabs/prysm/v7/cmd/beacon-chain/sync/backfill/flags"
	"github.com/OffchainLabs/prysm/v7/cmd/beacon-chain/sync/checkpoint"
	"github.com/OffchainLabs/prysm/v7/config/features"
	"github.com/OffchainLabs/prysm/v7/io/file"
	"github.com/OffchainLabs/prysm/v7/io/logs"
	"github.com/OffchainLabs/prysm/v7/monitoring/journald"
	"github.com/OffchainLabs/prysm/v7/runtime/debug"
	"github.com/OffchainLabs/prysm/v7/runtime/fdlimits"
	prefixed "github.com/OffchainLabs/prysm/v7/runtime/logging/logrus-prefixed-formatter"
	_ "github.com/OffchainLabs/prysm/v7/runtime/maxprocs"
	"github.com/OffchainLabs/prysm/v7/runtime/tos"
	"github.com/OffchainLabs/prysm/v7/runtime/version"
	gethlog "github.com/ethereum/go-ethereum/log"
	golog "github.com/ipfs/go-log/v2"
	joonix "github.com/joonix/log"
	"github.com/pkg/errors"
	"github.com/sirupsen/logrus"
	"github.com/urfave/cli/v2"
)

// gogcEnv is the environment variable the Go runtime reads its garbage collection target percentage from.
const gogcEnv = "GOGC"

var appFlags = []cli.Flag{
	flags.DepositContractFlag,
	flags.ExecutionEngineEndpoint,
	flags.ExecutionEngineHeaders,
	flags.ExecutionJWTSecretFlag,
	flags.RPCHost,
	flags.RPCPort,
	flags.CertFlag,
	flags.KeyFlag,
	flags.HTTPServerHost,
	flags.HTTPServerPort,
	flags.HTTPServerCorsDomain,
	flags.MinSyncPeers,
	flags.ContractDeploymentBlock,
	flags.SetGCPercent,
	flags.DisableSlotGC,
	flags.BlockBatchLimit,
	flags.BlockBatchLimitBurstFactor,
	flags.BlobBatchLimit,
	flags.BlobBatchLimitBurstFactor,
	flags.DataColumnBatchLimit,
	flags.DataColumnBatchLimitBurstFactor,
	flags.SlotsPerArchivedPoint,
	flags.DisableDebugRPCEndpoints,
	flags.SubscribeToAllSubnets,
	flags.Supernode,
	flags.SemiSupernode,
	flags.HistoricalSlasherNode,
	flags.ChainID,
	flags.NetworkID,
	flags.WeakSubjectivityCheckpoint,
	flags.Eth1HeaderReqLimit,
	flags.MinPeersPerSubnet,
	flags.MaxConcurrentDials,
	flags.SuggestedFeeRecipient,
	flags.TerminalTotalDifficultyOverride,
	flags.TerminalBlockHashOverride,
	flags.TerminalBlockHashActivationEpochOverride,
	flags.MevRelayEndpoint,
	flags.MaxBuilderEpochMissedSlots,
	flags.MaxBuilderConsecutiveMissedSlots,
	flags.EngineEndpointTimeoutSeconds,
	flags.LocalBlockValueBoost,
	flags.MinBuilderBid,
	flags.MinBuilderDiff,
	flags.BuilderHeaderTimeout,
	flags.BuilderAllowedFailures,
	flags.BuilderCriticalFailures,
	flags.BuilderBlacklistPeriod,
	flags.BuilderCriticalBlacklistPeriod,
	flags.BuilderRelayBlacklistPeriod,
	flags.BuilderFailureBackOffPeriod,
	flags.BuilderCriticalFailedBuilders,
	flags.BuilderBidTimeout,
	flags.BeaconDBPruning,
	flags.PrunerRetentionEpochs,
	flags.DisableBuilderSSZ,
	cmd.MinimalConfigFlag,
	cmd.E2EConfigFlag,
	cmd.RPCMaxPageSizeFlag,
	cmd.BootstrapNode,
	cmd.NoDiscovery,
	cmd.StaticPeers,
	cmd.RelayNode,
	cmd.P2PUDPPort,
	cmd.P2PQUICPort,
	cmd.P2PTCPPort,
	cmd.P2PIP,
	cmd.P2PHost,
	cmd.P2PHostDNS,
	cmd.P2PMaxPeers,
	cmd.P2PPrivKey,
	cmd.P2PStaticID,
	cmd.P2PAllowList,
	cmd.P2PDenyList,
	cmd.P2PColocationWhitelist,
	cmd.PubsubQueueSize,
	cmd.DataDirFlag,
	cmd.VerbosityFlag,
	cmd.LogVModuleFlag,
	cmd.EnableTracingFlag,
	cmd.TracingProcessNameFlag,
	cmd.TracingEndpointFlag,
	cmd.TraceSampleFractionFlag,
	cmd.MonitoringHostFlag,
	flags.MonitoringPortFlag,
	cmd.DisableMonitoringFlag,
	cmd.ClearDB,
	cmd.ForceClearDB,
	cmd.LogFormat,
	cmd.DisableLogColor,
	cmd.MaxGoroutines,
	debug.PProfFlag,
	debug.PProfAddrFlag,
	debug.PProfPortFlag,
	debug.MemProfileRateFlag,
	debug.BlockProfileRateFlag,
	debug.MutexProfileFractionFlag,
	cmd.LogFileName,
	cmd.EnableUPnPFlag,
	cmd.ConfigFileFlag,
	cmd.ChainConfigFileFlag,
	cmd.GrpcMaxCallRecvMsgSizeFlag,
	cmd.AcceptTosFlag,
	cmd.RestoreSourceFileFlag,
	cmd.RestoreTargetDirFlag,
	cmd.ValidatorMonitorIndicesFlag,
	cmd.ApiTimeoutFlag,
	checkpoint.BlockPath,
	checkpoint.StatePath,
	checkpoint.RemoteURL,
	genesis.StatePath,
	genesis.BeaconAPIURL,
	flags.SlasherDirFlag,
	flags.SlasherFlag,
	flags.JwtId,
	flags.DisableGetBlobsV2,
	flags.PostponeShutdownForProposals,
	storage.BlobStoragePathFlag,
	storage.DataColumnStoragePathFlag,
	storage.BlobStorageLayout,
	bflags.EnableExperimentalBackfill,
	bflags.BackfillBatchSize,
	bflags.BackfillWorkerCount,
	dasFlags.BackfillOldestSlot,
	dasFlags.BlobRetentionEpochFlag,
	flags.BatchVerifierLimit,
	flags.StateDiffExponents,
	flags.ArchiveOriginState,
	flags.DisableEphemeralLogFile,
	flags.DisablePartialDataColumns,
	flags.DisableGraffitiClientAppend,
}

func init() {
	appFlags = cmd.WrapFlags(append(appFlags, features.BeaconChainFlags...))
}

func before(ctx *cli.Context) error {
	// Load flags from config file, if specified.
	if err := cmd.LoadFlagsFromConfig(ctx, appFlags); err != nil {
		return errors.Wrap(err, "failed to load flags from config file")
	}

	// determine default log verbosity
	verbosity := ctx.String(cmd.VerbosityFlag.Name)
	verbosityLevel, err := logrus.ParseLevel(verbosity)
	if err != nil {
		return errors.Wrap(err, "failed to parse log verbosity")
	}

	// determine per package verbosity. if not set, maxLevel will be 0.
	vmoduleInput := strings.Join(ctx.StringSlice(cmd.LogVModuleFlag.Name), ",")
	vmodule, maxLevel, err := cmd.ParseVModule(vmoduleInput)
	if err != nil {
		return errors.Wrap(err, "failed to parse log vmodule")
	}

	// set the global logging level and data
	logs.SetLoggingLevelAndData(verbosityLevel, vmodule, maxLevel, ctx.Bool(flags.DisableEphemeralLogFile.Name))

	format := ctx.String(cmd.LogFormat.Name)
	switch format {
	case "text":
		// disabling logrus default output so we can control it via different hooks
		logrus.SetOutput(io.Discard)

		// create a custom formatter and hook for terminal output
		formatter := new(prefixed.TextFormatter)
		formatter.TimestampFormat = "2006-01-02 15:04:05.00"
		formatter.FullTimestamp = true
		formatter.ForceFormatting = true
		formatter.ForceColors = true
		formatter.DisableColors = ctx.Bool(cmd.DisableLogColor.Name)
		formatter.VModule = vmodule
		formatter.BaseVerbosity = verbosityLevel

		logrus.AddHook(&logs.WriterHook{
			Formatter:     formatter,
			Writer:        os.Stderr,
			AllowedLevels: logrus.AllLevels[:max(verbosityLevel, maxLevel)+1],
			Identifier:    logs.LogTargetUser,
		})
	case "fluentd":
		// disabling logrus default output so we can control it via hooks
		logrus.SetOutput(io.Discard)

		f := joonix.NewFormatter()
		if err := joonix.DisableTimestampFormat(f); err != nil {
			panic(err) // lint:nopanic -- This shouldn't happen, but crashing immediately at startup is OK.
		}

		logrus.AddHook(&logs.WriterHook{
			Formatter:     f,
			Writer:        os.Stderr,
			AllowedLevels: logrus.AllLevels[:verbosityLevel+1],
			Identifier:    logs.LogTargetUser,
		})
	case "json":
		// disabling logrus default output so we can control it via hooks
		logrus.SetOutput(io.Discard)
		logrus.AddHook(&logs.WriterHook{
			Formatter: &logrus.JSONFormatter{
				TimestampFormat: "2006-01-02 15:04:05.00",
			},
			Writer:        os.Stderr,
			AllowedLevels: logrus.AllLevels[:verbosityLevel+1],
			Identifier:    logs.LogTargetUser,
		})
	case "journald":
		if err := journald.Enable(verbosityLevel); err != nil {
			return err
		}
	default:
		return fmt.Errorf("unknown log format %s", format)
	}

	logFileName := ctx.String(cmd.LogFileName.Name)
	if logFileName != "" {
		if err := logs.ConfigurePersistentLogging(logFileName, format, verbosityLevel, vmodule); err != nil {
			log.WithError(err).Error("Failed to configuring logging to disk.")
		}
	}

	if !ctx.Bool(flags.DisableEphemeralLogFile.Name) {
		if err := logs.ConfigureEphemeralLogFile(ctx.String(cmd.DataDirFlag.Name), ctx.App.Name); err != nil {
			log.WithError(err).Error("Failed to configure debug log file")
		}
	}

	// Log Prysm version on startup. After initializing log-file and ephemeral log-file.
	log.WithFields(logrus.Fields{
		"version": version.Version(),
	}).Info("Prysm Beacon Chain started")

	if err := cmd.ExpandSingleEndpointIfFile(ctx, flags.ExecutionEngineEndpoint); err != nil {
		return errors.Wrap(err, "failed to expand single endpoint")
	}

	applyGCPercent(ctx)

	if err := debug.Setup(ctx); err != nil {
		return errors.Wrap(err, "failed to setup debug")
	}

	if err := fdlimits.SetMaxFdLimits(); err != nil {
		return errors.Wrap(err, "failed to set max fd limits")
	}

	if err := features.ValidateNetworkFlags(ctx); err != nil {
		return errors.Wrap(err, "provided multiple network flags")
	}

	return cmd.ValidateNoArgs(ctx)
}

func main() {
	// rctx = root context with cancellation.
	// note other instances of ctx in this func are *cli.Context.
	rctx, cancel := context.WithCancel(context.Background())
	app := cli.App{
		Name:    "beacon-chain",
		Usage:   "Ethereum beacon node",
		Authors: cmd.Authors,
		Action: func(ctx *cli.Context) error {
			if err := startNode(ctx, cancel); err != nil {
				log.Fatal(err.Error())
				return err
			}
			return nil
		},
		Version: version.Version(),
		Commands: []*cli.Command{
			dbcommands.Commands,
			jwtcommands.Commands,
			cmd.CompletionCommand("beacon-chain"),
		},
		Flags:                appFlags,
		Before:               before,
		EnableBashCompletion: true,
	}

	defer func() {
		if x := recover(); x != nil {
			log.Errorf("Runtime panic: %v\n%v", x, string(runtimeDebug.Stack()))
			panic(x) // lint:nopanic -- This is just resurfacing the original panic.
		}
	}()

	if err := app.RunContext(rctx, os.Args); err != nil {
		log.Error(err.Error())
	}
}

func startNode(ctx *cli.Context, cancel context.CancelFunc) error {
	// Fix data dir for Windows users.
	outdatedDataDir := filepath.Join(file.HomeDir(), "AppData", "Roaming", "Eth2")
	currentDataDir := ctx.String(cmd.DataDirFlag.Name)
	if err := cmd.FixDefaultDataDir(outdatedDataDir, currentDataDir); err != nil {
		return err
	}

	// verify if ToS accepted
	if err := tos.VerifyTosAcceptedOrPrompt(ctx); err != nil {
		return err
	}

	verbosity := ctx.String(cmd.VerbosityFlag.Name)
	level, err := logrus.ParseLevel(verbosity)
	if err != nil {
		return err
	}

	// Set libp2p logger to only panic logs for the info level.
	golog.SetAllLoggers(golog.LevelPanic)

	if level == logrus.DebugLevel {
		// Set libp2p logger to error logs for the debug level.
		golog.SetAllLoggers(golog.LevelError)
	}
	if level == logrus.TraceLevel {
		// libp2p specific logging.
		golog.SetAllLoggers(golog.LevelDebug)
		// Geth specific logging.
		gethlog.SetDefault(gethlog.NewLogger(gethlog.NewTerminalHandlerWithLevel(os.Stderr, gethlog.LvlTrace, true)))
	}

	blockchainFlagOpts, err := blockchaincmd.FlagOptions(ctx)
	if err != nil {
		return err
	}
	executionFlagOpts, err := execution.FlagOptions(ctx)
	if err != nil {
		return err
	}
	builderFlagOpts, err := builder.FlagOptions(ctx)
	if err != nil {
		return err
	}
	opts := []node.Option{
		node.WithBlockchainFlagOptions(blockchainFlagOpts),
		node.WithExecutionChainOptions(executionFlagOpts),
		node.WithBuilderFlagOptions(builderFlagOpts),
	}

	optFuncs := []func(*cli.Context) ([]node.Option, error){
		genesis.BeaconNodeOptions,
		checkpoint.BeaconNodeOptions,
		storage.BeaconNodeOptions,
		backfill.BeaconNodeOptions,
		das.BeaconNodeOptions,
	}

	beacon, err := node.New(ctx, cancel, optFuncs, opts...)
	if err != nil {
		return fmt.Errorf("unable to start beacon node: %w", err)
	}
	beacon.Start()
	return nil
}

// applyGCPercent sets the garbage collection target percentage to the value of the flag.
// The GOGC environment variable wins over the default value of the flag, but not over an explicit one.
func applyGCPercent(ctx *cli.Context) {
	if !ctx.IsSet(flags.SetGCPercent.Name) && os.Getenv(gogcEnv) != "" {
		return
	}

	runtimeDebug.SetGCPercent(ctx.Int(flags.SetGCPercent.Name))
}
