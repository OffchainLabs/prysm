package decoupled

import (
	"errors"
	"fmt"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/pq"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/signing"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/encoding/bytesutil"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/time/slots"
	"github.com/OffchainLabs/prysm/v7/validator/db/signingprotection"
)

// ValidateFinalityShape checks height at least 1, a nonempty target, and a finality pair that is absent or below the height.
func ValidateFinalityShape(d *ethpb.AttestationDataDecoupled) error {
	if d == nil {
		return errNilAttestationData
	}
	if d.Height == 0 {
		return errors.New("height must be at least 1")
	}
	if bytesutil.ZeroRoot(d.Target) {
		return errors.New("empty target")
	}
	if d.FinalityHeight == 0 {
		if !bytesutil.ZeroRoot(d.FinalityTarget) {
			return errors.New("finality target without a height")
		}
		return nil
	}
	if bytesutil.ZeroRoot(d.FinalityTarget) || d.FinalityHeight >= d.Height {
		return errors.New("finality pair must be nonempty and below the height")
	}
	return nil
}

// FinalityDomain is pinned to the fork version so late rows still verify.
func FinalityDomain(st state.ReadOnlyBeaconState) ([]byte, error) {
	cfg := params.BeaconConfig()
	return signing.ComputeDomain(cfg.DomainFinalityAttestation, cfg.DecoupledForkVersion, st.GenesisValidatorsRoot())
}

// AvailableDomain returns the AC vote domain at slot.
func AvailableDomain(st state.ReadOnlyBeaconState, slot primitives.Slot) ([]byte, error) {
	return signing.Domain(st.Fork(), slots.ToEpoch(slot), params.BeaconConfig().DomainAvailableAttestation, st.GenesisValidatorsRoot())
}

func pubkey(st state.ReadOnlyBeaconState, v primitives.ValidatorIndex) ([]byte, error) {
	if uint64(v) >= uint64(st.NumValidators()) {
		return nil, fmt.Errorf("validator %d is not in the registry", v)
	}
	pk := st.PubkeyAtIndex(v)
	return pk[:], nil
}

// VerifyFinalityAttestation checks signer, shape and signature.
func VerifyFinalityAttestation(st state.ReadOnlyBeaconState, m *ethpb.FinalityAttestationMessage) error {
	if err := ValidateFinalityShape(m.Data); err != nil {
		return err
	}
	pk, err := pubkey(st, m.ValidatorIndex)
	if err != nil {
		return err
	}
	domain, err := FinalityDomain(st)
	if err != nil {
		return err
	}
	root, err := m.Data.HashTreeRoot()
	if err != nil {
		return err
	}
	return pq.VerifySlotMessage(pk, signingprotection.FinalityAttestation, m.Slot, root, domain, m.Signature)
}

// VerifyAvailableAttestation checks signer and signature. The committee is every validator.
func VerifyAvailableAttestation(st state.ReadOnlyBeaconState, m *ethpb.AvailableAttestationMessage) error {
	if m.Data == nil {
		return errNilAttestationData
	}
	pk, err := pubkey(st, m.ValidatorIndex)
	if err != nil {
		return err
	}
	domain, err := AvailableDomain(st, m.Data.Slot)
	if err != nil {
		return err
	}
	root, err := m.Data.HashTreeRoot()
	if err != nil {
		return err
	}
	return pq.VerifySlotMessage(pk, signingprotection.AvailableAttestation, m.Data.Slot, root, domain, m.Signature)
}
