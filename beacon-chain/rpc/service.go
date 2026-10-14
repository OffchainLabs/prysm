// Package rpc defines a gRPC server implementing the Ethereum consensus API as needed
// by validator clients and consumers of chain data.
package rpc

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"sync"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/blockchain"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/builder"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/cache"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/cache/depositsnapshot"
	blockfeed "github.com/OffchainLabs/prysm/v7/beacon-chain/core/feed/block"
	opfeed "github.com/OffchainLabs/prysm/v7/beacon-chain/core/feed/operation"
	statefeed "github.com/OffchainLabs/prysm/v7/beacon-chain/core/feed/state"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/db"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/db/filesystem"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/execution"
	lightClient "github.com/OffchainLabs/prysm/v7/beacon-chain/light-client"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/operations/attestations"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/operations/attestations/pqpool"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/operations/blstoexec"
	decoupledpool "github.com/OffchainLabs/prysm/v7/beacon-chain/operations/decoupled"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/operations/payloadattestation"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/operations/slashings"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/operations/synccommittee"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/operations/voluntaryexits"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/p2p"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/rpc/core"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/rpc/eth/rewards"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/rpc/lookup"
	beaconv1alpha1 "github.com/OffchainLabs/prysm/v7/beacon-chain/rpc/prysm/v1alpha1/beacon"
	debugv1alpha1 "github.com/OffchainLabs/prysm/v7/beacon-chain/rpc/prysm/v1alpha1/debug"
	nodev1alpha1 "github.com/OffchainLabs/prysm/v7/beacon-chain/rpc/prysm/v1alpha1/node"
	validatorv1alpha1 "github.com/OffchainLabs/prysm/v7/beacon-chain/rpc/prysm/v1alpha1/validator"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/startup"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state/stategen"
	chainSync "github.com/OffchainLabs/prysm/v7/beacon-chain/sync"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/verification"
	"github.com/OffchainLabs/prysm/v7/config/features"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/interfaces"
	"github.com/OffchainLabs/prysm/v7/io/logs"
	"github.com/OffchainLabs/prysm/v7/monitoring/tracing"
	ethpbv1alpha1 "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	middleware "github.com/grpc-ecosystem/go-grpc-middleware"
	recovery "github.com/grpc-ecosystem/go-grpc-middleware/recovery"
	grpcopentracing "github.com/grpc-ecosystem/go-grpc-middleware/tracing/opentracing"
	grpcprometheus "github.com/grpc-ecosystem/go-grpc-prometheus"
	"github.com/pkg/errors"
	"github.com/sirupsen/logrus"
	"go.opentelemetry.io/contrib/instrumentation/google.golang.org/grpc/otelgrpc"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/peer"
	"google.golang.org/grpc/reflection"
)

const attestationBufferSize = 100

// Service defining an RPC server for a beacon node.
type Service struct {
	cfg                  *Config
	ctx                  context.Context
	cancel               context.CancelFunc
	listener             net.Listener
	grpcServer           *grpc.Server
	incomingAttestation  chan *ethpbv1alpha1.Attestation
	credentialError      error
	connectedRPCClients  map[net.Addr]bool
	clientConnectionLock sync.Mutex
	validatorServer      *validatorv1alpha1.Server
}

