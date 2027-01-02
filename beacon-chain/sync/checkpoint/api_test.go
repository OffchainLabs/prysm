package checkpoint

import (
	"bytes"
	"io"
	"net/http"
	"path"
	"strings"
	"testing"

	"github.com/OffchainLabs/prysm/v7/api/client"
	"github.com/OffchainLabs/prysm/v7/api/client/beacon"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/blocks"
	blocktest "github.com/OffchainLabs/prysm/v7/consensus-types/blocks/testing"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/encoding/bytesutil"
	"github.com/OffchainLabs/prysm/v7/encoding/ssz/detect"
	"github.com/OffchainLabs/prysm/v7/runtime/version"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"github.com/OffchainLabs/prysm/v7/testing/util"
	"github.com/OffchainLabs/prysm/v7/time/slots"
	"github.com/pkg/errors"
)

func TestDownloadFinalizedData(t *testing.T) {
	t.Run("state and block in the same fork", func(t *testing.T) {
		ctx := t.Context()
		cfg := params.MainnetConfig()
		cfg.InitializeForkSchedule()

		// avoid the altair zone because genesis tests are easier to set up
		epoch := cfg.AltairForkEpoch - 1
		// set up checkpoint state, using the epoch that will be computed as the ws checkpoint state based on the head state
		slot, err := slots.EpochStart(epoch)
		require.NoError(t, err)
		st, err := util.NewBeaconState()
		require.NoError(t, err)
		fork := params.ForkFromConfig(cfg, epoch)
		require.NoError(t, err)
		require.NoError(t, st.SetFork(fork))
		require.NoError(t, st.SetSlot(slot))

		// set up checkpoint block
		b, err := blocks.NewSignedBeaconBlock(util.NewBeaconBlock())
		require.NoError(t, err)
		b, err = blocktest.SetBlockParentRoot(b, cfg.ZeroHash)
		require.NoError(t, err)
		b, err = blocktest.SetBlockSlot(b, slot)
		require.NoError(t, err)
		b, err = blocktest.SetProposerIndex(b, 0)
		require.NoError(t, err)

		// set up state header pointing at checkpoint block - this is how the block is downloaded by root
		header, err := b.Header()
		require.NoError(t, err)
		require.NoError(t, st.SetLatestBlockHeader(header.Header))

		// order of operations can be confusing here:
		// - when computing the state root, make sure block header is complete, EXCEPT the state root should be zero-value
		// - before computing the block root (to match the request route), the block should include the state root
		//   *computed from the state with a header that does not have a state root set yet*
		sr, err := st.HashTreeRoot(ctx)
		require.NoError(t, err)

		b, err = blocktest.SetBlockStateRoot(b, sr)
		require.NoError(t, err)
		mb, err := b.MarshalSSZ()
		require.NoError(t, err)
		br, err := b.Block().HashTreeRoot()
		require.NoError(t, err)

		ms, err := st.MarshalSSZ()
		require.NoError(t, err)

		c := newTestClient(t, map[string][]byte{
			beacon.RenderGetStatePath(beacon.IdFinalized):                  ms,
			beacon.RenderGetBlockPath(beacon.IdFromSlot(b.Block().Slot())): mb,
		})
		// sanity check before we go through checkpoint
		// make sure we can download the state and unmarshal it with the VersionedUnmarshaler
		sb, err := c.GetState(ctx, beacon.IdFinalized)
		require.NoError(t, err)
		require.Equal(t, true, bytes.Equal(sb, ms))
		vu, err := detect.FromState(sb)
		require.NoError(t, err)
		us, err := vu.UnmarshalBeaconState(sb)
		require.NoError(t, err)
		ushtr, err := us.HashTreeRoot(ctx)
		require.NoError(t, err)
		require.Equal(t, sr, ushtr)

		expected := &OriginData{
			sb: ms,
			bb: mb,
			br: br,
			sr: sr,
		}
		od, err := DownloadFinalizedData(ctx, c)
		require.NoError(t, err)
		require.Equal(t, true, bytes.Equal(expected.sb, od.sb))
		require.Equal(t, true, bytes.Equal(expected.bb, od.bb))
		require.Equal(t, expected.br, od.br)
		require.Equal(t, expected.sr, od.sr)
	})

	t.Run("fork boundary", func(t *testing.T) {
		params.SetupTestConfigCleanup(t)
		cfg := params.BeaconConfig().Copy()
		cfg.AltairForkEpoch = 0
		cfg.BellatrixForkEpoch = 0
		cfg.CapellaForkEpoch = 0
		cfg.DenebForkEpoch = 0
		cfg.ElectraForkEpoch = 0
		cfg.FuluForkEpoch = 1
		cfg.GloasForkEpoch = 2
		cfg.InitializeForkSchedule()
		params.OverrideBeaconConfig(cfg)

		tests := []struct {
			name         string
			stateVersion int
			stateSlot    primitives.Slot
			wantErr      string
		}{
			{name: "upgraded state with pre-fork block", stateVersion: version.Gloas, stateSlot: 64},
			{name: "pre-fork state at fork epoch start", stateVersion: version.Fulu, stateSlot: 64, wantErr: "finalized state: state fork fulu"},
			{name: "upgraded state before fork epoch", stateVersion: version.Gloas, stateSlot: 63, wantErr: "finalized state: state fork gloas"},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				ctx := t.Context()
				st, mb, _ := checkpointStateWithFuluBlock(t, tt.stateVersion, tt.stateSlot)
				ms, err := st.MarshalSSZ()
				require.NoError(t, err)

				c := newTestClient(t, map[string][]byte{
					beacon.RenderGetStatePath(beacon.IdFinalized):                  ms,
					beacon.RenderGetBlockPath(beacon.IdFromSlot(tt.stateSlot - 1)): mb,
				})

				od, err := DownloadFinalizedData(ctx, c)
				if tt.wantErr != "" {
					require.ErrorContains(t, tt.wantErr, err)
					return
				}
				require.NoError(t, err)
				require.Equal(t, version.Gloas, od.st.Version())
				require.Equal(t, version.Fulu, od.b.Version())
				require.Equal(t, true, bytes.Equal(mb, od.bb))

				blockPath, err := od.SaveBlock(t.TempDir())
				require.NoError(t, err)
				require.Equal(t, true, strings.Contains(path.Base(blockPath), "_fulu_63-"), blockPath)
				statePath, err := od.SaveState(t.TempDir())
				require.NoError(t, err)
				require.Equal(t, true, strings.Contains(path.Base(statePath), "_gloas_64-"), statePath)
			})
		}
	})
}

