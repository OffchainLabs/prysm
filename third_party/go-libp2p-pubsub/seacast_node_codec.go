package pubsub

// The binding of the core's node to this router: the registry of the object types, and the
// codec between the router's RPCs and the node's messages and entries.

import (
	"slices"
	"time"

	core "github.com/cskiraly/seacast-go"
)

// TypeID is the core's id of an object type, as the node names a group's type.
type TypeID = core.TypeID

// SeacastTypeAggregate is the node's type id of the aggregates' groups. It is the binding's own:
// on gossipsub's wires the topic names a group's type and no type id travels; seacast-go names
// Payload 0, Column 1 and Row 2 and treats 1 and 2 as cell types; pq-silver numbers its kinds
// inside its node alone; and the spec's registry gives aggregates none. 3 is the next free value.
const SeacastTypeAggregate = TypeID(3)

// SeacastTyped is an ObjectType whose groups the node names by a type id of their own, the
// aggregates' (SeacastTypeAggregate); a type without it is the payload's. Such a type's TopicOf
// answers only for the roots it recorded (its first valid chunk of a group, or its own group
// before it publishes it), so that a root it places is its own, and a root it never recorded
// stays the payload's (seacastTopicOfPlaces).
type SeacastTyped interface {
	SeacastTypeID() TypeID
}

// nodeTypeID is the node's type id of T's groups: the one T names, the payload's otherwise.
func nodeTypeID(T ObjectType) core.TypeID {
	if x, ok := T.(SeacastTyped); ok {
		return x.SeacastTypeID()
	}
	return core.TypePayload
}

// nodeTypeIDKnown says whether the binding names groups of type t: the payload's and the
// aggregates'.
func nodeTypeIDKnown(t core.TypeID) bool {
	return t == core.TypePayload || t == SeacastTypeAggregate
}

// nodeRegistry is the core's Registry over the path's object types, by the node's type id: the
// payload's, and the aggregates' where the router has their type (seacastGroupIDOf maps both).
type nodeRegistry struct{ gs *GossipSubRouter }

func (r nodeRegistry) Type(t core.TypeID) (core.ObjectType, bool) {
	T := r.gs.nodeObjectType(t)
	if T == nil {
		return nil, false
	}
	if _, ok := T.(Decoder); ok {
		return nodeDecodingType{nodeType{T}}, true
	}
	return nodeType{T}, true
}

// nodePayloadType is the path's one type of the payload's id, nil without the path or with more
// than one.
func (gs *GossipSubRouter) nodePayloadType() ObjectType { return gs.nodeObjectType(core.TypePayload) }

// nodeObjectType is the path's one type of id t, nil without the path, with none, or with more
// than one.
func (gs *GossipSubRouter) nodeObjectType(t core.TypeID) ObjectType {
	if gs.seacast == nil {
		return nil
	}
	var only ObjectType
	for _, T := range gs.seacast.types {
		if nodeTypeID(T) != t {
			continue
		}
		if only != nil && T != only {
			return nil
		}
		only = T
	}
	return only
}

// nodeTypeIDs is the ids of the path's types, in order: the payload's first.
func (gs *GossipSubRouter) nodeTypeIDs() []core.TypeID {
	var ids []core.TypeID
	if gs.seacast == nil {
		return nil
	}
	for _, T := range gs.seacast.types {
		if t := nodeTypeID(T); !slices.Contains(ids, t) {
			ids = append(ids, t)
		}
	}
	slices.Sort(ids)
	return ids
}

// nodeGroupOf is the node's GroupID of the group the binding names by root alone (a holding, a
// WANT, the application's word on a root): of the type that owns the root (seacastRootType),
// the payload's where none does.
func (gs *GossipSubRouter) nodeGroupOf(root string) (core.GroupID, bool) {
	t := core.TypePayload
	if T := gs.seacastRootType(root); T != nil {
		t = nodeTypeID(T)
	}
	return seacastGroupIDOf(t, root)
}