// Config options for the beacon node RPC server.
type Config struct {
	ExecutionReconstructor           execution.Reconstructor
	Host                             string
	Port                             string
	CertFlag                         string
	KeyFlag                          string
	BeaconMonitoringHost             string
	BeaconMonitoringPort             int
	BeaconDB                         db.HeadAccessDatabase
	ChainInfoFetcher                 blockchain.ChainInfoFetcher
	HeadFetcher                      blockchain.HeadFetcher
	CanonicalFetcher                 blockchain.CanonicalFetcher
	ForkFetcher                      blockchain.ForkFetcher
	ForkchoiceFetcher                blockchain.ForkchoiceFetcher
	FinalizationFetcher              blockchain.FinalizationFetcher
	AttestationReceiver              blockchain.AttestationReceiver
	BlockReceiver                    blockchain.BlockReceiver
	PayloadAttestationReceiver       blockchain.PayloadAttestationReceiver
	DecoupledReceiver                blockchain.DecoupledReceiver
	ExecutionPayloadEnvelopeReceiver blockchain.ExecutionPayloadEnvelopeReceiver
	BlobReceiver                     blockchain.BlobReceiver
	DataColumnReceiver               blockchain.DataColumnReceiver
	ExecutionChainService            execution.Chain
	ExecutionChainInfoFetcher        execution.ChainInfoFetcher
	GenesisTimeFetcher               blockchain.TimeFetcher
	GenesisFetcher                   blockchain.GenesisFetcher
	EnableDebugRPCEndpoints          bool
	AttestationCache                 *cache.AttestationCache
	AttestationDataCache             *cache.AttestationDataCache
	AttestationsPool                 attestations.Pool
	PQAttestationPool                *pqpool.Pool
	PayloadAttestationPool           payloadattestation.PoolManager
	DecoupledFGPool                  *decoupledpool.FGPool
	DecoupledVotePool                *decoupledpool.VotePool
	ExitPool                         voluntaryexits.PoolManager
	SlashingsPool                    slashings.PoolManager
	SyncCommitteeObjectPool          synccommittee.Pool
	BLSChangesPool                   blstoexec.PoolManager
	SyncService                      chainSync.Checker
	Broadcaster                      p2p.Broadcaster
	PeersFetcher                     p2p.PeersProvider
	PeerManager                      p2p.PeerManager
	MetadataProvider                 p2p.MetadataProvider
	CustodyManager                   p2p.CustodyManager
	DepositFetcher                   cache.DepositFetcher
	PendingDepositFetcher            depositsnapshot.PendingDepositsFetcher
	StateNotifier                    statefeed.Notifier
	BlockNotifier                    blockfeed.Notifier
	OperationNotifier                opfeed.Notifier
	StateGen                         *stategen.State
	MaxMsgSize                       int
	ExecutionEngineCaller            execution.EngineCaller
	OptimisticModeFetcher            blockchain.OptimisticModeFetcher
	BlockBuilder                     builder.BlockBuilder
	Router                           *http.ServeMux
	ClockWaiter                      startup.ClockWaiter
	BlobStorage                      *filesystem.BlobStorage
	DataColumnStorage                *filesystem.DataColumnStorage
	ProposerPreferencesCache         *cache.ProposerPreferencesCache
	SubscribedValidatorsCache        *cache.SubscribedValidatorsCache
	HighestBidCache                  *cache.HighestExecutionPayloadBidCache
	BuilderCircuitBreaker            *cache.BuilderCircuitBreaker
	PayloadIDCache                   *cache.PayloadIDCache
	ExecutionPayloadEnvelopeCache    *cache.ExecutionPayloadEnvelopeCache
	LCStore                          *lightClient.Store
	GraffitiInfo                     *execution.GraffitiInfo
	VerifierWaiter                   *verification.InitializerWaiter
}

