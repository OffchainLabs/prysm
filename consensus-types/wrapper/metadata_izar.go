package wrapper

import (
	"github.com/OffchainLabs/go-bitfield"
	pb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1/metadata"
	"github.com/OffchainLabs/prysm/v7/runtime/version"
	"google.golang.org/protobuf/proto"
)

type MetadataV3 struct {
	md *pb.MetaDataV3
}

func WrappedMetadataV3(md *pb.MetaDataV3) MetadataV3 {
	return MetadataV3{md: md}
}

func (m MetadataV3) SequenceNumber() uint64 {
	return m.md.SeqNumber
}

func (m MetadataV3) AttnetsBitfield() bitfield.Bitvector64 {
	return m.md.Attnets
}

func (MetadataV3) SyncnetsBitfield() bitfield.Bitvector4 {
	return bitfield.Bitvector4{0}
}

func (m MetadataV3) CustodyGroupCount() uint64 {
	return m.md.CustodyGroupCount
}

func (m MetadataV3) InnerObject() any {
	return m.md
}

func (m MetadataV3) IsNil() bool {
	return m.md == nil
}

func (m MetadataV3) Copy() metadata.Metadata {
	return WrappedMetadataV3(proto.Clone(m.md).(*pb.MetaDataV3))
}

func (m MetadataV3) MarshalSSZ() ([]byte, error) {
	return m.md.MarshalSSZ()
}

func (m MetadataV3) MarshalSSZTo(dst []byte) ([]byte, error) {
	return m.md.MarshalSSZTo(dst)
}

func (m MetadataV3) SizeSSZ() int {
	return m.md.SizeSSZ()
}

func (m MetadataV3) MaxSizeSSZ() int {
	return m.SizeSSZ()
}

func (m MetadataV3) UnmarshalSSZ(buf []byte) error {
	return m.md.UnmarshalSSZ(buf)
}

func (MetadataV3) MetadataObjV0() *pb.MetaDataV0 {
	return nil
}

func (MetadataV3) MetadataObjV1() *pb.MetaDataV1 {
	return nil
}

func (MetadataV3) MetadataObjV2() *pb.MetaDataV2 {
	return nil
}

func (MetadataV3) Version() int {
	return version.Izar
}
