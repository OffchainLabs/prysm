package gloas

import (
	"slices"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/helpers"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state/stateutil"
	fieldparams "github.com/OffchainLabs/prysm/v7/config/fieldparams"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/encoding/bytesutil"
	enginev1 "github.com/OffchainLabs/prysm/v7/proto/engine/v1"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/time/slots"
	"github.com/pkg/errors"
)

type xmssPubkey = [fieldparams.XMSSPubkeyLength]byte

type preregistration interface {
	GetPubkey() []byte
}

func toXMSSPubkey(b []byte) xmssPubkey {
	var key xmssPubkey
	copy(key[:], b)
	return key
}

// Spec: get_validator_preregistration and get_builder_preregistration
func preregistrationsByPubkey[T preregistration](list []T) map[xmssPubkey]T {
	byPubkey := make(map[xmssPubkey]T, len(list))
	for _, p := range list {
		byPubkey[toXMSSPubkey(p.GetPubkey())] = p
	}
	return byPubkey
}

// Spec: remove_validator_preregistration and remove_builder_preregistration
func remainingPreregistrations[T preregistration](list []T, kept map[xmssPubkey]T) []T {
	return slices.DeleteFunc(list, func(p T) bool {
		_, ok := kept[toXMSSPubkey(p.GetPubkey())]
		return !ok
	})
}

// Spec: process_validator_preregistration_request
func processValidatorPreregistrationRequests(st state.BeaconState, requests []*enginev1.ValidatorPreregistrationRequest) error {
	if len(requests) == 0 {
		return nil
	}
	preregistrations, err := st.ValidatorPreregistrations()
	if err != nil {
		return errors.Wrap(err, "could not get validator preregistrations")
	}
	known := preregistrationsByPubkey(preregistrations)

	// Spec: is_pending_validator, one pass over the queue for the whole batch
	pending := make(map[[fieldparams.BLSPubkeyLength]byte]bool, len(requests))
	for _, request := range requests {
		pending[stateutil.PadXMSSPubkey(request.GetPubkey())] = false
	}
	if err := st.ForEachPendingDeposit(func(deposit *ethpb.PendingDeposit) error {
		pubkey := helpers.ValidatorDepositPubkeyPQ(deposit.PublicKey, deposit.WithdrawalCredentials)
		if _, ok := pending[pubkey]; ok {
			pending[pubkey] = true
		}
		return nil
	}); err != nil {
		return errors.Wrap(err, "could not read pending deposits")
	}

	cfg := params.BeaconConfig()
	expiry := slots.ToEpoch(st.Slot()) + cfg.PreregistrationExpiryEpochs
	before := len(preregistrations)
	for _, request := range requests {
		if uint64(len(preregistrations)) >= cfg.PreregistrationsLimit {
			break
		}
		if request == nil {
			continue
		}
		key := toXMSSPubkey(request.Pubkey)
		if _, ok := known[key]; ok {
			continue
		}
		padded := stateutil.PadXMSSPubkey(request.Pubkey)
		if _, ok := st.ValidatorIndexByPubkey(padded); ok || pending[padded] {
			continue
		}
		p := &ethpb.ValidatorPreregistration{
			Pubkey:                bytesutil.SafeCopyBytes(request.Pubkey),
			WithdrawalCredentials: bytesutil.SafeCopyBytes(request.WithdrawalCredentials),
			VrfRoot:               bytesutil.SafeCopyBytes(request.VrfRoot),
			ExpiryEpoch:           expiry,
		}
		preregistrations = append(preregistrations, p)
		known[key] = p
	}
	if len(preregistrations) == before {
		return nil
	}
	return st.SetValidatorPreregistrations(preregistrations)
}

// Spec: process_builder_preregistration_request
func processBuilderPreregistrationRequests(st state.BeaconState, requests []*enginev1.BuilderPreregistrationRequest) error {
	if len(requests) == 0 {
		return nil
	}
	preregistrations, err := st.BuilderPreregistrations()
	if err != nil {
		return errors.Wrap(err, "could not get builder preregistrations")
	}
	known := preregistrationsByPubkey(preregistrations)

	cfg := params.BeaconConfig()
	expiry := slots.ToEpoch(st.Slot()) + cfg.PreregistrationExpiryEpochs
	before := len(preregistrations)
	for _, request := range requests {
		if uint64(len(preregistrations)) >= cfg.PreregistrationsLimit {
			break
		}
		if request == nil {
			continue
		}
		key := toXMSSPubkey(request.Pubkey)
		if _, ok := known[key]; ok {
			continue
		}
		if _, ok := st.BuilderIndexByPubkey(stateutil.PadXMSSPubkey(request.Pubkey)); ok {
			continue
		}
		p := &ethpb.BuilderPreregistration{
			Pubkey:                bytesutil.SafeCopyBytes(request.Pubkey),
			WithdrawalCredentials: bytesutil.SafeCopyBytes(request.WithdrawalCredentials),
			ExpiryEpoch:           expiry,
		}
		preregistrations = append(preregistrations, p)
		known[key] = p
	}
	if len(preregistrations) == before {
		return nil
	}
	return st.SetBuilderPreregistrations(preregistrations)
}

// Spec: process_preregistration_expiry
func ProcessPreregistrationExpiry(st state.BeaconState) error {
	bid, err := st.LatestExecutionPayloadBid()
	if err != nil {
		return errors.Wrap(err, "could not get latest execution payload bid")
	}
	// The latest payload's requests are applied in the next block, so expiry follows its epoch.
	epoch := slots.ToEpoch(bid.Slot())

	validators, err := st.ValidatorPreregistrations()
	if err != nil {
		return errors.Wrap(err, "could not get validator preregistrations")
	}
	if kept := slices.DeleteFunc(validators, func(p *ethpb.ValidatorPreregistration) bool { return p.ExpiryEpoch <= epoch }); len(kept) != len(validators) {
		if err := st.SetValidatorPreregistrations(kept); err != nil {
			return errors.Wrap(err, "could not set validator preregistrations")
		}
	}
	builders, err := st.BuilderPreregistrations()
	if err != nil {
		return errors.Wrap(err, "could not get builder preregistrations")
	}
	if kept := slices.DeleteFunc(builders, func(p *ethpb.BuilderPreregistration) bool { return p.ExpiryEpoch <= epoch }); len(kept) != len(builders) {
		return st.SetBuilderPreregistrations(kept)
	}
	return nil
}
