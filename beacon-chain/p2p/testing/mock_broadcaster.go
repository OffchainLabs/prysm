package testing

import (
	"context"
	"sync"
	"sync/atomic"

	"github.com/OffchainLabs/prysm/v7/consensus-types/blocks"
	"github.com/OffchainLabs/prysm/v7/consensus-types/interfaces"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/container/segments"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"google.golang.org/protobuf/proto"
)

// MockBroadcaster implements p2p.Broadcaster for testing.
type MockBroadcaster struct {
	BroadcastCalled       atomic.Bool
	BroadcastMessages     []proto.Message
	BroadcastEpochs       []primitives.Epoch
	BroadcastAttestations []ethpb.Att
	msgLock               sync.Mutex
	attLock               sync.Mutex

	// BroadcastErr, when set, is Broadcast's error; the message is not recorded.
	BroadcastErr error
	// SegmentsErr, when set, is BroadcastSegments' error; the segments are still recorded.
	SegmentsErr error
	// BroadcastedSegments holds the segments of every BroadcastSegments call, in order.
	BroadcastedSegments [][]*segments.SegmentMessage
	// AggregateChunked is what BroadcastAggregateSegments reports: whether the aggregate went out as
	// chunks. AggregateSegmentsErr, when set, is its error.
	AggregateChunked     bool
	AggregateSegmentsErr error
	// BroadcastedAggregates holds the aggregate of every BroadcastAggregateSegments call, in order.
	BroadcastedAggregates []*ethpb.SignedAggregateAttestationAndProofPQ
}

// Broadcast records a broadcast occurred.
func (m *MockBroadcaster) Broadcast(_ context.Context, msg proto.Message) error {
	m.BroadcastCalled.Store(true)
	if m.BroadcastErr != nil {
		return m.BroadcastErr
	}
	m.msgLock.Lock()
	defer m.msgLock.Unlock()
	m.BroadcastMessages = append(m.BroadcastMessages, msg)
	return nil
}

// BroadcastForEpoch records a broadcast occurred with the target epoch.
func (m *MockBroadcaster) BroadcastForEpoch(ctx context.Context, msg proto.Message, epoch primitives.Epoch) error {
	m.msgLock.Lock()
	m.BroadcastEpochs = append(m.BroadcastEpochs, epoch)
	m.msgLock.Unlock()
	return m.Broadcast(ctx, msg)
}

// BroadcastAttestation records a broadcast occurred.
func (m *MockBroadcaster) BroadcastAttestation(_ context.Context, _ uint64, a ethpb.Att) error {
	m.BroadcastCalled.Store(true)
	m.attLock.Lock()
	defer m.attLock.Unlock()
	m.BroadcastAttestations = append(m.BroadcastAttestations, a)
	return nil
}

// BroadcastSyncCommitteeMessage records a broadcast occurred.
func (m *MockBroadcaster) BroadcastSyncCommitteeMessage(_ context.Context, _ uint64, _ *ethpb.SyncCommitteeMessage) error {
	m.BroadcastCalled.Store(true)
	return nil
}

// BroadcastBlob broadcasts a blob for mock.
func (m *MockBroadcaster) BroadcastBlob(context.Context, uint64, *ethpb.BlobSidecar) error {
	m.BroadcastCalled.Store(true)
	return nil
}

// BroadcastLightClientOptimisticUpdate records a broadcast occurred.
func (m *MockBroadcaster) BroadcastLightClientOptimisticUpdate(_ context.Context, _ interfaces.LightClientOptimisticUpdate) error {
	m.BroadcastCalled.Store(true)
	return nil
}

// BroadcastLightClientFinalityUpdate records a broadcast occurred.
func (m *MockBroadcaster) BroadcastLightClientFinalityUpdate(_ context.Context, _ interfaces.LightClientFinalityUpdate) error {
	m.BroadcastCalled.Store(true)
	return nil
}

// BroadcastDataColumnSidecar broadcasts a data column for mock.
func (m *MockBroadcaster) BroadcastDataColumnSidecars(context.Context, []blocks.VerifiedRODataColumn, []blocks.PartialDataColumn) error {
	m.BroadcastCalled.Store(true)
	return nil
}

// NumMessages returns the number of messages broadcasted.
func (m *MockBroadcaster) NumMessages() int {
	m.msgLock.Lock()
	defer m.msgLock.Unlock()
	return len(m.BroadcastMessages)
}

// NumAttestations returns the number of attestations broadcasted.
func (m *MockBroadcaster) NumAttestations() int {
	m.attLock.Lock()
	defer m.attLock.Unlock()
	return len(m.BroadcastAttestations)
}

// BroadcastSegments records the segments and returns SegmentsErr.
func (m *MockBroadcaster) BroadcastSegments(_ context.Context, segs []*segments.SegmentMessage) error {
	m.msgLock.Lock()
	defer m.msgLock.Unlock()
	m.BroadcastedSegments = append(m.BroadcastedSegments, segs)
	return m.SegmentsErr
}

// NumSegmentBroadcasts returns the number of BroadcastSegments calls.
func (m *MockBroadcaster) NumSegmentBroadcasts() int {
	m.msgLock.Lock()
	defer m.msgLock.Unlock()
	return len(m.BroadcastedSegments)
}

// BroadcastAggregateSegments records the aggregate and reports AggregateChunked and
// AggregateSegmentsErr.
func (m *MockBroadcaster) BroadcastAggregateSegments(_ context.Context, signed *ethpb.SignedAggregateAttestationAndProofPQ) (bool, error) {
	m.msgLock.Lock()
	defer m.msgLock.Unlock()
	m.BroadcastedAggregates = append(m.BroadcastedAggregates, signed)
	return m.AggregateChunked, m.AggregateSegmentsErr
}
