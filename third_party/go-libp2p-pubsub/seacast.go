package pubsub

// SEACAST (seacast.md) in the fork: one
// option, one path beside the phase path, in the form of the v0.5 rules (specv05.go): a struct of
// what the application supplies, counters, and hooks guarded by gs.seacast. The path runs on the
// topics the registered object types own; every other topic runs as today, and
// nothing changes with the option absent. A topic owned by a type and matched by the phase path's
// matcher is refused at installation (the matcher is a predicate, so the registered topics are
// what can be checked), and a Join of such a topic is refused and counted.
//
// This first step carries the column proxy's cells on the path with the phase path's machinery
// (trimDegree, the offers, the HAVE bitmaps) under the type's parameters: R_NODE is the type's
// push budget. The parts that replace that machinery
// (the accepted-chunk path, the encodings, admission by WANT, the standing WANT, completion) come
// each behind its own default.

import (
	"fmt"
	"reflect"
	"sync/atomic"

	core "github.com/cskiraly/seacast-go"

	pb "github.com/libp2p/go-libp2p-pubsub/pb"
	"github.com/libp2p/go-libp2p/core/peer"
)

// TypeParams is an object type's parameters (seacast.md §6.3): the core's.
type TypeParams = core.TypeParams

// ChunkSlotter is an ObjectType that reads, from a chunk's id, the slot its copy names (seacast-lite.md §4.2's
// f.slot; spec f6c19db), for drop_stale_waits: what waits for a root the application cannot place yet
// (SlotOf unknown) goes when that slot leaves the live window. Optional. Nothing reads it under the
// node.
type ChunkSlotter interface {
	ChunkSlot(mid string) (slot uint64, ok bool)
}

// ObjectType is what the application supplies per object type: its name, its parameters, and the
// topics it owns on v0.3's wire (the binding's rendezvous, seacast.md §7). The lookups the
// later parts need (IndexCount, Verify, Decode, Project, Cross, the store) are added with them.
type ObjectType interface {
	Name() string
	Params() TypeParams
	Topics() []string
	// HeaderKnown says whether the group's header is validated (the gate, §4.2): a chunk of a
	// group whose header is not yet validated waits in the pending store (seacast_accept.go). Once
	// true it stays true while the group lives (seacast-lite.md's authenticable: an installed
	// block); the path asks for nothing of a group before, and a gate that closed again would not
	// stop an ask the retry had already scheduled.
	HeaderKnown(root string) bool
	// IndexCount is the group's number of indices (the claim_all flag counts against it).
	IndexCount(root string) int
	// Store is the type's cell store (seacast_store.go): filled at ACCEPT and with the node's own
	// chunks, asked when the message cache has let a chunk go; nil for a type that keeps none.
	Store() CellStore
	// DerivedInterest is the type's rule for a DERIVED interest (§1.2): what a node with this id
	// and the Join's custody count is to receive of the group, as indices or as every index.
	DerivedInterest(root string, id NodeID, j Join) (indices []uint32, all bool)
	// SlotOf is the slot of the group's key (v0.3 §1, §8.1): the slot of the block whose bid
	// commits the group, fixed by its name. ok is false for a root the application cannot place
	// yet; the live window (seacast_window.go) then leaves the group alone.
	SlotOf(root string) (slot uint64, ok bool)
	// TopicOf is the topic the group root's chunks travel on, from the root alone (the binding's
	// rendezvous, §7): the path learns a root's type from the first chunk it sees of the group,
	// and a WANT may name a root before any chunk reached the node (a sampler's at block
	// arrival, a routed request at a forwarder, §4.10), so the type answers for it. ok is false
	// for a root the type does not place.
	TopicOf(root string) (topic string, ok bool)
	// Threshold is K, the chunks of a group from which the whole follows (§1.1's table): a
	// column's IndexCount, since nothing is coded across a column's cells, a row's 64. The
	// window's projection reads it (§4.9): a type with K = N projects nothing.
	Threshold(root string) int
	// Cross is the chunk's other (group, index) pair, from the ids alone (§1.1's cross, R4; the
	// fork acts on none), with
	// the message id of the chunk's wire form on that axis: the cell at index r of column c is
	// index c of row r. ok is false for a type whose chunks belong to one group (the payload), or
	// while the other axis is not placed. The draft's cross returns a list; the two-axis types
	// here have one other pair each, a stated specialization.
	Cross(root string, index uint32) (other GroupIndex, mid string, ok bool)
	// Family is the relation key of the group (§1.3): a column's index, a row's subnet.
	Family(root string) string
}

