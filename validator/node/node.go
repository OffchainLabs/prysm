// Package node is the main process which handles the lifecycle of
// the runtime services in a validator client process, gracefully shutting
// everything down upon close.
package node

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/OffchainLabs/prysm/v7/api"
	"github.com/OffchainLabs/prysm/v7/api/rest"
	"github.com/OffchainLabs/prysm/v7/api/server/middleware"
	"github.com/OffchainLabs/prysm/v7/api/server/structs"
	"github.com/OffchainLabs/prysm/v7/async/event"
	"github.com/OffchainLabs/prysm/v7/cmd"
	"github.com/OffchainLabs/prysm/v7/cmd/validator/flags"
	"github.com/OffchainLabs/prysm/v7/config/features"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/config/proposer"
	"github.com/OffchainLabs/prysm/v7/config/proposer/loader"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/io/file"
	"github.com/OffchainLabs/prysm/v7/monitoring/prometheus"
	"github.com/OffchainLabs/prysm/v7/monitoring/tracing"
	"github.com/OffchainLabs/prysm/v7/network/httputil"
	"github.com/OffchainLabs/prysm/v7/runtime"
	"github.com/OffchainLabs/prysm/v7/runtime/prereqs"
	"github.com/OffchainLabs/prysm/v7/time/slots"
	"github.com/OffchainLabs/prysm/v7/validator/accounts/wallet"
	"github.com/OffchainLabs/prysm/v7/validator/client"
	"github.com/OffchainLabs/prysm/v7/validator/db"
	"github.com/OffchainLabs/prysm/v7/validator/db/filesystem"
	"github.com/OffchainLabs/prysm/v7/validator/db/iface"
	"github.com/OffchainLabs/prysm/v7/validator/db/kv"
	g "github.com/OffchainLabs/prysm/v7/validator/graffiti"
	remoteweb3signer "github.com/OffchainLabs/prysm/v7/validator/keymanager/remote-web3signer"
	"github.com/OffchainLabs/prysm/v7/validator/rpc"
	"github.com/pkg/errors"
	"github.com/sirupsen/logrus"
	"github.com/urfave/cli/v2"
)

const (
	pqForkGenesisTimeout    = 30 * time.Second // Timeout of a genesis request to know if the PQ fork is active.
	pqForkGenesisRetryDelay = 5 * time.Second  // Delay between genesis requests while the beacon node does not answer.
)

// ValidatorClient defines an instance of an Ethereum validator that manages
// the entire lifecycle of services attached to it participating in proof of stake.
type ValidatorClient struct {
	cliCtx                *cli.Context
	ctx                   context.Context
	cancel                context.CancelFunc
	db                    iface.ValidatorDB
	services              *runtime.ServiceRegistry // Lifecycle and service store.
	lock                  sync.RWMutex
	wallet                *wallet.Wallet
	walletInitializedFeed *event.Feed
	stop                  chan struct{} // Channel to wait for termination notifications.
	once                  sync.Once
}

// NewValidatorClient creates a new instance of the Prysm validator client.
func NewValidatorClient(cliCtx *cli.Context) (*ValidatorClient, error) {
	// TODO(#9883) - Maybe we can pass in a new validator client config instead of the cliCTX to abstract away the use of flags here .
	if err := tracing.Setup(
		cliCtx.Context,
		"validator", // service name
		cliCtx.String(cmd.TracingProcessNameFlag.Name),
		cliCtx.String(cmd.TracingEndpointFlag.Name),
		cliCtx.Float64(cmd.TraceSampleFractionFlag.Name),
		cliCtx.Bool(cmd.EnableTracingFlag.Name),
	); err != nil {
		return nil, err
	}

	// Warn if user's platform is not supported
	prereqs.WarnIfPlatformNotSupported(cliCtx.Context)

	if err := features.ConfigureValidator(cliCtx); err != nil {
		return nil, err
	}
	if err := cmd.ConfigureValidator(cliCtx); err != nil {
		return nil, err
	}

	if cliCtx.IsSet(cmd.ChainConfigFileFlag.Name) {
		chainConfigFileName := cliCtx.String(cmd.ChainConfigFileFlag.Name)
		if err := params.LoadChainConfigFile(chainConfigFileName, nil); err != nil {
			return nil, err
		}
	}

	w, err := getWallet(cliCtx)
	if err != nil {
		return nil, err
	}

	registry := runtime.NewServiceRegistry()
	ctx, cancel := context.WithCancel(cliCtx.Context)
	validatorClient := &ValidatorClient{
		cliCtx:                cliCtx,
		ctx:                   ctx,
		cancel:                cancel,
		services:              registry,
		wallet:                w,
		walletInitializedFeed: new(event.Feed),
		stop:                  make(chan struct{}),
	}

	if err := validatorClient.initializeDB(cliCtx); err != nil {
		return nil, errors.Wrapf(err, "could not initialize database")
	}

	if err := validatorClient.registerServices(cliCtx); err != nil {
		return nil, err
	}

	return validatorClient, nil
}

