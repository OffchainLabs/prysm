package pubsub

// The send path under the node: each peer's queue is the core's (nodeQueue), attached to the
// node's writer, and the router's rpcQueue stands for it, so that every send, the router's and
// the node's, enters the same queue. The peer's sending loop takes its batches from the writer,
// encodes and writes them, and reports each write.

import (
	"context"
	"encoding/binary"
	"math"
	"time"

	core "github.com/cskiraly/seacast-go"
	pool "github.com/libp2p/go-buffer-pool"
	"github.com/libp2p/go-libp2p/core/network"
	"github.com/libp2p/go-libp2p/core/peer"
	"github.com/multiformats/go-varint"
	"google.golang.org/protobuf/proto"
)

// nodeLane is a peer's queue as the node has it: the link's end and the queue attached.
type nodeLane struct {
	b   *nodeBinding
	p   peer.ID
	end core.End
	ref core.QueueRef
	q   *nodeQueue
}

// nodeWirePlain is an RPC put in the queue as it is, as a direct push to the queue puts it (the
// subscriptions' announcements): no control rides with it, and it is neither split nor lost.
type nodeWirePlain struct{ rpc *RPC }

// queueMade is the router's queue to p made: the link comes up and the node's queue is attached,
// the router's queue standing for it. Router goroutine.
func (b *nodeBinding) queueMade(p peer.ID, rq *rpcQueue) {
	if _, up := b.links[p]; up {
		b.queueGone(p) // a queue not closed before its replacement
	}
	now := time.Now()
	l := b.n.LinkUp(now, p, core.ConnUnknown, nil)
	b.subscribe(l)
	nq := newNodeQueue(b.gs, p, rq.maxSize)
	ref := b.n.AttachQueue(now, l.End(), nq)
	b.links[p], b.peers[l.End()] = l, p
	b.queues[p] = nodeAttached{q: nq, ref: ref}
	rq.node = &nodeLane{b: b, p: p, end: l.End(), ref: ref, q: nq}
	b.after()
}

// queueGone is the router's queue to p closed: the queue goes, then the link. Router goroutine.
func (b *nodeBinding) queueGone(p peer.ID) {
	l, up := b.links[p]
	if !up {
		return
	}
	now := time.Now()
	if a, ok := b.queues[p]; ok {
		b.n.DetachQueue(now, a.ref)
		delete(b.queues, p)
	}
	b.n.LinkDown(now, l)
	delete(b.links, p)
	delete(b.peers, l.End())
	b.after()
}

// send is sendRPC under the node: out enters p's queue through the writer, with the control and
// gossip owed to p ahead of it (nodeQueue.PushParts). It says whether the queue admitted it.
// Router goroutine.
func (b *nodeBinding) send(p peer.ID, out *RPC, urgent bool) bool {
	l, ok := b.links[p]
	if !ok {
		b.gs.doDropRPC(out, p, "No send queue for peer. Can't send RPC")
		return false
	}
	e := core.Entry{Lane: core.LaneNormal, Items: []core.EntryItem{{Wire: out}}}
	if urgent {
		e.Lane = core.LaneUrgent
	}
	got := b.w.Enqueue(l.End(), e)
	b.after()
	return got.RPCOK
}

// push is a direct push to the router's queue under the node.
func (l *nodeLane) push(rpc *RPC, urgent bool) error {
	e := core.Entry{Lane: core.LaneNormal, Items: []core.EntryItem{{Wire: nodeWirePlain{rpc}}}}
	if urgent {
		e.Lane = core.LaneUrgent
	}
	if !l.b.w.Enqueue(l.end, e).RPCOK {
		return ErrQueueFull
	}
	return nil
}

// written is a writer's report, on the router's goroutine. The asks a write accounts for open the
// score's promises pending their write, and the stock messages' asks their park promises
// (v05QueueHooks' report): the node's asks, and the router's own IWANTs among the parts it wrote.
// The asks a queue evicted are dropped as a refused RPC's are (noteIWantDropped). A report of a link
// since gone does neither, its promises gone with it.
func (b *nodeBinding) written(now time.Time, end core.End, r core.Report) {
	gs := b.gs
	if p, up := b.peers[end]; up {
		if r.Kind == core.ReportWritten {
			var mids, stock []string
			r.AccountedAsks(func(a core.AskItem) {
				if id, ok := gs.nodeAskID(a.Ask); ok {
					mids = append(mids, id)
					if a.Ask.Stock {
						stock = append(stock, id)
					}
				}
			})
			for _, it := range r.Written {
				ids := wireAskIDs(it)
				mids, stock = append(mids, ids...), append(stock, ids...)
			}
			// The pop's stamp on the asks' counter (writerConfig's PopStamp): an ask of the same id
			// numbered after it, queued after the pop, is not this batch's (rpcQueue.dispatch's popped).
			popped := r.PopStamp
			if popped == 0 {
				popped = math.MaxUint64
			}
			if len(mids) > 0 {
				opened := gs.gossipTracer.promisesWritten(p, mids, popped, r.At)
				gs.v05Ctr().ScorePromisesAtWrite.Add(int64(opened))
			}
			if len(stock) > 0 {
				gs.promisesFromWrite(p, stock, popped, r.At)
			}
		}
		var dropped []string
		for _, a := range r.EvictedAsks {
			if id, ok := gs.nodeAskID(a.Ask); ok {
				dropped = append(dropped, id)
			}
		}
		for _, e := range r.Evicted {
			for _, it := range e.Items {
				dropped = append(dropped, wireAskIDs(it)...)
			}
		}
		if len(dropped) > 0 {
			gs.noteIWantDropped(p, dropped)
		}
	}
	b.n.Written(now, end, r)
}

