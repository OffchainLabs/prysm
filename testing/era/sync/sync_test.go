package sync_test

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"testing"
	"time"

	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/testing/era"
	"github.com/OffchainLabs/prysm/v7/testing/era/mockel"
	"github.com/OffchainLabs/prysm/v7/testing/era/peer"
	"github.com/OffchainLabs/prysm/v7/testing/require"
)

const (
	slotsPerEra   = 8192
	pollInterval  = 2 * time.Second
	logEvery      = 30 * time.Second
	statusTimeout = 8 * time.Second
	stopTimeout   = time.Minute
	tailLines     = 60
	timeoutPerEra = time.Hour
	stallTimeout  = 10 * time.Minute
)

var (
	errorLine = regexp.MustCompile(`^\[[^\]]*\]\s+(ERROR|FATAL|PANIC)\b`)
	// The README explains each benign error line.
	benignErrors = []*regexp.Regexp{
		regexp.MustCompile(`execution: Unable to retrieve latest execution client header`),
		regexp.MustCompile(`blockchain: Unable to log debug block payload data error=gas limit should not be 0`),
		regexp.MustCompile(`blockchain: Unable to get blob KZG commitments error=BlobKzgCommitments is not supported for (phase0|altair|bellatrix|capella): unsupported getter`),
	}
)

