package segmentgossip_test

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"math/rand"
	"sync"
	"testing"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/p2p/internal/segmentgossip"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"github.com/golang/snappy"
	pubsub "github.com/libp2p/go-libp2p-pubsub"
	pubsubpb "github.com/libp2p/go-libp2p-pubsub/pb"
	"github.com/libp2p/go-libp2p/core/peer"
)

var (
	_ pubsub.ObjectType       = (*segmentgossip.AggregateType)(nil)
	_ pubsub.SeacastTyped     = (*segmentgossip.AggregateType)(nil)
	_ pubsub.SeacastAttaching = (*segmentgossip.AggregateType)(nil)
)

// aggregateTypeScene is the vectors' group as a node holds it: the type with the group's record
// open, the group's root, and each chunk's stored message, received as the frame alone, or with the
// claim at the even indices when claimedStored.
type aggregateTypeScene struct {
	v      *aggregateVectors
	t      *segmentgossip.AggregateType
	root   string
	claim  []byte
	frames [][]byte
	stored []*pubsub.Message
}

func newAggregateTypeScene(t *testing.T, claimedStored bool, from peer.ID) *aggregateTypeScene {
	v := loadAggregateVectors(t)
	s := &aggregateTypeScene{v: v, claim: unhex(t, v.Claim), frames: vectorFrames(t, v)}
	s.root = string(s.frames[0][:32])
	s.t = segmentgossip.NewAggregateType(segmentgossip.AggregateConfig{Topics: []string{v.Topic}, UplinkMbps: 50})
	for i, f := range s.frames {
		var attachment []byte
		if claimedStored && i%2 == 0 {
			attachment = s.claim
		}
		topic := v.Topic
		s.stored = append(s.stored, &pubsub.Message{Message: &pubsubpb.Message{
			Data: snappy.Encode(nil, segmentgossip.Attach(attachment, f)), Topic: &topic}})
	}
	require.Equal(t, true, s.t.Open(s.root, v.Topic, s.claim, v.N, v.K, from))
	return s
}

// write is chunk i written to p, decompressed.
func (s *aggregateTypeScene) write(t *testing.T, i int, p peer.ID) []byte {
	t.Helper()
	m := s.t.SeacastWrite(s.root, uint32(i), s.stored[i], p)
	require.NotNil(t, m, "chunk %d to %s put off", i, p)
	require.Equal(t, s.v.Topic, m.GetTopic())
	dec, err := snappy.Decode(nil, m.GetData())
	require.NoError(t, err)
	return dec
}

// The group's record: until it is open the type places no root (so the binding takes an unseen root
// for the payload's), and once open it answers with the group's topic, count, threshold and slot.
// The slot is the wall slot of the group's first chunk (as Silver opens a group), here the
// clock's 40, not the claim's 33.
func TestAggregateTypeRecord(t *testing.T) {
	v := loadAggregateVectors(t)
	frames := vectorFrames(t, v)
	root := string(frames[0][:32])
	typ := segmentgossip.NewAggregateType(segmentgossip.AggregateConfig{Topics: []string{v.Topic}, UplinkMbps: 50,
		CurrentSlot: func() uint64 { return 40 }})
	_, ok := typ.TopicOf(root)
	require.Equal(t, false, ok)
	_, ok = typ.SlotOf(root)
	require.Equal(t, false, ok)
	require.Equal(t, pubsub.SeacastTypeAggregate, typ.SeacastTypeID())
	require.Equal(t, true, typ.Open(root, v.Topic, unhex(t, v.Claim), v.N, v.K, ""))
	require.Equal(t, false, typ.Open(root, v.Topic, unhex(t, v.Claim), v.N, v.K, ""), "a record opened twice")
	topic, ok := typ.TopicOf(root)
	require.Equal(t, true, ok)
	require.Equal(t, v.Topic, topic)
	require.Equal(t, v.N, typ.IndexCount(root))
	require.Equal(t, v.K, typ.Threshold(root))
	slot, ok := typ.SlotOf(root)
	require.Equal(t, true, ok)
	require.Equal(t, uint64(40), slot)
	require.NotEqual(t, v.Input.Slot, slot)
	_, ok = typ.TopicOf(string(frames[0][1:33]))
	require.Equal(t, false, ok, "a root never opened placed")
}

