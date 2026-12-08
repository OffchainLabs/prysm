package blocks

import (
	"fmt"

	"github.com/OffchainLabs/go-bitfield"
	consensus_types "github.com/OffchainLabs/prysm/v7/consensus-types"
	"github.com/OffchainLabs/prysm/v7/consensus-types/interfaces"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/encoding/bytesutil"
	enginev1 "github.com/OffchainLabs/prysm/v7/proto/engine/v1"
	eth "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/runtime/version"
)

// SetSignature sets the signature of the signed beacon block.
// This function is not thread safe, it is only used during block creation.
func (b *SignedBeaconBlock) SetSignature(sig []byte) {
	if b.version >= version.PQ {
		b.xmssSignature = bytesutil.SafeCopyBytes(sig)
		return
	}
	copy(b.signature[:], sig)
}

// SetSlot sets the respective slot of the block.
// This function is not thread safe, it is only used during block creation.
func (b *SignedBeaconBlock) SetSlot(slot primitives.Slot) {
	b.block.slot = slot
}

// SetProposerIndex sets the proposer index of the beacon block.
// This function is not thread safe, it is only used during block creation.
func (b *SignedBeaconBlock) SetProposerIndex(proposerIndex primitives.ValidatorIndex) {
	b.block.proposerIndex = proposerIndex
}

// SetParentRoot sets the parent root of beacon block.
// This function is not thread safe, it is only used during block creation.
func (b *SignedBeaconBlock) SetParentRoot(parentRoot []byte) {
	copy(b.block.parentRoot[:], parentRoot)
}

// SetStateRoot sets the state root of the underlying beacon block
// This function is not thread safe, it is only used during block creation.
func (b *SignedBeaconBlock) SetStateRoot(root []byte) {
	copy(b.block.stateRoot[:], root)
}

// SetRandaoReveal sets the randao reveal in the block body.
// This function is not thread safe, it is only used during block creation.
func (b *SignedBeaconBlock) SetRandaoReveal(r []byte) {
	if b.version >= version.PQ {
		b.block.body.vrfProof = bytesutil.SafeCopyBytes(r)
		return
	}
	copy(b.block.body.randaoReveal[:], r)
}

// SetGraffiti sets the graffiti in the block.
// This function is not thread safe, it is only used during block creation.
func (b *SignedBeaconBlock) SetGraffiti(g []byte) {
	copy(b.block.body.graffiti[:], g)
}

// SetEth1Data sets the eth1 data in the block.
// This function is not thread safe, it is only used during block creation.
func (b *SignedBeaconBlock) SetEth1Data(e *eth.Eth1Data) {
	b.block.body.eth1Data = e
}

// SetProposerSlashings sets the proposer slashings in the block.
// This function is not thread safe, it is only used during block creation.
func (b *SignedBeaconBlock) SetProposerSlashings(p []*eth.ProposerSlashing) {
	b.block.body.proposerSlashings = p
}

// SetAttesterSlashings sets the attester slashings in the block.
// This function is not thread safe, it is only used during block creation.
func (b *SignedBeaconBlock) SetAttesterSlashings(slashings []eth.AttSlashing) error {
	if b.version >= version.PQ {
		blockSlashings := make([]*eth.AttesterSlashingPQ, 0, len(slashings))
		for _, slashing := range slashings {
			s, ok := slashing.(*eth.AttesterSlashingPQ)
			if !ok {
				return fmt.Errorf("slashing of type %T is not *eth.AttesterSlashingPQ", slashing)
			}
			blockSlashings = append(blockSlashings, s)
		}
		b.block.body.attesterSlashingsPQ = blockSlashings
		return nil
	}
	if b.version >= version.Gloas {
		blockSlashings := make([]*eth.AttesterSlashingGloas, 0, len(slashings))
		for _, slashing := range slashings {
			s, ok := eth.AttesterSlashingGloasFromAttSlashing(slashing)
			if !ok {
				return fmt.Errorf("slashing of type %T is not *eth.AttesterSlashingGloas or *eth.AttesterSlashingElectra", slashing)
			}
			blockSlashings = append(blockSlashings, s)
		}
		b.block.body.attesterSlashingsGloas = blockSlashings
	} else if b.version >= version.Electra {
		blockSlashings := make([]*eth.AttesterSlashingElectra, 0, len(slashings))
		for _, slashing := range slashings {
			s, ok := slashing.(*eth.AttesterSlashingElectra)
			if !ok {
				return fmt.Errorf("slashing of type %T is not *eth.AttesterSlashingElectra", slashing)
			}
			blockSlashings = append(blockSlashings, s)
		}
		b.block.body.attesterSlashingsElectra = blockSlashings
	} else {
		blockSlashings := make([]*eth.AttesterSlashing, 0, len(slashings))
		for _, slashing := range slashings {
			s, ok := slashing.(*eth.AttesterSlashing)
			if !ok {
				return fmt.Errorf("slashing of type %T is not *eth.AttesterSlashing", slashing)
			}
			blockSlashings = append(blockSlashings, s)
		}
		b.block.body.attesterSlashings = blockSlashings
	}
	return nil
}

