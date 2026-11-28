package pubsub

import (
	"context"
	"flag"
	"fmt"
	"iter"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	pb "github.com/libp2p/go-libp2p-pubsub/pb"
	"github.com/libp2p/go-libp2p/core/host"
	"github.com/libp2p/go-libp2p/core/peer"
	"google.golang.org/protobuf/proto"
)

// Ordered traces of the send path, kept as data in testdata/seacast-traces: what a node admits,
// refuses, owes and writes, in order, in cases a binding-neutral core must reproduce. A trace
// names messages by their role in it (a, b, …), not by id, where the router's own enumeration
// decides which is which; the test logs the ids each run.

var updateTraces = flag.Bool("update-traces", false, "rewrite testdata/seacast-traces from this run")

// traceRec records one router's sends to one peer, in order: each RPC admitted to the queue, each
// dropped, and each write completed.
type traceRec struct {
	mockRawTracer
	mu   sync.Mutex
	to   peer.ID
	id   func(*pb.Message) string // a message's id; the v05 tests' by default
	recv bool                     // also record what the router receives from the peer
	// detail renders holdings, offers and asks by content: groups as G1, G2, … in order of first
	// sight, indices as given, or by role when roles is set (where the router draws the order).
	detail, roles bool
	events        bool              // also record validation, delivery and mesh events
	topics        bool              // also name each message's wire topic (msg:a@topic)
	sizes         bool              // also give each written RPC's encoded size
	groups        map[string]string // root -> its name in the trace
	role          map[string]string // message id -> its role in the trace
	lines         []string
}

func newTraceRec() *traceRec {
	return &traceRec{role: map[string]string{}, id: func(m *pb.Message) string { return string(m.Data[:v05IDLen]) }}
}

// nameOf is name for a caller that doesn't hold r.mu.
func (r *traceRec) nameOf(m *pb.Message) string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.name(m)
}

// name is m's role, given one at its first sight in the order roles are handed out. Under r.mu.
func (r *traceRec) name(m *pb.Message) string {
	id := r.id(m)
	if n, ok := r.role[id]; ok {
		return n
	}
	n := string(rune('a' + len(r.role)))
	r.role[id] = n
	return n
}

// describe is an RPC's content in a trace line: its messages by role, its asks and offers by
// count, and the other control by kind.
func (r *traceRec) describe(rpc *RPC) string {
	var parts []string
	for _, sub := range rpc.GetSubscriptions() {
		sign := "-"
		if sub.GetSubscribe() {
			sign = "+"
		}
		parts = append(parts, "sub:"+sign+sub.GetTopicid())
	}
	for _, m := range rpc.GetPublish() {
		part := "msg:" + r.name(m)
		if r.topics {
			part += "@" + m.GetTopic()
		}
		parts = append(parts, part)
	}
	if c := rpc.GetControl(); c != nil {
		for _, iw := range c.GetIwant() {
			if r.detail {
				parts = append(parts, "iwant:["+r.ids(iw.GetMessageIDs())+"]")
				continue
			}
			parts = append(parts, fmt.Sprintf("iwant:%d", len(iw.GetMessageIDs())))
		}
		for _, ih := range c.GetIhave() {
			if r.detail {
				parts = append(parts, "ihave:["+r.ids(ih.GetMessageIDs())+"]")
				continue
			}
			parts = append(parts, fmt.Sprintf("ihave:%d", len(ih.GetMessageIDs())))
		}
		if n := len(c.GetGraft()); n > 0 {
			parts = append(parts, fmt.Sprintf("graft:%d", n))
		}
		if n := len(c.GetPrune()); n > 0 {
			parts = append(parts, fmt.Sprintf("prune:%d", n))
		}
		if n := len(c.GetIdontwant()); n > 0 && !r.detail {
			parts = append(parts, fmt.Sprintf("idontwant:%d", n))
		}
		for _, w := range c.GetIdontwant() {
			if r.detail {
				parts = append(parts, "idontwant:["+r.ids(w.GetMessageIDs())+"]")
			}
		}
	}
	if len(parts) == 0 {
		return "empty"
	}
	return strings.Join(parts, " ")
}

// group is root's name in the trace. Under r.mu.
func (r *traceRec) group(root string) string {
	if r.groups == nil {
		r.groups = map[string]string{}
	}
	if g, ok := r.groups[root]; ok {
		return g
	}
	g := fmt.Sprintf("G%d", len(r.groups)+1)
	r.groups[root] = g
	return g
}

