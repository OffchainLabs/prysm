package pq

import (
	"context"
	"crypto/sha256"
	"slices"
	"time"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/helpers"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/signing"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	lruwrpr "github.com/OffchainLabs/prysm/v7/cache/lru"
	fieldparams "github.com/OffchainLabs/prysm/v7/config/fieldparams"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	orbittel "github.com/OffchainLabs/prysm/v7/monitoring/telemetry/orbit"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/pkg/errors"
)

var ErrInvalidAttestationSignature = errors.New("invalid attestation signature")

var verifiedAttestations = lruwrpr.New(1 << 17)

// A vote verified on gossip is not verified again at block import.
func verifyAttestationXMSS(pubkey [fieldparams.BLSPubkeyLength]byte, message [32]byte, sig []byte) (bool, error) {
	h := sha256.New()
	h.Write(pubkey[:])
	h.Write(message[:])
	h.Write(sig)
	key := [32]byte(h.Sum(nil))
	if verifiedAttestations.Contains(key) {
		return true, nil
	}
	if err := VerifyXMSS(pubkey[:], message, sig); err != nil {
		return false, err
	}
	verifiedAttestations.Add(key, struct{}{})
	return false, nil
}

func attestationMessage(st state.ReadOnlyBeaconState, data *ethpb.AttestationData) ([32]byte, error) {
	domain, err := signing.Domain(st.Fork(), data.Target.Epoch, params.BeaconConfig().DomainBeaconAttester, st.GenesisValidatorsRoot())
	if err != nil {
		return [32]byte{}, err
	}
	return signing.ComputeSigningRoot(data, domain)
}

// Runs before any signature work so an over budget block costs no XMSS verification.
// Spec: has_valid_signature_counts
func CheckBlockAttestations(atts []ethpb.Att, slashings []ethpb.AttSlashing) error {
	cfg := params.BeaconConfig()
	if uint64(len(atts)) > cfg.MaxAttestationsPQ {
		return errors.Errorf("block has %d attestations, the limit is %d", len(atts), cfg.MaxAttestationsPQ)
	}
	if uint64(len(slashings)) > cfg.MaxAttesterSlashingsPQ {
		return errors.Errorf("block has %d attester slashings, the limit is %d", len(slashings), cfg.MaxAttesterSlashingsPQ)
	}
	total := uint64(0)
	for _, slashing := range slashings {
		if slashing == nil || slashing.IsNil() {
			return errors.New("nil attester slashing")
		}
		for _, att := range []ethpb.IndexedAtt{slashing.FirstAttestation(), slashing.SecondAttestation()} {
			count := uint64(len(att.GetAttestingIndices()))
			if uint64(len(att.GetSignature())) != count*XMSSSignatureLength {
				return errors.Errorf("attester slashing attestation has %d signature bytes for %d attesters", len(att.GetSignature()), count)
			}
			total += count
		}
	}
	if total > cfg.MaxAttesterSlashingSignaturesPerBlock {
		return errors.Errorf("block has %d attester slashing signatures, the limit is %d", total, cfg.MaxAttesterSlashingSignaturesPerBlock)
	}
	for _, att := range atts {
		if att == nil || att.IsNil() {
			return errors.New("nil attestation")
		}
		count := att.GetAggregationBits().Count()
		if uint64(len(att.GetSignature())) != count*XMSSSignatureLength {
			return errors.Errorf("attestation has %d signature bytes for %d attesters", len(att.GetSignature()), count)
		}
		total += count
	}
	if total > cfg.MaxAttestationSignaturesPerBlock {
		return errors.Errorf("block has %d attestation signatures, the limit is %d", total, cfg.MaxAttestationSignaturesPerBlock)
	}
	return nil
}

func VerifyBlockAttestationSignatures(ctx context.Context, st state.ReadOnlyBeaconState, atts []ethpb.Att) error {
	start := time.Now()
	verification := orbittel.VerificationFrom(ctx)
	signatures, fresh, hits := uint64(0), uint64(0), uint64(0)
	for _, att := range atts {
		attFresh, attHits, err := verifyAttestationSignatures(ctx, st, att)
		fresh, hits = fresh+attFresh, hits+attHits
		if err != nil {
			verification.Failed(start, fresh, hits, errors.Is(err, ErrInvalidAttestationSignature))
			return err
		}
		signatures += att.GetAggregationBits().Count()
	}
	verification.Valid(start, len(atts), signatures, fresh, hits)
	attestationVerifyDuration.Observe(time.Since(start).Seconds())
	blockAttestationSignatures.Observe(float64(signatures))
	return nil
}