// SetAttestations sets the attestations in the block.
// This function is not thread safe, it is only used during block creation.
func (b *SignedBeaconBlock) SetAttestations(atts []eth.Att) error {
	if b.version >= version.PQ {
		blockAtts := make([]*eth.AttestationPQ, 0, len(atts))
		for _, att := range atts {
			a, ok := att.(*eth.AttestationPQ)
			if !ok {
				return fmt.Errorf("attestation of type %T is not *eth.AttestationPQ", att)
			}
			blockAtts = append(blockAtts, a)
		}
		b.block.body.attestationsPQ = blockAtts
		return nil
	}
	if b.version >= version.Decoupled {
		return consensus_types.ErrNotSupported("SetAttestations", b.version)
	}
	if b.version >= version.Gloas {
		blockAtts := make([]*eth.AttestationGloas, 0, len(atts))
		for _, att := range atts {
			a, ok := eth.AttestationGloasFromAtt(att)
			if !ok {
				return fmt.Errorf("attestation of type %T is not *eth.AttestationGloas or *eth.AttestationElectra", att)
			}
			blockAtts = append(blockAtts, a)
		}
		b.block.body.attestationsGloas = blockAtts
	} else if b.version >= version.Electra {
		blockAtts := make([]*eth.AttestationElectra, 0, len(atts))
		for _, att := range atts {
			a, ok := att.(*eth.AttestationElectra)
			if !ok {
				return fmt.Errorf("attestation of type %T is not *eth.AttestationElectra", att)
			}
			blockAtts = append(blockAtts, a)
		}
		b.block.body.attestationsElectra = blockAtts
	} else {
		blockAtts := make([]*eth.Attestation, 0, len(atts))
		for _, att := range atts {
			a, ok := att.(*eth.Attestation)
			if !ok {
				return fmt.Errorf("attestation of type %T is not *eth.Attestation", att)
			}
			blockAtts = append(blockAtts, a)
		}
		b.block.body.attestations = blockAtts
	}
	return nil
}

// SetDeposits sets the deposits in the block.
// This function is not thread safe, it is only used during block creation.
func (b *SignedBeaconBlock) SetDeposits(d []*eth.Deposit) {
	b.block.body.deposits = d
}

// SetVoluntaryExits sets the voluntary exits in the block.
// This function is not thread safe, it is only used during block creation.
func (b *SignedBeaconBlock) SetVoluntaryExits(v []*eth.SignedVoluntaryExit) {
	b.block.body.voluntaryExits = v
}

// SetSyncAggregate sets the sync aggregate in the block.
// This function is not thread safe, it is only used during block creation.
func (b *SignedBeaconBlock) SetSyncAggregate(s *eth.SyncAggregate) error {
	if b.version == version.Phase0 {
		return consensus_types.ErrNotSupported("SyncAggregate", b.version)
	}
	b.block.body.syncAggregate = s
	return nil
}

// SetExecution sets the execution payload of the block body.
// This function is not thread safe, it is only used during block creation.
func (b *SignedBeaconBlock) SetExecution(e interfaces.ExecutionData) error {
	if b.version == version.Phase0 || b.version == version.Altair || b.version >= version.Gloas {
		return consensus_types.ErrNotSupported("Execution", b.version)
	}
	if e.IsBlinded() {
		b.block.body.executionPayloadHeader = e
		return nil
	}
	b.block.body.executionPayload = e
	return nil
}