// GroupIndex names one (group, index) pair (§1.1's project and cross): the core's.
type GroupIndex = core.GroupIndex

// SeacastCounters counts what the path did, for the harness's lines and its positive controls. Under
// the node, the node's own counters feed many of them (nodeCounterFields and Event,
// seacast_node_host.go); a counter nothing feeds any more is kept, and its doc says so.
type SeacastCounters struct {
	// Forwarded is the messages dispatched on the path's topics; Pushed and Offered the peers
	// pushed and offered per message, summed; Refused the Joins refused for an overlap.
	Forwarded, Pushed, Offered, Refused atomic.Int64
	// The wire (seacast_wire.go): v4 holdings absorbed and v4 WANTs received; entries ignored
	// as codec-malformed or as unknown pseudo ids; v4 entries refused for a root of the phase path.
	HoldingsV4, WantsV4, Malformed, OffPath atomic.Int64
	// The accepted-chunk path (seacast_accept.go, and the node's admission): arrivals from a peer on
	// the path's topics, and apart the node's own publications passing Preprocess (Own: stored and
	// seen without reception, §4.7); accepted (the fill), rejected, ignored; copies the node kept at
	// a closed gate, duplicates of a kept id, copies refused at the per-peer bound, released at the
	// gate's opening, kept copies dropped.
	Arrived, Own, Accepted, Rejected, Ignored              atomic.Int64
	Pending, PendingDup, PendingRefused, Released, Expired atomic.Int64
	UnknownRefused                                         atomic.Int64 // copies of a group beyond the sender's MAX_PENDING_GROUPS: neither kept nor tied (not counted under the node)
	SeenAtGate                                             atomic.Int64 // copies of a seen id meeting a closed gate: duplicates, not kept (not counted under the node)
	StaleWaits                                             atomic.Int64 // kept copies and ties dropped as their copy's slot left the live window (not counted under the node)
	DroppedBeyond                                          atomic.Int64 // ids beyond a group's count dropped once it is known (drop_beyond) (not counted under the node)
	OriginAcked                                            atomic.Int64 // own chunks acknowledged at the source (origin_acked): a peer's HAVE, or the first copy's window timeout
	ProbesNoVerdict                                        atomic.Int64 // probes given no verdict: refused by a full queue, or not written by the reconsider (§4.6)
	ProbesRefused                                          atomic.Int64 // probes a full queue refused at the decision
	ProbesKept                                             atomic.Int64 // as a claimant still decoding, marked asks kept until the cell is stored (probe_waiting)
	// ExpiredDropped counts chunks of an expired group refused at admission: a copy arriving after
	// the expiry, or one that was in validation when its group expired (dropped at the admission
	// that follows validation, as v0.5's D′ drops them).
	ExpiredDropped atomic.Int64
	// HoldingsSent counts the fills whose holding was attempted (the send to the scope and the
	// sender's acknowledgement are not counted apart) (not counted under the node).
	HoldingsSent atomic.Int64
	// DupUnacked counts the later copies of a pending, rejected or unaccepted id refused an
	// acknowledgement; DupAcked the later copies of an accepted id acknowledged, counted at the send
	// ([c14], draft §4.2).
	DupUnacked, DupAcked atomic.Int64
	// The store (seacast_store.go): chunks filed in the types' stores; asks answered from them.
	Stored, ServedFromStore atomic.Int64
	// Admission by WANT (seacast_want.go): WANTs the path sent; chunks admitted on an unsubscribed
	// topic because their (group, index) was asked of the sender.
	WantsSent, AdmittedByWant atomic.Int64
	// The reporting path: the bytes of the RPCs dispatched on the path's topics (the
	// write, apart from the arrival and the acceptance), and the standing v4 WANTs received apart
	// from the plain indexed ones counted in WantsV4.
	WriteBytes, WantsStanding atomic.Int64
	// The live window (the node's, seacast_window.go): chunks of a later slot ignored; groups
	// expired because their slot left the window.
	Future, WindowExpired atomic.Int64
	// TombstonesDropped counts the tombstones dropped once the window passed their slot (not counted
	// under the node).
	TombstonesDropped atomic.Int64
	// SlotRegress counts the advances to a lower slot ignored.
	SlotRegress atomic.Int64
	// RootsReplaced counts the roots placed again on their type's topic at an accepted chunk (not
	// counted under the node).
	RootsReplaced atomic.Int64
	// Tied counts the senders tied for an index by a copy that waits.
	Tied atomic.Int64
	// TiedPassedOver counts the offers passed over for a tied sender; TiesToOffers the ties turned
	// into offers at the gate's opening (not counted under the node).
	TiedPassedOver, TiesToOffers atomic.Int64
	// No second ask of a peer at once: offers passed over because an ask of the chunk to the
	// offering peer is outstanding; retries deferred because every announcer was.
	AskOutstanding, RetryDeferred atomic.Int64
	// An ask goes with its announcer's offers (drop_offer): promises closed with the offer that drew
	// them; queued asks dropped at the writer with it.
	F13Closed, F13AskDropped atomic.Int64
	// The IHAVE limits as written (seacast_ihave.go): asks held back to the next heartbeat because
	// a limit was reached; held-back asks retried at the heartbeat.
	HeldBack, HeldBackRetried atomic.Int64
	// The standing table and the serving limit (§4.5): asks refused at the
	// limit; standing requests kept for a chunk not held; served when the chunk arrived or was
	// published; refused by a full queue (owed under v0.5); skipped at the limit when the chunk
	// came; dropped with their group's expiry (not counted under the node).
	ServeLimited, StandingKept, StandingServed, StandingRefused, StandingLimited, StandingExpired atomic.Int64
	// AskOutside counts asks outside may_be_asked (§4.5, P7; seacast_route.go): refused at the
	// sender on the path's own asks, counted on the ordinary ones.
	AskOutside atomic.Int64
	// GossipJobs counts the typed gossip's per-peer heartbeat jobs (§4.8), counted by the node.
	GossipJobs atomic.Int64
	// GossipIdsOffered counts the ids offered in the typed gossip's jobs (not counted under the
	// node).
	GossipIdsOffered atomic.Int64
	// The node's group events (Event): groups completed, later duties armed and cancelled (the group
	// whole by then), late decodes, decodes started.
	GroupsCompleted, DutiesArmed, DutiesCancelled, LateDecodes, DecodesStarted atomic.Int64
	// PromisesClosed counts the promises closed at a completion (not counted under the node).
	PromisesClosed atomic.Int64
	// StopPullDeclined counts the asks declined by stop_pull.
	StopPullDeclined atomic.Int64
	// The claims and the probe: claims noted, probes asked.
	ClaimsNoted, ProbesAsked atomic.Int64
	// ProbesAnswered counts the probes answered; ProbesBroken the probes broken (not counted under
	// the node).
	ProbesAnswered, ProbesBroken atomic.Int64
	// ProbesNone counts the probes none possible (no claimant with allowance left).
	ProbesNone atomic.Int64
	// Probes whose claimant's connection closed while their promise ran: cancelled, not charged
	// (not counted under the node).
	ProbesCancelled atomic.Int64
	// Penalties counts the probes the claimant failed; ClaimsVerified the verified claims ending a
	// duty.
	Penalties, ClaimsVerified atomic.Int64
	// The probe's verdict on the claimant (seacast.md §4.6, R5): only its own copy passes it.
	// ProbesOwnCopy counts the claimant's copies that passed a probe (first or a duplicate) (not
	// counted under the node).
	ProbesOwnCopy atomic.Int64
	// VerdictsPassed counts the verdicts taken at reconsider that passed (those that failed are
	// Penalties); ProbesServed our answers, as a claimant, to a peer's marked probe, counted when
	// decided.
	VerdictsPassed, ProbesServed atomic.Int64
	// decode_group and push_rebuilt (the node's): decodes done, failed and stale, cells rebuilt,
	// repair pushes.
	DecodesDone, DecodesFailed, DecodesStale, CellsRebuilt, RepairPushes atomic.Int64
	// RepairOffers counts push_rebuilt's offers (not counted under the node).
	RepairOffers atomic.Int64
	// RepairGroups counts the groups push_rebuilt reached.
	RepairGroups atomic.Int64
	// RepairNoType counts the groups whose type no lookup placed (not counted under the node).
	RepairNoType atomic.Int64
	// push_rebuilt's other filters: candidates with no interest in the group, candidates not short
	// of K.
	RepairNoInterest, RepairNotShort atomic.Int64
	// The faults (seacast_fault.go): a hoarder's refused and served asks for rebuilt chunks (not
	// counted under the node).
	HoardRefused, HoardServed atomic.Int64
	// The queued control entries of the v4 forms (holdings, WANTs) a group's expiry discarded from
	// the peers' queues (v0.5's D′; the review of part 4's build, finding 2) (not counted under the
	// node).
	ExpiredV4Discards atomic.Int64
	// The group's asks still queued at its completion, dropped from the writers' queues (stop_pull at
	// the writers; the review of part 4's gate, finding 1) (not counted under the node).
	StopPullDiscards atomic.Int64
	// Offers and gossip that named a group past its lifetime or dropped INVALID, left out at the
	// encoding (the review of part 4's gate, finding 5).
	ExpiredOffersSkipped atomic.Int64
	// join_push (seacast.md §4.1, part 6; WithSeacastJoinPush): the peers that entered the mesh of
	// an EAGER type's topic, by the entry (a GRAFT accepted, our own GRAFT at the heartbeat or at a
	// Join), and the groups offered them. The entries that added nothing (the peer already in the
	// mesh) run nothing and are not counted.
	JoinPushAccepted, JoinPushOwn, JoinPushGroups atomic.Int64
	// JoinPushIDs counts the ids join_push offered (not counted under the node).
	JoinPushIDs atomic.Int64
	// The source's offers to a peer it pushes the same chunk (v0.7's single offer, §4.7 publish):
	// want 0, counted at the dispatch whether or not join_push is on.
	SourceOfferOverlap atomic.Int64
	// The ordering checks, each counted at the act's site against the node's own
	// state at that instant; every one is want 0 on an honest node. (i) a cell filed, sent or
	// acknowledged before its group's header validated; (ii) a holding for a group the node holds
	// nothing of, and a claim_all with fewer than K held and no successful decode; (iii) a rebuilt
	// cell sent whose decode had not succeeded from K held; (iv) a probe asked of a peer whose claim
	// for the group was not noted first. The rebuilders' per-event conditions: a decode started short
	// of K, a decode started on a group already whole, a rebuilt cell sent after its group expired.
	// A faulty node's own acts (seacast_fault.go) count in the OrdF twins, never in the honest ones
	// (not counted under the node).
	OrdBeforeHeader, OrdHoldingUnheld, OrdClaimShort, OrdRebuiltEarly, OrdProbeBeforeClaim      atomic.Int64
	OrdDecodeShort, OrdDecodeWhole, OrdRebuiltExpired                                           atomic.Int64
	OrdFBeforeHeader, OrdFHoldingUnheld, OrdFClaimShort, OrdFRebuiltEarly, OrdFProbeBeforeClaim atomic.Int64
	OrdFDecodeShort, OrdFDecodeWhole, OrdFRebuiltExpired                                        atomic.Int64
}

