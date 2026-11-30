package segmentgossip

import (
	"errors"
	"fmt"

	"github.com/OffchainLabs/prysm/v7/container/segments"
	"github.com/golang/snappy"
	pubsub "github.com/libp2p/go-libp2p-pubsub"
	pubsubpb "github.com/libp2p/go-libp2p-pubsub/pb"
)

// Decode is the aggregates' level 2 (seacast.md §4.6's T.decode), as Silver's is
// (crates/gossip/src/handler/seacast/mod.rs:795-821): the group's missing chunks rebuilt from those
// held, and the cut checked to be the group's. It does not compare the body with the claim. On the
// router's goroutine it takes the held chunks' messages from the store and the group's topic from its
// record. Off it, it rebuilds the missing chunks, each as its frame with an empty attachment (the
// message every peer told of the group gets, with the id the network uses for it), and settles the
// group under the rule, passed or failed (Settle). A root without a record decodes nothing.
func (t *AggregateType) Decode(root string, held []uint32) func() (map[uint32]*pubsub.Message, bool) {
	g := t.record(root)
	if g == nil {
		return func() (map[uint32]*pubsub.Message, bool) { return nil, false }
	}
	t.mu.Lock()
	topic := g.topic
	t.mu.Unlock()
	chunks := make(map[uint32][]byte, len(held))
	for _, i := range held {
		m, ok := t.store.Get(root, i)
		if !ok || m == nil || m.Message == nil {
			continue
		}
		chunks[i] = m.GetData()
	}
	return func() (map[uint32]*pubsub.Message, bool) {
		out, err := rebuildAttached(root, topic, chunks)
		t.Settle(root, err == nil)
		if err != nil {
			return nil, false
		}
		return out, true
	}
}

var errAggregateDecode = errors.New("aggregate decode")

// rebuildAttached is Decode's work: the missing chunks of the attached group whose key is group,
// from the held chunks' messages, as messages on topic. A coded group's bytes are recovered from K
// held chunks and checked against the root (segments.RecoverAndVerify); a plain group's are joined.
// The bytes are then cut again as the publisher cut them, and the cut must give the held chunks'
// descriptor and group key.
func rebuildAttached(group, topic string, chunks map[uint32][]byte) (map[uint32]*pubsub.Message, error) {
	if topic == "" || len(chunks) == 0 {
		return nil, fmt.Errorf("%w: no held chunk", errAggregateDecode)
	}
	var d *segments.Descriptor
	var h segments.Hasher
	var segs [][]byte
	for i, wire := range chunks {
		body, err := snappy.Decode(nil, wire)
		if err != nil {
			return nil, fmt.Errorf("%w: %w", errAggregateDecode, err)
		}
		_, frame, ok := SplitAttached(body)
		if !ok {
			return nil, fmt.Errorf("%w: a held chunk that does not split", errAggregateDecode)
		}
		m, mh, err := segments.UnmarshalAttached(frame)
		if err != nil {
			return nil, fmt.Errorf("%w: %w", errAggregateDecode, err)
		}
		if string(m.Group) != group {
			return nil, fmt.Errorf("%w: a held chunk of another group", errAggregateDecode)
		}
		if d == nil {
			d, h = m.Descriptor, mh
			segs = make([][]byte, d.Count)
		} else if !sameDescriptor(d, m.Descriptor) {
			return nil, fmt.Errorf("%w: held chunks disagree on the descriptor", errAggregateDecode)
		}
		if m.Index != i || int(i) >= len(segs) {
			return nil, fmt.Errorf("%w: chunk %d held under index %d", errAggregateDecode, m.Index, i)
		}
		segs[i] = m.Data
	}
	parity := len(segs) - int(d.Required()) // lint:ignore uintcast -- bounded by MaxSegments.
	var committed []byte
	var err error
	if d.Version == segments.VersionCoded {
		committed, err = segments.RecoverAndVerify(d, h, segs)
	} else {
		parity = 0
		committed, err = segments.Join(d, h, segs)
	}
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errAggregateDecode, err)
	}
	cut, err := segments.Build(committed, segments.Layout{
		SegmentSize: int(d.SegmentSize),
		Hasher:      h,
		Encoding:    d.Encoding,
		Parity:      parity,
	})
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errAggregateDecode, err)
	}
	if len(cut) != len(segs) || !sameDescriptor(d, cut[0].Descriptor) {
		return nil, fmt.Errorf("%w: the rebuilt group is not the committed one", errAggregateDecode)
	}
	if err := segments.WithAttachedKey(cut, h); err != nil {
		return nil, fmt.Errorf("%w: %w", errAggregateDecode, err)
	}
	if string(cut[0].Group) != group {
		return nil, fmt.Errorf("%w: the rebuilt group's key is not the group's", errAggregateDecode)
	}
	out := make(map[uint32]*pubsub.Message, len(segs)-len(chunks))
	for i, seg := range cut {
		if segs[i] != nil {
			continue
		}
		frame, err := seg.MarshalAttached()
		if err != nil {
			return nil, fmt.Errorf("%w: %w", errAggregateDecode, err)
		}
		tp := topic
		out[seg.Index] = &pubsub.Message{Message: &pubsubpb.Message{Data: snappy.Encode(nil, Attach(nil, frame)), Topic: &tp}}
	}
	return out, nil
}
