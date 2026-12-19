package client

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/OffchainLabs/prysm/v7/api"
	"github.com/OffchainLabs/prysm/v7/api/client"
	eventClient "github.com/OffchainLabs/prysm/v7/api/client/event"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/encoding/bytesutil"
	prysmTrace "github.com/OffchainLabs/prysm/v7/monitoring/tracing/trace"
	"github.com/OffchainLabs/prysm/v7/time/slots"
	"github.com/pkg/errors"
	"go.opentelemetry.io/otel/trace"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// Time to wait before trying to reconnect with beacon node.
var backOffPeriod = 10 * time.Second

// runner encapsulates the main validator routine.
type runner struct {
	validator *validator
	// duties tracks the in-flight slot duties, which may outlive run.
	duties sync.WaitGroup
}

// newRunner creates a new runner instance and performs all necessary initialization.
// This function can return an error if initialization fails.
//
// Order of operations:
// 1 - Initialize validator data
// 2 - Wait for validator activation
func newRunner(ctx context.Context, v *validator) (*runner, error) {
	// Initialize validator and get head slot
	err := initialize(ctx, v)
	if err != nil {
		v.Done()
		return nil, err
	}
	currentSlot := slots.CurrentSlot(v.GenesisTime()) // set in v.WaitForChainStart
	// Prepare initial duties update
	ss, err := slots.EpochStart(slots.ToEpoch(currentSlot + 1))
	if err != nil {
		log.WithError(err).Error("Failed to get epoch start")
		ss = currentSlot
	}
	startDeadline := v.SlotDeadline(ss + params.BeaconConfig().SlotsPerEpoch - 1)
	startCtx, startCancel := context.WithDeadline(ctx, startDeadline)
	if err := v.UpdateDuties(startCtx); err != nil {
		// Don't return error here, just log it
		handleAssignmentError(err, currentSlot)
	}
	startCancel()

	v.logMissingPQKeys(currentSlot)
	v.checkPQRegistrations(ctx, currentSlot)

	// check if proposer settings is still nil
	// Set properties on the beacon node like the fee recipient for validators that are being used & active.
	if v.ProposerSettings() == nil {
		log.Warn("Validator client started without proposer settings such as fee recipient" +
			" and will continue to use settings provided in the beacon node.")
	}
	if err := v.PushProposerSettings(ctx, currentSlot, true); err != nil {
		log.WithError(err).Warn("Failed to push initial proposer settings, will retry on next slot")
	}
	return &runner{
		validator: v,
	}, nil
}

