package node

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/blockchain"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/pq"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/operations/attestations/pqpool"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/startup"
	initialsync "github.com/OffchainLabs/prysm/v7/beacon-chain/sync/initial-sync"
	"github.com/OffchainLabs/prysm/v7/cmd"
	"github.com/OffchainLabs/prysm/v7/cmd/beacon-chain/flags"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/monitoring/telemetry"
	cltel "github.com/OffchainLabs/prysm/v7/monitoring/telemetry/cl"
	pqtel "github.com/OffchainLabs/prysm/v7/monitoring/telemetry/pq"
	"github.com/OffchainLabs/prysm/v7/runtime/version"
	"github.com/pkg/errors"
	"github.com/urfave/cli/v2"
)

func configurePQProver(cliCtx *cli.Context) error {
	threads := cliCtx.Int(flags.PQProverThreads.Name)
	if threads < 0 {
		return errors.New("pq-prover-threads must not be negative")
	}
	backend, err := pq.NewLeanVMBackend(threads)
	if err != nil {
		return errors.Wrap(err, "could not start the leanVM prover")
	}
	pq.Proofs = backend
	return nil
}

func (b *BeaconNode) registerPQTimingService() error {
	measure := b.cliCtx.Bool(flags.PQMeasurement.Name)
	output := b.cliCtx.String(flags.PQTimingOutput.Name)
	if measure && output == "" {
		output = filepath.Join(b.cliCtx.String(cmd.DataDirFlag.Name), "pq-timing")
	}
	if output == "" {
		return nil
	}
	var chainService *blockchain.Service
	if err := b.services.FetchService(&chainService); err != nil {
		return err
	}
	var initSync *initialsync.Service
	if err := b.services.FetchService(&initSync); err != nil {
		return err
	}
	peers := b.fetchP2P().Peers()
	backend := "concatenation"
	if pq.Proofs.Succinct() {
		backend = "leanvm"
	}
	return b.services.RegisterService(pqpool.NewObserver(b.ctx, &pqpool.ObserverConfig{
		Pool:        b.pqAttestationPool,
		Head:        chainService,
		ClockWaiter: b.ClockWaiter,
		Syncing:     initSync.Syncing,
		Peers:       func() int { return len(peers.Connected()) },
		Output:      output,
		Measure:     measure,
		Network:     params.BeaconConfig().ConfigName,
		Version:     version.Version(),
		Backend:     backend,
	}))
}

const telemetryShutdownTimeout = 5 * time.Second

type telemetryService struct {
	ctx           context.Context
	cancel        context.CancelFunc
	started       sync.WaitGroup
	emitter       *telemetry.Emitter
	clockWaiter   startup.ClockWaiter
	proverThreads int
	// Sorted slot positions of the vote profiles, nil for a profile that is off.
	ptcSlots         []uint64
	attestationSlots []uint64
}

// The flag and the exporter settings are checked here, so a bad configuration stops the node at startup.
func (b *BeaconNode) registerTelemetryService() error {
	var families []string
	if b.cliCtx.IsSet(flags.TelemetryEvents.Name) {
		if telemetry.FlagOccurrences(os.Args[1:], telemetry.FlagName, valuedFlag(b.cliCtx)) > 1 {
			return errors.Errorf("--%s may be given only once", telemetry.FlagName)
		}
		var err error
		if families, err = telemetry.ParseFamilies(b.cliCtx.String(flags.TelemetryEvents.Name)); err != nil {
			return err
		}
	}
	slotsPerEpoch := uint64(params.BeaconConfig().SlotsPerEpoch)
	ptcSlots, err := telemetry.ParseSlotSampling(telemetry.PTCSlotsFlagName, voteSlotOccurrences(b.cliCtx, telemetry.PTCSlotsFlagName),
		b.cliCtx.String(flags.TelemetryPTCSlots.Name), slices.Contains(families, telemetry.FamilyCLPTC), slotsPerEpoch)
	if err != nil {
		return err
	}
	attestationSlots, err := telemetry.ParseSlotSampling(telemetry.AttestationSlotsFlagName, voteSlotOccurrences(b.cliCtx, telemetry.AttestationSlotsFlagName),
		b.cliCtx.String(flags.TelemetryAttestationSlots.Name), slices.Contains(families, telemetry.FamilyCLAttestation), slotsPerEpoch)
	if err != nil {
		return err
	}
	if len(families) == 0 {
		return nil
	}
	emitter, err := telemetry.New(b.ctx, telemetry.Config{Families: families, ServiceName: "prysm-bn"})
	if err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(b.ctx)
	return b.services.RegisterService(&telemetryService{
		ctx:              ctx,
		cancel:           cancel,
		emitter:          emitter,
		clockWaiter:      b.ClockWaiter,
		proverThreads:    b.cliCtx.Int(flags.PQProverThreads.Name),
		ptcSlots:         ptcSlots,
		attestationSlots: attestationSlots,
	})
}