// Start every service in the validator client.
func (c *ValidatorClient) Start() {
	c.lock.Lock()

	c.services.StartAll()

	stop := c.stop
	c.lock.Unlock()

	go func() {
		sigc := make(chan os.Signal, 1)
		signal.Notify(sigc, syscall.SIGINT, syscall.SIGTERM)
		defer signal.Stop(sigc)
		<-sigc

		log.Info("Got interrupt, shutting down...")
		c.shutdown(sigc)

		for i := 10; i > 0; i-- {
			<-sigc
			if i > 1 {
				log.WithField("times", i-1).Info("Already shutting down, interrupt more to panic.")
			}
		}
		panic("Panic closing the validator client") // lint:nopanic -- Panic is requested by user.
	}()

	// Wait for stop channel to be closed.
	<-stop
}

// shutdown closes the validator client. Unless disabled, it first waits for the moment in the slot
// where a restart would not miss any rewarded duty. It returns early on another interrupt, which
// closes the validator client immediately.
func (c *ValidatorClient) shutdown(sigc <-chan os.Signal) {
	if features.Get().DisableDutyAwareShutdown {
		go c.Close()
		return
	}

	ctx, cancel := context.WithCancel(c.ctx)

	go func() {
		c.waitForDutyAwareShutdown(ctx)
		c.Close()
	}()

	<-sigc
	log.Info("Got interrupt, shutting down immediately...")
	cancel()
}

// waitForDutyAwareShutdown blocks until the validator client can be stopped and restarted
// without missing any rewarded duty, or until the context is done.
func (c *ValidatorClient) waitForDutyAwareShutdown(ctx context.Context) {
	var vs *client.ValidatorService
	if err := c.services.FetchService(&vs); err != nil {
		log.WithError(err).Debug("Could not fetch validator service, stopping immediately")
		return
	}

	vs.WaitForDutyAwareShutdown(ctx)
}

// Close handles graceful shutdown of the system.
func (c *ValidatorClient) Close() {
	c.once.Do(func() { // runs exactly one time
		c.lock.Lock()
		defer c.lock.Unlock()

		c.services.StopAll()
		log.Info("Stopping Prysm validator")
		c.cancel()
		close(c.stop)
	})
}

// checkLegacyDatabaseLocation checks is a database exists in the specified location.
// If it does not, it checks if a database exists in the legacy location.
// If it does, it returns the legacy location.
func (c *ValidatorClient) getLegacyDatabaseLocation(
	isWeb3SignerURLFlagSet bool,
	dataDir string,
	dataFile string,
	walletDir string,
) (string, string, error) {
	exists, err := file.Exists(dataFile, file.Regular)
	if err != nil {
		return "", "", errors.Wrapf(err, "could not check if file exists: %s", dataFile)
	}

	if dataDir != cmd.DefaultDataDir() || exists || (c.wallet == nil && !isWeb3SignerURLFlagSet) {
		return dataDir, dataFile, nil
	}

	// We look in the previous, legacy directories.
	// See https://github.com/prysmaticlabs/prysm/issues/13391
	legacyDataDir := walletDir
	if !isWeb3SignerURLFlagSet {
		legacyDataDir = c.wallet.AccountsDir()
	}

	legacyDataFile := filepath.Join(legacyDataDir, kv.ProtectionDbFileName)

	legacyDataFileExists, err := file.Exists(legacyDataFile, file.Regular)
	if err != nil {
		return "", "", errors.Wrapf(err, "could not check if file exists: %s", legacyDataFile)
	}

	if legacyDataFileExists {
		log.Infof(`Database not found in the --datadir directory (%s)
		but found in the --wallet-dir directory (%s),
		which was the legacy default.
		The next time you run the validator client without a database,
		it will be created into the --datadir directory (%s).
		To silence this message, you can move the database from (%s)
		to (%s).`,
			dataDir, legacyDataDir, dataDir, legacyDataFile, dataFile)

		dataDir = legacyDataDir
		dataFile = legacyDataFile
	}

	return dataDir, dataFile, nil
}

func getWallet(cliCtx *cli.Context) (*wallet.Wallet, error) {
	if cliCtx.IsSet(flags.Web3SignerURLFlag.Name) {
		log.Info("No Prysm wallet required for web3signer validation")
		return nil, nil
	}

	if err := setWalletPasswordFilePath(cliCtx); err != nil {
		return nil, errors.Wrap(err, "could not read wallet password file")
	}
	w, err := wallet.OpenWalletOrElseCli(cliCtx, func(cliCtx *cli.Context) (*wallet.Wallet, error) {
		// handle nil wallet in key manager initialization, give a chance for user to create a wallet
		return nil, nil
	})
	if err != nil {
		return nil, errors.Wrap(err, "could not open wallet")
	}
	return w, nil
}

