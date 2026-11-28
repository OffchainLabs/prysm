package pubsub

// The live window (seacast.md §4.2 and v0.3 §8.1). A group is a
// descriptor committed at a slot, named by its key, so its slot is fixed; a node's current slot
// only moves forward (SeacastAdvanceSlot), and a group's slot is live from its start until it is
// LiveWindow slots behind the current one. A chunk, offer or ask of a group whose slot has left the
// window is ignored before level 1, as is a chunk of a later slot (a block from a future slot). A
// group's active lifetime ends when its slot leaves the window if it has not ended before. Nodes need
// not agree on the window or the slot. The application supplies the slots: the type's SlotOf for a
// root it can place, and the node's current slot.

// seacastRootState is root's place in the node's window: expired (its slot has left the window) or
// future (its slot is ahead of the current one). A root the path does not own, or whose slot the
// application cannot place, or before the first advance, is neither.
func (gs *GossipSubRouter) seacastRootState(root string) (expired, future bool) {
	sc := gs.seacast
	if sc == nil {
		return false, false
	}
	if !sc.slotKnown {
		return false, false
	}
	s, ok := gs.seacastSlotOf(root)
	if !ok {
		return false, false
	}
	if s > sc.slot {
		return false, true
	}
	return s+sc.limits.LiveWindow <= sc.slot, false
}

// seacastRootExpired is seacastRootState's first answer, for the callers that drop both ways.
func (gs *GossipSubRouter) seacastRootExpired(root string) bool {
	e, _ := gs.seacastRootState(root)
	return e
}

// seacastSlotOf asks the root's owning type for its slot.
func (gs *GossipSubRouter) seacastSlotOf(root string) (uint64, bool) {
	T := gs.seacastRootType(root)
	if T == nil {
		return 0, false
	}
	return T.SlotOf(root)
}

// seacastAdvanceSlot moves the node's current slot forward (the node's AdvanceSlot: the tombstones
// the window has passed go, and the groups whose slot has left it expire), and records it for
// SeacastSlot when the node moved; a lower slot is ignored and counted (the window only moves
// forward). Router goroutine.
func (gs *GossipSubRouter) seacastAdvanceSlot(slot uint64) {
	sc := gs.seacast
	if sc == nil || gs.node == nil {
		return
	}
	if gs.node.advance(slot) {
		sc.slot, sc.slotKnown = slot, true // SeacastSlot's reading
	}
}

// SeacastAdvanceSlot tells the path the node's current slot (the harness: the block's number as
// block m starts on every router). Any goroutine.
func (p *PubSub) SeacastAdvanceSlot(slot uint64) {
	gs, ok := p.rt.(*GossipSubRouter)
	if !ok || gs.seacast == nil {
		return
	}
	select {
	case p.eval <- func() { gs.seacastAdvanceSlot(slot) }:
	case <-p.ctx.Done():
	}
}

// SeacastAdvanceSlotWith tells the path the node's current slot, as SeacastAdvanceSlot does, then
// runs then(slot) on the router's goroutine in the same router event, and returns once both are done
// or the router stopped. An object type's own advance goes in then: the router's expiry at this slot
// reads the type's records before the type moves, so it never misses one the type then drops, and
// every later router event sees both moved. What the type does on other goroutines between the two
// still sees the type's earlier slot. then must not wait on the router. Once the router has taken the
// event, then runs even if the router's context ends meanwhile, and the call may return before then
// does; without a path, then runs at once, on the caller's goroutine. Any goroutine.
func (p *PubSub) SeacastAdvanceSlotWith(slot uint64, then func(slot uint64)) {
	gs, ok := p.rt.(*GossipSubRouter)
	if !ok || gs.seacast == nil {
		then(slot)
		return
	}
	done := make(chan struct{})
	select {
	case p.eval <- func() {
		defer close(done)
		gs.seacastAdvanceSlot(slot)
		then(slot)
	}:
	case <-p.ctx.Done():
		return
	}
	select {
	case <-done:
	case <-p.ctx.Done():
	}
}

// SeacastSlot is the node's current slot and whether one was set, for the harness's lines and the
// fixtures. Any goroutine.
func (p *PubSub) SeacastSlot() (uint64, bool) {
	var slot uint64
	var known bool
	p.seacastRead(func(gs *GossipSubRouter) { slot, known = gs.seacast.slot, gs.seacast.slotKnown })
	return slot, known
}

// seacastRead runs f on the router goroutine with the path installed, and waits for it.
func (p *PubSub) seacastRead(f func(gs *GossipSubRouter)) {
	gs, ok := p.rt.(*GossipSubRouter)
	if !ok || gs.seacast == nil {
		return
	}
	done := make(chan struct{})
	select {
	case p.eval <- func() { f(gs); close(done) }:
	case <-p.ctx.Done():
		return
	}
	select {
	case <-done:
	case <-p.ctx.Done():
	}
}
