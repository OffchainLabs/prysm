package mock

import (
	"context"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
)

// PoolMock is a fake implementation of PoolManager.
type PoolMock struct {
	PendingAttSlashings      []ethpb.AttSlashing
	PendingPropSlashings     []*ethpb.ProposerSlashing
	PendingPropSlashingsIzar []*ethpb.ProposerSlashingIzar
}

// PendingAttesterSlashings --
func (m *PoolMock) PendingAttesterSlashings(_ context.Context, _ state.ReadOnlyBeaconState, _ bool) []ethpb.AttSlashing {
	return m.PendingAttSlashings
}

// PendingProposerSlashings --
func (m *PoolMock) PendingProposerSlashings(_ context.Context, _ state.ReadOnlyBeaconState, _ bool) []*ethpb.ProposerSlashing {
	return m.PendingPropSlashings
}

// InsertAttesterSlashing --
func (m *PoolMock) InsertAttesterSlashing(_ context.Context, _ state.ReadOnlyBeaconState, slashing ethpb.AttSlashing) error {
	m.PendingAttSlashings = append(m.PendingAttSlashings, slashing)
	return nil
}

// InsertProposerSlashing --
func (m *PoolMock) InsertProposerSlashing(_ context.Context, _ state.ReadOnlyBeaconState, slashing *ethpb.ProposerSlashing) error {
	m.PendingPropSlashings = append(m.PendingPropSlashings, slashing)
	return nil
}

// ConvertToElectra --
func (*PoolMock) ConvertToElectra() {}

// MarkIncludedAttesterSlashing --
func (*PoolMock) MarkIncludedAttesterSlashing(_ ethpb.AttSlashing) {
	panic("implement me") // lint:nopanic -- Test / mock code.
}

// MarkIncludedProposerSlashing --
func (*PoolMock) MarkIncludedProposerSlashing(_ *ethpb.ProposerSlashing) {
	panic("implement me") // lint:nopanic -- Test / mock code.
}

func (m *PoolMock) PendingProposerSlashingsIzar(_ context.Context, _ state.ReadOnlyBeaconState, _ bool) []*ethpb.ProposerSlashingIzar {
	return m.PendingPropSlashingsIzar
}

func (m *PoolMock) InsertProposerSlashingIzar(_ context.Context, _ state.ReadOnlyBeaconState, slashing *ethpb.ProposerSlashingIzar) error {
	m.PendingPropSlashingsIzar = append(m.PendingPropSlashingsIzar, slashing)
	return nil
}

func (*PoolMock) MarkIncludedProposerSlashingIzar(_ *ethpb.ProposerSlashingIzar) {
	panic("implement me") // lint:nopanic -- Test / mock code.
}
