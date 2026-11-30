package segmentgossip

// PutOffCount is the number of writes of root's group the type holds put off now; 0 without a
// record. For tests.
func (t *AggregateType) PutOffCount(root string) int {
	t.mu.Lock()
	defer t.mu.Unlock()
	if g, ok := t.groups[root]; ok {
		return len(g.putOff)
	}
	return 0
}
