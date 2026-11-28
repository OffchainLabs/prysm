package pubsub

import (
	"time"

	core "github.com/cskiraly/seacast-go"
	"github.com/libp2p/go-libp2p/core/peer"
)

// lrTakesEnv is a last resort's env over one parked announcer whose queue takes the ask, sending
// nothing: it gives a chunk a last-resort count without an ask on the wire.
type lrTakesEnv struct{ p peer.ID }

func (lrTakesEnv) Held(core.GroupID, uint32) bool                     { return false }
func (lrTakesEnv) StopPull(core.GroupID) bool                         { return false }
func (lrTakesEnv) Expired(core.GroupID) bool                          { return false }
func (e lrTakesEnv) Announcers(core.GroupID, uint32) []peer.ID        { return []peer.ID{e.p} }
func (lrTakesEnv) Parked(peer.ID, core.GroupID) bool                  { return true }
func (lrTakesEnv) Tied(peer.ID, core.GroupID, uint32) bool            { return false }
func (lrTakesEnv) Outstanding(peer.ID, core.GroupID, uint32) bool     { return false }
func (lrTakesEnv) AskParkedAfter(core.GroupID, uint32, time.Duration) {}
func (lrTakesEnv) Enqueue(peer.ID, core.GroupID, uint32) bool         { return true }
