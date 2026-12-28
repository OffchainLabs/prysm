package operations

import (
	"testing"

	"github.com/OffchainLabs/prysm/v7/consensus-types/interfaces"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/runtime/version"
	common "github.com/OffchainLabs/prysm/v7/testing/spectest/shared/common/operations"
)

func blockWithAttesterSlashing(asSSZ []byte) (interfaces.SignedBeaconBlock, error) {
	as := &ethpb.AttesterSlashingPQ{}
	if err := as.UnmarshalSSZ(asSSZ); err != nil {
		return nil, err
	}
	return blockWithBody(&ethpb.BeaconBlockBodyPQ{AttesterSlashings: []*ethpb.AttesterSlashingPQ{as}})
}

func RunAttesterSlashingTest(t *testing.T, config string) {
	common.RunAttesterSlashingTest(t, config, version.String(version.PQ), blockWithAttesterSlashing, sszToState)
}
