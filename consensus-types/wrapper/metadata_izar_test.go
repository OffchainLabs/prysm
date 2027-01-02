package wrapper_test

import (
	"testing"

	"github.com/OffchainLabs/go-bitfield"
	"github.com/OffchainLabs/prysm/v7/consensus-types/wrapper"
	pb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/runtime/version"
	"github.com/OffchainLabs/prysm/v7/testing/require"
)

func TestMetadataV3(t *testing.T) {
	attnets := bitfield.NewBitvector64()
	attnets.SetBitAt(0, true)
	md := wrapper.WrappedMetadataV3(&pb.MetaDataV3{SeqNumber: 7, Attnets: attnets, CustodyGroupCount: 4})

	require.Equal(t, version.Izar, md.Version())
	require.Equal(t, uint64(7), md.SequenceNumber())
	require.DeepEqual(t, attnets, md.AttnetsBitfield())
	require.DeepEqual(t, bitfield.Bitvector4{0}, md.SyncnetsBitfield())
	require.Equal(t, uint64(4), md.CustodyGroupCount())
	require.Equal(t, false, md.IsNil())
	require.Equal(t, true, md.MetadataObjV0() == nil)
	require.Equal(t, true, md.MetadataObjV1() == nil)
	require.Equal(t, true, md.MetadataObjV2() == nil)

	// Sequence number, attnets and custody group count, with no syncnets byte.
	encoded, err := md.MarshalSSZ()
	require.NoError(t, err)
	require.Equal(t, 24, len(encoded))
	require.Equal(t, 24, md.SizeSSZ())
	require.Equal(t, 24, md.MaxSizeSSZ())

	decoded := wrapper.WrappedMetadataV3(&pb.MetaDataV3{})
	require.NoError(t, decoded.UnmarshalSSZ(encoded))
	require.DeepEqual(t, md.InnerObject(), decoded.InnerObject())

	copied := md.Copy()
	copied.AttnetsBitfield().SetBitAt(5, true)
	require.Equal(t, false, md.AttnetsBitfield().BitAt(5))
}