// NewService instantiates a new RPC service instance that will
// be registered into a running beacon node.
func NewService(ctx context.Context, cfg *Config) *Service {
	ctx, cancel := context.WithCancel(ctx)
	s := &Service{
		cfg:                 cfg,
		ctx:                 ctx,
		cancel:              cancel,
		incomingAttestation: make(chan *ethpbv1alpha1.Attestation, params.BeaconConfig().DefaultBufferSize),
		connectedRPCClients: make(map[net.Addr]bool),
	}

	address := net.JoinHostPort(s.cfg.Host, s.cfg.Port)
	lis, err := net.Listen("tcp", address)
	if err != nil {
		log.WithError(err).Errorf("Could not listen to port in Start() %s", address)
	}
	s.listener = lis
	log.WithField("address", address).Info("Beacon chain gRPC server listening")

	opts := []grpc.ServerOption{
		grpc.StatsHandler(otelgrpc.NewServerHandler()),
		grpc.StreamInterceptor(middleware.ChainStreamServer(
			recovery.StreamServerInterceptor(
				recovery.WithRecoveryHandlerContext(tracing.RecoveryHandlerFunc),
			),
			grpcprometheus.StreamServerInterceptor,
			grpcopentracing.StreamServerInterceptor(),
			s.validatorStreamConnectionInterceptor,
		)),
		grpc.UnaryInterceptor(middleware.ChainUnaryServer(
			recovery.UnaryServerInterceptor(
				recovery.WithRecoveryHandlerContext(tracing.RecoveryHandlerFunc),
			),
			grpcprometheus.UnaryServerInterceptor,
			grpcopentracing.UnaryServerInterceptor(),
			s.validatorUnaryConnectionInterceptor,
		)),
		grpc.MaxRecvMsgSize(s.cfg.MaxMsgSize),
	}
	if s.cfg.CertFlag != "" && s.cfg.KeyFlag != "" {
		creds, err := credentials.NewServerTLSFromFile(s.cfg.CertFlag, s.cfg.KeyFlag)
		if err != nil {
			log.WithError(err).Fatal("Could not load TLS keys")
		}
		opts = append(opts, grpc.Creds(creds))
	} else {
		log.Warn("You are using an insecure gRPC server. If you are running your beacon node and " +
			"validator on the same machines, you can ignore this message. If you want to know " +
			"how to enable secure connections, see: https://docs.prylabs.network/docs/prysm-usage/secure-grpc")
	}
	s.grpcServer = grpc.NewServer(opts...)

	var stateCache stategen.CachedGetter
	if s.cfg.StateGen != nil {
		stateCache = s.cfg.StateGen.CombinedCache()
	}
	withCache := stategen.WithCache(stateCache)
	ch := stategen.NewCanonicalHistory(s.cfg.BeaconDB, s.cfg.ChainInfoFetcher, s.cfg.ChainInfoFetcher, withCache)
	stater := &lookup.BeaconDbStater{
		BeaconDB:           s.cfg.BeaconDB,
		ChainInfoFetcher:   s.cfg.ChainInfoFetcher,
		GenesisTimeFetcher: s.cfg.GenesisTimeFetcher,
		StateGenService:    s.cfg.StateGen,
		ReplayerBuilder:    ch,
	}
	blocker := &lookup.BeaconDbBlocker{
		BeaconDB:           s.cfg.BeaconDB,
		ChainInfoFetcher:   s.cfg.ChainInfoFetcher,
		GenesisTimeFetcher: s.cfg.GenesisTimeFetcher,
		BlobStorage:        s.cfg.BlobStorage,
		DataColumnStorage:  s.cfg.DataColumnStorage,
	}
	rewardFetcher := &rewards.BlockRewardService{Replayer: ch, DB: s.cfg.BeaconDB}
	coreService := &core.Service{
		BeaconDB:              s.cfg.BeaconDB,
		ChainInfoFetcher:      s.cfg.ChainInfoFetcher,
		HeadFetcher:           s.cfg.HeadFetcher,
		ForkchoiceFetcher:     s.cfg.ForkchoiceFetcher,
		GenesisTimeFetcher:    s.cfg.GenesisTimeFetcher,
		SyncChecker:           s.cfg.SyncService,
		Broadcaster:           s.cfg.Broadcaster,
		SyncCommitteePool:     s.cfg.SyncCommitteeObjectPool,
		OperationNotifier:     s.cfg.OperationNotifier,
		AttestationCache:      s.cfg.AttestationDataCache,
		StateGen:              s.cfg.StateGen,
		P2P:                   s.cfg.Broadcaster,
		FinalizedFetcher:      s.cfg.FinalizationFetcher,
		ReplayerBuilder:       ch,
		OptimisticModeFetcher: s.cfg.OptimisticModeFetcher,
	}
	validatorServer := &validatorv1alpha1.Server{
		Ctx:                              s.ctx,
		AttestationCache:                 s.cfg.AttestationCache,
		AttPool:                          s.cfg.AttestationsPool,
		PQAttPool:                        s.cfg.PQAttestationPool,
		ExitPool:                         s.cfg.ExitPool,
		HeadFetcher:                      s.cfg.HeadFetcher,
		ForkFetcher:                      s.cfg.ForkFetcher,
		ForkchoiceFetcher:                s.cfg.ForkchoiceFetcher,
		GenesisFetcher:                   s.cfg.GenesisFetcher,
		FinalizationFetcher:              s.cfg.FinalizationFetcher,
		TimeFetcher:                      s.cfg.GenesisTimeFetcher,
		BlockFetcher:                     s.cfg.ExecutionChainService,
		DepositFetcher:                   s.cfg.DepositFetcher,
		Eth1InfoFetcher:                  s.cfg.ExecutionChainService,
		OptimisticModeFetcher:            s.cfg.OptimisticModeFetcher,
		SyncChecker:                      s.cfg.SyncService,
		StateNotifier:                    s.cfg.StateNotifier,
		BlockNotifier:                    s.cfg.BlockNotifier,
		OperationNotifier:                s.cfg.OperationNotifier,
		P2P:                              s.cfg.Broadcaster,
		BlockReceiver:                    s.cfg.BlockReceiver,
		PayloadAttestationPool:           s.cfg.PayloadAttestationPool,
		DecoupledFGPool:                  s.cfg.DecoupledFGPool,
		DecoupledVotePool:                s.cfg.DecoupledVotePool,
		PayloadAttestationReceiver:       s.cfg.PayloadAttestationReceiver,
		DecoupledReceiver:                s.cfg.DecoupledReceiver,
		ExecutionPayloadEnvelopeReceiver: s.cfg.ExecutionPayloadEnvelopeReceiver,
		BlobReceiver:                     s.cfg.BlobReceiver,
		DataColumnReceiver:               s.cfg.DataColumnReceiver,
		Eth1BlockFetcher:                 s.cfg.ExecutionChainService,
		PendingDepositsFetcher:           s.cfg.PendingDepositFetcher,
		SlashingsPool:                    s.cfg.SlashingsPool,
		StateGen:                         s.cfg.StateGen,
		SyncCommitteePool:                s.cfg.SyncCommitteeObjectPool,
		ReplayerBuilder:                  ch,
		ExecutionEngineCaller:            s.cfg.ExecutionEngineCaller,
		BeaconDB:                         s.cfg.BeaconDB,
		BlockBuilder:                     s.cfg.BlockBuilder,
		BLSChangesPool:                   s.cfg.BLSChangesPool,
		ClockWaiter:                      s.cfg.ClockWaiter,
		CoreService:                      coreService,
		ProposerPreferencesCache:         s.cfg.ProposerPreferencesCache,
		SubscribedValidatorsCache:        s.cfg.SubscribedValidatorsCache,
		HighestBidCache:                  s.cfg.HighestBidCache,
		BuilderCircuitBreaker:            s.cfg.BuilderCircuitBreaker,
		PayloadIDCache:                   s.cfg.PayloadIDCache,
		ExecutionPayloadEnvelopeCache:    s.cfg.ExecutionPayloadEnvelopeCache,
		AttestationStateFetcher:          s.cfg.AttestationReceiver,
		GraffitiInfo:                     s.cfg.GraffitiInfo,
	}
	s.validatorServer = validatorServer
	nodeServer := &nodev1alpha1.Server{
		LogsStreamer:          logs.NewStreamServer(),
		StreamLogsBufferSize:  1000, // Enough to handle bursts of beacon node logs for gRPC streaming.
		BeaconDB:              s.cfg.BeaconDB,
		Server:                s.grpcServer,
		SyncChecker:           s.cfg.SyncService,
		GenesisTimeFetcher:    s.cfg.GenesisTimeFetcher,
		PeersFetcher:          s.cfg.PeersFetcher,
		PeerManager:           s.cfg.PeerManager,
		GenesisFetcher:        s.cfg.GenesisFetcher,
		POWChainInfoFetcher:   s.cfg.ExecutionChainInfoFetcher,
		BeaconMonitoringHost:  s.cfg.BeaconMonitoringHost,
		BeaconMonitoringPort:  s.cfg.BeaconMonitoringPort,
		OptimisticModeFetcher: s.cfg.OptimisticModeFetcher,
	}
	beaconChainServer := &beaconv1alpha1.Server{
		Ctx:                         s.ctx,
		BeaconDB:                    s.cfg.BeaconDB,
		AttestationCache:            s.cfg.AttestationCache,
		AttestationsPool:            s.cfg.AttestationsPool,
		SlashingsPool:               s.cfg.SlashingsPool,
		OptimisticModeFetcher:       s.cfg.OptimisticModeFetcher,
		HeadFetcher:                 s.cfg.HeadFetcher,
		FinalizationFetcher:         s.cfg.FinalizationFetcher,
		CanonicalFetcher:            s.cfg.CanonicalFetcher,
		DepositFetcher:              s.cfg.DepositFetcher,
		BlockFetcher:                s.cfg.ExecutionChainService,
		GenesisTimeFetcher:          s.cfg.GenesisTimeFetcher,
		StateNotifier:               s.cfg.StateNotifier,
		BlockNotifier:               s.cfg.BlockNotifier,
		AttestationNotifier:         s.cfg.OperationNotifier,
		Broadcaster:                 s.cfg.Broadcaster,
		StateGen:                    s.cfg.StateGen,
		SyncChecker:                 s.cfg.SyncService,
		ReceivedAttestationsBuffer:  make(chan *ethpbv1alpha1.Attestation, attestationBufferSize),
		CollectedAttestationsBuffer: make(chan []*ethpbv1alpha1.Attestation, attestationBufferSize),
		ReplayerBuilder:             ch,
		CoreService:                 coreService,
	}

	go validatorServer.PreparePQProposals()
	endpoints := s.endpoints(s.cfg.EnableDebugRPCEndpoints, blocker, stater, rewardFetcher, validatorServer, coreService, ch)
	for _, e := range endpoints {
		for i := range e.methods {
			s.cfg.Router.HandleFunc(
				fmt.Sprintf("%s %s", e.methods[i], e.template),
				e.handlerWithMiddleware(),
			)
		}
	}

	ethpbv1alpha1.RegisterNodeServer(s.grpcServer, nodeServer)
	ethpbv1alpha1.RegisterHealthServer(s.grpcServer, nodeServer)
	ethpbv1alpha1.RegisterBeaconChainServer(s.grpcServer, beaconChainServer)
	if s.cfg.EnableDebugRPCEndpoints {
		debugServer := &debugv1alpha1.Server{
			GenesisTimeFetcher: s.cfg.GenesisTimeFetcher,
			BeaconDB:           s.cfg.BeaconDB,
			StateGen:           s.cfg.StateGen,
			HeadFetcher:        s.cfg.HeadFetcher,
			PeerManager:        s.cfg.PeerManager,
			PeersFetcher:       s.cfg.PeersFetcher,
			ReplayerBuilder:    ch,
		}
		ethpbv1alpha1.RegisterDebugServer(s.grpcServer, debugServer)
	}
	ethpbv1alpha1.RegisterBeaconNodeValidatorServer(s.grpcServer, validatorServer)
	// Register reflection service on gRPC server.
	reflection.Register(s.grpcServer)

	return s
}