func (c *ValidatorClient) registerServices(cliCtx *cli.Context) error {
	if err := c.registerPrometheusService(cliCtx); err != nil {
		return errors.Wrapf(err, "could not register prometheus service")
	}

	if err := c.registerValidatorService(cliCtx); err != nil {
		return errors.Wrapf(err, "could not register validator service")
	}

	if err := c.registerRPCService(cliCtx); err != nil {
		return errors.Wrapf(err, "could not register RPC service")
	}

	return nil
}

func (c *ValidatorClient) initializeDB(cliCtx *cli.Context) error {
	fileSystemDataDir := cliCtx.String(cmd.DataDirFlag.Name)
	kvDataDir := cliCtx.String(cmd.DataDirFlag.Name)
	kvDataFile := filepath.Join(kvDataDir, kv.ProtectionDbFileName)
	walletDir := cliCtx.String(flags.WalletDirFlag.Name)
	isWeb3SignerURLFlagSet := cliCtx.IsSet(flags.Web3SignerURLFlag.Name)
	clearFlag := cliCtx.Bool(cmd.ClearDB.Name)
	forceClearFlag := cliCtx.Bool(cmd.ForceClearDB.Name)

	// Workaround for https://github.com/prysmaticlabs/prysm/issues/13391
	kvDataDir, _, err := c.getLegacyDatabaseLocation(
		isWeb3SignerURLFlagSet,
		kvDataDir,
		kvDataFile,
		walletDir,
	)

	if err != nil {
		return errors.Wrap(err, "could not get legacy database location")
	}

	active, err := isPQForkActive(cliCtx.Context, cliCtx)
	if err != nil {
		return fmt.Errorf("is PQ fork active: %w", err)
	}

	if active {
		return c.initializePQDB(cliCtx, fileSystemDataDir, kvDataDir, clearFlag, forceClearFlag)
	}

	// Check if minimal slashing protection is requested.
	isMinimalSlashingProtectionRequested := cliCtx.Bool(features.EnableMinimalSlashingProtection.Name)

	if clearFlag || forceClearFlag {
		var err error

		if isMinimalSlashingProtectionRequested {
			err = clearDB(cliCtx.Context, fileSystemDataDir, forceClearFlag, true)
		} else {
			err = clearDB(cliCtx.Context, kvDataDir, forceClearFlag, false)
			// Reset the BoltDB datadir to the requested location, so the new one is not located any more in the legacy location.
			kvDataDir = cliCtx.String(cmd.DataDirFlag.Name)
		}

		if err != nil {
			return errors.Wrap(err, "could not clear database")
		}
	}

	// Check if a minimal database exists.
	minimalDatabasePath := path.Join(fileSystemDataDir, filesystem.DatabaseDirName)
	minimalDatabaseExists, err := file.Exists(minimalDatabasePath, file.Directory)
	if err != nil {
		return errors.Wrapf(err, "could not check if minimal slashing protection database exists")
	}

	// Check if a complete database exists.
	completeDatabasePath := path.Join(kvDataDir, kv.ProtectionDbFileName)
	completeDatabaseExists, err := file.Exists(completeDatabasePath, file.Regular)
	if err != nil {
		return errors.Wrapf(err, "could not check if complete slashing protection database exists")
	}

	// If both a complete and minimal database exist, return on error.
	if completeDatabaseExists && minimalDatabaseExists {
		log.Fatalf(
			"Both complete (%s) and minimal slashing (%s) protection databases exist. Please delete one of them.",
			path.Join(kvDataDir, kv.ProtectionDbFileName),
			path.Join(fileSystemDataDir, filesystem.DatabaseDirName),
		)
		return nil
	}

	// If a minimal database exists AND complete slashing protection is requested, convert the minimal
	// database to a complete one and use the complete database.
	if !isMinimalSlashingProtectionRequested && minimalDatabaseExists {
		log.Warning("Complete slashing protection database requested, while minimal slashing protection database currently used. Converting.")

		if err := db.ConvertDatabase(cliCtx.Context, fileSystemDataDir, kvDataDir, true); err != nil {
			return errors.Wrapf(err, "could not convert minimal slashing protection database to complete slashing protection database")
		}
	}

	// If a complete database exists AND minimal slashing protection is requested, use complete database.
	useMinimalSlashingProtection := isMinimalSlashingProtectionRequested
	if isMinimalSlashingProtectionRequested && completeDatabaseExists {
		log.Warningf(`Minimal slashing protection database requested, while complete slashing protection database currently used.
		Will continue to use complete slashing protection database.
		Please convert your database by using 'validator db convert-complete-to-minimal --source-data-dir %s --target-data-dir %s'`,
			kvDataDir, fileSystemDataDir,
		)

		useMinimalSlashingProtection = false
	}

	// Create / get the database.
	var valDB iface.ValidatorDB
	if useMinimalSlashingProtection {
		log.WithField("databasePath", fileSystemDataDir).Info("Checking DB")
		valDB, err = filesystem.NewStore(fileSystemDataDir, nil)
	} else {
		log.WithField("databasePath", kvDataDir).Info("Checking DB")
		valDB, err = kv.NewKVStore(cliCtx.Context, kvDataDir, nil)
	}

	if err != nil {
		return errors.Wrap(err, "could not create validator database")
	}

	// Assign the database to the validator client.
	c.db = valDB

	// Migrate the database
	if err := valDB.RunUpMigrations(cliCtx.Context); err != nil {
		return errors.Wrap(err, "could not run database migration")
	}

	return nil
}