// Reset stores zero into every counter, atomically each, so an owner may reset them (the harness
// between blocks) while the routers add. Any goroutine.
func (c *SeacastCounters) Reset() {
	v := reflect.ValueOf(c).Elem()
	for i := 0; i < v.NumField(); i++ {
		if f, ok := v.Field(i).Addr().Interface().(*atomic.Int64); ok {
			f.Store(0)
		}
	}
}

// seacast is the router's registry: each owned topic's type.
type seacast struct {
	types map[string]ObjectType
	ctr   *SeacastCounters
	// roots is the type owning each group root the router has seen on an owned topic; offRoots
	// the roots seen on unowned topics (seacast_wire.go: a control resolves to its root's path).
	roots    map[string]ObjectType
	offRoots map[string]bool
	// The accepted-chunk path's state (seacast_accept.go).
	limits SeacastLimits
	// The role table (seacast_roles.go) and each root's topic.
	roles     RoleTable
	rootTopic map[string]string
	// asked is the admission registry (seacast_want.go): root, index, the peers asked.
	asked map[string]map[uint32]map[peer.ID]struct{}
	// slot is the node's current slot, once the application set it (SeacastAdvanceSlot); it only
	// moves forward. The window applies from the first advance.
	slot      uint64
	slotKnown bool
	// askQueued is the asks dispatched and not yet written or dropped (seacast_ask.go), per chunk
	// the peers asked, with when each was dispatched: a write reported later matches only an ask
	// dispatched before that write.
	askQueued map[string]map[peer.ID]uint64
	// heldBack is the ids outside the core's pull whose ask a limit held back to the next heartbeat,
	// with the peers that offered them (seacast_ihave.go): the retry asks one of them where the offer
	// table, bounded per peer, kept no entry. A chunk's are the pull's (chunkPull.held).
	heldBack map[string]map[peer.ID]struct{}
	// joinPush is WithSeacastJoinPush (seacast.go's seacastJoinPush, part 6).
	joinPush bool
	// fault is the toy's fault on this node (seacast_fault.go).
	fault int
}

