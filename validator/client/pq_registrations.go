package client

import (
	"context"
	"errors"
	"fmt"
	"slices"

	fieldparams "github.com/OffchainLabs/prysm/v7/config/fieldparams"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/encoding/bytesutil"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/time/slots"
	"github.com/OffchainLabs/prysm/v7/validator/client/iface"
	"github.com/OffchainLabs/prysm/v7/validator/pqkeys"
	"github.com/sirupsen/logrus"
)

const pqProposerSettingsErrorEpochs = 2 // Epochs before the PQ fork from which a missing XMSS-keyed proposer setting is an error.

var errXMSSKeyRegisteredTwice = errors.New("another validator registered the same XMSS key") // Two validators registered one XMSS key.

// isPQRegistrationSlot reports whether `slot` is between the Hegota (Heze) and the PQ forks: the only slots when the
// beacon state holds EIP-8483 registrations still to apply. With the PQ fork at genesis, no slot is.
func isPQRegistrationSlot(slot primitives.Slot) bool {
	return slots.ToEpoch(slot) >= params.BeaconConfig().HezeForkEpoch && !isPQSlot(slot)
}

// hasValidatorIndex reports whether a validator of status `status` is in the beacon state, with an index.
func hasValidatorIndex(status ethpb.ValidatorStatus) bool {
	switch status {
	case ethpb.ValidatorStatus_PENDING,
		ethpb.ValidatorStatus_ACTIVE,
		ethpb.ValidatorStatus_EXITING,
		ethpb.ValidatorStatus_SLASHING,
		ethpb.ValidatorStatus_EXITED:
		return true
	default:
		return false
	}
}

// checkPQRegistrations checks the EIP-8483 registration of each validator of the validator client, as the head state
// holds it at `slot`. From the PQ fork on, a validator is named by its registered XMSS key: its registration must
// match a local key.
//
// It logs once each change of the registration status of a validator: no registration, a registration that does not
// match a local key, or a matching one. At each call, it also warns about each validator with proposer settings for
// its BLS key and none for its registered XMSS key: these settings stop applying at the PQ fork.
// It does nothing outside the slots between the Hegota and the PQ forks, or without post-quantum keys.
// It is not safe for concurrent use: it updates v.pqRegistrationLogs without a lock.
func (v *validator) checkPQRegistrations(ctx context.Context, slot primitives.Slot) {
	if v.pqKeys == nil || !isPQRegistrationSlot(slot) {
		return
	}

	client, ok := v.pqClient()
	if !ok {
		log.Error("The validator client has no PQ beacon API client: cannot read the PQ registrations")
		return
	}

	pubkeyByIndex := make(map[primitives.ValidatorIndex][fieldparams.BLSPubkeyLength]byte)
	for pubkey, status := range v.statusCache() {
		if status.status == nil || !hasValidatorIndex(status.status.Status) {
			continue
		}

		pubkeyByIndex[status.index] = pubkey
	}

	if len(pubkeyByIndex) == 0 {
		return
	}

	indices := make([]primitives.ValidatorIndex, 0, len(pubkeyByIndex))
	for index := range pubkeyByIndex {
		indices = append(indices, index)
	}
	slices.Sort(indices)

	registrations, err := client.ValidatorPQRegistrations(ctx, indices)
	if err != nil {
		log.WithError(err).Warning("Could not get the PQ registrations of the validators")
		return
	}

	registrationByIndex := make(map[primitives.ValidatorIndex]*iface.ValidatorPQRegistration, len(registrations))
	registrationCount := make(map[[fieldparams.XMSSPubkeyLength]byte]int, len(registrations))
	for _, registration := range registrations {
		pubkey, ok := pubkeyByIndex[registration.Index]
		if !ok || pubkey != registration.BLSPubkey {
			log.WithFields(logrus.Fields{
				"index":  registration.Index,
				"pubkey": fmt.Sprintf("%#x", bytesutil.Trunc(registration.BLSPubkey[:])),
			}).Warning("The beacon node returned a PQ registration for a validator not asked for")
			continue
		}

		registrationByIndex[registration.Index] = registration
		registrationCount[registration.XMSSPubkey]++
	}

	for _, index := range indices {
		pubkey := pubkeyByIndex[index]
		registration, ok := registrationByIndex[index]
		if !ok {
			v.logPQRegistration(pubkey, index, nil, nil)
			continue
		}

		err := v.pqKeys.CheckRegistration(registration.XMSSPubkey, registration.VRFRoot)
		if err == nil && registrationCount[registration.XMSSPubkey] > 1 {
			err = errXMSSKeyRegisteredTwice
		}

		v.logPQRegistration(pubkey, index, registration, err)
		if err == nil {
			v.warnPQProposerSettings(pubkey, registration, slot)
		}
	}
}