// index is a chunk's index in a detailed line: as given, or its role. Under r.mu.
func (r *traceRec) index(root string, i uint32) string {
	if !r.roles {
		return fmt.Sprint(i)
	}
	id := root + string([]byte{byte(i)})
	if n, ok := r.role[id]; ok {
		return n
	}
	n := string(rune('a' + len(r.role)))
	r.role[id] = n
	return n
}

// bitmap is a holding's or offer's group and indices, as G{indices}. Under r.mu.
func (r *traceRec) bitmap(root string, enc []byte) string {
	var b haveBits
	var is []string
	for _, i := range b.Or(enc) {
		is = append(is, r.index(root, i))
	}
	return r.group(root) + "{" + strings.Join(is, " ") + "}"
}

// ids renders ids of a control field by content: a holding or offer bitmap as have:G{indices}, an
// ask by index as want:G/index, a probe as probe:G/index, a chunk id as G/index, anything else as
// given. Under r.mu.
func (r *traceRec) ids(mids []string) string {
	var out []string
	for _, mid := range mids {
		if root, enc, ok := decodeHave(mid); ok {
			out = append(out, "have:"+r.bitmap(root, enc))
			continue
		}
		if root, claimAll, complete, enc, ok, _ := decodeHaveV2(mid); ok {
			flags := ""
			if claimAll {
				flags += " claim-all"
			}
			if complete {
				flags += " complete"
			}
			out = append(out, "have4:"+r.bitmap(root, enc)+flags)
			continue
		}
		if root, i, _, _, ok, _ := decodeWantV2(mid); ok {
			kind := "want"
			if mid == encodeWantV2Probe(root, i) {
				kind = "probe"
			}
			out = append(out, kind+":"+r.group(root)+"/"+r.index(root, i))
			continue
		}
		if root, i, ok := decodeWant(mid); ok {
			out = append(out, "want:"+r.group(root)+"/"+r.index(root, i))
			continue
		}
		if len(mid) == haveRootLen+1 {
			root := mid[:haveRootLen]
			out = append(out, r.group(root)+"/"+r.index(root, uint32(mid[haveRootLen])))
			continue
		}
		out = append(out, fmt.Sprintf("%q", mid))
	}
	return strings.Join(out, " ")
}

func (r *traceRec) event(line string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.events {
		r.lines = append(r.lines, line)
	}
}

func (r *traceRec) msgEvent(kind string, m *Message) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.events {
		r.lines = append(r.lines, kind+" msg:"+r.name(m.Message)+" on "+m.GetTopic())
	}
}

func (r *traceRec) ValidateMessage(m *Message)  { r.msgEvent("validate", m) }
func (r *traceRec) DeliverMessage(m *Message)   { r.msgEvent("deliver", m) }
func (r *traceRec) DuplicateMessage(m *Message) { r.msgEvent("duplicate", m) }
func (r *traceRec) RejectMessage(m *Message, reason string) {
	r.msgEvent("reject ("+reason+")", m)
}
func (r *traceRec) Graft(p peer.ID, topic string) {
	if p == r.to {
		r.event("mesh: graft on " + topic)
	}
}
func (r *traceRec) Prune(p peer.ID, topic string) {
	if p == r.to {
		r.event("mesh: prune on " + topic)
	}
}

func (r *traceRec) add(kind string, rpc *RPC, p peer.ID) {
	if p != r.to {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if kind == "recv" && !r.recv {
		return
	}
	line := kind + " " + r.describe(rpc)
	if r.sizes && kind == "written" {
		line += fmt.Sprintf(" (%d bytes)", proto.Size(&rpc.RPC))
	}
	r.lines = append(r.lines, line)
}

func (r *traceRec) SendRPC(rpc *RPC, p peer.ID) { r.add("admit", rpc, p) }
func (r *traceRec) RecvRPC(rpc *RPC)            { r.add("recv", rpc, rpc.from) }

// set changes the recorder's switches (recv, detail, roles, events, topics) under its lock: the
// router's goroutines read them.
func (r *traceRec) set(f func(r *traceRec)) {
	r.mu.Lock()
	defer r.mu.Unlock()
	f(r)
}
func (r *traceRec) DropRPC(rpc *RPC, p peer.ID) { r.add("drop", rpc, p) }
func (r *traceRec) SendRPCCompleted(rpc *RPC, p peer.ID, _ time.Duration) {
	r.add("written", rpc, p)
}

// note adds a line of the test's own, such as a state read at a barrier.
func (r *traceRec) note(format string, args ...any) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.lines = append(r.lines, fmt.Sprintf(format, args...))
}

