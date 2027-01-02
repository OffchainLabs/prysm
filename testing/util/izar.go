package util

import (
	"fmt"

	"github.com/OffchainLabs/go-bitfield"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	state_native "github.com/OffchainLabs/prysm/v7/beacon-chain/state/state-native"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state/stateutil"
	fieldparams "github.com/OffchainLabs/prysm/v7/config/fieldparams"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	enginev1 "github.com/OffchainLabs/prysm/v7/proto/engine/v1"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
)

func NewBeaconStateIzar(options ...func(state *ethpb.BeaconStateIzar) error) (state.BeaconState, error) {
	builderPendingPayments := make([]*ethpb.BuilderPendingPayment, 2*params.BeaconConfig().SlotsPerEpoch)
	for i := range builderPendingPayments {
		builderPendingPayments[i] = &ethpb.BuilderPendingPayment{
			Withdrawal: &ethpb.BuilderPendingWithdrawal{
				FeeRecipient: make([]byte, fieldparams.FeeRecipientLength),
			},
		}
	}

	ptcWindow := make([]*ethpb.PTCsIzar, 3*params.BeaconConfig().SlotsPerEpoch)
	for i := range ptcWindow {
		ptcWindow[i] = &ethpb.PTCsIzar{
			ValidatorIndices: make([]primitives.ValidatorIndex, fieldparams.PTCSizeIzar),
		}
	}

	attestingSets := make([]*ethpb.AttestingSet, fieldparams.AttestingSetEpochs)
	for i := range attestingSets {
		attestingSets[i] = &ethpb.AttestingSet{Epoch: primitives.Epoch(i)}
	}

	seed := &ethpb.BeaconStateIzar{
		BlockRoots:                 filledByteSlice2D(uint64(params.BeaconConfig().SlotsPerHistoricalRoot), 32),
		StateRoots:                 filledByteSlice2D(uint64(params.BeaconConfig().SlotsPerHistoricalRoot), 32),
		Slashings:                  make([]uint64, params.BeaconConfig().EpochsPerSlashingsVector),
		RandaoMixes:                filledByteSlice2D(uint64(params.BeaconConfig().EpochsPerHistoricalVector), 32),
		Validators:                 make([]*ethpb.ValidatorIzar, 0),
		CurrentJustifiedCheckpoint: &ethpb.Checkpoint{Root: make([]byte, fieldparams.RootLength)},
		Fork: &ethpb.Fork{
			PreviousVersion: make([]byte, 4),
			CurrentVersion:  make([]byte, 4),
		},
		HistoricalRoots:              make([][]byte, 0),
		JustificationBits:            bitfield.Bitvector4{0x0},
		FinalizedCheckpoint:          &ethpb.Checkpoint{Root: make([]byte, fieldparams.RootLength)},
		LatestBlockHeader:            HydrateBeaconHeader(&ethpb.BeaconBlockHeader{}),
		PreviousJustifiedCheckpoint:  &ethpb.Checkpoint{Root: make([]byte, fieldparams.RootLength)},
		PreviousEpochParticipation:   make([]byte, 0),
		CurrentEpochParticipation:    make([]byte, 0),
		ProposerLookahead:            make([]primitives.ValidatorIndex, (params.BeaconConfig().MinSeedLookahead+1)*primitives.Epoch(params.BeaconConfig().SlotsPerEpoch)),
		LatestExecutionPayloadBid:    HydrateExecutionPayloadBid(nil),
		Builders:                     make([]*ethpb.BuilderIzar, 0),
		ExecutionPayloadAvailability: make([]byte, params.BeaconConfig().SlotsPerHistoricalRoot/8),
		BuilderPendingPayments:       builderPendingPayments,
		BuilderPendingWithdrawals:    make([]*ethpb.BuilderPendingWithdrawal, 0),
		LatestBlockHash:              make([]byte, 32),
		PayloadExpectedWithdrawals:   make([]*enginev1.Withdrawal, 0),
		PtcWindow:                    ptcWindow,
		AttestingSets:                attestingSets,
		PendingValidatorDeposits:     make([]*ethpb.PendingValidatorDeposit, 0),
	}

	for _, opt := range options {
		if err := opt(seed); err != nil {
			return nil, fmt.Errorf("apply state option: %w", err)
		}
	}

	return state_native.NewUnsafe(seed)
}