// initializePQDB opens the database of the validator client once the PQ fork is active: the configuration file of `dataDir`.
// The configuration of a legacy database is moved into it, its BLS slashing protection is left behind, not converted.
// The XMSS signing protection is not part of this database: the validator client opens it in `dataDir` with its keys.
func (c *ValidatorClient) initializePQDB(cliCtx *cli.Context, dataDir, kvDataDir string, clearFlag, forceClearFlag bool) error {
	if cliCtx.Bool(features.EnableMinimalSlashingProtection.Name) {
		log.WithField("flag", features.EnableMinimalSlashingProtection.Name).Info("Ignoring the flag: the PQ fork is active, the validator client database is its configuration file")
	}

	store, err := db.OpenPQConfigurationStore(cliCtx.Context, dataDir, kvDataDir)
	if err != nil {
		return fmt.Errorf("open the PQ configuration store: %w", err)
	}

	if clearFlag || forceClearFlag {
		if err := clearPQDB(store, forceClearFlag); err != nil {
			return fmt.Errorf("clear the PQ configuration store: %w", err)
		}
	}

	log.WithField("databasePath", store.ConfigurationFilePath()).Info("Checking DB")
	c.db = store

	return nil
}

func (c *ValidatorClient) registerPrometheusService(cliCtx *cli.Context) error {
	if cliCtx.Bool(cmd.DisableMonitoringFlag.Name) {
		log.Info("Prometheus service disabled")
		return nil
	}
	service := prometheus.NewService(
		cliCtx.Context,
		fmt.Sprintf("%s:%d", cliCtx.String(cmd.MonitoringHostFlag.Name), cliCtx.Int(flags.MonitoringPortFlag.Name)),
		c.services,
	)
	logrus.AddHook(prometheus.NewLogrusCollector())
	return c.services.RegisterService(service)
}

