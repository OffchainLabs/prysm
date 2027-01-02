package client

import (
	"context"
	"slices"
	"time"

	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/monitoring/tracing"
	"github.com/OffchainLabs/prysm/v7/monitoring/tracing/trace"
	"github.com/OffchainLabs/prysm/v7/time/slots"
	"github.com/pkg/errors"
)

// WaitForActivation checks whether the validator pubkey is in the active
// validator set. If not, this operation will block until an activation message is
// received. This method also monitors the keymanager for updates while waiting for an activation
// from the gRPC server.
//
// If the channel parameter is nil, WaitForActivation creates and manages its own channel.
func (v *validator) WaitForActivation(ctx context.Context) error {
	return v.waitForActivation(ctx, false)
}

// waitForActivation implements WaitForActivation. accountsChanged marks passes
// entered after a key change, whose keys HandleKeyReload never saw.
func (v *validator) waitForActivation(ctx context.Context, accountsChanged bool) error {
	ctx, span := trace.StartSpan(ctx, "validator.WaitForActivation")
	defer span.End()

	for {
		// Step 1: Fetch validating public keys.
		validatingKeys, err := v.km.FetchValidatingPublicKeys(ctx)
		if err != nil {
			return errors.Wrap(err, msgCouldNotFetchKeys)
		}

		// Startup keys are vetted by the startup doppelganger check instead.
		if accountsChanged {
			v.trackReloadedKeysForDoppelGanger(validatingKeys)
		}

		// Step 2: If no keys, wait for accounts change or context cancellation.
		if len(validatingKeys) == 0 {
			log.Warn(msgNoKeysFetched)
			if err := v.waitForAccountsChange(ctx); err != nil {
				return errors.Wrap(err, "could not wait for accounts change")
			}
			accountsChanged = true
			continue
		}

		// Step 3: update validator statuses in cache, waiting out a broken connection.
		if err := v.updateValidatorStatusCache(ctx, validatingKeys); err != nil {
			if ctx.Err() != nil {
				return errors.Wrap(ctx.Err(), "context closed while waiting for activation")
			}
			tracing.AnnotateError(span, err)
			log.WithError(err).Error("Connection broken while waiting for activation. Reconnecting...")
			if err := v.healthMonitor.WaitForHealthy(ctx); err != nil {
				return errors.Wrap(err, "could not wait for a healthy beacon node")
			}
			continue
		}

		// Step 4: Check and log validator statuses.
		if v.checkAndLogValidatorStatus() {
			return nil
		}

		// Step 5: An exited validator keeps its sync committee seat until the period
		// ends: that duty is still to be served with no active validator left.
		if v.exitedKeysHoldSyncDuty(ctx) {
			log.Info("No active validator keys, but an exited validator still holds a sync committee duty")
			return nil
		}

		// Step 6: If no active validators, wait for accounts change, context cancellation, or next epoch.
		changed, err := v.waitForNextEpoch(ctx, v.genesisTime)
		if err != nil {
			return errors.Wrap(err, "could not wait for next epoch")
		}
		if changed {
			accountsChanged = true
		}
	}
}

// exitedKeysHoldSyncDuty reports whether an exited validator sits in the sync
// committee of the current or of the next epoch: the last slot of an epoch signs
// for the next epoch's committee. A failed lookup counts as no duty, which leaves
// the caller waiting and checking again at the next epoch. Keys held pending a
// doppelganger check count too: only the duty loop can clear them.
func (v *validator) exitedKeysHoldSyncDuty(ctx context.Context) bool {
	epoch := slots.ToEpoch(slots.CurrentSlot(v.genesisTime))
	if epoch < params.BeaconConfig().AltairForkEpoch {
		return false
	}
	var indices []primitives.ValidatorIndex
	for _, st := range v.statusCache() {
		if mayHoldSyncDuty(st.status) {
			indices = append(indices, st.index)
		}
	}
	if len(indices) == 0 {
		return false
	}
	slices.Sort(indices)

	epochs := []primitives.Epoch{epoch}
	// The next epoch has a different committee only across a period boundary.
	if slots.SyncCommitteePeriod(epoch+1) != slots.SyncCommitteePeriod(epoch) {
		epochs = append(epochs, epoch+1)
	}
	for _, e := range epochs {
		resp, err := v.validatorClient.SyncCommitteeDuties(ctx, e, indices)
		if err != nil {
			log.WithError(err).Warn("Could not check the sync committee duties of exited validators")
			continue
		}
		if resp != nil && len(resp.Duties) > 0 {
			return true
		}
	}
	return false
}

// waitForAccountsChange blocks until the keymanager reports a key change.
func (v *validator) waitForAccountsChange(ctx context.Context) error {
	select {
	case <-ctx.Done():
		log.Debug("Context closed, exiting waitForAccountsChange")
		return ctx.Err()
	case <-v.accountsChangedChannel:
		return nil
	}
}

// waitForNextEpoch blocks until the next epoch starts, or returns true as soon
// as the accounts change instead.
func (v *validator) waitForNextEpoch(ctx context.Context, genesis time.Time) (bool, error) {
	waitTime, err := slots.SecondsUntilNextEpochStart(genesis)
	if err != nil {
		return false, errors.Wrap(err, "could not compute time until next epoch")
	}
	log.WithField("seconds_until_next_epoch", waitTime).Warn("No active validator keys provided. Waiting until next epoch to check again...")
	select {
	case <-ctx.Done():
		log.Debug("Context closed, exiting waitForNextEpoch")
		return false, ctx.Err()
	case <-v.accountsChangedChannel:
		return true, nil
	case <-time.After(time.Duration(waitTime) * time.Second):
		log.Debug("Done waiting for epoch start")
		return false, nil
	}
}
