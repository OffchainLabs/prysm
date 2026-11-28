package pubsub

// The cell store (seacast.md §4.2's fill and §4.5's resolution): a type's
// store holds a group's chunks once, under the type's own key, and answers an indexed ask after
// the message cache has let the message go. The store is the application's (the harness's column
// type keeps one per block; part 3's row type builds both wire forms from it, so a cell is held
// once and served under either id). The path fills it at ACCEPT and for the node's own publishes
// (§4.7: own data is stored without reception), and resolves an ask through it when mcache misses;
// the copies served to a peer count against GossipRetransmission as mcache's do.

import (
	"sync"
)

// CellStore is what the path asks of a type's store. Both methods run on the router goroutine.
type CellStore interface {
	// Put keeps a chunk of the group under its index: an accepted one, or the node's own.
	Put(root string, index uint32, msg *Message)
	// Get is the chunk held under (root, index), if any.
	Get(root string, index uint32) (*Message, bool)
}

// MapCellStore is a CellStore in a map: the harness's per-node store, and the tests'. The path
// calls Put and Get on the router goroutine; the owner may Reset, Drop and Len from its own (the
// harness resets the stores between blocks), so the map is under a mutex.
type MapCellStore struct {
	mu    sync.Mutex
	cells map[string]map[uint32]*Message
}

// NewMapCellStore makes an empty MapCellStore.
func NewMapCellStore() *MapCellStore { return &MapCellStore{cells: map[string]map[uint32]*Message{}} }

// Put keeps the first copy under (root, index).
func (s *MapCellStore) Put(root string, index uint32, msg *Message) {
	s.mu.Lock()
	defer s.mu.Unlock()
	g := s.cells[root]
	if g == nil {
		g = map[uint32]*Message{}
		s.cells[root] = g
	}
	if _, held := g[index]; !held {
		g[index] = msg
	}
}

// Get is the chunk under (root, index).
func (s *MapCellStore) Get(root string, index uint32) (*Message, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	m, ok := s.cells[root][index]
	return m, ok
}

// Drop forgets a group (the application's expiry).
func (s *MapCellStore) Drop(root string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.cells, root)
}

// Reset forgets everything (the harness's next block).
func (s *MapCellStore) Reset() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cells = map[string]map[uint32]*Message{}
}

// Len is the chunks held over every group.
func (s *MapCellStore) Len() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, g := range s.cells {
		n += len(g)
	}
	return n
}
