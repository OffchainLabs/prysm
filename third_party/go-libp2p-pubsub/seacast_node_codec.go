package pubsub

// The binding of the core's node to this router: the registry of the object types, and the
// codec between the router's RPCs and the node's messages and entries.

import (
	"time"

	core "github.com/cskiraly/seacast-go"
)

// nodeRegistry is the core's Registry over the path's object types. The binding maps the
// payload's groups only (seacastGroupID), so it answers for the payload type, which is the one
// type the path runs; a router with more types keeps them off the node.
type nodeRegistry struct{ gs *GossipSubRouter }

func (r nodeRegistry) Type(t core.TypeID) (core.ObjectType, bool) {
	if t != core.TypePayload {
		return nil, false
	}
	T := r.gs.nodePayloadType()
	if T == nil {
		return nil, false
	}
	if _, ok := T.(Decoder); ok {
		return nodeDecodingType{nodeType{T}}, true
	}
	return nodeType{T}, true
}

// nodePayloadType is the path's one object type, nil without the path or with more than one.
func (gs *GossipSubRouter) nodePayloadType() ObjectType {
	if gs.seacast == nil {
		return nil
	}
	var only ObjectType
	for _, T := range gs.seacast.types {
		if only != nil && T != only {
			return nil
		}
		only = T
	}
	return only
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

// nodeChunkOf is m as the node's chunk: a payload group's chunk by its structured id, the message
// its Ref.
func (gs *GossipSubRouter) nodeChunkOf(m *Message) (core.Chunk, bool) {
	if gs.have == nil {
		return core.Chunk{}, false
	}
	root, index, ok := gs.have.index(gs.p.idGen.ID(m))
	if !ok {
		return core.Chunk{}, false
	}
	g, ok := seacastGroupID(root)
	if !ok {
		return core.Chunk{}, false
	}
	return core.Chunk{Group: g, Index: index, Data: m.GetData(), Ref: m}, true
}
