package pubsub

// seacastAskCell resolves the cell an ask id names, whatever its form: a v4 WANT first (its group
// named first, as parkScopeOf reads it), then the id parser, then a v1 WANT.
func (gs *GossipSubRouter) seacastAskCell(mid string) (string, uint32, bool) {
	root, index, _, _, ok, malformed := decodeWantV2(mid)
	if ok && !malformed {
		return root, index, true
	}
	if gs.have != nil {
		if root, index, ok = gs.have.index(mid); ok {
			return root, index, true
		}
	}
	return decodeWant(mid)
}