// Spec: get_orbit_attestation_signature_count, with the limit process_operations asserts
func CheckOrbitAttestationSignatures(ctx context.Context, st state.ReadOnlyBeaconState, atts []ethpb.Att) error {
	count := uint64(0)
	for _, att := range atts {
		set, err := st.AttestingSet(att.GetData().Target.Epoch)
		if err != nil {
			return err
		}
		indices, err := attestingIndices(ctx, st, att)
		if err != nil {
			return err
		}
		for _, index := range indices {
			// The orbit is stored in index order.
			if _, ok := slices.BinarySearch(set.Orbit, index); ok {
				count++
			}
		}
	}
	if limit := params.BeaconConfig().MaxOrbitAttestationSignaturesPerBlock; count > limit {
		return errors.Errorf("block has %d orbit attestation signatures, the limit is %d", count, limit)
	}
	return nil
}

func attestingIndices(ctx context.Context, st state.ReadOnlyBeaconState, att ethpb.Att) ([]primitives.ValidatorIndex, error) {
	data := att.GetData()
	bits := att.GetAggregationBits()
	var indices []primitives.ValidatorIndex
	offset := uint64(0)
	for _, ci := range att.CommitteeBitsVal().BitIndices() {
		committee, err := helpers.BeaconCommitteeFromState(ctx, st, data.Slot, primitives.CommitteeIndex(ci))
		if err != nil {
			return nil, err
		}
		if offset+uint64(len(committee)) > bits.Len() {
			return nil, errors.New("aggregation bits are shorter than the committees")
		}
		for i, index := range committee {
			if bits.BitAt(offset + uint64(i)) {
				indices = append(indices, index)
			}
		}
		offset += uint64(len(committee))
	}
	// Spec: signatures follow validator index order, so get_indexed_attestation passes them on unchanged.
	slices.Sort(indices)
	return indices, nil
}

func verifyAttestationSignatures(ctx context.Context, st state.ReadOnlyBeaconState, att ethpb.Att) (fresh, hits uint64, err error) {
	message, err := attestationMessage(st, att.GetData())
	if err != nil {
		return 0, 0, err
	}
	indices, err := attestingIndices(ctx, st, att)
	if err != nil {
		return 0, 0, err
	}
	sig := att.GetSignature()
	if len(sig) != len(indices)*XMSSSignatureLength {
		return 0, 0, errors.Wrapf(ErrInvalidAttestationSignature, "%d signature bytes for %d attesters", len(sig), len(indices))
	}
	for i, index := range indices {
		cached, err := verifyAttestationXMSS(st.PubkeyAtIndex(index), message, sig[i*XMSSSignatureLength:(i+1)*XMSSSignatureLength])
		if err != nil {
			return fresh + 1, hits, errors.Wrap(ErrInvalidAttestationSignature, err.Error())
		}
		if cached {
			hits++
		} else {
			fresh++
		}
	}
	return fresh, hits, nil
}

// Spec: is_valid_indexed_attestation
func VerifyIndexedAttestationSignature(st state.ReadOnlyBeaconState, att *ethpb.IndexedAttestationPQ) error {
	if len(att.Signatures) != len(att.AttestingIndices) {
		return errors.Wrapf(ErrInvalidAttestationSignature, "%d signatures for %d indices", len(att.Signatures), len(att.AttestingIndices))
	}
	message, err := attestationMessage(st, att.Data)
	if err != nil {
		return err
	}
	for i, index := range att.AttestingIndices {
		if _, err := verifyAttestationXMSS(st.PubkeyAtIndex(primitives.ValidatorIndex(index)), message, att.Signatures[i]); err != nil {
			return errors.Wrap(ErrInvalidAttestationSignature, err.Error())
		}
	}
	return nil
}

// Spec: the signature check of the beacon_attestation gossip rule
func VerifySingleAttestation(st state.ReadOnlyBeaconState, att *ethpb.SingleAttestationPQ) error {
	message, err := attestationMessage(st, att.Data)
	if err != nil {
		return err
	}
	_, err = verifyAttestationXMSS(st.PubkeyAtIndex(att.AttesterIndex), message, att.Signature)
	return err
}