func (c *ValidatorClient) registerValidatorService(cliCtx *cli.Context) error {
	distributed := cliCtx.Bool(flags.EnableDistributed.Name)
	if distributed && !features.Get().EnableBeaconRESTApi {
		return errors.New("--distributed requires --enable-beacon-rest-api")
	}

	var err error

	// Configure graffiti.
	graffitiStruct := &g.Graffiti{}
	if cliCtx.IsSet(flags.GraffitiFileFlag.Name) {
		graffitiFilePath := cliCtx.String(flags.GraffitiFileFlag.Name)

		graffitiStruct, err = g.ParseGraffitiFile(graffitiFilePath)
		if err != nil {
			log.WithError(err).Warn("Could not parse graffiti file")
		}
	}

	web3signerConfig, err := Web3SignerConfig(cliCtx)
	if err != nil {
		return err
	}

	ps, err := proposerSettings(cliCtx, c.db)
	if err != nil {
		return err
	}

	stateless := statelessMode(cliCtx)

	validatorService, err := client.NewValidatorService(cliCtx.Context, &client.Config{
		DB:                      c.db,
		Wallet:                  c.wallet,
		WalletInitializedFeed:   c.walletInitializedFeed,
		GRPCMaxCallRecvMsgSize:  cliCtx.Int(cmd.GrpcMaxCallRecvMsgSizeFlag.Name),
		GRPCRetries:             cliCtx.Uint(flags.GRPCRetriesFlag.Name),
		GRPCRetryDelay:          cliCtx.Duration(flags.GRPCRetryDelayFlag.Name),
		GRPCHeaders:             strings.Split(cliCtx.String(flags.GRPCHeadersFlag.Name), ","),
		BeaconNodeGRPCEndpoint:  cliCtx.String(flags.BeaconRPCProviderFlag.Name),
		BeaconNodeCert:          cliCtx.String(flags.CertFlag.Name),
		BeaconApiEndpoint:       cliCtx.String(flags.BeaconRESTApiProviderFlag.Name),
		BeaconApiHeaders:        parseBeaconApiHeaders(cliCtx.String(flags.BeaconRESTApiHeaders.Name)),
		BeaconApiTimeout:        time.Second * 30,
		Graffiti:                g.ParseHexGraffiti(cliCtx.String(flags.GraffitiFlag.Name)),
		GraffitiStruct:          graffitiStruct,
		Web3SignerConfig:        web3signerConfig,
		ProposerSettings:        ps,
		ValidatorsRegBatchSize:  cliCtx.Int(flags.ValidatorsRegistrationBatchSizeFlag.Name),
		EnableAPI:               features.Get().EnableWeb || cliCtx.Bool(flags.EnableRPCFlag.Name),
		LogValidatorPerformance: !cliCtx.Bool(flags.DisablePenaltyRewardLogFlag.Name),
		EmitAccountMetrics:      !cliCtx.Bool(flags.DisableAccountMetricsFlag.Name),
		Distributed:             distributed,
		Stateless:               stateless,
		PQMnemonicFile:          cliCtx.String(flags.PQMnemonicFileFlag.Name),
		PQAccounts:              cliCtx.String(flags.PQAccountsFlag.Name),
		XMSSKeysDir:             cliCtx.String(flags.XMSSKeysDirFlag.Name),
		XMSSSecretsDir:          cliCtx.String(flags.XMSSSecretsDirFlag.Name),
		InitSigningProtection:   cliCtx.Bool(flags.InitSigningProtectionFlag.Name),
		DataDir:                 cliCtx.String(cmd.DataDirFlag.Name),
		XMSSLeaves:              cliCtx.String(flags.XMSSLeavesFlag.Name),
		XMSSCacheURL:            cliCtx.String(flags.XMSSCacheURLFlag.Name),
		PQAllowPrunedKeys:       cliCtx.Bool(flags.PQAllowPrunedKeysFlag.Name),
		VRFSlots:                cliCtx.String(flags.VRFSlotsFlag.Name),
		CloseClientFunc:         c.Close,
		MaxHealthChecks:         cliCtx.Int(flags.MaxHealthChecksFlag.Name),
	})
	if err != nil {
		return errors.Wrap(err, "could not initialize validator service")
	}

	return c.services.RegisterService(validatorService)
}

// statelessMode resolves the stateless setting for Gloas and later forks. Only the beacon node that
// built a block can serve and reveal its execution payload, so with several beacon nodes stateless is forced on.
func statelessMode(cliCtx *cli.Context) bool {
	if cliCtx.Bool(flags.EnableStatelessFlag.Name) {
		return true
	}
	if !params.GloasEnabled() {
		return false
	}

	// Setting the REST provider flag implicitly enables the REST API, mirroring ConfigureValidator.
	endpointFlag := flags.BeaconRPCProviderFlag.Name
	if features.Get().EnableBeaconRESTApi || cliCtx.IsSet(flags.BeaconRESTApiProviderFlag.Name) {
		endpointFlag = flags.BeaconRESTApiProviderFlag.Name
	}
	hosts := 0
	for h := range strings.SplitSeq(cliCtx.String(endpointFlag), ",") {
		if strings.TrimSpace(h) != "" {
			hosts++
		}
	}
	if hosts < 2 {
		return false
	}

	if cliCtx.IsSet(flags.EnableStatelessFlag.Name) {
		log.Warnf("Ignoring --%s=false: only the beacon node that built a block can reveal its "+
			"execution payload, so multiple beacon nodes require stateless block production", flags.EnableStatelessFlag.Name)
	} else {
		log.Infof("Multiple beacon nodes configured: enabling --%s so block production works on every node",
			flags.EnableStatelessFlag.Name)
	}
	return true
}