// A flag set outside the arguments, in a config file, is one occurrence.
func voteSlotOccurrences(cliCtx *cli.Context, flag string) int {
	if n := telemetry.FlagOccurrences(os.Args[1:], flag, valuedFlag(cliCtx)); n > 0 || !cliCtx.IsSet(flag) {
		return n
	}
	return 1
}

// Every flag but a boolean one takes the next argument as its value.
func valuedFlag(cliCtx *cli.Context) func(name string) bool {
	booleans := make(map[string]bool)
	if cliCtx.App != nil {
		for _, f := range cliCtx.App.Flags {
			if _, ok := f.(*cli.BoolFlag); ok {
				for _, name := range f.Names() {
					booleans[name] = true
				}
			}
		}
	}
	return func(name string) bool { return !booleans[name] }
}

func (s *telemetryService) Start() {
	s.started.Go(func() {
		clock, err := s.clockWaiter.WaitForClock(s.ctx)
		if err != nil || s.ctx.Err() != nil {
			return
		}
		pqtel.Start(s.emitter, pqtel.Context{
			Network:                params.BeaconConfig().ConfigName,
			GenesisValidatorsRoot:  clock.GenesisValidatorsRoot(),
			GenesisTime:            clock.GenesisTime(),
			SlotDuration:           params.BeaconConfig().SlotDuration(),
			ClientCommit:           version.GitCommit(),
			ProverRevision:         pq.ProverRevision(),
			EffectiveProverThreads: s.proverThreads,
		})
		// The cl contract covers split envelopes only, a block that embeds its payload has stages it cannot carry.
		if params.BeaconConfig().GloasForkEpoch == 0 {
			cltel.Start(s.emitter, cltel.Context{
				GenesisValidatorsRoot: clock.GenesisValidatorsRoot(),
				GenesisTime:           clock.GenesisTime(),
				SlotDuration:          params.BeaconConfig().SlotDuration(),
				ClientCommit:          version.GitCommit(),
			})
		} else if s.emitter.Enabled(telemetry.FamilyCL) {
			log.Warn("The cl telemetry events need the Gloas fork at genesis, none are exported")
		}
		cltel.StartVotes(s.emitter, cltel.Context{
			GenesisValidatorsRoot: clock.GenesisValidatorsRoot(),
			GenesisTime:           clock.GenesisTime(),
			SlotDuration:          params.BeaconConfig().SlotDuration(),
			ClientCommit:          version.GitCommit(),
		}, uint64(params.BeaconConfig().SlotsPerEpoch), s.ptcSlots, s.attestationSlots)
		log.WithField("nodeId", s.emitter.NodeID()).Info("Exporting telemetry events")
	})
}

// The clock waiter is stopped and joined first, so it cannot start a recorder on an emitter that is shutting down.
func (s *telemetryService) Stop() error {
	s.cancel()
	s.started.Wait()
	ctx, cancel := context.WithTimeout(context.Background(), telemetryShutdownTimeout)
	defer cancel()
	pqtel.Stop()
	cltel.Stop()
	cltel.StopVotes(time.Now().Add(telemetryShutdownTimeout))
	return s.emitter.Shutdown(ctx)
}

func (*telemetryService) Status() error {
	return nil
}