// mark starts a phase of the trace: the lines before it are dropped when skip is set, so a trace
// starts at its case and not at the connection's own traffic.
func (r *traceRec) mark(phase string, skip bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if skip {
		r.lines = nil
		r.role = map[string]string{}
	}
	r.lines = append(r.lines, "# "+phase)
}

// check compares the trace with testdata/seacast-traces/<name>.txt, or rewrites it.
func (r *traceRec) check(t *testing.T, name, header string) {
	t.Helper()
	r.mu.Lock()
	body := header + strings.Join(r.lines, "\n") + "\n"
	ids := fmt.Sprintf("%q", r.role)
	r.mu.Unlock()
	t.Logf("roles this run: %s", ids)
	path := filepath.Join("testdata", "seacast-traces", name+".txt")
	if *updateTraces {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("trace %s: %v (go test -run %s -update-traces writes it)", name, err, t.Name())
	}
	if body != string(want) {
		t.Fatalf("trace differs from %s:\n%s", path, body)
	}
}

// replyCase is one run of the reply admitted in part: during sets a condition on the server's
// router for the reply only, on its loop, and returns what undoes it.
type replyCase struct {
	name, about string
	during      func(gs *GossipSubRouter, to peer.ID) (undo func())
}

var replyCases = []replyCase{
	{"reply-in-part", "the reply below the byte and control limits", nil},
	{"reply-split", "a size limit that holds one answer and not two (3000 bytes)", func(gs *GossipSubRouter, _ peer.ID) func() {
		old := gs.p.maxMessageSize
		gs.p.maxMessageSize = 3000
		return func() { gs.p.maxMessageSize = old }
	}},
	{"reply-oversize", "a size limit below one answer (1500 bytes)", func(gs *GossipSubRouter, _ peer.ID) func() {
		old := gs.p.maxMessageSize
		gs.p.maxMessageSize = 1500
		return func() { gs.p.maxMessageSize = old }
	}},
	{"reply-no-queue", "no outgoing queue to the asker", func(gs *GossipSubRouter, to peer.ID) func() {
		q := gs.p.peers[to]
		delete(gs.p.peers, to)
		return func() { gs.p.peers[to] = q }
	}},
	{"reply-class-loss", "every data entry lost at admission (class loss, data, 100%)", func(gs *GossipSubRouter, _ peer.ID) func() {
		class, pct := gs.lossClass, gs.lossPct
		gs.lossClass, gs.lossPct = lossClassData, 100
		return func() { gs.lossClass, gs.lossPct = class, pct }
	}},
}

// TestSeacastTraceReplyInPart: one frame's reply, two answers and an ask, meets a queue with one
// free place while the writer is held. With frame slots, the reply goes as one RPC per answer, the
// rest of the reply riding on the first; the first is admitted with the ask, the second refused and
// owed, and once the writer runs the owed answer is queued again and written after the first. The
// other cases repeat it with a size split, an oversize reply, no queue and class loss.
//
// The writer is held for less than the ask discipline (200ms in v05Base): an ask unanswered that
// long is asked again, and the case's peer never answers this one. Each trace ends when the queue
// is empty and nothing is owed.
func TestSeacastTraceReplyInPart(t *testing.T) {
	for _, c := range replyCases {
		t.Run(c.name, func(t *testing.T) { traceReplyInPart(t, c) })
	}
}

