package izar

import (
	"context"
	"slices"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/helpers"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/signing"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state/stateutil"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/crypto/xmss"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1/attestation"
	"github.com/pkg/errors"
)

// Spec: is_valid_indexed_attestation
func VerifyIndexedAttestationSignature(st state.ReadOnlyBeaconState, att *ethpb.IndexedAttestationIzar) error {
	if len(att.Signatures) != len(att.AttestingIndices) {
		return errors.Errorf("attestation has %d signatures for %d attesters", len(att.Signatures), len(att.AttestingIndices))
	}
	domain, err := signing.Domain(st.Fork(), att.Data.Target.Epoch, params.BeaconConfig().DomainBeaconAttester, st.GenesisValidatorsRoot())
	if err != nil {
		return err
	}
	signingRoot, err := signing.ComputeSigningRoot(att.Data, domain)
	if err != nil {
		return err
	}
	numValidators := uint64(st.NumValidators())
	for i, index := range att.AttestingIndices {
		if index >= numValidators {
			return errors.Errorf("attester %d is not a validator", index)
		}
		pubkey := st.PubkeyAtIndex(primitives.ValidatorIndex(index))
		if err := xmss.Verify(pubkey[stateutil.XMSSPubkeyPrefixLength:], signingRoot, att.Signatures[i]); err != nil {
			return errors.Wrapf(err, "attester %d", index)
		}
	}
	return nil
}

// Spec: validate_beacon_attestation_gossip, the signature condition.
func VerifySingleAttestationSignature(st state.ReadOnlyBeaconState, att *ethpb.SingleAttestationIzar) error {
	if uint64(att.AttesterIndex) >= uint64(st.NumValidators()) {
		return errors.Errorf("attester %d is not a validator", att.AttesterIndex)
	}
	domain, err := signing.Domain(st.Fork(), att.Data.Target.Epoch, params.BeaconConfig().DomainBeaconAttester, st.GenesisValidatorsRoot())
	if err != nil {
		return err
	}
	root, err := att.Data.HashTreeRoot()
	if err != nil {
		return err
	}
	return VerifySigningRoot(st.PubkeyAtIndex(att.AttesterIndex), root, domain, att.Signature)
}

func VerifyBlockAttestationSignatures(ctx context.Context, st state.ReadOnlyBeaconState, atts []ethpb.Att) error {
	for _, att := range atts {
		committees, err := helpers.AttestationCommitteesFromState(ctx, st, att)
		if err != nil {
			return err
		}
		indexed, err := attestation.ConvertToIndexed(ctx, att, committees...)
		if err != nil {
			return err
		}
		indexedIzar, ok := indexed.(*ethpb.IndexedAttestationIzar)
		if !ok {
			return errors.Errorf("unexpected indexed attestation type %T", indexed)
		}
		if err := VerifyIndexedAttestationSignature(st, indexedIzar); err != nil {
			return err
		}
	}
	return nil
}

// Spec: has_valid_signature_counts
func VerifyAttestationSignatureCount(atts []ethpb.Att) error {
	count := uint64(0)
	for _, att := range atts {
		count += att.GetAggregationBits().Count()
	}
	if limit := params.BeaconConfig().MaxAttestationSignaturesPerBlock; count > limit {
		return errors.Errorf("block has %d attestation signatures, the limit is %d", count, limit)
	}
	return nil
}

// Spec: get_orbit_attestation_signature_count
func VerifyOrbitAttestationSignatureCount(ctx context.Context, st state.ReadOnlyBeaconState, atts []ethpb.Att) error {
	count := uint64(0)
	for _, att := range atts {
		set, err := st.AttestingSet(att.GetData().Target.Epoch)
		if err != nil {
			return err
		}
		committees, err := helpers.AttestationCommitteesFromState(ctx, st, att)
		if err != nil {
			return err
		}
		indices, err := attestation.AttestingIndices(att, committees...)
		if err != nil {
			return err
		}
		for _, index := range indices {
			if _, ok := slices.BinarySearch(set.Orbit, primitives.ValidatorIndex(index)); ok {
				count++
			}
		}
	}
	if limit := params.BeaconConfig().MaxOrbitAttestationSignaturesPerBlock; count > limit {
		return errors.Errorf("block has %d orbit attestation signatures, the limit is %d", count, limit)
	}
	return nil
}