// paranoid build time check to ensure ChainInfoFetcher implements required interfaces
var _ stategen.CanonicalChecker = blockchain.ChainInfoFetcher(nil)
var _ stategen.CurrentSlotter = blockchain.ChainInfoFetcher(nil)

// Start the gRPC server.
func (s *Service) Start() {
	grpcprometheus.EnableHandlingTimeHistogram()
	if s.cfg.VerifierWaiter != nil && s.validatorServer != nil {
		go func() {
			ini, err := s.cfg.VerifierWaiter.WaitForInitializer(s.ctx)
			if err != nil {
				log.WithError(err).Error("Could not get verification initializer for validator server")
				return
			}
			s.validatorServer.NewExecutionPayloadBidVerifier = func(b interfaces.ROSignedExecutionPayloadBid, reqs []verification.Requirement) verification.ExecutionPayloadBidVerifier {
				return ini.NewExecutionPayloadBidVerifier(b, reqs)
			}
		}()
	}
	go func() {
		if s.listener != nil {
			if err := s.grpcServer.Serve(s.listener); err != nil {
				log.WithError(err).Errorf("Could not serve gRPC")
			}
		}
	}()
}

// Stop the service.
func (s *Service) Stop() error {
	s.cancel()
	if s.listener != nil {
		s.grpcServer.GracefulStop()
		log.Debug("Completed graceful stop of beacon-chain gRPC server")
	}
	return nil
}