func traceReplyInPart(t *testing.T, c replyCase) {
	synctestTest(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		root, other := strings.Repeat("a", 32), strings.Repeat("b", 32)
		rec := newTraceRec()
		ctr := &SpecV05Counters{}
		hosts := v05Hosts(t, 2, 20, 25*time.Millisecond)
		rec.to = hosts[1].ID()
		const capacity = 8
		psubs := getGossipsubsOptFn(ctx, hosts, func(i int, _ host.Host) []Option {
			opts := append(v05Base(nil), WithSpecV05(SpecV05{OfferSkipped: true}, ctr), WithPeerOutboundQueueSize(capacity))
			if i == 0 { // the server
				opts = append(opts, WithRawTracer(rec), WithHoseWindow(HoseConfig{Target: 20 * time.Millisecond, Kp: 1,
					Init: 4, Min: 1, Max: 4, Timeout: 1500 * time.Millisecond, FrameSlots: true}))
			}
			return opts
		})
		topics := v05Join(t, psubs)
		newV05Collect(ctx, t, topics) // subscribed: an offer on a topic without a mesh is ignored
		// The server publishes two frames of the group before the nodes connect, so it holds them in
		// its cache and the asker doesn't.
		var batch MessageBatch
		for i := byte(0); i < 2; i++ {
			if err := topics[0].AddToBatch(ctx, &batch, v05Frame(root, i)); err != nil {
				t.Fatal(err)
			}
		}
		if err := psubs[0].PublishBatch(&batch); err != nil {
			t.Fatal(err)
		}
		connectAll(t, hosts)
		time.Sleep(1500 * time.Millisecond) // the mesh forms at the first heartbeat; the cache keeps 5
		gsA := psubs[0].rt.(*GossipSubRouter)
		B := hosts[1].ID()
		on := func(f func()) {
			done := make(chan struct{})
			gsA.p.eval <- func() { f(); close(done) }
			<-done
		}
		topic := "t"
		filler := func() *RPC {
			return rpcWithControl(nil, []*pb.ControlIHave{{TopicID: &topic, MessageIDs: []string{"filler"}}}, nil, nil, nil, nil)
		}
		// Hold the server's writer: it pops the first filler and holds its write for 150ms.
		psubs[0].sendDelay.Store(int64(150 * time.Millisecond))
		on(func() { gsA.sendRPC(B, filler(), false) })
		time.Sleep(50 * time.Millisecond)
		rec.mark("the case: one free place, the writer held; "+c.about, true)
		var q *rpcQueue
		on(func() {
			q = gsA.p.peers[B]
			for {
				n, cp := q.Occupancy()
				if n >= cp-1 {
					break
				}
				gsA.sendRPC(B, filler(), false)
			}
			n, cp := q.Occupancy()
			rec.note("occupancy %d of %d", n, cp)
			var offer haveBits
			offer.Set(0)
			ask := encodeHave(other, &offer)
			undo := func() {}
			if c.during != nil {
				undo = c.during(gsA, B)
			}
			gsA.HandleRPC(&RPC{RPC: pb.RPC{Control: &pb.ControlMessage{
				Iwant: []*pb.ControlIWant{{MessageIDs: []string{testMid(root, 0), testMid(root, 1)}}},
				Ihave: []*pb.ControlIHave{{TopicID: &topic, MessageIDs: []string{ask}}},
			}}, from: B})
			undo()
			q.queueMu.Lock()
			var owed []string
			owedMsgs := append([]*pb.Message(nil), q.owedAnswers...)
			q.queueMu.Unlock()
			for _, m := range owedMsgs {
				owed = append(owed, "msg:"+rec.nameOf(m))
			}
			n, cp = q.Occupancy()
			rec.note("owed answers [%s]; occupancy %d of %d", strings.Join(owed, " "), n, cp)
		})
		rec.note("answers owed (counter) %d", ctr.AnswersOwed.Load())
		psubs[0].sendDelay.Store(0) // the writes after the held one are not delayed
		rec.mark("the held write ends, and the writer runs", false)
		for idle := false; !idle; {
			time.Sleep(time.Millisecond)
			on(func() {
				q.queueMu.Lock()
				owed := len(q.owedAnswers)
				q.queueMu.Unlock()
				n, _ := q.Occupancy()
				idle = n == 0 && owed == 0
			})
		}
		time.Sleep(10 * time.Millisecond) // the last write's report
		rec.check(t, c.name, "# A reply admitted in part (seacast_trace_test.go, TestSeacastTraceReplyInPart/"+c.name+").\n"+
			"# Roles: a is the answer the answer map gave first, b its sibling. An owed answer goes back\n"+
			"# into the queue inside the queue (requeueOwedAnswersLocked), which the tracer doesn't see: it\n"+
			"# has no admit line before it is written.\n")
	})
}

