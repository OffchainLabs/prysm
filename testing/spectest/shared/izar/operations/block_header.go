package operations

import (
	"testing"

	"github.com/OffchainLabs/prysm/v7/consensus-types/blocks"
	"github.com/OffchainLabs/prysm/v7/consensus-types/interfaces"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/runtime/version"
	common "github.com/OffchainLabs/prysm/v7/testing/spectest/shared/common/operations"
)

func RunBlockHeaderTest(t *testing.T, config string) {
	common.RunBlockHeaderTest(t, config, version.String(version.Izar), func(b []byte) (interfaces.SignedBeaconBlock, error) {
		block := &ethpb.BeaconBlockIzar{}
		if err := block.UnmarshalSSZ(b); err != nil {
			return nil, err
		}
		return blocks.NewSignedBeaconBlock(&ethpb.SignedBeaconBlockIzar{Block: block})
	}, sszToState)
}