// The first chunk of a group written to a peer decompresses to u16 LE len(claim) || claim ||
// frame, 2,799 on minimal; the second chunk to the same peer starts 0x0000, the frame alone. Another
// peer gets the claim with its own first chunk. What the node stored, a copy with the claim or
// without, makes no difference.
func TestAggregateTypeWritesTheClaimFirst(t *testing.T) {
	for _, claimedStored := range []bool{false, true} {
		t.Run(fmt.Sprintf("stored with the claim at even indices %v", claimedStored), func(t *testing.T) {
			s := newAggregateTypeScene(t, claimedStored, "")
			p, q := peer.ID("t-p"), peer.ID("t-q")
			first := s.write(t, 0, p)
			require.Equal(t, segmentgossip.AggregateClaimLen(), int(binary.LittleEndian.Uint16(first[:2])))
			if s.v.Preset == "minimal" {
				require.Equal(t, uint16(2799), binary.LittleEndian.Uint16(first[:2]))
			}
			require.DeepEqual(t, segmentgossip.Attach(s.claim, s.frames[0]), first)
			second := s.write(t, 1, p)
			require.DeepEqual(t, []byte{0, 0}, second[:2])
			require.DeepEqual(t, segmentgossip.Attach(nil, s.frames[1]), second)
			require.DeepEqual(t, segmentgossip.Attach(s.claim, s.frames[1]), s.write(t, 1, q))
			require.DeepEqual(t, segmentgossip.Attach(nil, s.frames[0]), s.write(t, 0, q))
		})
	}
}

// The two messages of a chunk have one id, the vectors' for every chunk of the group.
func TestAggregateTypeFormsHaveOneID(t *testing.T) {
	s := newAggregateTypeScene(t, false, "")
	for i := range s.frames {
		p := peer.ID(fmt.Sprintf("t-%d", i))
		claimed, plain := s.write(t, i, p), s.write(t, (i+1)%len(s.frames), p)
		require.Equal(t, true, len(claimed) > len(s.frames[i])+2)
		id, ok := segmentgossip.AggregateMessageID(s.v.Topic, claimed)
		require.Equal(t, true, ok)
		require.Equal(t, s.v.MessageIDs[i], hex.EncodeToString([]byte(id)), "chunk %d with the claim", i)
		j := (i + 1) % len(s.frames)
		id, ok = segmentgossip.AggregateMessageID(s.v.Topic, plain)
		require.Equal(t, true, ok)
		require.Equal(t, s.v.MessageIDs[j], hex.EncodeToString([]byte(id)), "chunk %d without the claim", j)
	}
}

// A peer that sent us a chunk of the group (the sender of the chunk that opened the record, or
// the node's word, SeacastTold) or a holding of it never gets the claim; the control, a peer of
// neither, does.
func TestAggregateTypeToldPeersGetNoClaim(t *testing.T) {
	opener, sender, holder, other := peer.ID("t-opener"), peer.ID("t-sender"), peer.ID("t-holder"), peer.ID("t-other")
	s := newAggregateTypeScene(t, false, opener)
	s.t.SeacastTold(s.root, sender)
	s.t.SeacastTold(s.root, holder)
	for _, p := range []peer.ID{opener, sender, holder} {
		for i := range s.frames {
			require.DeepEqual(t, segmentgossip.Attach(nil, s.frames[i]), s.write(t, i, p), "chunk %d to %s", i, p)
		}
	}
	require.DeepEqual(t, segmentgossip.Attach(s.claim, s.frames[3]), s.write(t, 3, other))
}

// Each chunk is compressed at most twice, whatever the number of peers. Forty peers are written
// the whole group, each from its own first index, so that every chunk goes with the claim to some
// peer and without it to others: 2n compressions, no more.
func TestAggregateTypeCompressesEachChunkAtMostTwice(t *testing.T) {
	s := newAggregateTypeScene(t, false, "")
	n := len(s.frames)
	require.Equal(t, int64(0), s.t.Compressions())
	for k := range 40 {
		p := peer.ID(fmt.Sprintf("t-%d", k))
		for j := range n {
			s.write(t, (k+j)%n, p)
		}
	}
	require.Equal(t, int64(2*n), s.t.Compressions())
}

// The send loops write at once. Eight peers are written the whole group in their own orders
// while another goroutine tells the type of other peers and asks for offers; go test -race with
// GOMAXPROCS 2 finds no race. Each peer gets the claim once, and no chunk is compressed more than
// twice.
func TestAggregateTypeConcurrentWrites(t *testing.T) {
	s := newAggregateTypeScene(t, false, "")
	n := len(s.frames)
	claims := make([]int, 8)
	var wg sync.WaitGroup
	for k := range claims {
		p := peer.ID(fmt.Sprintf("t-loop-%d", k))
		order := rand.New(rand.NewSource(int64(k))).Perm(n)
		wg.Go(func() {
			for _, i := range order {
				m := s.t.SeacastWrite(s.root, uint32(i), s.stored[i], p)
				dec, err := snappy.Decode(nil, m.GetData())
				if err == nil && !bytes.Equal(dec[:2], []byte{0, 0}) {
					claims[k]++
				}
			}
		})
	}
	wg.Go(func() {
		for k := range 200 {
			s.t.SeacastTold(s.root, peer.ID(fmt.Sprintf("t-told-%d", k)))
			_ = s.t.SeacastOfferable(s.root)
			_, _ = s.t.TopicOf(s.root)
		}
	})
	wg.Wait()
	for k, c := range claims {
		require.Equal(t, 1, c, "peer %d", k)
	}
	require.Equal(t, true, s.t.Compressions() <= int64(2*n))
}
