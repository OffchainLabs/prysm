package client

import (
	"context"
	"time"

	"github.com/OffchainLabs/prysm/v7/api"
	eventClient "github.com/OffchainLabs/prysm/v7/api/client/event"
	grpcutil "github.com/OffchainLabs/prysm/v7/api/grpc"
	"github.com/OffchainLabs/prysm/v7/api/rest"
	"github.com/OffchainLabs/prysm/v7/async/event"
	"github.com/OffchainLabs/prysm/v7/config/features"
	fieldparams "github.com/OffchainLabs/prysm/v7/config/fieldparams"
	"github.com/OffchainLabs/prysm/v7/config/proposer"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/validator/accounts/wallet"
	"github.com/OffchainLabs/prysm/v7/validator/client/iface"
	"github.com/OffchainLabs/prysm/v7/validator/db"
	"github.com/OffchainLabs/prysm/v7/validator/graffiti"
	validatorHelpers "github.com/OffchainLabs/prysm/v7/validator/helpers"
	"github.com/OffchainLabs/prysm/v7/validator/keymanager"
	remoteweb3signer "github.com/OffchainLabs/prysm/v7/validator/keymanager/remote-web3signer"
	"github.com/OffchainLabs/prysm/v7/validator/pqkeys"
	"github.com/dgraph-io/ristretto/v2"
	middleware "github.com/grpc-ecosystem/go-grpc-middleware"
	grpcretry "github.com/grpc-ecosystem/go-grpc-middleware/retry"
	grpcopentracing "github.com/grpc-ecosystem/go-grpc-middleware/tracing/opentracing"
	grpcprometheus "github.com/grpc-ecosystem/go-grpc-prometheus"
	"github.com/pkg/errors"
	"go.opentelemetry.io/contrib/instrumentation/google.golang.org/grpc/otelgrpc"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
	"google.golang.org/protobuf/proto"
)

// ValidatorService represents a service to manage the validator client
// routine.
type ValidatorService struct {
	ctx                     context.Context
	cancel                  context.CancelFunc
	validator               *validator
	dutyAwareShutdown       *dutyAwareShutdownTracker
	db                      db.Database
	conn                    *validatorHelpers.NodeConnection
	wallet                  *wallet.Wallet
	walletInitializedFeed   *event.Feed
	graffiti                []byte
	graffitiStruct          *graffiti.Graffiti
	web3SignerConfig        *remoteweb3signer.SetupConfig
	proposerSettings        *proposer.Settings
	maxHealthChecks         int
	validatorsRegBatchSize  int
	enableAPI               bool
	emitAccountMetrics      bool
	logValidatorPerformance bool
	distributed             bool
	disableDutiesPolling    bool
	stateless               bool
	vrfStateURL             string
	xmssCacheURL            string
	xmssKeymanager          *pqkeys.Keymanager
	initSigningProtection   bool
	closeClientFunc         func() // validator client stop function is used here
}

// Config for the validator service.
type Config struct {
	DB                      db.Database
	Wallet                  *wallet.Wallet
	WalletInitializedFeed   *event.Feed
	Conn                    *validatorHelpers.NodeConnection // Optional: pre-built connection (if nil, built from endpoint configs)
	MaxHealthChecks         int
	GRPCMaxCallRecvMsgSize  int
	GRPCRetries             uint
	GRPCRetryDelay          time.Duration
	GRPCHeaders             []string
	BeaconNodeGRPCEndpoint  string
	BeaconNodeCert          string
	BeaconApiEndpoint       string
	BeaconApiHeaders        map[string][]string
	BeaconApiTimeout        time.Duration
	Graffiti                string
	GraffitiStruct          *graffiti.Graffiti
	Web3SignerConfig        *remoteweb3signer.SetupConfig
	ProposerSettings        *proposer.Settings
	ValidatorsRegBatchSize  int
	EnableAPI               bool
	LogValidatorPerformance bool
	EmitAccountMetrics      bool
	Distributed             bool
	DisableDutiesPolling    bool
	Stateless               bool
	VRFStateURL             string             // Location of the VRF state of the PQ fork: an HTTP(S) URL, a file URI or a path.
	XMSSCacheURL            string             // Location of the published XMSS tree cache of the PQ fork: an HTTP(S) URL, a file URI or a path.
	XMSSKeymanager          *pqkeys.Keymanager // Keymanager of the XMSS validators of the PQ fork. Nil outside the PQ fork.
	InitSigningProtection   bool               // Create the missing signing protection records of the XMSS keys, conservatively.
	CloseClientFunc         func()
}