// Web3SignerConfig returns a SetupConfig for the remote web3signer key manager
// after validating the provided CLI flags.
func Web3SignerConfig(cliCtx *cli.Context) (*remoteweb3signer.SetupConfig, error) {
	// Return early if Web3Signer URL is not set.
	if !cliCtx.IsSet(flags.Web3SignerURLFlag.Name) {
		return nil, nil
	}

	// Warn if the user has provided password file as it is no-op.
	if cliCtx.IsSet(flags.WalletPasswordFileFlag.Name) {
		log.Warnf("%s was provided while using web3signer and will be ignored", flags.WalletPasswordFileFlag.Name)
	}

	cfg := &remoteweb3signer.SetupConfig{}

	urlStr := cliCtx.String(flags.Web3SignerURLFlag.Name)
	baseEndpoint, err := validateURL(urlStr)
	if err != nil {
		return nil, fmt.Errorf("web3signer url %s is invalid: %w", urlStr, err)
	}

	cfg.BaseEndpoint = baseEndpoint
	cfg.GenesisValidatorsRoot = nil // will be populated after the validator service is started and the beacon node is connected.

	// NOTE: Public keys can be seeded at start up in three ways.
	// 1. --validators-external-signer-public-keys with static list of keys (comma separated)
	// 2. --validators-external-signer-public-keys with a single URL (mostly /api/v1/eth2/publicKeys) to fetch keys from
	// 3. --validators-external-signer-keys-file with a file containing a list of keys (one per line)
	// Building the SetupConfig here only checks whether each flag is set and valid.

	if cliCtx.IsSet(flags.Web3SignerPublicValidatorKeysFlag.Name) {
		keys := cliCtx.StringSlice(flags.Web3SignerPublicValidatorKeysFlag.Name)
		switch {
		case len(keys) == 1:
			key := keys[0]
			url, err := validateURL(key)
			if err == nil {
				cfg.PublicKeysURL = url
			} else {
				cfg.ProvidedPublicKeys = strings.Split(key, ",")
			}
		default:
			cfg.ProvidedPublicKeys = keys
		}

		if cliCtx.IsSet(flags.Web3SignerKeyPollIntervalFlag.Name) {
			cfg.PollInterval = cliCtx.Duration(flags.Web3SignerKeyPollIntervalFlag.Name)

			// Warn users that poll interval flag is a no-op when no public keys URL is provided.
			if cfg.PublicKeysURL == "" {
				log.Warnf("%s was provided but no %s was provided, so the poll interval will be ignored", flags.Web3SignerKeyPollIntervalFlag.Name, flags.Web3SignerPublicValidatorKeysFlag.Name)
			}
		}
	}

	if cliCtx.IsSet(flags.Web3SignerKeyFileFlag.Name) {
		keyFilePath := cliCtx.String(flags.Web3SignerKeyFileFlag.Name)
		if keyFilePath == "" {
			return nil, errors.New("web3signer key file path is empty")
		}
		exists, err := file.Exists(keyFilePath, file.Regular)
		if err != nil {
			return nil, fmt.Errorf("could not check if remote signer persistent keys exist in %s: %v", keyFilePath, err)
		}
		if !exists {
			return nil, fmt.Errorf("no file exists in remote signer key file path %s", keyFilePath)
		}

		cfg.KeyFilePath = cliCtx.String(flags.Web3SignerKeyFileFlag.Name)
	}

	// If none of the three ways are provided, return an error.
	if cfg.PublicKeysURL == "" && len(cfg.ProvidedPublicKeys) == 0 && cfg.KeyFilePath == "" {
		return nil, errors.New("no web3signer public keys or key file path provided")
	}

	return cfg, nil
}

func proposerSettings(cliCtx *cli.Context, db iface.ValidatorDB) (*proposer.Settings, error) {
	l, err := loader.NewProposerSettingsLoader(
		cliCtx,
		db,
		loader.WithBuilderConfig(),
		loader.WithGasLimit(),
	)
	if err != nil {
		return nil, err
	}
	return l.Load(cliCtx)
}

func (c *ValidatorClient) registerRPCService(cliCtx *cli.Context) error {
	serveWebUI := features.Get().EnableWeb
	if !cliCtx.IsSet(flags.EnableRPCFlag.Name) && !serveWebUI {
		return nil
	}
	host := cliCtx.String(flags.HTTPServerHost.Name)
	port := cliCtx.Int(flags.HTTPServerPort.Name)
	walletDir := cliCtx.String(flags.WalletDirFlag.Name)

	var vs *client.ValidatorService
	if err := c.services.FetchService(&vs); err != nil {
		return err
	}

	if serveWebUI {
		if cliCtx.IsSet(flags.Web3SignerURLFlag.Name) || cliCtx.IsSet(flags.Web3SignerPublicValidatorKeysFlag.Name) {
			log.Warn("Remote Keymanager API enabled. Prysm web does not properly support web3signer at this time")
		}
	}

	if host != flags.DefaultHTTPServerHost {
		log.WithField("webHost", host).Warn(
			"You are using a non-default web host. Web traffic is served by HTTP, so be wary of " +
				"changing this parameter if you are exposing this host to the Internet!",
		)
	}
	var allowedOrigins []string
	if cliCtx.IsSet(flags.HTTPServerCorsDomain.Name) {
		allowedOrigins = strings.Split(cliCtx.String(flags.HTTPServerCorsDomain.Name), ",")
	} else {
		allowedOrigins = strings.Split(flags.HTTPServerCorsDomain.Value, ",")
	}

	middlewares := []middleware.Middleware{
		middleware.NormalizeQueryValuesHandler,
		middleware.CorsHandler(allowedOrigins),
	}
	s := rpc.NewServer(cliCtx.Context, &rpc.Config{
		HTTPHost:               host,
		HTTPPort:               port,
		GRPCMaxCallRecvMsgSize: cliCtx.Int(cmd.GrpcMaxCallRecvMsgSizeFlag.Name),
		GRPCRetries:            cliCtx.Uint(flags.GRPCRetriesFlag.Name),
		GRPCRetryDelay:         cliCtx.Duration(flags.GRPCRetryDelayFlag.Name),
		GRPCHeaders:            strings.Split(cliCtx.String(flags.GRPCHeadersFlag.Name), ","),
		BeaconNodeGRPCEndpoint: cliCtx.String(flags.BeaconRPCProviderFlag.Name),
		BeaconApiEndpoint:      cliCtx.String(flags.BeaconRESTApiProviderFlag.Name),
		BeaconAPIHeaders:       parseBeaconApiHeaders(cliCtx.String(flags.BeaconRESTApiHeaders.Name)),
		BeaconApiTimeout:       time.Second * 30,
		BeaconNodeCert:         cliCtx.String(flags.CertFlag.Name),
		DB:                     c.db,
		Wallet:                 c.wallet,
		WalletDir:              walletDir,
		WalletInitializedFeed:  c.walletInitializedFeed,
		ValidatorService:       vs,
		AuthTokenPath:          authTokenPath(cliCtx),
		Middlewares:            middlewares,
		Router:                 http.NewServeMux(),
	})
	return c.services.RegisterService(s)
}