func WithActiveValidatorsIzar(count int, effectiveBalance uint64) func(*ethpb.BeaconStateIzar) error {
	return func(s *ethpb.BeaconStateIzar) error {
		s.Validators = make([]*ethpb.ValidatorIzar, count)
		for i := range s.Validators {
			s.Validators[i] = &ethpb.ValidatorIzar{
				Version:             []byte{stateutil.IzarValidatorVersion},
				PublicKey:           make([]byte, fieldparams.XMSSPubkeyLength),
				VrfRoot:             make([]byte, fieldparams.VRFNodeLength),
				ExecutionAddress:    make([]byte, fieldparams.FeeRecipientLength),
				MaxEffectiveBalance: effectiveBalance,
				EffectiveBalance:    effectiveBalance,
				ExitEpoch:           params.BeaconConfig().FarFutureEpoch,
				WithdrawableEpoch:   params.BeaconConfig().FarFutureEpoch,
			}
		}
		s.Balances = make([]uint64, count)
		for i := range s.Balances {
			s.Balances[i] = effectiveBalance
		}
		s.InactivityScores = make([]uint64, count)
		s.PreviousEpochParticipation = make([]byte, count)
		s.CurrentEpochParticipation = make([]byte, count)
		return nil
	}
}

// Spec: VRFProof holds VRF_TREE_DEPTH + 1 nodes.
const vrfProofNodes = 33

func HydrateSignedBeaconBlockIzar(b *ethpb.SignedBeaconBlockIzar) *ethpb.SignedBeaconBlockIzar {
	if b == nil {
		b = &ethpb.SignedBeaconBlockIzar{}
	}
	if b.Signature == nil {
		b.Signature = make([]byte, fieldparams.XMSSSignatureLength)
	}
	b.Block = HydrateBeaconBlockIzar(b.Block)
	return b
}

func HydrateBeaconBlockIzar(b *ethpb.BeaconBlockIzar) *ethpb.BeaconBlockIzar {
	if b == nil {
		b = &ethpb.BeaconBlockIzar{}
	}
	if b.ParentRoot == nil {
		b.ParentRoot = make([]byte, fieldparams.RootLength)
	}
	if b.StateRoot == nil {
		b.StateRoot = make([]byte, fieldparams.RootLength)
	}
	b.Body = HydrateBeaconBlockBodyIzar(b.Body)
	return b
}

func HydrateBeaconBlockBodyIzar(b *ethpb.BeaconBlockBodyIzar) *ethpb.BeaconBlockBodyIzar {
	if b == nil {
		b = &ethpb.BeaconBlockBodyIzar{}
	}
	if b.RandaoReveal == nil {
		b.RandaoReveal = filledByteSlice2D(vrfProofNodes, fieldparams.VRFNodeLength)
	}
	if b.Graffiti == nil {
		b.Graffiti = make([]byte, fieldparams.RootLength)
	}
	if b.SignedExecutionPayloadBid == nil {
		b.SignedExecutionPayloadBid = &ethpb.SignedExecutionPayloadBidIzar{}
	}
	if b.SignedExecutionPayloadBid.Signature == nil {
		b.SignedExecutionPayloadBid.Signature = make([]byte, fieldparams.XMSSSignatureLength)
	}
	b.SignedExecutionPayloadBid.Message = HydrateExecutionPayloadBid(b.SignedExecutionPayloadBid.Message)
	if b.ParentExecutionRequests == nil {
		b.ParentExecutionRequests = &enginev1.ExecutionRequestsIzar{}
	}
	return b
}
