package p2p

import (
	"fmt"

	"github.com/OffchainLabs/go-bitfield"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/peerdas"
	"github.com/OffchainLabs/prysm/v7/consensus-types/wrapper"
	pb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/runtime/version"
	"github.com/ethereum/go-ethereum/p2p/enr"
)

func (s *Service) refreshSubnetRecordIzar(record *enr.Record, bitV bitfield.Bitvector64, isBitVUpToDate bool) {
	inRecordCustodyGroupCount, err := peerdas.CustodyGroupCountFromRecord(record)
	if err != nil {
		log.WithError(err).Error("Could not retrieve custody group count")
		return
	}
	custodyGroupCount, err := s.CustodyGroupCount(s.ctx)
	if err != nil {
		log.WithError(err).Error("Could not retrieve custody group count")
		return
	}
	metadata := s.Metadata()
	isCustodyGroupCountUpToDate := custodyGroupCount == inRecordCustodyGroupCount && custodyGroupCount == metadata.CustodyGroupCount()
	if metadata.Version() == version.Izar && isBitVUpToDate && isCustodyGroupCountUpToDate {
		return
	}
	if err := s.updateSubnetRecordWithMetadataV4(bitV, custodyGroupCount); err != nil {
		log.WithError(err).Error("Failed to update subnet record with metadata")
	}
	s.pingPeersAndLogEnr()
}

// Spec: MetaData
func (s *Service) updateSubnetRecordWithMetadataV4(bitVAtt bitfield.Bitvector64, custodyGroupCount uint64) error {
	localNode := s.dv5Listener.LocalNode()
	localNode.Set(enr.WithEntry(attSubnetEnrKey, &bitVAtt))
	localNode.Set(enr.WithEntry(custodyGroupCountEnrKey, custodyGroupCount))
	// Sync committees are gone at Izar, the record stops advertising their subnets.
	localNode.Delete(enr.WithEntry(syncCommsSubnetEnrKey, &bitfield.Bitvector4{}))

	s.metaData = wrapper.WrappedMetadataV3(&pb.MetaDataV3{
		SeqNumber:         s.metaData.SequenceNumber() + 1,
		Attnets:           bitVAtt,
		CustodyGroupCount: custodyGroupCount,
	})

	if err := s.saveSequenceNumberIfNeeded(); err != nil {
		return fmt.Errorf(errSavingSequenceNumber, err)
	}
	return nil
}