// NewValidatorService creates a new validator service for the service
// registry.
func NewValidatorService(ctx context.Context, cfg *Config) (*ValidatorService, error) {
	ctx, cancel := context.WithCancel(ctx)
	s := &ValidatorService{
		ctx:                     ctx,
		cancel:                  cancel,
		db:                      cfg.DB,
		wallet:                  cfg.Wallet,
		walletInitializedFeed:   cfg.WalletInitializedFeed,
		graffiti:                []byte(cfg.Graffiti),
		graffitiStruct:          cfg.GraffitiStruct,
		web3SignerConfig:        cfg.Web3SignerConfig,
		proposerSettings:        cfg.ProposerSettings,
		validatorsRegBatchSize:  cfg.ValidatorsRegBatchSize,
		enableAPI:               cfg.EnableAPI,
		emitAccountMetrics:      cfg.EmitAccountMetrics,
		logValidatorPerformance: cfg.LogValidatorPerformance,
		distributed:             cfg.Distributed,
		disableDutiesPolling:    cfg.DisableDutiesPolling,
		stateless:               cfg.Stateless,
		vrfStateURL:             cfg.VRFStateURL,
		xmssCacheURL:            cfg.XMSSCacheURL,
		xmssKeymanager:          cfg.XMSSKeymanager,
		initSigningProtection:   cfg.InitSigningProtection,
		closeClientFunc:         cfg.CloseClientFunc,
		maxHealthChecks:         cfg.MaxHealthChecks,
		dutyAwareShutdown:       newDutyAwareShutdownTracker(),
	}

	// Use pre-built connection if provided
	if cfg.Conn != nil {
		s.conn = cfg.Conn
		return s, nil
	}

	dialOpts := ConstructDialOptions(
		cfg.GRPCMaxCallRecvMsgSize,
		cfg.BeaconNodeCert,
		cfg.GRPCRetries,
		cfg.GRPCRetryDelay,
	)
	if dialOpts == nil {
		return s, nil
	}

	s.ctx = grpcutil.AppendHeaders(ctx, cfg.GRPCHeaders)

	conn, err := validatorHelpers.NewNodeConnection(
		validatorHelpers.WithGRPC(s.ctx, cfg.BeaconNodeGRPCEndpoint, dialOpts),
		validatorHelpers.WithREST(cfg.BeaconApiEndpoint,
			rest.WithHttpHeaders(cfg.BeaconApiHeaders),
			rest.WithHttpTimeout(cfg.BeaconApiTimeout),
			rest.WithTracing(),
		),
	)
	if err != nil {
		return s, err
	}
	if cfg.BeaconNodeCert != "" && cfg.BeaconNodeGRPCEndpoint != "" {
		log.Info("Established secure gRPC connection")
	}
	s.conn = conn

	return s, nil
}