// WithSeacast installs the path for the types' topics. Two types on one topic, a topic the
// installed phase matcher accepts, and a type naming a type id the binding doesn't map
// (SeacastTyped: the aggregates' alone) are refused.
func WithSeacast(types []ObjectType, ctr *SeacastCounters) Option {
	return func(ps *PubSub) error {
		gs, ok := ps.rt.(*GossipSubRouter)
		if !ok {
			return fmt.Errorf("seacast requires a gossipsub router")
		}
		if len(types) == 0 {
			return fmt.Errorf("seacast needs at least one object type")
		}
		// The path runs on the HAVE machinery (the gate at admission, the holdings, the ledger)
		// and the phase path's budget enforcement, so both must be installed before it: a
		// router without them would let the pending gate silently go unenforced.
		if gs.have == nil {
			return fmt.Errorf("seacast needs WithHaveBitmaps before it")
		}
		if gs.phaseForward == nil {
			return fmt.Errorf("seacast needs WithPhaseForwarding before it")
		}
		if ctr == nil {
			ctr = &SeacastCounters{}
		}
		sc := &seacast{types: map[string]ObjectType{}, ctr: ctr, limits: DefaultSeacastLimits}
		for _, T := range types {
			if T == nil {
				return fmt.Errorf("seacast: a nil object type")
			}
			if t := nodeTypeID(T); !nodeTypeIDKnown(t) {
				return fmt.Errorf("seacast: type %q names type id %d, neither the payload's nor the aggregates'", T.Name(), t)
			}
			for _, topic := range T.Topics() {
				if prev, dup := sc.types[topic]; dup {
					return fmt.Errorf("seacast: topic %q owned by types %q and %q", topic, prev.Name(), T.Name())
				}
				if gs.phaseForward != nil && gs.phaseForward.match(topic) {
					return fmt.Errorf("seacast: topic %q of type %q is also matched by the phase path", topic, T.Name())
				}
				sc.types[topic] = T
			}
		}
		gs.seacast = sc
		// The writers' index over a queued message, for the projection per type,
		// as WithHaveDispatchProjection installs it.
		if gs.have.msgIndex == nil {
			gs.have.msgIndex = func(m *pb.Message) (string, uint32, bool) { return gs.have.index(ps.idGen.RawID(m)) }
		}
		// The gate at admission, ahead of any admission the application set.
		prevAdmit := ps.admitMsg
		ps.admitMsg = func(m *Message, validated bool) bool {
			if !gs.seacastAdmit(m, validated) {
				return false
			}
			return prevAdmit == nil || prevAdmit(m, validated)
		}
		// A chunk on a topic we have not subscribed to enters when its (group, index) was asked of
		// the sender (seacast_want.go).
		ps.admitUnsubscribed = func(m *pb.Message, from peer.ID) bool { return gs.seacastExpects(m, from) }
		ps.onVerdict = func(src peer.ID, msg *Message, result ValidationResult) {
			// Off the path's topics the verdict is nobody's business here: no hop to the router
			// goroutine for them (the types map is fixed at installation, so this read is safe
			// from the validation goroutine).
			if gs.seacastType(msg.GetTopic()) == nil {
				return
			}
			select {
			case ps.eval <- func() { gs.seacastVerdict(src, msg, result) }:
			case <-ps.ctx.Done():
			}
		}
		return nil
	}
}