func forkState(t *testing.T, v int, slot primitives.Slot) state.BeaconState {
	var (
		st    state.BeaconState
		epoch primitives.Epoch
		err   error
	)
	switch v {
	case version.Fulu:
		st, err = util.NewBeaconStateFulu()
		epoch = params.BeaconConfig().FuluForkEpoch
	case version.Gloas:
		st, err = util.NewBeaconStateGloas()
		epoch = params.BeaconConfig().GloasForkEpoch
	default:
		t.Fatalf("unsupported state version %s", version.String(v))
	}
	require.NoError(t, err)
	fork, err := params.Fork(epoch)
	require.NoError(t, err)
	require.NoError(t, st.SetSlot(slot))
	require.NoError(t, st.SetFork(fork))
	return st
}

func checkpointStateWithFuluBlock(t *testing.T, v int, stateSlot primitives.Slot) (state.BeaconState, []byte, [32]byte) {
	cb := util.NewBeaconBlockFulu()
	cb.Block.Slot = stateSlot - 1
	cb.Block.StateRoot = bytesutil.PadTo([]byte("fulu block state root"), 32)
	b, err := blocks.NewSignedBeaconBlock(cb)
	require.NoError(t, err)
	header, err := b.Header()
	require.NoError(t, err)
	mb, err := b.MarshalSSZ()
	require.NoError(t, err)
	br, err := b.Block().HashTreeRoot()
	require.NoError(t, err)

	st := forkState(t, v, stateSlot)
	require.NoError(t, st.SetLatestBlockHeader(header.Header))
	return st, mb, br
}

func newTestClient(t *testing.T, responses map[string][]byte) *beacon.Client {
	trans := &testRT{rt: func(req *http.Request) (*http.Response, error) {
		body, ok := responses[req.URL.Path]
		status := http.StatusOK
		if !ok {
			status = http.StatusNotFound
		}
		return &http.Response{Request: req, StatusCode: status, Body: io.NopCloser(bytes.NewReader(body))}, nil
	}}
	c, err := beacon.NewClient("http://localhost:3500", client.WithRoundTripper(trans))
	require.NoError(t, err)
	return c
}

type testRT struct {
	rt func(*http.Request) (*http.Response, error)
}

func (rt *testRT) RoundTrip(req *http.Request) (*http.Response, error) {
	if rt.rt != nil {
		return rt.rt(req)
	}
	return nil, errors.New("RoundTripper not implemented")
}

var _ http.RoundTripper = &testRT{}