// Start the validator service. Launches the main go routine for the validator
// client.
func (v *ValidatorService) Start() {
	cache, err := ristretto.NewCache(&ristretto.Config[string, proto.Message]{
		NumCounters: 1920, // number of keys to track.
		MaxCost:     192,  // maximum cost of cache, 1 item = 1 cost.
		BufferItems: 64,   // number of keys per Get buffer.
	})
	if err != nil {
		panic(err) // lint:nopanic -- Only errors on misconfiguration of config values.
	}

	sPubKeys, err := v.db.EIPImportBlacklistedPublicKeys(v.ctx)
	if err != nil {
		log.WithError(err).Error("Could not read slashable public keys from disk")
		return
	}
	slashablePublicKeys := make(map[[fieldparams.BLSPubkeyLength]byte]bool)
	for _, pubKey := range sPubKeys {
		slashablePublicKeys[pubKey] = true
	}

	graffitiOrderedIndex, err := v.db.GraffitiOrderedIndex(v.ctx, v.graffitiStruct.Hash)
	if err != nil {
		log.WithError(err).Error("Could not read graffiti ordered index from disk")
		return
	}

	restProvider := v.conn.GetRestConnectionProvider()
	if restProvider == nil || len(restProvider.Hosts()) == 0 {
		log.Error("No REST API hosts provided")
		return
	}

	chainClient := NewChainClient(v.conn)
	pqKeys, err := newPQKeys(v.ctx, v.vrfStateURL, v.xmssCacheURL, v.db.DatabasePath(), chainClient)
	if err != nil {
		log.WithError(err).Error("Could not start the validator client")
		return
	}
	if pqKeys != nil && !features.Get().EnableBeaconRESTApi {
		log.Error("The PQ fork requires the beacon REST API: set --enable-beacon-rest-api")
		return
	}

	validatorClient := NewValidatorClient(v.conn, iface.WithStateless(v.stateless), iface.WithPQKeys(pqKeys))
	hm := newHealthMonitor(v.ctx, v.cancel, v.maxHealthChecks, validatorClient)

	v.validator = &validator{
		healthMonitor:                hm,
		slotFeed:                     new(event.Feed),
		startBalances:                make(map[[fieldparams.BLSPubkeyLength]byte]uint64),
		prevEpochBalances:            make(map[[fieldparams.BLSPubkeyLength]byte]uint64),
		attestedSlotsByKeyByEpoch:    make(map[primitives.Epoch]map[[fieldparams.BLSPubkeyLength]byte]primitives.Slot),
		blacklistedPubkeys:           slashablePublicKeys,
		pubkeyToStatus:               make(map[[fieldparams.BLSPubkeyLength]byte]*validatorStatus),
		wallet:                       v.wallet,
		walletInitializedChan:        make(chan *wallet.Wallet, 1),
		walletInitializedFeed:        v.walletInitializedFeed,
		graffiti:                     v.graffiti,
		graffitiStruct:               v.graffitiStruct,
		graffitiOrderedIndex:         graffitiOrderedIndex,
		conn:                         v.conn,
		validatorClient:              validatorClient,
		chainClient:                  chainClient,
		nodeClient:                   NewNodeClient(v.conn),
		db:                           v.db,
		km:                           nil,
		xmssKeymanager:               v.xmssKeymanager,
		initSigningProtection:        v.initSigningProtection,
		pqKeys:                       pqKeys,
		web3SignerConfig:             v.web3SignerConfig,
		proposerSettings:             v.proposerSettings,
		signedValidatorRegistrations: make(map[[fieldparams.BLSPubkeyLength]byte]*ethpb.SignedValidatorRegistrationV1),
		validatorsRegBatchSize:       v.validatorsRegBatchSize,
		domainDataCache:              cache,
		voteStats:                    voteStats{startEpoch: primitives.Epoch(^uint64(0))},
		submittedAtts:                make(map[submittedAttKey]*submittedAtt),
		submittedAggregates:          make(map[submittedAttKey]*submittedAtt),
		submittedSyncMessages:        make(map[slotRootKey][]uint64),
		submittedSyncContributions:   make(map[slotRootKey]*submittedSyncContribution),
		submittedPayloadAtts:         make(map[submittedPayloadAttKey][]uint64),
		logValidatorPerformance:      v.logValidatorPerformance,
		emitAccountMetrics:           v.emitAccountMetrics,
		enableAPI:                    v.enableAPI,
		duties:                       &dutyStore{},
		distributed:                  v.distributed,
		disableDutiesPolling:         v.disableDutiesPolling,
		accountsChangedChannel:       make(chan [][fieldparams.BLSPubkeyLength]byte, 1),
		eventsChannel:                make(chan *eventClient.Event, 1),
		payloadAvailability:          newPayloadAvailability(),
		head:                         newHeadTracker(),
		dutyAwareShutdown:            v.dutyAwareShutdown,
	}

	if v.distributed {
		v.validator.aggSelector = newDistributedSelector(v.validator)
	} else {
		selector, err := newLocalSelector(v.validator)
		if err != nil {
			log.WithError(err).Error("Could not create aggregator selector")
			return
		}
		v.validator.aggSelector = selector
	}

	hm.Start()
	defer v.closeClientFunc()

	for {
		select {
		case <-v.ctx.Done():
			log.Info("Validator service context canceled, stopping")
			return
		case isHealthy := <-hm.HealthyChan():
			if !isHealthy {
				// wait until the next health tracker update
				log.WithField("url", api.RedactEndpointList(v.validator.Host())).Warning("Validator service health check failed, waiting for healthy beacon node...")
				continue
			}

			log.Info("Starting validator runner")
			runnerCtx, runnerCancel := context.WithCancel(v.ctx)

			runner, err := newRunner(runnerCtx, v.validator)
			if err != nil {
				log.WithError(err).Error("Could not create validator runner")
				runnerCancel() // Ensure context is cancelled
				return
			}

			v.validator.EnsureEventStream(runnerCtx, eventClient.DefaultEventTopics)

			runner.run(runnerCtx)
			// run is finished if we get to this point
			runnerCancel()
		}
	}
}

// Stop the validator service.
func (v *ValidatorService) Stop() error {
	v.cancel()
	log.Info("Stopping service")
	return nil
}

