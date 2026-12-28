package sync

import (
	"testing"

	"github.com/OffchainLabs/prysm/v7/consensus-types/blocks"
	"github.com/OffchainLabs/prysm/v7/consensus-types/interfaces"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/testing/require"
)

func wrapEnvelope(t testing.TB, env *ethpb.SignedExecutionPayloadEnvelope) interfaces.ROSignedExecutionPayloadEnvelope {
	t.Helper()
	wrapped, err := blocks.WrappedROSignedExecutionPayloadEnvelope(env)
	require.NoError(t, err)
	return wrapped
}

func envelopeMessage(t testing.TB, env interfaces.ROSignedExecutionPayloadEnvelope) interfaces.ROExecutionPayloadEnvelope {
	t.Helper()
	msg, err := env.Envelope()
	require.NoError(t, err)
	return msg
}