// seacastType is the type that owns topic, nil for a topic the path does not run.
func (gs *GossipSubRouter) seacastType(topic string) ObjectType {
	if gs.seacast == nil {
		return nil
	}
	return gs.seacast.types[topic]
}

// WithSeacastJoinPush runs seacast.md §4.1's join_push on v0.3's wire (part 6, off by default):
// a peer that enters the mesh of an EAGER type's topic is offered what the node holds of the
// topic's live groups. Requires WithSeacast first.
func WithSeacastJoinPush() Option {
	return func(ps *PubSub) error {
		gs, ok := ps.rt.(*GossipSubRouter)
		if !ok || gs.seacast == nil {
			return fmt.Errorf("join push requires WithSeacast first")
		}
		gs.seacast.joinPush = true
		return nil
	}
}

// seacastJoinPush is join_push(p, T, fam, c) on v0.3's wire, where the relation for a column is its
// topic's mesh (M = 1). p entered the mesh of topic: at a GRAFT the node accepted (own false) or at
// its own GRAFT, which on gossipsub's wires puts it in the relation at once (own true;
// seacast.md §4.1 "On gossipsub's wires"). For each live group placed on the topic, it offers p
// the indices the node stores, received or rebuilt, minus what p holds, was pushed or does not want
// (haveIHaveIDs, the peer's interest): one holding per group, or one offer per id through the
// hose's offers when they are on. Not the decode claim, nothing of an expired or dropped group,
// Router goroutine.
func (gs *GossipSubRouter) seacastJoinPush(p peer.ID, topic string, own bool) {
	sc := gs.seacast
	if sc == nil || !sc.joinPush || gs.have == nil {
		return
	}
	if sc.types[topic] == nil {
		return
	}
	if own {
		sc.ctr.JoinPushOwn.Add(1)
	} else {
		sc.ctr.JoinPushAccepted.Add(1)
	}
	if gs.node != nil {
		gs.node.joinPush(p, topic, own) // the node's join_push
	}
}

