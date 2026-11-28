package pubsub

import (
	core "github.com/cskiraly/seacast-go"
)

// seacastGID is the core's key for root: the payload group's GroupID (seacast_wire.go), or, for
// a root of another length, which the path never names, the root itself as an opaque key.
func seacastGID(root string) core.GroupID {
	if g, ok := seacastGroupID(root); ok {
		return g
	}
	return core.GroupID(root)
}

// seacastGIDRoot is the root a core key names, seacastGID's inverse.
func seacastGIDRoot(g core.GroupID) string {
	if root, ok := seacastRootOf(g); ok {
		return root
	}
	return string(g)
}

// seacastAskRoot is the group an ask's id names, in any of its forms (a v4 WANT, a chunk id, a v1
// WANT); "" for none. Router goroutine.
func (gs *GossipSubRouter) seacastAskRoot(mid string) string {
	if r, _, _, _, ok, malformed := decodeWantV2(mid); ok && !malformed {
		return r
	}
	if gs.have != nil {
		if r, _, ok := gs.have.index(mid); ok && len(r) == haveRootLen {
			return r
		}
	}
	if r, _, ok := decodeWant(mid); ok {
		return r
	}
	return ""
}

// seacastUnauthenticable says whether mid is a chunk of a registered group whose gate is closed: no
// installed block's bid commits it yet (seacast-lite.md §4.4's authenticable, §3, "the block first").
// Its offer is recorded and not asked.
// With the chunk pull off there is no ledger, and the offer is asked as before.
// Router goroutine.
func (gs *GossipSubRouter) seacastUnauthenticable(mid string) bool {
	if gs.seacast == nil || !gs.pullOn() {
		return false
	}
	root, _, ok := gs.seacastAskCell(mid)
	if !ok {
		return false
	}
	T := gs.seacastRootOwner(root)
	if T == nil || T.HeaderKnown(root) {
		return false
	}
	return true
}