// logPQRegistration logs the registration status of the validator of BLS public key `pubkey` and index `index`: no
// registration when `registration` is nil, a registration that does not match a local key when `err` is not nil, or
// else a matching one. It logs a status once, until it changes.
// It is not safe for concurrent use: it updates v.pqRegistrationLogs without a lock.
func (v *validator) logPQRegistration(
	pubkey [fieldparams.BLSPubkeyLength]byte,
	index primitives.ValidatorIndex,
	registration *iface.ValidatorPQRegistration,
	err error,
) {
	logger := log.WithFields(logrus.Fields{
		"index":  index,
		"pubkey": fmt.Sprintf("%#x", bytesutil.Trunc(pubkey[:])),
	})

	status := "none"
	if registration != nil {
		logger = logger.WithField("xmssPubkey", fmt.Sprintf("%#x", bytesutil.Trunc(registration.XMSSPubkey[:])))
		status = fmt.Sprintf("%#x", registration.XMSSPubkey)
		if err != nil {
			status += ": " + err.Error()
		}
	}

	if v.pqRegistrationLogs == nil {
		v.pqRegistrationLogs = make(map[[fieldparams.BLSPubkeyLength]byte]string)
	}

	if v.pqRegistrationLogs[pubkey] == status {
		return
	}

	v.pqRegistrationLogs[pubkey] = status

	switch {
	case registration == nil:
		logger.Warning("The validator has no PQ registration: it gets no duty from the PQ fork on")
	case err != nil:
		logger.WithError(err).Error("The XMSS key registered for this validator cannot be used: it gets no duty from the PQ fork on")
	default:
		logger.Info("The validator registered a local XMSS key")
	}
}

// warnPQProposerSettings warns when the proposer settings hold an entry for the BLS public key `pubkey` of a
// validator and none for the 48 byte form of its registered XMSS key: from the PQ fork on, the validator is named by
// the latter, and the default settings apply to it. The warning is an error in the last epochs before the PQ fork.
func (v *validator) warnPQProposerSettings(pubkey [fieldparams.BLSPubkeyLength]byte, registration *iface.ValidatorPQRegistration, slot primitives.Slot) {
	settings := v.ProposerSettings()
	if settings == nil || settings.ProposeConfig == nil {
		return
	}

	pqPubkey := pqkeys.ClientPubkey(registration.XMSSPubkey)
	if settings.ProposeConfig[pubkey] == nil || settings.ProposeConfig[pqPubkey] != nil {
		return
	}

	pqForkEpoch := params.BeaconConfig().PQForkEpoch
	logger := log.WithFields(logrus.Fields{
		"index":       registration.Index,
		"pubkey":      fmt.Sprintf("%#x", pubkey),
		"addPubkey":   fmt.Sprintf("%#x", pqPubkey),
		"pqForkEpoch": pqForkEpoch,
	})

	message := "The proposer settings of this validator are keyed by its BLS public key: from the PQ fork on, its default settings apply. Add an entry for addPubkey"
	if slots.ToEpoch(slot)+pqProposerSettingsErrorEpochs >= pqForkEpoch {
		logger.Error(message)
		return
	}

	logger.Warning(message)
}
