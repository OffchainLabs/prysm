package pubsub

import (
	pb "github.com/libp2p/go-libp2p-pubsub/pb"
)

// seacastTestID is the test cells' message id: the data's first 33 bytes, root ‖ index.
func seacastTestID(m *pb.Message) string { return string(m.GetData()[:haveRootLen+1]) }

// seacastTestIndex reads the tests' chunk ids (seacastTestID): exactly a root and a one-byte index. Like
// Prysm's parser, which reads its own ids' length only, it reads no other id: an ask by index and a
// holding are not chunk ids.
func seacastTestIndex(mid string) (string, uint32, bool) {
	if len(mid) != haveRootLen+1 {
		return "", 0, false
	}
	return mid[:haveRootLen], uint32(mid[haveRootLen]), true
}