// run executes the main validator routine. This routine exits if the context is
// canceled. It returns a channel that will be closed when the routine exits.
//
// Order of operations:
// 1 - Wait for the next slot start
// 2 - Update assignments if needed
// 3 - Determine role at current slot
// 4 - Perform assigned role, if any
func (r *runner) run(ctx context.Context) {
	v := r.validator
	cleanup := v.Done
	defer cleanup()
	v.SetTicker()

	v.dutyAwareShutdown.start(v.GenesisTime(), v.hasRewardedDutyAt)
	defer v.dutyAwareShutdown.stop()

	for {
		select {
		case <-ctx.Done():
			log.Info("Context canceled, stopping validator")
			//nolint:govet
			return // Exit if context is canceled.
		case slot := <-v.NextSlot():
			if !v.healthMonitor.IsHealthy() {
				log.WithField("url", api.RedactEndpointList(r.validator.Host())).Warning("Beacon node unhealthy, stopping runner")
				return
			}

			// Restart the event stream if it died, or rebind it after a fallback
			v.EnsureEventStream(ctx, eventClient.DefaultEventTopics)

			deadline := v.SlotDeadline(slot)
			slotCtx, cancel := context.WithDeadline(ctx, deadline) //nolint:govet

			var span trace.Span
			slotCtx, span = prysmTrace.StartSpan(slotCtx, "validator.processSlot")
			span.SetAttributes(prysmTrace.Int64Attribute("slot", int64(slot))) // lint:ignore uintcast -- This conversion is OK for tracing.

			log := log.WithField("slot", slot)
			log.WithField("deadline", deadline).Debug("Set deadline for proposals and attestations")

			// Refresh assignments at the epoch boundary.
			if slots.IsEpochStart(slot) || v.retryPQKeyReload(slotCtx) {
				// From the PQ fork on, the duties are the ones of the XMSS names of the validators.
				if err := v.switchToPQKeymanager(slotCtx, slot); err != nil {
					log.WithError(err).Error("Could not name the validators by their XMSS keys at the PQ fork")
				}

				dutiesDeadline := v.SlotDeadline(slot + params.BeaconConfig().SlotsPerEpoch - 1)
				dutiesCtx, dutiesCancel := context.WithDeadline(ctx, dutiesDeadline)
				if err := v.UpdateDuties(dutiesCtx); err != nil {
					handleAssignmentError(err, slot)
					v.dutyAwareShutdown.markDone(slot)
					dutiesCancel()
					span.End()
					cancel()
					continue
				}
				dutiesCancel()

				v.logMissingPQKeys(slot)
				v.checkPQRegistrations(slotCtx, slot)
			}

			// Fetch the deferred next-epoch duties in the background. Pre-Gloas this
			// no-ops: only the split path records the indices needsNextFetch requires.
			if shouldFetchNextDuties(slot) {
				v.MaybeFetchNextDuties(ctx, slot)
			}

			// Background doppelganger check for keys quarantined by a key reload.
			v.CheckDoppelGangerMidEpoch(ctx, slot)

			// call push proposer settings often to account for the following edge cases:
			// proposer is activated at the start of epoch and tries to propose immediately
			// account has changed in the middle of an epoch
			if err := v.PushProposerSettings(slotCtx, slot, false); err != nil {
				log.WithError(err).Warn("Failed to update proposer settings")
			}

			// Start fetching domain data for the next epoch.
			if slots.IsEpochEnd(slot) {
				domainCtx, _ := context.WithDeadline(ctx, deadline) //nolint:govet
				go v.UpdateDomainDataCaches(domainCtx, slot+1)
			}

			var wg sync.WaitGroup

			allRoles, err := v.RolesAt(slotCtx, slot)
			if err != nil {
				log.WithError(err).Error("Could not get validator roles")
				v.dutyAwareShutdown.markDone(slot)
				span.End()
				cancel()
				continue
			}
			// performRoles calls span.End()
			rolesCtx, _ := context.WithDeadline(ctx, deadline) //nolint:govet
			performRoles(rolesCtx, allRoles, v, slot, &wg, span)
			r.duties.Go(wg.Wait)
		case e := <-v.EventsChan():
			v.ProcessEvent(ctx, e)
		case currentKeys := <-v.AccountsChangedChan(): // should be less of a priority than next slot
			onAccountsChanged(ctx, v, currentKeys)
		}
	}
}

func shouldFetchNextDuties(slot primitives.Slot) bool {
	return slots.SinceEpochStarts(slot) >= nextDutiesFetchSlot()
}

func onAccountsChanged(ctx context.Context, v *validator, current [][48]byte) {
	ctx, span := prysmTrace.StartSpan(ctx, "validator.accountsChanged")
	defer span.End()

	if err := v.loadPQKeys(ctx); err != nil {
		log.WithError(err).Error("Could not derive the post-quantum keys of the reloaded keys")
	}

	anyActive, err := v.HandleKeyReload(ctx, current)
	if err != nil {
		log.WithError(err).Error("Could not properly handle reloaded keys")
	}

	v.checkPQRegistrations(ctx, slots.CurrentSlot(v.GenesisTime()))
	if !anyActive {
		log.Warn("No active keys found. Waiting for activation...")
		err := v.WaitForActivation(ctx)
		if err != nil {
			log.WithError(err).Warn("Could not wait for validator activation")
		} else {
			log.Debug("Resetting slot ticker after waiting for validator activation.")
			v.SetTicker()
		}
	}
}

