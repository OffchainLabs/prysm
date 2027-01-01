package izar_test

import (
	"bytes"
	"testing"

	ethxmssvrf "ethereum.github.io/eth-xmss-vrf/go"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/izar"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state/stateutil"
	fieldparams "github.com/OffchainLabs/prysm/v7/config/fieldparams"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/blocks"
	"github.com/OffchainLabs/prysm/v7/consensus-types/interfaces"
	"github.com/OffchainLabs/prysm/v7/crypto/hash"
	"github.com/OffchainLabs/prysm/v7/crypto/vrf"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"github.com/OffchainLabs/prysm/v7/testing/util"
)

func TestRandao(t *testing.T) {
	key, err := ethxmssvrf.VrfSecretKeyFromSeed(ethxmssvrf.Seed{3}, 0, 31)
	require.NoError(t, err)
	t.Cleanup(func() {
		require.NoError(t, key.Close())
	})
	root, err := key.PublicKey()
	require.NoError(t, err)

	prevMix := bytes.Repeat([]byte{0x5a}, fieldparams.RootLength)
	st, err := util.NewBeaconStateIzar(func(s *ethpb.BeaconStateIzar) error {
		s.Slot = testSlot
		s.Validators = []*ethpb.ValidatorIzar{{
			Version:           []byte{stateutil.IzarValidatorVersion},
			PublicKey:         make([]byte, fieldparams.XMSSPubkeyLength),
			VrfRoot:           root[:],
			ExecutionAddress:  make([]byte, fieldparams.FeeRecipientLength),
			ExitEpoch:         params.BeaconConfig().FarFutureEpoch,
			WithdrawableEpoch: params.BeaconConfig().FarFutureEpoch,
		}}
		s.Balances = []uint64{0}
		s.InactivityScores = []uint64{0}
		s.PreviousEpochParticipation = []byte{0}
		s.CurrentEpochParticipation = []byte{0}
		s.RandaoMixes[0] = prevMix
		return nil
	})
	require.NoError(t, err)

	body := func(slot uint32) interfaces.ReadOnlyBeaconBlockBody {
		proof, err := key.Prove(slot)
		require.NoError(t, err)
		signed, err := blocks.NewSignedBeaconBlock(util.HydrateSignedBeaconBlockIzar(&ethpb.SignedBeaconBlockIzar{
			Block: &ethpb.BeaconBlockIzar{Body: &ethpb.BeaconBlockBodyIzar{RandaoReveal: ethpb.VRFProofNodes(proof[:])}},
		}))
		require.NoError(t, err)
		return signed.Block().Body()
	}

	require.NoError(t, izar.VerifyRandaoReveal(t.Context(), st, body(uint32(testSlot))))
	require.ErrorIs(t, izar.VerifyRandaoReveal(t.Context(), st, body(uint32(testSlot)+1)), vrf.ErrInvalidProof)

	proof, err := key.Prove(uint32(testSlot))
	require.NoError(t, err)
	secret := proof.Output()
	domain := params.BeaconConfig().DomainRandao
	want := hash.Hash(bytes.Join([][]byte{prevMix, secret[:], domain[:]}, nil))

	require.NoError(t, izar.ProcessRandaoNoVerify(st, body(uint32(testSlot))))
	mix, err := st.RandaoMixAtIndex(0)
	require.NoError(t, err)
	require.DeepEqual(t, want[:], mix)
}
