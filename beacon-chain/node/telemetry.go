package node

import (
	"context"
	"os"
	"slices"
	"sync"
	"time"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/startup"
	"github.com/OffchainLabs/prysm/v7/cmd/beacon-chain/flags"
	fieldparams "github.com/OffchainLabs/prysm/v7/config/fieldparams"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/monitoring/telemetry"
	cltel "github.com/OffchainLabs/prysm/v7/monitoring/telemetry/cl"
	orbittel "github.com/OffchainLabs/prysm/v7/monitoring/telemetry/orbit"
	"github.com/OffchainLabs/prysm/v7/runtime/version"
	"github.com/pkg/errors"
	"github.com/urfave/cli/v2"
)

const telemetryShutdownTimeout = 5 * time.Second

type telemetryService struct {
	ctx         context.Context
	cancel      context.CancelFunc
	started     sync.WaitGroup
	emitter     *telemetry.Emitter
	clockWaiter startup.ClockWaiter
	// Sorted slot positions of the vote profiles, nil for a profile that is off.
	ptcSlots         []uint64
	attestationSlots []uint64
}

// The flag and the exporter settings are checked here so a bad configuration stops the node at startup.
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
		cfg := params.BeaconConfig()
		clContext := cltel.Context{
			GenesisValidatorsRoot: clock.GenesisValidatorsRoot(),
			GenesisTime:           clock.GenesisTime(),
			SlotDuration:          cfg.SlotDuration(),
			ClientCommit:          version.GitCommit(),
		}
		// The cl contract covers split envelopes only, a block that embeds its payload has stages it cannot carry.
		if cfg.GloasForkEpoch == 0 {
			cltel.Start(s.emitter, clContext)
		} else if s.emitter.Enabled(telemetry.FamilyCL) {
			log.Warn("The cl telemetry events need the Gloas fork at genesis, none are exported")
		}
		cltel.StartVotes(s.emitter, clContext, uint64(cfg.SlotsPerEpoch), s.ptcSlots, s.attestationSlots)
		if cfg.PQForkEpoch != cfg.FarFutureEpoch {
			orbittel.Start(s.emitter, orbittel.Context{
				GenesisValidatorsRoot: clock.GenesisValidatorsRoot(),
				GenesisTime:           clock.GenesisTime(),
				SlotDuration:          cfg.SlotDuration(),
				ClientCommit:          version.GitCommit(),
				ForkDigest:            params.ForkDigest(cfg.PQForkEpoch),
				TotalSignatures:       cfg.MaxAttestationSignaturesPerBlock,
				OrbitSignatures:       cfg.MaxOrbitAttestationSignaturesPerBlock,
				SlashingSignatures:    cfg.MaxAttesterSlashingSignaturesPerBlock,
				SignatureBytes:        fieldparams.XMSSSignatureLength,
			})
		} else if s.emitter.Enabled(telemetry.FamilyOrbit) {
			log.Warn("The orbit telemetry events need the PQ fork scheduled, none are exported")
		}
		log.WithField("nodeId", s.emitter.NodeID()).Info("Exporting telemetry events")
	})
}

// The clock waiter is joined first so it cannot start a recorder on an emitter that is shutting down.
func (s *telemetryService) Stop() error {
	s.cancel()
	s.started.Wait()
	ctx, cancel := context.WithTimeout(context.Background(), telemetryShutdownTimeout)
	defer cancel()
	cltel.Stop()
	cltel.StopVotes(time.Now().Add(telemetryShutdownTimeout))
	orbittel.Stop()
	return s.emitter.Shutdown(ctx)
}

func (*telemetryService) Status() error {
	return nil
}