func initialize(ctx context.Context, v *validator) error {
	ctx, span := prysmTrace.StartSpan(ctx, "validator.initialize")
	defer span.End()

	ticker := time.NewTicker(backOffPeriod)
	defer ticker.Stop()

	firstTime := true
	kmInitialized := false

	for {
		if !firstTime {
			// Wait out the backoff before retrying, but keep watching the context so a
			// cancellation is observed immediately instead of up to backOffPeriod later.
			select {
			case <-ticker.C:
			case <-ctx.Done():
				log.Info("Context canceled, stopping validator")
				return ctx.Err()
			}
		}

		firstTime = false

		if err := v.WaitForChainStart(ctx); err != nil {
			if isConnectionError(err) {
				log.WithError(err).Warn("Could not determine if beacon chain started")
				continue
			}

			return errors.Wrap(err, "could not determine if beacon chain started")
		}

		// Initialize the keymanager once per runner.
		if !kmInitialized {
			if err := v.WaitForKeymanagerInitialization(ctx); err != nil {
				return errors.Wrap(err, "Wallet is not ready")
			}
			kmInitialized = true
		}

		if err := v.WaitForSync(ctx); err != nil {
			if isConnectionError(err) {
				log.WithError(err).Warn("Could not determine if beacon chain started")
				continue
			}

			return errors.Wrap(err, "could not determine if beacon node synced")
		}

		if err := v.WaitForActivation(ctx); err != nil {
			return errors.Wrap(err, "could not wait for validator activation")
		}

		if err := v.CheckDoppelGangerAtStartup(ctx); err != nil {
			if isConnectionError(err) {
				log.WithError(err).Warn("Could not wait for checking doppelganger")
				continue
			}

			return errors.Wrap(err, "could not succeed with doppelganger check")
		}
		break
	}

	return nil
}

func performRoles(slotCtx context.Context, allRoles map[[48]byte][]validatorRole, v *validator, slot primitives.Slot, wg *sync.WaitGroup, span trace.Span) {
	// Tracks the duties earning rewards, to know when the validator client can be restarted without missing any of them.
	var rewardedWg sync.WaitGroup

	for pubKey, roles := range allRoles {
		for _, role := range roles {
			rewarded := isRewardedRole(role)
			if rewarded {
				rewardedWg.Add(1)
			}

			wg.Go(func() {
				if rewarded {
					defer rewardedWg.Done()
				}

				if isPQSlot(slot) {
					v.performRolePQ(slotCtx, role, slot, pubKey)
					return
				}

				switch role {
				case roleAttester:
					v.SubmitAttestation(slotCtx, slot, pubKey)
				case roleProposer:
					v.ProposeBlock(slotCtx, slot, pubKey)
				case roleAggregator:
					v.SubmitAggregateAndProof(slotCtx, slot, pubKey)
				case roleSyncCommittee:
					v.SubmitSyncCommitteeMessage(slotCtx, slot, pubKey)
				case roleSyncCommitteeAggregator:
					v.SubmitSignedContributionAndProof(slotCtx, slot, pubKey)
				case rolePTCMember:
					v.SubmitPayloadAttestation(slotCtx, slot, pubKey)
				case roleUnknown:
					log.WithField("pubkey", fmt.Sprintf("%#x", bytesutil.Trunc(pubKey[:]))).Trace("No active roles, doing nothing")
				default:
					log.Warnf("Unhandled role %v", role)
				}
			})
		}
	}

	go func() {
		rewardedWg.Wait()
		v.dutyAwareShutdown.markDone(slot)
	}()

	// Wait for all processes to complete, then report span complete.
	go func() {
		wg.Wait()
		defer span.End()
		defer func() {
			if err := recover(); err != nil { // catch any panic in logging
				log.WithField("error", err).
					Error("Panic occurred when logging validator report. This" +
						" should never happen! Please file a report at github.com/prysmaticlabs/prysm/issues/new")
			}
		}()
		// Log submissions from the current slot
		v.LogSubmissions(slot)

		// Log performance in the previous slot
		if err := v.LogValidatorGainsAndLosses(slotCtx, slot); err != nil {
			log.WithError(err).Error("Could not report validator's rewards/penalties")
		}
	}()
}

// isRewardedRole returns true if performing the role earns rewards.
// Aggregations, sync committee contributions and payload attestations do not.
func isRewardedRole(role validatorRole) bool {
	return role == roleAttester || role == roleProposer || role == roleSyncCommittee
}

func isConnectionError(err error) bool {
	return err != nil && errors.Is(err, client.ErrConnectionIssue)
}

func handleAssignmentError(err error, slot primitives.Slot) {
	if errors.Is(err, ErrValidatorsAllExited) {
		log.Warn(ErrValidatorsAllExited)
	} else if errCode, ok := status.FromError(err); ok && errCode.Code() == codes.NotFound {
		log.WithField(
			"epoch", slot/params.BeaconConfig().SlotsPerEpoch,
		).Warn("Validator not yet assigned to epoch")
	} else {
		log.WithError(err).Error("Failed to update assignments")
	}
}
