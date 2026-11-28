package pubsub

// What reaches the node from off the router's goroutine: the writer's reports, posted from the
// peers' sending loops, and the node's timers. Both come back through the router's eval.

import (
	"sync"
	"time"

	core "github.com/cskiraly/seacast-go"
)

// nodeReport is a writer's report for end.
type nodeReport struct {
	end core.End
	r   core.Report
}

// nodeMailbox holds the writer's reports until the router's goroutine takes them. post never
// blocks: the writer posts under its peer lock, which the router's goroutine may wait for.
type nodeMailbox struct {
	b    *nodeBinding
	mu   sync.Mutex
	q    []nodeReport
	wake chan struct{}
}

func (m *nodeMailbox) start(b *nodeBinding) {
	m.b, m.wake = b, make(chan struct{}, 1)
	go m.pump()
}

// post queues a report and wakes the pump.
func (m *nodeMailbox) post(end core.End, r core.Report) {
	m.mu.Lock()
	m.q = append(m.q, nodeReport{end, r})
	m.mu.Unlock()
	select {
	case m.wake <- struct{}{}:
	default:
	}
}

// pump hands the reports to the router's goroutine, a batch at a time.
func (m *nodeMailbox) pump() {
	p := m.b.gs.p
	for {
		select {
		case <-m.wake:
			select {
			case p.eval <- m.drain:
			case <-p.ctx.Done():
				return
			}
		case <-p.ctx.Done():
			return
		}
	}
}

// drain gives the node the reports posted so far. Router goroutine.
func (m *nodeMailbox) drain() {
	m.mu.Lock()
	q := m.q
	m.q = nil
	m.mu.Unlock()
	if len(q) == 0 {
		return
	}
	now := time.Now()
	for _, nr := range q {
		m.b.written(now, nr.end, nr.r)
	}
	m.b.after()
}

// nodeTimer is one timer for the node's deadlines and the writer's.
type nodeTimer struct {
	b     *nodeBinding
	t     *time.Timer
	at    time.Time
	armed bool
}

func (t *nodeTimer) start(b *nodeBinding) { t.b = b }

// arm sets the timer for at, or stops it.
func (t *nodeTimer) arm(at time.Time, ok bool) {
	if ok == t.armed && (!ok || at.Equal(t.at)) {
		return
	}
	if t.t != nil {
		t.t.Stop()
	}
	t.at, t.armed = at, ok
	if !ok {
		return
	}
	p := t.b.gs.p
	t.t = time.AfterFunc(time.Until(at), func() {
		select {
		case p.eval <- t.b.tick:
		case <-p.ctx.Done():
		}
	})
}

// after arms the timer for the next deadline, after a call into the node. Router goroutine.
func (b *nodeBinding) after() {
	at, ok := b.n.Deadline()
	if wat, wok := b.w.Deadline(); wok && (!ok || wat.Before(at)) {
		at, ok = wat, true
	}
	b.timer.arm(at, ok)
}

// tick runs the deadlines due. Router goroutine.
func (b *nodeBinding) tick() {
	b.timer.armed = false
	now := time.Now()
	if at, ok := b.n.Deadline(); ok && !at.After(now) {
		b.n.Tick(now)
	}
	if at, ok := b.w.Deadline(); ok && !at.After(now) {
		b.w.Tick(now)
	}
	b.after()
}
