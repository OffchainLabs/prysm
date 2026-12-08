package validator

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/OffchainLabs/prysm/v7/api"
	mockChain "github.com/OffchainLabs/prysm/v7/beacon-chain/blockchain/testing"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/cache"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/signing"
	p2pmock "github.com/OffchainLabs/prysm/v7/beacon-chain/p2p/testing"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/encoding/bytesutil"
	ethpbalpha "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/runtime/version"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"github.com/OffchainLabs/prysm/v7/testing/util"
	"github.com/OffchainLabs/prysm/v7/time/slots"
	"github.com/OffchainLabs/prysm/v7/validator/db/signingprotection"
	"github.com/OffchainLabs/prysm/v7/validator/xmsssigner"
	leanpq "leanvm.org/go"
)

// TestSubmitProposerPreferencesPQ checks that PQ proposer preferences are cached only once verified and broadcast.
func TestSubmitProposerPreferencesPQ(t *testing.T) {
	const (
		validatorIndex = primitives.ValidatorIndex(0)
		targetGasLimit = uint64(200_000_000)
	)

	currentSlot := primitives.Slot(31)
	proposalSlot := primitives.Slot(32)
	dependentRoot := bytesutil.ToBytes32(bytes.Repeat([]byte{0xcc}, 32))

	key, err := leanpq.XmssSecretKeyFromSeed([32]byte{0x01})
	require.NoError(t, err)
	defer key.Close()
	pubkey, err := key.PublicKey()
	require.NoError(t, err)

	st, err := util.NewBeaconState()
	require.NoError(t, err)
	require.NoError(t, st.SetGenesisValidatorsRoot(bytes.Repeat([]byte{0x42}, 32)))
	require.NoError(t, st.SetValidators([]*ethpbalpha.Validator{{
		PublicKey:             append(make([]byte, 16), pubkey[:]...),
		WithdrawalCredentials: make([]byte, 32),
	}}))

	message := &ethpbalpha.ProposerPreferences{
		DependentRoot:  dependentRoot[:],
		ProposalSlot:   proposalSlot,
		ValidatorIndex: validatorIndex,
		FeeRecipient:   bytes.Repeat([]byte{0xaa}, 20),
		TargetGasLimit: targetGasLimit,
	}

	epoch := slots.ToEpoch(proposalSlot)
	fork, err := params.Fork(epoch)
	require.NoError(t, err)
	domain, err := signing.Domain(fork, epoch, params.BeaconConfig().DomainProposerPreferences, st.GenesisValidatorsRoot())
	require.NoError(t, err)
	root, err := message.HashTreeRoot()
	require.NoError(t, err)
	signingRoot, err := signing.ComputeSigningRootForRoot(root, domain)
	require.NoError(t, err)
	leafIndex, err := xmsssigner.SlotLeafIndex(proposalSlot, signingprotection.ProposerPreferences)
	require.NoError(t, err)
	signature, err := key.Sign(signingRoot, leafIndex)
	require.NoError(t, err)

	// submit posts signed as SSZ to the PQ handler and returns the response code and the preferences cache.
	submit := func(t *testing.T, signed *ethpbalpha.SignedProposerPreferencesPQ) (int, *cache.ProposerPreferencesCache) {
		body, err := signed.MarshalSSZ()
		require.NoError(t, err)

		preferencesCache := cache.NewProposerPreferencesCache()
		s := &Server{
			HeadFetcher:              &mockChain.ChainService{State: st},
			TimeFetcher:              &mockChain.ChainService{Slot: &currentSlot},
			Broadcaster:              &p2pmock.MockBroadcaster{},
			ProposerPreferencesCache: preferencesCache,
		}

		req := httptest.NewRequest(http.MethodPost, "http://example.com/eth/v1/validator/proposer_preferences", bytes.NewBuffer(body))
		req.Header.Set(api.VersionHeader, version.String(version.PQ))
		req.Header.Set("Content-Type", api.OctetStreamMediaType)
		w := httptest.NewRecorder()
		w.Body = &bytes.Buffer{}

		s.SubmitSignedProposerPreferences(w, req)
		return w.Code, preferencesCache
	}

	t.Run("valid preference is cached", func(t *testing.T) {
		code, preferencesCache := submit(t, &ethpbalpha.SignedProposerPreferencesPQ{Message: message, Signature: signature[:]})
		require.Equal(t, http.StatusOK, code)

		pref, ok := preferencesCache.BestFor(dependentRoot, proposalSlot, validatorIndex)
		require.Equal(t, true, ok)
		require.Equal(t, targetGasLimit, pref.TargetGasLimit)
		require.Equal(t, bytesutil.ToBytes20(message.FeeRecipient), [20]byte(pref.FeeRecipient))
	})

	t.Run("invalid signature is not cached", func(t *testing.T) {
		badSignature := signature
		badSignature[len(badSignature)-1] ^= 0xff

		code, preferencesCache := submit(t, &ethpbalpha.SignedProposerPreferencesPQ{Message: message, Signature: badSignature[:]})
		require.Equal(t, http.StatusBadRequest, code)
		require.Equal(t, false, preferencesCache.Has(dependentRoot, proposalSlot))
	})
}
