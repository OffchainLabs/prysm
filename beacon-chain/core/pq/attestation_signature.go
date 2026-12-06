package pq

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"time"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/helpers"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/signing"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	lruwrpr "github.com/OffchainLabs/prysm/v7/cache/lru"
	fieldparams "github.com/OffchainLabs/prysm/v7/config/fieldparams"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/validator/xmsssigner"
	"github.com/pkg/errors"
)

var ErrInvalidAttestationSignature = errors.New("invalid attestation signature")

var verifiedAttestations = lruwrpr.New(1 << 17)

// A vote verified on gossip is not verified again at block import.
func verifyAttestationXMSS(pubkey [fieldparams.BLSPubkeyLength]byte, leafIndex uint32, message [32]byte, sig []byte) error {
	h := sha256.New()
	h.Write(pubkey[:])
	h.Write(binary.LittleEndian.AppendUint32(nil, leafIndex))
	h.Write(message[:])
	h.Write(sig)
	key := [32]byte(h.Sum(nil))
	if verifiedAttestations.Contains(key) {
		return nil
	}
	if err := VerifyXMSS(pubkey[:], leafIndex, message, sig); err != nil {
		return err
	}
	verifiedAttestations.Add(key, struct{}{})
	return nil
}

func attestationMessage(st state.ReadOnlyBeaconState, data *ethpb.AttestationData) (uint32, [32]byte, error) {
	domain, err := signing.Domain(st.Fork(), data.Target.Epoch, params.BeaconConfig().DomainBeaconAttester, st.GenesisValidatorsRoot())
	if err != nil {
		return 0, [32]byte{}, err
	}
	message, err := signing.ComputeSigningRoot(data, domain)
	if err != nil {
		return 0, [32]byte{}, err
	}
	leafIndex, err := xmsssigner.AttestationLeafIndex(data.Target.Epoch)
	if err != nil {
		return 0, [32]byte{}, err
	}
	return leafIndex, message, nil
}

// Runs before any signature work so an over budget block costs no XMSS verification.
func CheckBlockAttestations(atts []ethpb.Att) error {
	cfg := params.BeaconConfig()
	if uint64(len(atts)) > cfg.MaxAttestationsPQ {
		return errors.Errorf("block has %d attestations, the limit is %d", len(atts), cfg.MaxAttestationsPQ)
	}
	seen := make(map[[32]byte]struct{}, len(atts))
	total := uint64(0)
	for _, att := range atts {
		if att == nil || att.IsNil() {
			return errors.New("nil attestation")
		}
		count := att.GetAggregationBits().Count()
		if uint64(len(att.GetSignature())) != count*XMSSSignatureLength {
			return errors.Errorf("attestation has %d signature bytes for %d attesters", len(att.GetSignature()), count)
		}
		root, err := att.GetData().HashTreeRoot()
		if err != nil {
			return err
		}
		if _, ok := seen[root]; ok {
			return errors.New("block has two attestations with the same data")
		}
		seen[root] = struct{}{}
		total += count
	}
	if total > cfg.MaxAttestationSignatures {
		return errors.Errorf("block has %d attestation signatures, the limit is %d", total, cfg.MaxAttestationSignatures)
	}
	return nil
}

func VerifyBlockAttestationSignatures(ctx context.Context, st state.ReadOnlyBeaconState, atts []ethpb.Att) error {
	start := time.Now()
	signatures := uint64(0)
	for _, att := range atts {
		if err := verifyAttestationSignatures(ctx, st, att); err != nil {
			return err
		}
		signatures += att.GetAggregationBits().Count()
	}
	attestationVerifyDuration.Observe(time.Since(start).Seconds())
	blockAttestationSignatures.Observe(float64(signatures))
	return nil
}

func verifyAttestationSignatures(ctx context.Context, st state.ReadOnlyBeaconState, att ethpb.Att) error {
	data := att.GetData()
	leafIndex, message, err := attestationMessage(st, data)
	if err != nil {
		return err
	}
	bits := att.GetAggregationBits()
	sig := att.GetSignature()
	offset := uint64(0)
	for _, ci := range att.CommitteeBitsVal().BitIndices() {
		committee, err := helpers.BeaconCommitteeFromState(ctx, st, data.Slot, primitives.CommitteeIndex(ci))
		if err != nil {
			return err
		}
		if offset+uint64(len(committee)) > bits.Len() {
			return errors.New("aggregation bits are shorter than the committees")
		}
		for i, index := range committee {
			if !bits.BitAt(offset + uint64(i)) {
				continue
			}
			if len(sig) < XMSSSignatureLength {
				return errors.Wrap(ErrInvalidAttestationSignature, "signature is too short")
			}
			if err := verifyAttestationXMSS(st.PubkeyAtIndex(index), leafIndex, message, sig[:XMSSSignatureLength]); err != nil {
				return errors.Wrap(ErrInvalidAttestationSignature, err.Error())
			}
			sig = sig[XMSSSignatureLength:]
		}
		offset += uint64(len(committee))
	}
	if len(sig) != 0 {
		return errors.Wrap(ErrInvalidAttestationSignature, "signature is too long")
	}
	return nil
}

// Spec: is_valid_indexed_attestation, the proof is one signature per index in order.
func VerifyIndexedAttestationProof(st state.ReadOnlyBeaconState, att *ethpb.IndexedAttestationPQ) error {
	if len(att.Proof) != len(att.AttestingIndices)*XMSSSignatureLength {
		return errors.Wrapf(ErrInvalidAttestationSignature, "proof has %d bytes for %d indices", len(att.Proof), len(att.AttestingIndices))
	}
	leafIndex, message, err := attestationMessage(st, att.Data)
	if err != nil {
		return err
	}
	for i, index := range att.AttestingIndices {
		if err := verifyAttestationXMSS(st.PubkeyAtIndex(primitives.ValidatorIndex(index)), leafIndex, message, att.Proof[i*XMSSSignatureLength:(i+1)*XMSSSignatureLength]); err != nil {
			return errors.Wrap(ErrInvalidAttestationSignature, err.Error())
		}
	}
	return nil
}

// Spec: the signature check of the beacon_attestation gossip rule
func VerifySingleAttestation(st state.ReadOnlyBeaconState, att *ethpb.SingleAttestationPQ) error {
	leafIndex, message, err := attestationMessage(st, att.Data)
	if err != nil {
		return err
	}
	return verifyAttestationXMSS(st.PubkeyAtIndex(att.AttesterIndex), leafIndex, message, att.Signature)
}
