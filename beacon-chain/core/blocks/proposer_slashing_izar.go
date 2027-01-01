package blocks

import (
	"context"
	"fmt"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/helpers"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/izar"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/time"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/validators"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/pkg/errors"
	"google.golang.org/protobuf/proto"
)

// Spec: process_proposer_slashing
func ProcessProposerSlashingsIzar(ctx context.Context, st state.BeaconState, slashings []*ethpb.ProposerSlashingIzar) (state.BeaconState, error) {
	for i, slashing := range slashings {
		if err := VerifyProposerSlashingIzar(st, slashing); err != nil {
			return nil, errors.Wrapf(err, "could not verify proposer slashing %d", i)
		}
		var err error
		st, err = validators.SlashValidator(ctx, st, slashing.Header_1.Header.ProposerIndex, nil /* post-Electra */)
		if err != nil {
			return nil, errors.Wrapf(err, "could not slash proposer index %d", slashing.Header_1.Header.ProposerIndex)
		}
	}
	return st, nil
}

func VerifyProposerSlashingIzar(st state.ReadOnlyBeaconState, slashing *ethpb.ProposerSlashingIzar) error {
	if slashing == nil || slashing.Header_1 == nil || slashing.Header_1.Header == nil || slashing.Header_2 == nil || slashing.Header_2.Header == nil {
		return errors.New("nil header cannot be verified")
	}
	h1, h2 := slashing.Header_1.Header, slashing.Header_2.Header
	if h1.Slot != h2.Slot {
		return fmt.Errorf("mismatched header slots, received %d == %d", h1.Slot, h2.Slot)
	}
	if h1.ProposerIndex != h2.ProposerIndex {
		return fmt.Errorf("mismatched indices, received %d == %d", h1.ProposerIndex, h2.ProposerIndex)
	}
	if proto.Equal(h1, h2) {
		return errors.New("expected slashing headers to differ")
	}
	proposer, err := st.ValidatorAtIndexReadOnly(h1.ProposerIndex)
	if err != nil {
		return err
	}
	if !helpers.IsSlashableValidatorUsingTrie(proposer, time.CurrentEpoch(st)) {
		return fmt.Errorf("validator with key %#x is not slashable", proposer.PublicKey())
	}
	for _, header := range []*ethpb.SignedBeaconBlockHeaderIzar{slashing.Header_1, slashing.Header_2} {
		if err := izar.VerifyBlockHeaderSignature(st, header); err != nil {
			return errors.Wrap(ErrCouldNotVerifyBlockHeader, err.Error())
		}
	}
	return nil
}
