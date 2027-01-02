package blocks_test

import (
	"bytes"
	"testing"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/blocks"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/signing"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state/stateutil"
	fieldparams "github.com/OffchainLabs/prysm/v7/config/fieldparams"
	"github.com/OffchainLabs/prysm/v7/config/params"
	consensusblocks "github.com/OffchainLabs/prysm/v7/consensus-types/blocks"
	xmsstest "github.com/OffchainLabs/prysm/v7/crypto/xmss/testing"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/runtime/version"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"github.com/OffchainLabs/prysm/v7/testing/util"
)

func TestVerifyBlockSignatureUsingCurrentFork_Izar(t *testing.T) {
	params.SetupTestConfigCleanup(t)
	params.SetGenesisFork(t, params.BeaconConfig().Copy(), version.Izar)

	proposer, other := xmsstest.NewKey(t, 1), xmsstest.NewKey(t, 2)
	st, err := util.NewBeaconStateIzar(func(s *ethpb.BeaconStateIzar) error {
		s.GenesisValidatorsRoot = bytes.Repeat([]byte{0x77}, fieldparams.RootLength)
		s.Validators = []*ethpb.ValidatorIzar{{
			Version:           []byte{stateutil.IzarValidatorVersion},
			PublicKey:         proposer.Pubkey,
			VrfRoot:           make([]byte, fieldparams.VRFNodeLength),
			ExecutionAddress:  make([]byte, fieldparams.FeeRecipientLength),
			ExitEpoch:         params.BeaconConfig().FarFutureEpoch,
			WithdrawableEpoch: params.BeaconConfig().FarFutureEpoch,
		}}
		s.Balances = []uint64{0}
		s.InactivityScores = []uint64{0}
		s.PreviousEpochParticipation = []byte{0}
		s.CurrentEpochParticipation = []byte{0}
		return nil
	})
	require.NoError(t, err)

	signed, err := consensusblocks.NewSignedBeaconBlock(util.HydrateSignedBeaconBlockIzar(&ethpb.SignedBeaconBlockIzar{
		Block: &ethpb.BeaconBlockIzar{Slot: 9},
	}))
	require.NoError(t, err)
	blkRoot, err := signed.Block().HashTreeRoot()
	require.NoError(t, err)

	fork, err := params.Fork(0)
	require.NoError(t, err)
	require.DeepEqual(t, params.BeaconConfig().IzarForkVersion, fork.CurrentVersion)
	domain, err := signing.Domain(fork, 0, params.BeaconConfig().DomainBeaconProposer, st.GenesisValidatorsRoot())
	require.NoError(t, err)
	signingRoot, err := signing.ComputeSigningRootForRoot(blkRoot, domain)
	require.NoError(t, err)

	signed.SetSignature(proposer.Sign(t, signingRoot))
	require.NoError(t, blocks.VerifyBlockSignatureUsingCurrentFork(st, signed, blkRoot))

	t.Run("signed by another key", func(t *testing.T) {
		signed.SetSignature(other.Sign(t, signingRoot))
		require.ErrorIs(t, blocks.VerifyBlockSignatureUsingCurrentFork(st, signed, blkRoot), blocks.ErrInvalidSignature)
	})

	t.Run("unknown proposer", func(t *testing.T) {
		pb, err := signed.Proto()
		require.NoError(t, err)
		unknown := pb.(*ethpb.SignedBeaconBlockIzar)
		unknown.Block.ProposerIndex = 1
		blk, err := consensusblocks.NewSignedBeaconBlock(unknown)
		require.NoError(t, err)
		require.ErrorIs(t, blocks.VerifyBlockSignatureUsingCurrentFork(st, blk, blkRoot), blocks.ErrInvalidProposerIndex)
	})
}
