package structs

import (
	"encoding/json"
	"strings"
	"testing"

	enginev1 "github.com/OffchainLabs/prysm/v7/proto/engine/v1"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"github.com/OffchainLabs/prysm/v7/testing/util"
)

func TestSignedBeaconBlockHezeRoundTrip(t *testing.T) {
	blk := util.NewBeaconBlockHeze()
	blk.Block.Slot = 7

	jsonBlock, err := SignedBeaconBlockHezeFromConsensus(blk)
	require.NoError(t, err)
	encoded, err := json.Marshal(jsonBlock)
	require.NoError(t, err)
	require.Equal(t, false, strings.Contains(string(encoded), "eth1_data"))

	decoded := &SignedBeaconBlockHeze{}
	require.NoError(t, json.Unmarshal(encoded, decoded))
	got, err := decoded.ToConsensus()
	require.NoError(t, err)
	require.DeepEqual(t, blk, got)

	generic, err := decoded.ToGeneric()
	require.NoError(t, err)
	require.DeepEqual(t, blk, generic.GetHeze())
}

func TestBeaconBlockBodyHeze_ToConsensus_NilFields(t *testing.T) {
	tests := []struct {
		name  string
		field string
		clear func(b *BeaconBlockBodyHeze)
	}{
		{name: "nil SyncAggregate", field: "SyncAggregate", clear: func(b *BeaconBlockBodyHeze) { b.SyncAggregate = nil }},
		{name: "nil SignedExecutionPayloadBid", field: "SignedExecutionPayloadBid", clear: func(b *BeaconBlockBodyHeze) { b.SignedExecutionPayloadBid = nil }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			blk, err := SignedBeaconBlockHezeFromConsensus(util.NewBeaconBlockHeze())
			require.NoError(t, err)
			body := blk.Message.Body
			tt.clear(body)
			_, err = body.ToConsensus()
			require.ErrorContains(t, "could not decode "+tt.field+": "+errNilValue.Error(), err)
		})
	}
}

func TestExecutionPayloadEnvelope_RequestsFollowFork(t *testing.T) {
	gloasEnv := testEnvelopeProto()
	j, err := ExecutionPayloadEnvelopeFromConsensus(gloasEnv)
	require.NoError(t, err)
	enc, err := json.Marshal(j)
	require.NoError(t, err)
	require.Equal(t, false, strings.Contains(string(enc), "pq_registrations"))
	decoded := &ExecutionPayloadEnvelope{}
	require.NoError(t, json.Unmarshal(enc, decoded))
	back, err := decoded.ToConsensus()
	require.NoError(t, err)
	require.NotNil(t, back.ExecutionRequests)
	require.Equal(t, true, back.ExecutionRequestsHeze == nil)

	hezeEnv := testEnvelopeProto()
	hezeEnv.ExecutionRequests = nil
	hezeEnv.ExecutionRequestsHeze = &enginev1.ExecutionRequestsHeze{}
	j, err = ExecutionPayloadEnvelopeFromConsensus(hezeEnv)
	require.NoError(t, err)
	enc, err = json.Marshal(j)
	require.NoError(t, err)
	require.Equal(t, true, strings.Contains(string(enc), `"validator_pq_registrations":[]`))
	require.Equal(t, true, strings.Contains(string(enc), `"builder_pq_registrations":[]`))
	decoded = &ExecutionPayloadEnvelope{}
	require.NoError(t, json.Unmarshal(enc, decoded))
	back, err = decoded.ToConsensus()
	require.NoError(t, err)
	require.NotNil(t, back.ExecutionRequestsHeze)
	require.Equal(t, true, back.ExecutionRequests == nil)
	want, err := hezeEnv.HashTreeRoot()
	require.NoError(t, err)
	got, err := back.HashTreeRoot()
	require.NoError(t, err)
	require.Equal(t, want, got)
}