// nodeGroupOn is the node's GroupID of root's group met on topic (a chunk, an offer): of the type
// owning the topic, or by the root alone on a topic the path does not own.
func (gs *GossipSubRouter) nodeGroupOn(topic, root string) (core.GroupID, bool) {
	if T := gs.seacastType(topic); T != nil {
		return seacastGroupIDOf(nodeTypeID(T), root)
	}
	return gs.nodeGroupOf(root)
}

// nodeType is one of the path's object types as the core reads it, by the group's root.
type nodeType struct{ T ObjectType }

func (t nodeType) IndexCount(g core.GroupID) int {
	if root, ok := seacastRootOf(g); ok {
		return t.T.IndexCount(root)
	}
	return 0
}

func (t nodeType) Threshold(g core.GroupID) int {
	if root, ok := seacastRootOf(g); ok {
		return t.T.Threshold(root)
	}
	return 0
}

// Verify is level 1's verdict as far as the node reads it: deferred while the group's header
// is unknown (the gate), accepted otherwise. The chunk's own check is the router's validation,
// whose verdict reaches the node through Validated.
func (t nodeType) Verify(c core.Chunk) core.Verdict {
	if !t.Authenticable(c.Group) {
		return core.VerdictDefer
	}
	return core.VerdictAccept
}

func (t nodeType) Authenticable(g core.GroupID) bool {
	root, ok := seacastRootOf(g)
	return ok && t.T.HeaderKnown(root)
}

// SlotOf is the slot of the group's key, where the type can place it.
func (t nodeType) SlotOf(g core.GroupID) (uint64, bool) {
	root, ok := seacastRootOf(g)
	if !ok {
		return 0, false
	}
	return t.T.SlotOf(root)
}

// nodeDecodingType is a type with a level 2 (Decoder) and its policy, the duty's DECODE_AT_K and
// DECODE_LATER from its parameters. A type without one decodes nothing: its claim alone.
type nodeDecodingType struct{ nodeType }

// Decode is the type's level 2 over the indices held, its cells as chunks of g.
func (t nodeDecodingType) Decode(g core.GroupID, held []uint32) func() (map[uint32]core.Chunk, bool) {
	root, ok := seacastRootOf(g)
	if !ok {
		return func() (map[uint32]core.Chunk, bool) { return nil, false }
	}
	work := t.T.(Decoder).Decode(root, held)
	return func() (map[uint32]core.Chunk, bool) {
		cells, ok := work()
		if !ok {
			return nil, false
		}
		out := make(map[uint32]core.Chunk, len(cells))
		for i, m := range cells {
			if m != nil {
				out[i] = core.Chunk{Group: g, Index: i, Data: m.GetData(), Ref: m}
			}
		}
		return out, true
	}
}

func (t nodeDecodingType) DecodeAtK(g core.GroupID) bool {
	root, ok := seacastRootOf(g)
	p := t.T.Params()
	return ok && p.DecodeAtK != nil && p.DecodeAtK(root)
}

func (t nodeDecodingType) DecodeLater(g core.GroupID) (time.Duration, bool) {
	root, ok := seacastRootOf(g)
	p := t.T.Params()
	if !ok || p.DecodeLater == nil {
		return 0, false
	}
	return p.DecodeLater(root)
}

// nodeChunkOf is m as the node's chunk: a group's chunk by its structured id, of the type owning
// m's topic, the message its Ref.
func (gs *GossipSubRouter) nodeChunkOf(m *Message) (core.Chunk, bool) {
	if gs.have == nil {
		return core.Chunk{}, false
	}
	root, index, ok := gs.have.index(gs.p.idGen.ID(m))
	if !ok {
		return core.Chunk{}, false
	}
	g, ok := gs.nodeGroupOn(m.GetTopic(), root)
	if !ok {
		return core.Chunk{}, false
	}
	return core.Chunk{Group: g, Index: index, Data: m.GetData(), Ref: m}, true
}
