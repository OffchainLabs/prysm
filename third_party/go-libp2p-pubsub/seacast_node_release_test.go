package pubsub

import (
	"bytes"
	"context"
	"slices"
	"sync"
	"testing"
	"time"

	pb "github.com/libp2p/go-libp2p-pubsub/pb"
	"github.com/libp2p/go-libp2p/core/host"
	"github.com/libp2p/go-libp2p/core/peer"
)

// The release of put-off writes (SeacastReleasing): a type that holds a group puts off its chunks'
// writes (SeacastWrite gives nil), and gives them back when it lets the group go, in its level 2.
// The node then makes them, each to its peer, through the write-time hook again.

// testReleasingType is the attaching test type with a level 2 (Decoder) at K = 2 of 4. A group it
// holds has its writes put off, by peer and index. Its level 2 waits for gate, where there is one,
// then rebuilds the missing chunks in the tests' form; where pass, it lets the group go and gives
// back the group's put-off writes, once; otherwise it drops them, and the group stays held.
type testReleasingType struct {
	*testAttachingType
	pass bool
	gate chan struct{}

	pending  map[string][]SeacastPutOff // under amu
	released []SeacastPutOff            // under amu
	// atDecode is the number of writes put off when the group's level 2 ran.
	atDecode map[string]int // under amu
	// given is every write given back, in order.
	given []SeacastPutOff // under amu
}

func newTestReleasingType(pass bool) *testReleasingType {
	A := newTestAttachingType(bytes.Repeat([]byte{0xC3}, 40))
	A.threshold = 2
	A.params.DecodeAtK = func(string) bool { return true }
	return &testReleasingType{testAttachingType: A, pass: pass,
		pending: map[string][]SeacastPutOff{}, atDecode: map[string]int{}}
}

func (t *testReleasingType) SeacastWrite(root string, index uint32, m *Message, p peer.ID) *pb.Message {
	t.amu.Lock()
	if t.held[root] {
		t.pending[root] = append(t.pending[root], SeacastPutOff{Root: root, Index: index, Peer: p})
		t.amu.Unlock()
		return nil
	}
	t.amu.Unlock()
	return t.testAttachingType.SeacastWrite(root, index, m, p)
}

func (t *testReleasingType) SeacastReleased() []SeacastPutOff {
	t.amu.Lock()
	defer t.amu.Unlock()
	out := t.released
	t.released = nil
	return out
}

func (t *testReleasingType) Decode(root string, held []uint32) func() (map[uint32]*Message, bool) {
	return func() (map[uint32]*Message, bool) {
		if t.gate != nil {
			<-t.gate
		}
		t.amu.Lock()
		defer t.amu.Unlock()
		t.atDecode[root] = len(t.pending[root])
		if !t.pass {
			delete(t.pending, root)
			return nil, false
		}
		t.held[root] = false
		t.released = append(t.released, t.pending[root]...)
		t.given = append(t.given, t.pending[root]...)
		delete(t.pending, root)
		out := map[uint32]*Message{}
		for i := range uint32(4) {
			if !slices.Contains(held, i) {
				topic := typesAggregateTopic
				out[i] = &Message{Message: &pb.Message{Data: typesChunk(root, int(i)), Topic: &topic}}
			}
		}
		return out, true
	}
}

// givenTo is the indices of root's chunks whose writes to p the type gave back.
func (t *testReleasingType) givenTo(root string, p peer.ID) []uint32 {
	t.amu.Lock()
	defer t.amu.Unlock()
	var out []uint32
	for _, w := range t.given {
		if w.Root == root && w.Peer == p {
			out = append(out, w.Index)
		}
	}
	return out
}

// putOffTo is the number of writes of root's chunks to p the type holds put off now.
func (t *testReleasingType) putOffTo(root string, p peer.ID) int {
	t.amu.Lock()
	defer t.amu.Unlock()
	n := 0
	for _, w := range t.pending[root] {
		if w.Peer == p {
			n++
		}
	}
	return n
}

// putOffAtDecode is the number of writes of root's group the type had put off when its level 2 ran,
// and whether it ran.
func (t *testReleasingType) putOffAtDecode(root string) (int, bool) {
	t.amu.Lock()
	defer t.amu.Unlock()
	n, ok := t.atDecode[root]
	return n, ok
}

// indexRec records, at a node, the indices of each group's chunks it receives, by sender. It takes
// the tracer's other methods from chunkRec, whose RecvRPC it replaces.
type indexRec struct {
	chunkRec
	imu  sync.Mutex
	from map[string]map[peer.ID]map[uint32]bool
}

func (r *indexRec) indices(root string, p peer.ID) map[uint32]bool {
	r.imu.Lock()
	defer r.imu.Unlock()
	out := map[uint32]bool{}
	for i := range r.from[root][p] {
		out[i] = true
	}
	return out
}