// --- Recovery from a full queue for a push ---

// traceOn runs f on gs's loop and waits for it.
func traceOn(gs *GossipSubRouter, f func()) {
	done := make(chan struct{})
	gs.p.eval <- func() { f(); close(done) }
	<-done
}

func traceFiller(topic string) *RPC {
	return rpcWithControl(nil, []*pb.ControlIHave{{TopicID: &topic, MessageIDs: []string{"filler"}}}, nil, nil, nil, nil)
}

// traceFillTo tops p's queue up with fillers until free places are left. On gs's loop.
func traceFillTo(gs *GossipSubRouter, p peer.ID, topic string, free int) *rpcQueue {
	q := gs.p.peers[p]
	for {
		n, c := q.Occupancy()
		if n >= c-free {
			return q
		}
		gs.sendRPC(p, traceFiller(topic), false)
	}
}

// owedNote notes what q owes, answers and offers, and its occupancy. On gs's loop.
func (r *traceRec) owedNote(q *rpcQueue) {
	q.queueMu.Lock()
	msgs := append([]*pb.Message(nil), q.owedAnswers...)
	var offers []string
	for _, g := range q.owed {
		for _, i := range g.bits.Indices() {
			offers = append(offers, fmt.Sprint(i))
		}
	}
	q.queueMu.Unlock()
	var answers []string
	for _, m := range msgs {
		answers = append(answers, "msg:"+r.nameOf(m))
	}
	n, c := q.Occupancy()
	r.note("owed answers [%s], offers [%s]; occupancy %d of %d", strings.Join(answers, " "), strings.Join(offers, " "), n, c)
}

// traceIdle waits until q is empty and owes nothing, then for the last write's report.
func traceIdle(gs *GossipSubRouter, q *rpcQueue) {
	for idle := false; !idle; {
		time.Sleep(time.Millisecond)
		traceOn(gs, func() {
			q.queueMu.Lock()
			owed := len(q.owedAnswers)
			for _, g := range q.owed {
				owed += g.bits.Count()
			}
			q.queueMu.Unlock()
			n, _ := q.Occupancy()
			idle = n == 0 && owed == 0
		})
	}
	time.Sleep(10 * time.Millisecond)
}

// tracePerPeer is a batch scheduler that sends each peer one RPC with all of its messages, in the
// order the peers were first planned.
type tracePerPeer struct {
	order []peer.ID
	rpcs  map[peer.ID]*RPC
}

func (s *tracePerPeer) AddRPC(p peer.ID, _ string, rpc *RPC) {
	if s.rpcs == nil {
		s.rpcs = map[peer.ID]*RPC{}
	}
	if r := s.rpcs[p]; r != nil {
		r.Publish = append(r.Publish, rpc.Publish...)
		return
	}
	s.order = append(s.order, p)
	s.rpcs[p] = &RPC{RPC: pb.RPC{Publish: append([]*pb.Message(nil), rpc.Publish...)}, from: rpc.from}
}

func (s *tracePerPeer) All() iter.Seq2[peer.ID, *RPC] {
	return func(yield func(peer.ID, *RPC) bool) {
		for _, p := range s.order {
			if !yield(p, s.rpcs[p]) {
				return
			}
		}
	}
}

// pushCase is one run of the push recovery: free is the places left in S's queue to P when the case
// starts; publish is what the case does there, on the test's goroutine.
type pushCase struct {
	name, about string
	free        int
	frameSlots  bool
	early       []byte // chunks S publishes before the nodes connect: cached at S, pushed to nobody
	publish     func(t *testing.T, s *pushScene)
}

// pushScene: S (router 0) has joined the column topic without subscribing, so it has no mesh for it
// and publishes to its fanout, P (router 1), which has subscribed: a peer of S's source pool with an
// empty mesh (seacast_unpush_test.go's scene). S's queue to P holds 4 entries.
type pushScene struct {
	rec   *traceRec
	ctr   *SpecV05Counters
	psubs []*PubSub
	tps   []*Topic
	gs    *GossipSubRouter
	P     peer.ID
	q     *rpcQueue
	root  string
	topic string
	mu    sync.Mutex
	got   map[uint32]bool
}

func (s *pushScene) cell(i byte) *pb.Message {
	return &pb.Message{Data: seacastCell(s.root, i), Topic: &s.topic}
}