// authTokenPath returns the path set with --keymanager-token-file, or auth-token in the wallet directory.
func authTokenPath(cliCtx *cli.Context) string {
	if p := cliCtx.String(flags.AuthTokenPathFlag.Name); p != "" {
		return p
	}

	return filepath.Join(cliCtx.String(flags.WalletDirFlag.Name), api.AuthTokenFileName)
}

func setWalletPasswordFilePath(cliCtx *cli.Context) error {
	walletDir := cliCtx.String(flags.WalletDirFlag.Name)
	defaultWalletPasswordFilePath := filepath.Join(walletDir, wallet.DefaultWalletPasswordFile)
	exists, err := file.Exists(defaultWalletPasswordFilePath, file.Regular)
	if err != nil {
		return errors.Wrap(err, "could not check if default wallet password file exists")
	}

	if exists {
		// Ensure file has proper permissions.
		hasPerms, err := file.HasReadWritePermissions(defaultWalletPasswordFilePath)
		if err != nil {
			return err
		}
		if !hasPerms {
			return fmt.Errorf(
				"wallet password file %s does not have proper 0600 permissions",
				defaultWalletPasswordFilePath,
			)
		}

		// Set the filepath into the cli context.
		if err := cliCtx.Set(flags.WalletPasswordFileFlag.Name, defaultWalletPasswordFilePath); err != nil {
			return errors.Wrap(err, "could not set default wallet password file path")
		}
	}
	return nil
}

func clearDB(ctx context.Context, dataDir string, force bool, isDatabaseMinimal bool) error {
	var (
		valDB iface.ValidatorDB
		err   error
	)

	clearDBConfirmed := force

	if !force {
		actionText := "This will delete your validator's historical actions database stored in your data directory. " +
			"This may lead to potential slashing - do you want to proceed? (Y/N)"
		deniedText := "The historical actions database will not be deleted. No changes have been made."
		clearDBConfirmed, err = cmd.ConfirmAction(actionText, deniedText)
		if err != nil {
			return errors.Wrapf(err, "Could not clear DB in dir %s", dataDir)
		}
	}

	if clearDBConfirmed {
		if isDatabaseMinimal {
			valDB, err = filesystem.NewStore(dataDir, nil)
		} else {
			valDB, err = kv.NewKVStore(ctx, dataDir, nil)
		}

		if err != nil {
			return errors.Wrap(err, "could not create validator database")
		}

		if err := valDB.Close(); err != nil {
			return errors.Wrapf(err, "could not close DB in dir %s", dataDir)
		}

		log.Warning("Removing database")
		if err := valDB.ClearDB(); err != nil {
			return errors.Wrapf(err, "Could not clear DB in dir %s", dataDir)
		}
	}

	return nil
}

