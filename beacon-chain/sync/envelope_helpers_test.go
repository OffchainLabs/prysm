package sync

import (
	"errors"
	"testing"

	fieldparams "github.com/OffchainLabs/prysm/v7/config/fieldparams"
	"github.com/OffchainLabs/prysm/v7/consensus-types/blocks"
	"github.com/OffchainLabs/prysm/v7/consensus-types/interfaces"
	enginev1 "github.com/OffchainLabs/prysm/v7/proto/engine/v1"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/testing/require"
)

// roEnvelope wraps the Gloas envelope env in the read-only envelope interface. The wrapper refuses an envelope
// without the roots or the execution requests of its message: those of env that are missing are set to zero values.
func roEnvelope(t testing.TB, env *ethpb.SignedExecutionPayloadEnvelope) interfaces.ROSignedExecutionPayloadEnvelope {
	t.Helper()

	if m := env.GetMessage(); m != nil {
		if len(m.BeaconBlockRoot) == 0 {
			m.BeaconBlockRoot = make([]byte, fieldparams.RootLength)
		}
		if len(m.ParentBeaconBlockRoot) == 0 {
			m.ParentBeaconBlockRoot = make([]byte, fieldparams.RootLength)
		}
		if m.ExecutionRequests == nil {
			m.ExecutionRequests = &enginev1.ExecutionRequestsGloas{}
		}
	}

	ro, err := blocks.WrappedROSignedExecutionPayloadEnvelope(env)
	require.NoError(t, err)

	return ro
}

// envelopeProto returns the Gloas proto of the read-only envelope env.
func envelopeProto(t testing.TB, env interfaces.ROSignedExecutionPayloadEnvelope) *ethpb.SignedExecutionPayloadEnvelope {
	t.Helper()

	p, ok := env.Proto().(*ethpb.SignedExecutionPayloadEnvelope)
	require.Equal(t, true, ok)

	return p
}

// malformedEnvelope is a signed envelope whose message cannot be read. The wrapper refuses to build one,
// so it embeds a valid envelope for the other methods.
type malformedEnvelope struct {
	interfaces.ROSignedExecutionPayloadEnvelope
}

// Envelope returns an error: the message cannot be read.
func (malformedEnvelope) Envelope() (interfaces.ROExecutionPayloadEnvelope, error) {
	return nil, errors.New("malformed envelope")
}