// batch publishes chunks of the group at S as one batch, with the strategy when given, and notes how
// many peers the router reports the batch admitted to.
func (s *pushScene) batch(t *testing.T, strategy RPCScheduler, chunks ...byte) {
	ctx := context.Background()
	var batch MessageBatch
	for _, i := range chunks {
		if err := s.tps[0].AddToBatch(ctx, &batch, seacastCell(s.root, i)); err != nil {
			t.Fatal(err)
		}
	}
	report := make(chan int, 1)
	opts := []BatchPubOpt{WithBatchEnqueued(func(n int) { report <- n })}
	if strategy != nil {
		opts = append(opts, func(o *BatchPublishOptions) error { o.Strategy = strategy; return nil })
	}
	if err := s.psubs[0].PublishBatch(&batch, opts...); err != nil {
		t.Fatal(err)
	}
	s.rec.note("batch admitted whole to %d peers", <-report)
}

// emulatePush is the router's send of a push (sendRPC, doSendRPC) split in two at the refusal: the
// queue's Push, then, after between, what the router does with a refused push (oweRefused,
// doDropRPC). So a writer can pop between the two, as it can in the router.
func (s *pushScene) emulatePush(t *testing.T, i byte, between func()) {
	push := &RPC{RPC: pb.RPC{Publish: []*pb.Message{s.cell(i)}}}
	push.size = proto.Size(&push.RPC)
	traceOn(s.gs, func() {
		err := s.q.Push(push, false)
		s.rec.note("the queue's push: %v", err)
	})
	if between != nil {
		between()
	}
	traceOn(s.gs, func() {
		s.gs.oweRefused(s.P, s.q, push)
		s.gs.doDropRPC(push, s.P, "queue full")
	})
}

var pushCases = []pushCase{
	{name: "push-refused", about: "a push of chunk 0 at a full queue", free: 0,
		publish: func(t *testing.T, s *pushScene) { s.batch(t, nil, 0) }},
	{name: "push-refused-split", about: "the same push, the router's steps split at the refusal, nothing between", free: 0,
		early: []byte{0}, publish: func(t *testing.T, s *pushScene) { s.emulatePush(t, 0, nil) }},
	{name: "push-refused-pop-between", about: "the same push, a writer pop between the refusal and the owed offer", free: 0,
		early: []byte{0}, publish: func(t *testing.T, s *pushScene) {
			s.emulatePush(t, 0, func() {
				for popped := false; !popped; {
					time.Sleep(time.Millisecond)
					traceOn(s.gs, func() {
						n, c := s.q.Occupancy()
						if popped = n < c; popped {
							s.rec.note("the writer popped: occupancy %d of %d", n, c)
						}
					})
				}
			})
		}},
	{name: "batch-two-chunks", about: "two chunks in one RPC to P, a place for the lead holding and one data place", free: 2,
		publish: func(t *testing.T, s *pushScene) { s.batch(t, &tracePerPeer{}, 0, 1) }},
	{name: "batch-two-chunks-frame-slots", about: "the same with frame slots", free: 2, frameSlots: true,
		publish: func(t *testing.T, s *pushScene) { s.batch(t, &tracePerPeer{}, 0, 1) }},
}

// TestSeacastTracePushRecovery: a source's push refused by a full queue is owed as an offer to P, a
// peer of its source pool outside any mesh, and P gets the chunk by asking. The cases split the
// router's steps to let a writer pop between the refusal and the owed offer, and send a batch of two
// chunks in one RPC where one data place is left, with and without frame slots: the batch's report
// counts a peer only when every fragment was admitted. Each trace ends when P holds every chunk
// published and S's queue is empty and owes nothing.
func TestSeacastTracePushRecovery(t *testing.T) {
	for _, c := range pushCases {
		t.Run(c.name, func(t *testing.T) { tracePushRecovery(t, c) })
	}
}