// clearPQDB removes the configuration file of `store`, after a confirmation unless `force`.
// The XMSS signing protection is never removed: a validator without it would refuse to sign, or sign twice at one leaf.
func clearPQDB(store *filesystem.ConfigurationStore, force bool) error {
	confirmed := force

	if !force {
		actionText := "This will delete the configuration of your validator client (" + store.ConfigurationFilePath() + "). " +
			"The signing protection is kept. Do you want to proceed? (Y/N)"
		deniedText := "The configuration will not be deleted. No changes have been made."

		var err error
		if confirmed, err = cmd.ConfirmAction(actionText, deniedText); err != nil {
			return fmt.Errorf("confirm action: %w", err)
		}
	}

	if !confirmed {
		return nil
	}

	log.WithField("path", store.ConfigurationFilePath()).Warning("Removing the configuration")
	if err := store.ClearDB(); err != nil {
		return fmt.Errorf("clear db: %w", err)
	}

	return nil
}

// isPQForkActive reports whether the PQ fork is active.
// A PQ fork at genesis is always active: such a chain has no BLS era, and no older validator client runs it.
// Otherwise, the genesis time is asked to the beacon node, which is waited for. Before genesis, the fork is not active.
func isPQForkActive(ctx context.Context, cliCtx *cli.Context) (bool, error) {
	config := params.BeaconConfig()

	switch config.PQForkEpoch {
	case config.FarFutureEpoch:
		return false, nil
	case 0:
		return true, nil
	}

	provider, err := rest.NewRestConnectionProvider(
		cliCtx.String(flags.BeaconRESTApiProviderFlag.Name),
		rest.WithHttpTimeout(pqForkGenesisTimeout),
		rest.WithHttpHeaders(parseBeaconApiHeaders(cliCtx.String(flags.BeaconRESTApiHeaders.Name))),
	)
	if err != nil {
		return false, fmt.Errorf("new rest connection provider: %w", err)
	}

	genesisTime, started, err := beaconGenesisTime(ctx, provider.Handler(), pqForkGenesisRetryDelay)
	if err != nil {
		return false, fmt.Errorf("beacon genesis time: %w", err)
	}

	if !started {
		return false, nil
	}

	active, err := isPQForkActiveAt(time.Now(), genesisTime, config.PQForkEpoch)
	if err != nil {
		return false, fmt.Errorf("pq fork active at: %w", err)
	}

	return active, nil
}

// isPQForkActiveAt reports whether the PQ fork at `forkEpoch` of the chain of `genesisTime` is active at `now`.
func isPQForkActiveAt(now, genesisTime time.Time, forkEpoch primitives.Epoch) (bool, error) {
	forkSlot, err := slots.EpochStart(forkEpoch)
	if err != nil {
		return false, fmt.Errorf("epoch start: %w", err)
	}

	forkTime, err := slots.StartTime(genesisTime, forkSlot)
	if err != nil {
		return false, fmt.Errorf("start time: %w", err)
	}

	return !now.Before(forkTime), nil
}

// beaconGenesisTime returns the genesis time of the beacon node of `handler`, and false if its chain has not started yet.
// It retries every `retryDelay` while the beacon node does not answer.
func beaconGenesisTime(ctx context.Context, handler rest.Handler, retryDelay time.Duration) (time.Time, bool, error) {
	for {
		response := &structs.GetGenesisResponse{}
		err := handler.Get(ctx, "/eth/v1/beacon/genesis", response)

		switch {
		case err == nil && response.Data == nil:
			return time.Time{}, false, errors.New("the beacon node returned no genesis data")
		case err == nil:
			genesisTime, err := strconv.ParseInt(response.Data.GenesisTime, 10, 64)
			if err != nil {
				return time.Time{}, false, fmt.Errorf("parse genesis time %s: %w", response.Data.GenesisTime, err)
			}

			return time.Unix(genesisTime, 0), true, nil
		case errors.Is(err, &httputil.DefaultJsonError{Code: http.StatusNotFound}):
			return time.Time{}, false, nil
		}

		log.WithError(err).Warning("Could not get the genesis time from the beacon node to know if the PQ fork is active, retrying")

		select {
		case <-ctx.Done():
			return time.Time{}, false, fmt.Errorf("wait for the beacon node: %w", ctx.Err())
		case <-time.After(retryDelay):
		}
	}
}

func parseBeaconApiHeaders(rawHeaders string) map[string][]string {
	result := make(map[string][]string)
	pairs := strings.SplitSeq(rawHeaders, ",")
	for pair := range pairs {
		key, value, found := strings.Cut(pair, "=")
		if !found {
			// Skip malformed pairs
			continue
		}
		key = strings.TrimSpace(key)
		value = strings.TrimSpace(value)
		if key == "" || value == "" {
			// Skip malformed pairs
			continue
		}
		result[key] = append(result[key], value)
	}
	return result
}

func validateURL(s string) (string, error) {
	u, err := url.ParseRequestURI(s)
	if err != nil {
		return "", fmt.Errorf("invalid URL: %v", err)
	}

	if u.Scheme == "" || u.Host == "" {
		return "", errors.New("missing scheme or host")
	}

	return u.String(), nil
}
