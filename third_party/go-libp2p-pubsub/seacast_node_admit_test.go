package pubsub

import (
	"bytes"
	"context"
	"sync"
	"testing"
	"time"

	"github.com/libp2p/go-libp2p/core/host"
	"github.com/libp2p/go-libp2p/core/peer"
)

// The admission of an attaching type's chunk before the seen check (SeacastAdmitting): a copy the
// type refuses never enters the router, so its id stays unseen, and a later copy the type takes is
// no duplicate. The aggregates' type refuses a chunk without the claim of a group it has no record
// of, as pq-silver f06eaec1c2's read_chunk does.

// testAdmittingType is the attaching test type that takes a copy of a chunk only where its group is
// recorded or noted, or the copy carries the claim, which notes the group; it counts the copies it
// refused.
type testAdmittingType struct {
	*testAttachingType
	nmu     sync.Mutex
	noted   map[string]bool
	refused int
}

func newTestAdmittingType() *testAdmittingType {
	return &testAdmittingType{testAttachingType: newTestAttachingType(bytes.Repeat([]byte{0xC5}, 40)), noted: map[string]bool{}}
}

func (t *testAdmittingType) SeacastAdmit(root string, m *Message) bool {
	if _, recorded := t.TopicOf(root); recorded {
		return true
	}
	t.nmu.Lock()
	defer t.nmu.Unlock()
	if len(m.GetData()) > t.base {
		t.noted[root] = true
	}
	if t.noted[root] {
		return true
	}
	t.refused++
	return false
}

func (t *testAdmittingType) refusedCount() int {
	t.nmu.Lock()
	defer t.nmu.Unlock()
	return t.refused
}

// TestSeacastNodeAttachAdmit (the binding's part): a claimless chunk of an unknown group is
// refused before the seen check, and a later copy with the claim opens the group and is accepted. B
// links to A and to C, which do not link to each other. A takes B to be told of the group and sends
// it the group's 4 chunks without the claim: B refuses every copy, validates and delivers none.
// C then publishes the same 4 chunks, the first to B with the claim: B takes them all, its validator
// records the group, and B delivers 4, which it could not do had A's copies been marked seen.
func TestSeacastNodeAttachAdmit(t *testing.T) {
	synctestTest(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		hosts := getDefaultHosts(t, 3)
		Ps := []*testObjectType{newTestPayloadType(), newTestPayloadType(), newTestPayloadType()}
		A, C := newTestAttachingType(bytes.Repeat([]byte{0xC5}, 40)), newTestAttachingType(bytes.Repeat([]byte{0xC5}, 40))
		B := newTestAdmittingType()
		types := []ObjectType{A, B, C}
		psubs := getGossipsubsOptFn(ctx, hosts, func(i int, _ host.Host) []Option {
			return []Option{
				WithGossipSubParams(DefaultGossipSubParams()),
				WithMessageSignaturePolicy(StrictNoSign), WithNoAuthor(),
				WithMessageIdFn(seacastTestID),
				WithHaveBitmaps(seacastTestIndex),
				WithPhaseForwarding(func(string) bool { return false }, 2),
				WithSeacast([]ObjectType{Ps[i], types[i]}, nil),
			}
		})
		root := typesRoot(12)
		var vmu sync.Mutex
		validated := 0
		if err := psubs[1].RegisterTopicValidator(typesAggregateTopic, func(_ context.Context, _ peer.ID, m *Message) bool {
			vmu.Lock()
			validated++
			vmu.Unlock()
			B.record(string(m.GetData()[:haveRootLen]))
			return true
		}); err != nil {
			t.Fatal(err)
		}
		var tps []*Topic
		var dmu sync.Mutex
		delivered := 0
		for i, ps := range psubs {
			tp, err := ps.Join(typesAggregateTopic)
			if err != nil {
				t.Fatal(err)
			}
			sub, err := tp.Subscribe()
			if err != nil {
				t.Fatal(err)
			}
			if i == 1 {
				countDeliveries(ctx, sub, &dmu, &delivered)
			}
			tps = append(tps, tp)
		}
		connect(t, hosts[0], hosts[1])
		connect(t, hosts[2], hosts[1])
		time.Sleep(2 * time.Second)

		A.record(root)
		A.SeacastTold(root, hosts[1].ID()) // A takes B to have the claim
		publishGroup(t, ctx, psubs[0], tps[0], root, 4)
		time.Sleep(2 * time.Second)
		dmu.Lock()
		got := delivered
		dmu.Unlock()
		vmu.Lock()
		checked := validated
		vmu.Unlock()
		if got != 0 || checked != 0 {
			t.Fatalf("B delivered %d and validated %d of the chunks A sent without the claim; want none", got, checked)
		}
		if n := B.refusedCount(); n < 4 {
			t.Fatalf("B refused %d copies from A; want at least the 4 chunks", n)
		}

		C.record(root)
		publishGroup(t, ctx, psubs[2], tps[2], root, 4)
		time.Sleep(2 * time.Second)
		dmu.Lock()
		got = delivered
		dmu.Unlock()
		if got != 4 {
			t.Fatalf("B delivered %d chunks of C's copies with the claim; want 4", got)
		}
		if _, recorded := B.TopicOf(root); !recorded {
			t.Fatalf("B's validator did not record the group")
		}
	})
}