func tracePushRecovery(t *testing.T, c pushCase) {
	synctestTest(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		s := &pushScene{rec: newTraceRec(), ctr: &SpecV05Counters{}, root: strings.Repeat("u", haveRootLen),
			topic: "seg/col/0", got: map[uint32]bool{}}
		s.rec.id = seacastTestID
		hosts := v05Hosts(t, 2, 20, 25*time.Millisecond)
		s.rec.to, s.P = hosts[1].ID(), hosts[1].ID()
		params := DefaultGossipSubParams()
		params.IDontWantMessageThreshold = 1
		params.Dlazy = 0
		params.GossipFactor = 0
		s.psubs = getGossipsubsOptFn(ctx, hosts, func(i int, _ host.Host) []Option {
			T := &testObjectType{name: "col", params: TypeParams{RNode: 2}, topics: []string{s.topic}, store: NewMapCellStore()}
			opts := []Option{
				WithGossipSubParams(params), WithMessageSignaturePolicy(StrictNoSign), WithNoAuthor(),
				WithMessageIdFn(seacastTestID), WithHaveBitmaps(seacastTestIndex), WithHaveAnnounceBitmaps(),
				WithPhaseForwarding(func(tp string) bool { return tp != s.topic }, 2),
				WithIWantDiscipline(200 * time.Millisecond),
				WithSeacast([]ObjectType{T}, nil),
				WithSpecV05(SpecV05{OfferSkipped: true}, s.ctr),
			}
			if i == 0 {
				opts = append(opts, WithPeerOutboundQueueSize(4), WithRawTracer(s.rec))
				if c.frameSlots {
					opts = append(opts, WithHoseWindow(HoseConfig{Target: 20 * time.Millisecond, Kp: 1,
						Init: 4, Min: 1, Max: 4, Timeout: 1500 * time.Millisecond, FrameSlots: true}))
				}
			}
			return opts
		})
		for _, ps := range s.psubs {
			tp, err := ps.Join(s.topic)
			if err != nil {
				t.Fatal(err)
			}
			s.tps = append(s.tps, tp)
		}
		sub, err := s.tps[1].Subscribe()
		if err != nil {
			t.Fatal(err)
		}
		go func() {
			for {
				m, err := sub.Next(ctx)
				if err != nil {
					return
				}
				if _, i, ok := seacastTestIndex(seacastTestID(m.Message)); ok {
					s.mu.Lock()
					s.got[i] = true
					s.mu.Unlock()
				}
			}
		}()
		if len(c.early) > 0 {
			s.batch(t, nil, c.early...)
		}
		connect(t, hosts[0], hosts[1])
		time.Sleep(2 * time.Second)
		s.gs = s.psubs[0].rt.(*GossipSubRouter)
		var mesh int
		traceOn(s.gs, func() { mesh = len(s.gs.mesh[s.topic]) })
		if mesh != 0 {
			t.Fatalf("the scene: S has %d mesh peers on the topic, want 0", mesh)
		}
		// Hold S's writer: it pops the first filler and holds its write for 150ms, less than the ask
		// discipline.
		s.psubs[0].sendDelay.Store(int64(150 * time.Millisecond))
		traceOn(s.gs, func() { s.gs.sendRPC(s.P, traceFiller(s.topic), false) })
		time.Sleep(50 * time.Millisecond)
		s.rec.mark("the case: "+c.about+"; the writer held", true)
		traceOn(s.gs, func() {
			s.q = traceFillTo(s.gs, s.P, s.topic, c.free)
			n, cp := s.q.Occupancy()
			s.rec.note("occupancy %d of %d", n, cp)
		})
		c.publish(t, s)
		traceOn(s.gs, func() { s.rec.owedNote(s.q) })
		s.rec.note("unpushed %d, offers owed %d", s.ctr.Unpushed.Load(), s.ctr.OffersOwed.Load())
		s.psubs[0].sendDelay.Store(0)
		s.rec.mark("the held write ends, and the writer runs", false)
		want := len(c.early)
		if c.name == "push-refused" {
			want = 1
		} else if strings.HasPrefix(c.name, "batch-") {
			want = 2
		}
		for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(time.Millisecond) {
			s.mu.Lock()
			n := len(s.got)
			s.mu.Unlock()
			if n >= want {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("P holds %d of the %d chunks published after 5s", n, want)
			}
		}
		traceIdle(s.gs, s.q)
		s.rec.note("P holds %d chunks; offers sent %d", want, s.ctr.OwedSent.Load())
		s.rec.check(t, c.name, "# Recovery from a full queue for a push (seacast_trace_test.go, TestSeacastTracePushRecovery/"+c.name+").\n"+
			"# Roles: messages by their first sight in the trace (a, b, ...). The case's lines are S's sends to P.\n")
	})
}
