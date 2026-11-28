package pubsub

import (
	"strings"
	"testing"
	"time"

	core "github.com/cskiraly/seacast-go"
	pb "github.com/libp2p/go-libp2p-pubsub/pb"
	"github.com/libp2p/go-libp2p-pubsub/timecache"
	"github.com/libp2p/go-libp2p/core/peer"
)

// seacastTestID is the test cells' message id: the data's first 33 bytes, root ‖ index.
func seacastTestID(m *pb.Message) string { return string(m.GetData()[:haveRootLen+1]) }

// seacastTestIndex reads the tests' chunk ids (seacastTestID): exactly a root and a one-byte index. Like
// Prysm's parser, which reads its own ids' length only, it reads no other id: an ask by index and a
// holding are not chunk ids.
func seacastTestIndex(mid string) (string, uint32, bool) {
	if len(mid) != haveRootLen+1 {
		return "", 0, false
	}
	return mid[:haveRootLen], uint32(mid[haveRootLen]), true
}

// TestSeacastPendingStore is the store's own contract on a hand-built router: the per-peer bound,
// one copy per id, a reject's dedup without acknowledgement, and the expiry. A reject of a kept id
// (only the node's own publication can reach validation while a copy waits) leaves the copy kept:
// the core keeps a copy by root until its gate opens or its group goes. A rejected id goes
// unacknowledged on its own too: one not kept, whose index the node holds.
func TestSeacastPendingStore(t *testing.T) {
	root := strings.Repeat("g", haveRootLen)
	T := &testObjectType{name: "col", params: TypeParams{RNode: 2}, topics: []string{"seg/col/0"}, gateClosed: true}
	ctr := &SeacastCounters{}
	gs := &GossipSubRouter{}
	gs.p = &PubSub{host: getDefaultHosts(t, 1)[0], idGen: &msgIDGenerator{Default: seacastTestID, topicGens: map[string]MsgIdFunction{}},
		seenMessages: timecache.NewTimeCache(time.Minute)}
	gs.have = newHaveState(seacastTestIndex)
	gs.seacast = &seacast{types: map[string]ObjectType{"seg/col/0": T}, ctr: ctr, limits: SeacastLimits{PendingPerPeer: 2}}
	topic := "seg/col/0"
	msg := func(index byte) *Message {
		return &Message{Message: &pb.Message{Topic: &topic, Data: append([]byte(root+string(index)), 'x')}, ReceivedFrom: peer.ID("p")}
	}
	for _, m := range []*Message{msg(1), msg(1), msg(2), msg(3)} {
		if gs.seacastAdmit(m, false) {
			t.Fatalf("a message of a closed gate admitted")
		}
	}
	if gs.seacast.waits.Len() != 2 || len(gs.seacast.waitMsg) != 2 || ctr.Pending.Load() != 2 || ctr.PendingDup.Load() != 1 || ctr.PendingRefused.Load() != 1 {
		t.Fatalf("pending %d, messages %d (counters pending %d dup %d refused %d), want 2, 2 (2 1 1)", gs.seacast.waits.Len(), len(gs.seacast.waitMsg), ctr.Pending.Load(), ctr.PendingDup.Load(), ctr.PendingRefused.Load())
	}
	mid1 := seacastTestID(msg(1).Message)
	if gs.seacastAckAllowed(mid1) {
		t.Fatalf("a pending id's duplicate acknowledged")
	}
	gs.seacastVerdict(peer.ID("p"), msg(1), ValidationReject)
	if pending := gs.seacast.waits.Has(mid1); !pending || ctr.Rejected.Load() != 1 || gs.seacastAckAllowed(mid1) {
		t.Fatalf("a rejected id: still pending %v, rejected %d, ack allowed %v; want true 1 false", pending, ctr.Rejected.Load(), gs.seacastAckAllowed(mid1))
	}
	mid5 := seacastTestID(msg(5).Message)
	var held core.Bits
	held.Set(5)
	gs.have.mine[seacastGID(root)] = &core.Holding{Bits: held} // index 5 held, so only the reject keeps its id unacknowledged
	if !gs.seacastAckAllowed(mid5) {
		t.Fatalf("a held index's id, neither kept nor rejected, not acknowledged")
	}
	gs.seacastVerdict(peer.ID("p"), msg(5), ValidationReject)
	if pending := gs.seacast.waits.Has(mid5); pending || gs.seacastAckAllowed(mid5) {
		t.Fatalf("a rejected id not kept: pending %v, ack allowed %v; want false false", pending, gs.seacastAckAllowed(mid5))
	}
	delete(gs.have.mine, seacastGID(root))
	gs.seacastExpire([]string{root})
	if gs.seacast.waits.Len() != 0 || len(gs.seacast.waitMsg) != 0 || ctr.Expired.Load() != 2 || gs.seacast.waits.Of(peer.ID("p")) != 0 {
		t.Fatalf("after expiry: pending %d, messages %d, expired %d, per-peer count %d; want 0 0 2 0", gs.seacast.waits.Len(), len(gs.seacast.waitMsg), ctr.Expired.Load(), gs.seacast.waits.Of(peer.ID("p")))
	}
	if ctr.DupUnacked.Load() != 3 {
		t.Fatalf("duplicates not acknowledged %d, want 3", ctr.DupUnacked.Load())
	}
}