func (r *indexRec) RecvRPC(rpc *RPC) {
	r.imu.Lock()
	defer r.imu.Unlock()
	for _, m := range rpc.GetPublish() {
		if m.GetTopic() != typesAggregateTopic || len(m.GetData()) <= haveRootLen {
			continue
		}
		root := string(m.GetData()[:haveRootLen])
		if r.from == nil {
			r.from = map[string]map[peer.ID]map[uint32]bool{}
		}
		if r.from[root] == nil {
			r.from[root] = map[peer.ID]map[uint32]bool{}
		}
		if r.from[root][rpc.from] == nil {
			r.from[root][rpc.from] = map[uint32]bool{}
		}
		r.from[root][rpc.from][uint32(m.GetData()[haveRootLen])] = true
	}
}

// TestSeacastNodeAttachRelease (the binding's part): the writes a type put off of a held group
// are made once the type lets the group go in its level 2, and never when the group fails. A
// publishes a group of 4 chunks (K = 2) to B, which holds the group from its first valid chunk and
// is C's only link. B's level 2 waits until the test lets it run. Meanwhile B puts off its writes of
// the group's chunks to C, and C receives none from B. When B's level 2 passes, C receives from B
// every chunk B put off to it; when it fails, C receives no chunk of the group from B.
func TestSeacastNodeAttachRelease(t *testing.T) {
	for _, pass := range []bool{true, false} {
		t.Run(map[bool]string{true: "passed", false: "failed"}[pass], func(t *testing.T) {
			synctestTest(t, func(t *testing.T) {
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				hosts := getDefaultHosts(t, 3)
				Ps := []*testObjectType{newTestPayloadType(), newTestPayloadType(), newTestPayloadType()}
				As := []*testReleasingType{newTestReleasingType(true), newTestReleasingType(pass), newTestReleasingType(true)}
				As[1].gate = make(chan struct{})
				rec := &indexRec{}
				psubs := getGossipsubsOptFn(ctx, hosts, func(i int, _ host.Host) []Option {
					// Unsigned, as Prysm runs: a chunk's form with the claim is not the data a
					// signature would cover.
					opts := []Option{
						WithGossipSubParams(DefaultGossipSubParams()),
						WithMessageSignaturePolicy(StrictNoSign), WithNoAuthor(),
						WithMessageIdFn(seacastTestID),
						WithHaveBitmaps(seacastTestIndex),
						WithPhaseForwarding(func(string) bool { return false }, 2),
						WithSeacast([]ObjectType{Ps[i], As[i]}, nil),
					}
					if i == 2 {
						opts = append(opts, WithRawTracer(rec))
					}
					return opts
				})
				root := typesRoot(11)
				var tps []*Topic
				for i, ps := range psubs {
					if i > 0 {
						A, hold := As[i], i == 1
						if err := ps.RegisterTopicValidator(typesAggregateTopic, func(_ context.Context, _ peer.ID, m *Message) bool {
							r := string(m.GetData()[:haveRootLen])
							A.amu.Lock()
							if hold {
								if _, settled := A.atDecode[r]; !settled {
									A.held[r] = true
								}
							}
							A.amu.Unlock()
							A.record(r)
							return true
						}); err != nil {
							t.Fatal(err)
						}
					}
					tp, err := ps.Join(typesAggregateTopic)
					if err != nil {
						t.Fatal(err)
					}
					if _, err := tp.Subscribe(); err != nil {
						t.Fatal(err)
					}
					tps = append(tps, tp)
				}
				connect(t, hosts[0], hosts[1])
				connect(t, hosts[1], hosts[2])
				time.Sleep(2 * time.Second)
				As[0].record(root)
				publishGroup(t, ctx, psubs[0], tps[0], root, 4)
				time.Sleep(time.Second)

				B, idB, idC := As[1], hosts[1].ID(), hosts[2].ID()
				if got := rec.indices(root, idB); len(got) != 0 {
					t.Errorf("C received chunks %v from B while B held the group; want none", got)
				}
				if B.putOffTo(root, idC) == 0 {
					t.Fatalf("B put off no write to C before its level 2; the test shows nothing")
				}
				close(B.gate)
				time.Sleep(2 * time.Second)
				if _, ran := B.putOffAtDecode(root); !ran {
					t.Fatalf("B's level 2 did not run")
				}
				got := rec.indices(root, idB)
				if !pass {
					if len(got) != 0 {
						t.Errorf("C received chunks %v of a failed group from B; want none", got)
					}
					return
				}
				given := B.givenTo(root, idC)
				if len(given) == 0 {
					t.Fatalf("B gave back no write to C; the test shows nothing")
				}
				for _, i := range given {
					if !got[i] {
						t.Errorf("C did not receive chunk %d from B, put off and given back (received %v)", i, got)
					}
				}
			})
		})
	}
}