// Status returns nil or credentialError
func (s *Service) Status() error {
	optimistic, err := s.cfg.OptimisticModeFetcher.IsOptimistic(s.ctx)
	if err != nil {
		return errors.Wrap(err, "failed to check if service is optimistic")
	}
	if optimistic {
		return errors.New("service is optimistic, validators can't perform duties " +
			"please check if execution layer is fully synced")
	}
	if s.cfg.SyncService.Syncing() {
		return errors.New("syncing")
	}
	if s.credentialError != nil {
		return s.credentialError
	}
	return nil
}

// Stream interceptor for new validator client connections to the beacon node.
func (s *Service) validatorStreamConnectionInterceptor(
	srv any,
	ss grpc.ServerStream,
	_ *grpc.StreamServerInfo,
	handler grpc.StreamHandler,
) error {
	s.logNewClientConnection(ss.Context())
	return handler(srv, ss)
}

// Unary interceptor for new validator client connections to the beacon node.
func (s *Service) validatorUnaryConnectionInterceptor(
	ctx context.Context,
	req any,
	_ *grpc.UnaryServerInfo,
	handler grpc.UnaryHandler,
) (any, error) {
	s.logNewClientConnection(ctx)
	return handler(ctx, req)
}

func (s *Service) logNewClientConnection(ctx context.Context) {
	if features.Get().DisableGRPCConnectionLogs {
		return
	}
	if clientInfo, ok := peer.FromContext(ctx); ok {
		// Check if we have not yet observed this grpc client connection
		// in the running beacon node.
		s.clientConnectionLock.Lock()
		defer s.clientConnectionLock.Unlock()
		if !s.connectedRPCClients[clientInfo.Addr] {
			log.WithFields(logrus.Fields{
				"addr": clientInfo.Addr.String(),
			}).Infof("gRPC client connected to beacon node")
			s.connectedRPCClients[clientInfo.Addr] = true
		}
	}
}