// seacastJoinPushGrafted runs join_push for the heartbeat's own GRAFTs (tograft, by peer), once
// sendGraftPrune has queued them: each offer enters the peer's queue after the GRAFT that put the
// peer in the relation, so it never takes the queue's last place ahead of it. A peer no longer in
// the topic's mesh is skipped. Router goroutine.
func (gs *GossipSubRouter) seacastJoinPushGrafted(tograft map[peer.ID][]string) {
	if gs.seacast == nil || !gs.seacast.joinPush {
		return
	}
	for p, topics := range tograft {
		for _, topic := range topics {
			if _, in := gs.mesh[topic][p]; in {
				gs.seacastJoinPush(p, topic, true) // our own GRAFT, at the heartbeat
			}
		}
	}
}

// seacastSourceOverlap is how many of the source's offers of a chunk go to a peer it pushes the same
// chunk: v0.7's single offer wants none (§4.7 publish).
func seacastSourceOverlap(announce []peer.ID, tosend map[peer.ID]struct{}) int {
	n := 0
	for _, p := range announce {
		if _, pushed := tosend[p]; pushed {
			n++
		}
	}
	return n
}

// seacastDegree is the push budget the path gives a message on topic: the type's R_NODE; ok is
// false off the path.
func (gs *GossipSubRouter) seacastDegree(topic string) (degree int, ok bool) {
	T := gs.seacastType(topic)
	if T == nil {
		return 0, false
	}
	return T.Params().RNode, true
}

// seacastPushBudget is the push budget the path gives a message on topic that this node sends:
// for our own chunk (own: published here and not rebuilt, ownPublication) the type's RSource when
// set, else its R_NODE (seacastDegree); ok is false off the path. A chunk we rebuilt and publish is
// not our own: it gets R_NODE.
func (gs *GossipSubRouter) seacastPushBudget(topic string, own bool) (budget int, ok bool) {
	T := gs.seacastType(topic)
	if T == nil {
		return 0, false
	}
	p := T.Params()
	if own && p.RSource != 0 {
		return p.RSource, true
	}
	return p.RNode, true
}

// seacastJoinRefused says whether a Join of topic is refused: the topic is owned by a type and
// matched by the phase path too (a matcher installed after the types). Counted.
func (gs *GossipSubRouter) seacastJoinRefused(topic string) bool {
	if gs.seacast == nil || gs.phaseForward == nil {
		return false
	}
	if _, owned := gs.seacast.types[topic]; owned && gs.phaseForward.match(topic) {
		gs.seacast.ctr.Refused.Add(1)
		return true
	}
	return false
}

// seacastNoteDispatch counts a message dispatched on the path: the peers pushed and offered.
func (gs *GossipSubRouter) seacastNoteDispatch(pushed, offered int) {
	if gs.seacast == nil {
		return
	}
	gs.seacast.ctr.Forwarded.Add(1)
	gs.seacast.ctr.Pushed.Add(int64(pushed))
	gs.seacast.ctr.Offered.Add(int64(offered))
}
