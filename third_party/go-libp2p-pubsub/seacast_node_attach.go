package pubsub

// The write-time hook of an attaching type (pq-silver's Attached layout): each chunk the node writes
// to a peer passes nodeEncode on the peer's send loop (pushes, forwards, answers, our own
// publication), where the type gives the message the chunk goes as to that peer.

import (
	core "github.com/cskiraly/seacast-go"
	pb "github.com/libp2p/go-libp2p-pubsub/pb"
	"github.com/libp2p/go-libp2p/core/peer"
)

// SeacastAttaching is an ObjectType whose chunks the node writes to each peer in the form the type
// chooses at the write: the aggregates', whose message carries the group's claim to a peer not yet
// told of the group and an empty attachment otherwise, and whose held group's writes wait. The node
// stores one message per chunk; every form the type gives of a chunk has the chunk's id. The
// methods run on the peers' send loops and the router's goroutine at once.
type SeacastAttaching interface {
	// SeacastWrite is chunk index of root's group, stored as m, as written to p now: the message to
	// write, or nil to put the write off (a held group's chunk, which the type keeps and gives back
	// when it lets the group go). A send loop.
	SeacastWrite(root string, index uint32, m *Message, p peer.ID) *pb.Message
	// SeacastOfferable says whether an offer of root's group may go out now: false while the type
	// holds the group. A send loop.
	SeacastOfferable(root string) bool
	// SeacastTold is the node's word that p has root's group: p sent us a chunk of it (any copy,
	// before validation) or a holding of it. Router goroutine.
	SeacastTold(root string, p peer.ID)
}

// SeacastAdmitting is an attaching type that admits each received copy of a chunk before the seen
// check. A copy it refuses never enters the router: its id stays unseen, so a later copy it takes is
// no duplicate. The aggregates' type refuses a chunk of a group it has no record of when the copy
// carries no claim.
type SeacastAdmitting interface {
	// SeacastAdmit says whether the received copy m of a chunk of root's group enters. Router
	// goroutine.
	SeacastAdmit(root string, m *Message) bool
}

// SeacastPutOff is a write an attaching type put off: chunk Index of Root's group to Peer.
type SeacastPutOff struct {
	Root  string
	Index uint32
	Peer  peer.ID
}

// SeacastReleasing is an attaching type that gives back the writes it put off once it lets their
// group go. A type lets a group go in a level 2 (Decoder), its own group's or another's of the same
// rank, so the node asks after each decode's result.
type SeacastReleasing interface {
	// SeacastReleased is the writes put off of the groups the type let go since the last call, each
	// once. Router goroutine.
	SeacastReleased() []SeacastPutOff
}

// nodeAttaching is g's type where it attaches (SeacastAttaching), with g's root.
func (gs *GossipSubRouter) nodeAttaching(g core.GroupID) (SeacastAttaching, string) {
	A, ok := gs.nodeObjectType(g.Type()).(SeacastAttaching)
	if !ok {
		return nil, ""
	}
	root, ok := seacastRootOf(g)
	if !ok {
		return nil, ""
	}
	return A, root
}

// nodeAdmits is g's type's word on the received copy m of a chunk of g, where the type admits
// copies (SeacastAdmitting); true where it does not.
func (gs *GossipSubRouter) nodeAdmits(g core.GroupID, m *Message) bool {
	A, ok := gs.nodeObjectType(g.Type()).(SeacastAdmitting)
	if !ok {
		return true
	}
	root, ok := seacastRootOf(g)
	return !ok || A.SeacastAdmit(root, m)
}

// nodeTold tells g's type, where it attaches, that p has the group.
func (gs *GossipSubRouter) nodeTold(g core.GroupID, p peer.ID) {
	if A, root := gs.nodeAttaching(g); A != nil {
		A.SeacastTold(root, p)
	}
}

// release makes the writes the path's types gave back (SeacastReleasing): each enters its peer's
// queue as the chunk the store holds now, and passes the write-time hook again. A write whose chunk
// left the store, or whose peer's link is gone, is dropped. Router goroutine.
func (b *nodeBinding) release() {
	for _, t := range b.gs.nodeTypeIDs() {
		R, ok := b.gs.nodeObjectType(t).(SeacastReleasing)
		if !ok {
			continue
		}
		for _, w := range R.SeacastReleased() {
			g, ok := seacastGroupIDOf(t, w.Root)
			if !ok {
				continue
			}
			c, held := b.Get(g, w.Index)
			l, up := b.links[w.Peer]
			if !held || !up {
				continue
			}
			b.w.Enqueue(l.End(), core.Entry{Lane: core.LaneNormal, Items: []core.EntryItem{{Msg: c}}})
		}
	}
}