// wireAskIDs is the ids the IWANTs of an item's router part carry.
func wireAskIDs(it core.EntryItem) []string {
	w, ok := it.Wire.(*RPC)
	if !ok {
		return nil
	}
	var ids []string
	for _, iw := range w.GetControl().GetIwant() {
		ids = append(ids, iw.GetMessageIDs()...)
	}
	return ids
}

// nodeSendLoop is handleSendingMessages under the node: the hello first, then each batch the
// writer dispatches to the peer's queue, finalized after any send delay, encoded, written and
// reported. A failed write resets the stream, as the router's loop does.
func (p *PubSub) nodeSendLoop(ctx context.Context, s network.Stream, outgoing *rpcQueue, firstMessage chan *RPC,
	write func(*RPC) error) {
	l := outgoing.node
	w := l.b.w
	select {
	case rpc := <-firstMessage:
		if proto.Size(&rpc.RPC) > 0 {
			if d := time.Duration(p.sendDelay.Load()); d > 0 {
				select {
				case <-time.After(d):
				case <-ctx.Done():
					s.Reset()
					return
				}
			}
			if err := write(rpc); err != nil {
				s.Reset()
				p.logger.Debug("error writing message to peer", "peer", s.Conn().RemotePeer(), "err", err)
				return
			}
		}
	case <-ctx.Done():
		s.Reset()
		return
	}
	defer s.Close()
	for ctx.Err() == nil {
		batch, err := w.Dispatch(ctx, l.ref)
		if err != nil {
			p.logger.Debug("error popping message from the queue to send to peer", "peer", s.Conn().RemotePeer(), "err", err)
			return
		}
		if d := time.Duration(p.sendDelay.Load()); d > 0 {
			select {
			case <-time.After(d):
			case <-ctx.Done():
				w.Done(l.ref, batch, core.WriteAborted, time.Now())
				return
			}
		}
		batch, mode := w.Finalize(l.ref, batch)
		switch mode {
		case core.SkipWrite:
			continue // a probe settled while queued was all: not written
		case core.LostOnly:
			w.Done(l.ref, batch, core.WriteOK, time.Now()) // its asks lost on the wire, as written
			continue
		}
		var failed error
		for _, rpc := range l.b.gs.nodeEncodeBatch(l.p, batch.Entry.Items) {
			if failed = write(rpc); failed != nil {
				break
			}
		}
		if failed != nil {
			// Not reported as written: the asks never left. The stream resets, and the peer is
			// declared dead (handlePeerDead).
			w.Done(l.ref, batch, core.WriteFailed, time.Now())
			s.Reset()
			p.logger.Debug("error writing message to peer", "peer", s.Conn().RemotePeer(), "err", failed)
			return
		}
		w.Done(l.ref, batch, core.WriteOK, time.Now())
	}
}

// nodeEncodeBatch is the RPCs a batch of items is written to p as: nodeEncode's, with a plain RPC
// passed through (a direct push is its batch's one item). The queue split the entry at the size
// limit with the chunks as stored; where the forms an attaching type gives at the write push the RPC
// over it (a claim adds some 2.8 KB to a chunk), it is split again, and a part still over the limit
// is dropped. p's send loop.
func (gs *GossipSubRouter) nodeEncodeBatch(p peer.ID, items []core.EntryItem) []*RPC {
	if len(items) == 1 {
		if w, ok := items[0].Wire.(nodeWirePlain); ok {
			return []*RPC{w.rpc}
		}
	}
	rpc := gs.nodeEncode(p, items)
	if rpc == nil {
		return nil
	}
	limit, climit := gs.p.maxMessageSize, gs.p.maxControlMessageSize
	if !rpc.exceedsSizeLimits(limit, climit) {
		return []*RPC{rpc}
	}
	var out []*RPC
	for sub := range rpc.split(limit, climit) {
		if sub.exceedsSizeLimits(limit, climit) {
			gs.logger.Warn("SEACAST: dropping a part of a write over the size limit", "peer", p,
				"size", proto.Size(&sub.RPC), "limit", limit, "messages", len(sub.Publish))
			continue
		}
		sub.solicited, sub.own, sub.repair = rpc.solicited, rpc.own, rpc.repair
		out = append(out, sub)
	}
	return out
}

// nodeWriteRPC is the router's write of one RPC to s: its length and bytes under the write
// deadline, the queue's write accounting, the repair count, the upload's and the tracer's.
func (p *PubSub) nodeWriteRPC(s network.Stream, outgoing *rpcQueue, rpc *RPC) error {
	size := uint64(proto.Size(&rpc.RPC))
	buf := pool.Get(varint.UvarintSize(size) + int(size))
	defer pool.Put(buf)
	n := binary.PutUvarint(buf, size)
	out, err := proto.MarshalOptions{}.MarshalAppend(buf[:n], &rpc.RPC)
	if err != nil {
		return err
	}
	if err := s.SetWriteDeadline(time.Now().Add(time.Second * 30)); err != nil {
		p.rpcLogger.Debug("failed to set write deadline", "peer", s.Conn().RemotePeer(), "err", err)
		return err
	}
	wt := time.Now()
	_, err = s.Write(out)
	writeDuration := time.Since(wt)
	outgoing.noteWrite(writeDuration)
	if err != nil {
		p.rpcLogger.Debug("failed to send message", "peer", s.Conn().RemotePeer(), "rpc", rpc, "err", err)
		return err
	}
	outgoing.noteRepairWritten(rpc)
	p.upload.note(rpc, len(out))
	p.rpcLogger.Debug("sent", "peer", s.Conn().RemotePeer(), "rpc", rpc)
	p.tracer.SendRPCCompleted(rpc, s.Conn().RemotePeer(), writeDuration)
	return nil
}