// Status of the validator service.
func (v *ValidatorService) Status() error {
	if v.conn == nil {
		return errors.New("no connection to beacon RPC")
	}
	return nil
}

// Keymanager returns the underlying keymanager in the validator
func (v *ValidatorService) Keymanager() (keymanager.IKeymanager, error) {
	return v.validator.Keymanager()
}

// RemoteSignerConfig returns the web3signer configuration
func (v *ValidatorService) RemoteSignerConfig() *remoteweb3signer.SetupConfig {
	return v.web3SignerConfig
}

// ProposerSettings returns a deep copy of the underlying proposer settings in the validator
func (v *ValidatorService) ProposerSettings() *proposer.Settings {
	settings := v.validator.ProposerSettings()
	if settings != nil {
		return settings.Clone()
	}
	return nil
}

// GenesisTime returns the chain's genesis time, zero until the chain has started.
func (v *ValidatorService) GenesisTime() time.Time {
	return v.validator.GenesisTime()
}

// WaitForDutyAwareShutdown blocks until the validator client can be stopped and restarted
// without missing any rewarded duty, or until the context is done.
func (v *ValidatorService) WaitForDutyAwareShutdown(ctx context.Context) {
	v.dutyAwareShutdown.wait(ctx)
}

// UpdateProposerSettings atomically mutates the proposer settings on the
// underlying validator; see iface.Validator.UpdateProposerSettings.
func (v *ValidatorService) UpdateProposerSettings(ctx context.Context, mutate func(*proposer.Settings) (*proposer.Settings, error)) error {
	return v.validator.UpdateProposerSettings(ctx, mutate)
}

// ConstructDialOptions constructs a list of grpc dial options
func ConstructDialOptions(
	maxCallRecvMsgSize int,
	withCert string,
	grpcRetries uint,
	grpcRetryDelay time.Duration,
	extraOpts ...grpc.DialOption,
) []grpc.DialOption {
	var transportSecurity grpc.DialOption
	if withCert != "" {
		creds, err := credentials.NewClientTLSFromFile(withCert, "")
		if err != nil {
			log.WithError(err).Error("Could not get valid credentials")
			return nil
		}
		transportSecurity = grpc.WithTransportCredentials(creds)
	} else {
		transportSecurity = grpc.WithInsecure()
		log.Warn("You are using an insecure gRPC connection. If you are running your beacon node and " +
			"validator on the same machines, you can ignore this message. If you want to know " +
			"how to enable secure connections, see: https://docs.prylabs.network/docs/prysm-usage/secure-grpc")
	}

	if maxCallRecvMsgSize == 0 {
		maxCallRecvMsgSize = 10 * 5 << 20 // Default 50Mb
	}

	dialOpts := []grpc.DialOption{
		transportSecurity,
		grpc.WithDefaultCallOptions(
			grpc.MaxCallRecvMsgSize(maxCallRecvMsgSize),
			grpcretry.WithMax(grpcRetries),
			grpcretry.WithBackoff(grpcretry.BackoffLinear(grpcRetryDelay)),
		),
		grpc.WithStatsHandler(otelgrpc.NewClientHandler()),
		grpc.WithUnaryInterceptor(middleware.ChainUnaryClient(
			grpcopentracing.UnaryClientInterceptor(),
			grpcprometheus.UnaryClientInterceptor,
			grpcretry.UnaryClientInterceptor(),
			grpcutil.LogRequests,
		)),
		grpc.WithChainStreamInterceptor(
			grpcutil.LogStream,
			grpcopentracing.StreamClientInterceptor(),
			grpcprometheus.StreamClientInterceptor,
			grpcretry.StreamClientInterceptor(),
		),
	}

	dialOpts = append(dialOpts, extraOpts...)
	return dialOpts
}

func (v *ValidatorService) Graffiti(ctx context.Context, pubKey [fieldparams.BLSPubkeyLength]byte) ([]byte, error) {
	if v.validator == nil {
		return nil, errors.New("validator is unavailable")
	}
	return v.validator.Graffiti(ctx, pubKey)
}

func (v *ValidatorService) SetGraffiti(ctx context.Context, pubKey [fieldparams.BLSPubkeyLength]byte, graffiti []byte) error {
	if v.validator == nil {
		return errors.New("validator is unavailable")
	}
	return v.validator.SetGraffiti(ctx, pubKey, graffiti)
}

func (v *ValidatorService) DeleteGraffiti(ctx context.Context, pubKey [fieldparams.BLSPubkeyLength]byte) error {
	if v.validator == nil {
		return errors.New("validator is unavailable")
	}
	return v.validator.DeleteGraffiti(ctx, pubKey)
}