// TestSyncMainnetEra syncs the beacon-chain binary from era files. See testing/era/README.md.
func TestSyncMainnetEra(t *testing.T) {
	dir, bin := os.Getenv("PRYSM_ERA_DIR"), os.Getenv("PRYSM_BEACON_BINARY")
	if dir == "" || bin == "" {
		t.Skip("PRYSM_ERA_DIR and PRYSM_BEACON_BINARY are not both set")
	}

	// Read the start era N and the number K of eras to sync.
	require.NotEqual(t, "", os.Getenv("PRYSM_ERA_NUMBER"), "PRYSM_ERA_NUMBER is not set")
	n := envUint(t, "PRYSM_ERA_NUMBER", 0)
	k := envUint(t, "PRYSM_ERA_COUNT", 1)
	require.NotEqual(t, uint64(0), k, "PRYSM_ERA_COUNT must be at least 1")

	repeat := fmt.Sprintf("PRYSM_ERA_DIR=%s PRYSM_BEACON_BINARY=%s PRYSM_ERA_NUMBER=%d PRYSM_ERA_COUNT=%d go test ./testing/era/sync -run TestSyncMainnetEra -v -count=1 -timeout 0", dir, bin, n, k)
	t.Logf("Era %d, count %d. Repeat with: %s", n, k, repeat)

	// Open era files N to N+K+1.
	ef := make([]*era.File, k+2)
	for i := range ef {
		e := n + uint64(i)

		matches, err := filepath.Glob(filepath.Join(dir, fmt.Sprintf("mainnet-%05d-*.era", e)))
		require.NoError(t, err)
		require.Equal(t, 1, len(matches), "number of era %d files in %s", e, dir)

		f, err := era.Open(matches[0])
		require.NoError(t, err)
		t.Cleanup(func() { _ = f.Close() })

		require.Equal(t, primitives.Slot(e*slotsPerEra), f.StateSlot(), "era %d state slot", e)

		ef[i] = f
	}

	// Start from the state of era N, or from the embedded genesis for era 0.
	work := workDir(t, n)
	flags := []string{}
	originSlot := primitives.Slot(0)

	if n > 0 {
		var stateFile, blockFile string
		originSlot, stateFile, blockFile = writeOrigin(t, work, ef[0], ef[1])
		flags = append(flags, "--checkpoint-state="+stateFile, "--checkpoint-block="+blockFile)
	}

	// Serve the blocks after the origin, up to the first slot of era N+K+1.
	boundary := ef[k].StateSlot()
	blockAt := func(slot primitives.Slot) ([]byte, error) {
		if slot <= originSlot || slot > boundary {
			return nil, nil
		}

		return ef[uint64(slot)/slotsPerEra+1-n].Block(slot)
	}

	// The peer announces this head and finalized checkpoint in its Status.
	head := headBlock(t, ef, k, boundary)
	finalized := eraFinalized(t, ef[k])

	// Start the mock execution client and the peer.
	el, err := mockel.Start()
	require.NoError(t, err)
	t.Cleanup(func() { _ = el.Close() })

	p, err := peer.Start(peer.Config{
		Block:         blockAt,
		HeadSlot:      head.slot,
		HeadRoot:      head.root,
		Finalized:     finalized,
		StatusTimeout: statusTimeout,
		Logf:          t.Logf,
	})
	require.NoError(t, err)
	t.Cleanup(func() { _ = p.Close() })

	t.Logf("Peer serves slots (%d, %d], head slot %d root %#x, finalized epoch %d", originSlot, boundary, head.slot, head.root, finalized.Epoch)

	// Start the node.
	node := startNode(t, bin, work, p.Addr(), el.URL(), flags)

	// fail stops the test with the progress, the repeat command and the end of the node log.
	fail := func(format string, args ...any) {
		t.Helper()
		t.Fatalf("Era %d, count %d: %s\nSlot reached: %d. Peer: %+v. Execution calls: %s\nRepeat with: %s\nLast %d lines of %s:\n%s",
			n, k, fmt.Sprintf(format, args...), node.headSlot, p.Stats(), el.CallSummary(), repeat, tailLines, node.logPath, node.tail())
	}

	// check fails on a peer error, a rejected payload or an error line in the node log.
	check := func() {
		t.Helper()
		if err := p.Err(); err != nil {
			fail("peer: %v", err)
		}

		if f := el.Failures(); len(f) > 0 {
			fail("%d payloads rejected by the mock execution client, first: %s", len(f), f[0])
		}

		if lines := node.newErrorLines(); len(lines) > 0 {
			fail("%d node log lines at error level, first: %s", len(lines), lines[0])
		}
	}

	// Stop before the deadline of `go test`, to have the time to report the failure.
	start := time.Now()
	deadline := start.Add(time.Duration(k) * timeoutPerEra)
	if d, ok := t.Deadline(); ok && d.Add(-stopTimeout).Before(deadline) {
		deadline = d.Add(-stopTimeout)
	}

	// Wait for the node to reach the head of the peer.
	lastLog, lastMove, lastSlot := start, start, node.headSlot
	for node.headSlot != head.slot {
		select {
		case <-node.exited:
			fail("the node exited: %v", node.waitErr)
		case <-time.After(pollInterval):
		}

		check()
		node.poll()

		if time.Since(lastLog) >= logEvery {
			lastLog = time.Now()
			t.Logf("Head slot %d of %d after %s, %d blocks served", node.headSlot, head.slot,
				time.Since(start).Round(time.Second), p.Stats().Blocks)
		}

		if node.headSlot != lastSlot {
			lastMove, lastSlot = time.Now(), node.headSlot
		}

		if time.Since(lastMove) > stallTimeout {
			fail("the head stayed at slot %d for %s, want slot %d", node.headSlot, stallTimeout, head.slot)
		}

		if time.Now().After(deadline) {
			fail("timeout after %s: head slot %d, want %d", time.Since(start).Round(time.Second), node.headSlot, head.slot)
		}
	}

	syncTime := time.Since(start)

	// Check the head root.
	root, err := node.headRoot()
	if err != nil {
		fail("read the head root: %v", err)
	}

	if root != head.root {
		fail("head root %#x at slot %d, want %#x", root, head.slot, head.root)
	}

	t.Logf("Reached head slot %d in %s, %d blocks served in %d requests", head.slot, syncTime.Round(time.Second), p.Stats().Blocks, p.Stats().RangeRequests)

	// Compare the node state with the era file state at the end of each era.
	for i := uint64(1); i <= k; i++ {
		begin := time.Now()
		if err := compareState(node, ef[i]); err != nil {
			fail("era %d end state: %v", n+i, err)
		}

		t.Logf("Era %d end state at slot %d equals the era file state (%s)", n+i, ef[i].StateSlot(), time.Since(begin).Round(time.Millisecond))
	}

	// Check the engine API method of the head payload.
	if err := checkPayloadMethod(head.block, el.Calls()); err != nil {
		fail("%v", err)
	}

	// Check the log lines and the payloads since the last poll.
	check()

	t.Logf("Done in %s. Execution calls: %s", time.Since(start).Round(time.Second), el.CallSummary())
}

func envUint(t *testing.T, name string, def uint64) uint64 {
	s := os.Getenv(name)
	if s == "" {
		return def
	}
	v, err := strconv.ParseUint(s, 10, 64)
	require.NoError(t, err, "parse %s", name)
	return v
}

func workDir(t *testing.T, n uint64) string {
	base := os.Getenv("PRYSM_ERA_WORK_DIR")
	if base == "" {
		return t.TempDir()
	}
	require.NoError(t, os.MkdirAll(base, 0o750))
	d, err := os.MkdirTemp(base, fmt.Sprintf("era%d-", n))
	require.NoError(t, err)
	t.Logf("Work directory %s is kept", d)
	return d
}
