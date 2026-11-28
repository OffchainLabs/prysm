package pubsub

import (
	"strings"
	"testing"

	pb "github.com/libp2p/go-libp2p-pubsub/pb"
	"github.com/libp2p/go-libp2p/core/peer"
)

// TestSeacastRoles is the role table's lookups on a hand-built router: a peer with interest ALL,
// one with DERIVED (the type's rule from its node id and custody count), one with DECLARED (no
// standing WANT yet), one the table does not know, and one known but not subscribed.
func TestSeacastRoles(t *testing.T) {
	root := strings.Repeat("r", haveRootLen)
	topic := "seg/col/0"
	T := &testObjectType{name: "col", params: TypeParams{RNode: 2}, topics: []string{topic},
		derived: func(_ string, id NodeID, j Join) ([]uint32, bool) {
			if j.CustodyCount == 0 {
				return nil, false
			}
			if id[0] == 1 {
				return nil, true // every index
			}
			return []uint32{3, 4}, false
		}}
	all, derivedAll, derivedTwo, declared, unknown, unsubscribed := peer.ID("all"), peer.ID("d1"), peer.ID("d2"), peer.ID("decl"), peer.ID("x"), peer.ID("y")
	table := &MapRoleTable{
		Joins: map[peer.ID]map[string]Join{
			all:          {"col": {Interest: InterestAll, Duty: DutyForward}},
			derivedAll:   {"col": {Interest: InterestDerived, CustodyCount: 8, Duty: DutyForward}},
			derivedTwo:   {"col": {Interest: InterestDerived, CustodyCount: 8, Duty: DutyForward}},
			declared:     {"col": {Interest: InterestDeclared, Duty: DutyNone}},
			unsubscribed: {"col": {Interest: InterestAll, Duty: DutyForward}},
		},
		IDs: map[peer.ID]NodeID{derivedAll: {1}, derivedTwo: {2}},
	}
	gs := &GossipSubRouter{}
	gs.p = &PubSub{host: getDefaultHosts(t, 1)[0], idGen: &msgIDGenerator{Default: seacastTestID, topicGens: map[string]MsgIdFunction{}},
		topics: map[string]map[peer.ID]peerTopicState{topic: {all: {}, derivedAll: {}, derivedTwo: {}, declared: {}, unknown: {}}}}
	gs.have = newHaveState(seacastTestIndex)
	gs.seacast = &seacast{types: map[string]ObjectType{topic: T}, ctr: &SeacastCounters{}, roles: table}
	mid := seacastTestID(&pb.Message{Data: append([]byte(root+string(byte(0))), 'x')})
	gs.seacastNoteRoot(topic, mid)

	count := func(b *haveBits) int {
		if b == nil {
			return -1
		}
		return b.Count()
	}
	for _, c := range []struct {
		p    peer.ID
		want int
	}{{all, 32}, {derivedAll, 32}, {derivedTwo, 2}, {declared, 0}, {unknown, -1}, {unsubscribed, -1}} {
		if got := count(gs.seacastInterestOfPeer(c.p, root)); got != c.want {
			t.Errorf("interest of %s: %d indices, want %d", c.p, got, c.want)
		}
	}
}