// SetBLSToExecutionChanges sets the BLS to execution changes in the block.
// This function is not thread safe, it is only used during block creation.
func (b *SignedBeaconBlock) SetBLSToExecutionChanges(blsToExecutionChanges []*eth.SignedBLSToExecutionChange) error {
	if b.version < version.Capella {
		return consensus_types.ErrNotSupported("BLSToExecutionChanges", b.version)
	}
	b.block.body.blsToExecutionChanges = blsToExecutionChanges
	return nil
}

// SetBlobKzgCommitments sets the blob kzg commitments in the block.
func (b *SignedBeaconBlock) SetBlobKzgCommitments(c [][]byte) error {
	if b.version < version.Deneb {
		return consensus_types.ErrNotSupported("SetBlobKzgCommitments", b.version)
	}
	b.block.body.blobKzgCommitments = c
	return nil
}

// SetExecutionRequests sets the execution requests in the block.
func (b *SignedBeaconBlock) SetExecutionRequests(req *enginev1.ExecutionRequests) error {
	if b.version < version.Electra || b.version >= version.Gloas {
		return consensus_types.ErrNotSupported("SetExecutionRequests", b.version)
	}
	b.block.body.executionRequests = req
	return nil
}

// SetPayloadAttestations sets the payload attestations in the block.
func (b *SignedBeaconBlock) SetPayloadAttestations(pa []*eth.PayloadAttestation) error {
	if b.version < version.Gloas {
		return consensus_types.ErrNotSupported("SetPayloadAttestations", b.version)
	}
	b.block.body.payloadAttestations = pa
	return nil
}

// SetParentExecutionRequests sets the parent execution requests in the block.
func (b *SignedBeaconBlock) SetParentExecutionRequests(r *enginev1.ExecutionRequestsGloas) error {
	if b.version < version.Gloas {
		return consensus_types.ErrNotSupported("SetParentExecutionRequests", b.version)
	}
	b.block.body.parentExecutionRequests = r
	return nil
}

// SetSignedExecutionPayloadBid sets the signed execution payload bid in the block.
func (b *SignedBeaconBlock) SetSignedExecutionPayloadBid(bid interfaces.ROSignedExecutionPayloadBid) error {
	if b.version < version.Gloas {
		return consensus_types.ErrNotSupported("SetSignedExecutionPayloadBid", b.version)
	}
	if bid == nil || bid.IsNil() {
		return consensus_types.ErrNilObjectWrapped
	}
	switch w := bid.(type) {
	case signedExecutionPayloadBid:
		if b.version == version.Heze {
			return errIncorrectBlockVersion
		}
		b.block.body.signedExecutionPayloadBid = w.bid
	case signedExecutionPayloadBidHeze:
		if b.version != version.Heze {
			return errIncorrectBlockVersion
		}
		b.block.body.signedExecutionPayloadBidHeze = w.bid
	default:
		return fmt.Errorf("unsupported signed execution payload bid type %T", bid)
	}
	return nil
}

// SetAttestationsDecoupled sets the FG rows.
func (b *SignedBeaconBlock) SetAttestationsDecoupled(atts []*eth.IndexedAttestationDecoupled) error {
	if b.version < version.Decoupled {
		return consensus_types.ErrNotSupported("SetAttestationsDecoupled", b.version)
	}
	b.block.body.attestationsDecoupled = atts
	return nil
}

// SetAvailableAttestations sets the AC aggregates.
func (b *SignedBeaconBlock) SetAvailableAttestations(atts []*eth.AvailableAttestation) error {
	if b.version < version.Decoupled {
		return consensus_types.ErrNotSupported("SetAvailableAttestations", b.version)
	}
	b.block.body.availableAttestations = atts
	return nil
}

// SetSupportVotes sets the support bits.
func (b *SignedBeaconBlock) SetSupportVotes(votes bitfield.Bitlist) error {
	if b.version < version.Decoupled {
		return consensus_types.ErrNotSupported("SetSupportVotes", b.version)
	}
	b.block.body.supportVotes = votes
	return nil
}
