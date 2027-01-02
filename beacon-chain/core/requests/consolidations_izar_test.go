package requests_test

import (
	"testing"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/requests"
	fieldparams "github.com/OffchainLabs/prysm/v7/config/fieldparams"
	enginev1 "github.com/OffchainLabs/prysm/v7/proto/engine/v1"
	"github.com/OffchainLabs/prysm/v7/testing/require"
)

func TestProcessConsolidationRequests_Izar_ZeroExecutionAddress(t *testing.T) {
	st := izarRequestState(t)
	source, target := st.PubkeyAtIndex(0), st.PubkeyAtIndex(1)
	require.NoError(t, requests.ProcessConsolidationRequests(t.Context(), st, []*enginev1.ConsolidationRequest{{
		SourceAddress: make([]byte, fieldparams.FeeRecipientLength),
		SourcePubkey:  source[:],
		TargetPubkey:  target[:],
	}}))

	pending, err := st.NumPendingConsolidations()
	require.NoError(t, err)
	require.Equal(t, uint64(1), pending)
}
