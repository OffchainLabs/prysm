package pubsub

// An object type's level 2 (seacast.md §4.6). The node decodes a group and pushes what it rebuilt
// (decode_group, push_rebuilt); the path only hands it the type's Decode, through the node's
// registry (nodeDecodingType, seacast_node_codec.go). A type without one decodes nothing.

// Decoder is an object type's level 2 (§4.6's T.decode). Decode is called on the router's goroutine
// with the indices held, takes there whatever it needs of its own state (the block the group
// belongs to), and returns the work, run off the router's goroutine: from the held chunks, the
// missing ones, or ok false when the group cannot be decoded. The work prices itself (the harness on
// its verifier workers).
type Decoder interface {
	Decode(root string, held []uint32) func() (cells map[uint32]*Message, ok bool)
}
