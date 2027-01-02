package sync_test

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/transition"
	"github.com/OffchainLabs/prysm/v7/config/params"
	consensusblocks "github.com/OffchainLabs/prysm/v7/consensus-types/blocks"
	"github.com/OffchainLabs/prysm/v7/consensus-types/interfaces"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/encoding/ssz/detect"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/runtime/version"
	"github.com/OffchainLabs/prysm/v7/testing/era"
	"github.com/OffchainLabs/prysm/v7/testing/require"
)

// The node decodes the checkpoint block with the fork of the state, so an older-fork block moves the origin one block on.
func writeOrigin(t *testing.T, dir string, cur, next *era.File) (primitives.Slot, string, string) {
	stateBytes, err := cur.State()
	require.NoError(t, err)
	headerSlot, err := stateHeaderSlot(stateBytes)
	require.NoError(t, err)
	src := cur
	if headerSlot == cur.StateSlot() {
		src = next
	}
	blockBytes, err := src.Block(headerSlot)
	require.NoError(t, err)
	require.NotNil(t, blockBytes, "no block at the latest block header slot %d", headerSlot)
	stateFork, err := detect.FromState(stateBytes)
	require.NoError(t, err)
	blockFork, err := detect.FromBlock(blockBytes)
	require.NoError(t, err)
	originSlot := headerSlot
	if blockFork.Fork != stateFork.Fork {
		t.Logf("The latest block of the era state is %s and the state is %s", version.String(blockFork.Fork), version.String(stateFork.Fork))
		st, err := detect.UnmarshalState(stateBytes)
		require.NoError(t, err)
		originSlot = next.BlockSlots()[0]
		blockBytes, err = next.Block(originSlot)
		require.NoError(t, err)
		blk, err := decodeBlock(blockBytes)
		require.NoError(t, err)
		post, err := transition.ExecuteStateTransition(context.Background(), st, blk)
		require.NoError(t, err, "apply the block at slot %d to the era state", originSlot)
		stateBytes, err = post.MarshalSSZ()
		require.NoError(t, err)
		t.Logf("The origin is the block at slot %d and its post-state", originSlot)
	}
	stateFile, blockFile := filepath.Join(dir, "origin-state.ssz"), filepath.Join(dir, "origin-block.ssz")
	require.NoError(t, os.WriteFile(stateFile, stateBytes, 0o600))
	require.NoError(t, os.WriteFile(blockFile, blockBytes, 0o600))
	return originSlot, stateFile, blockFile
}

// Fixed offsets, the same from phase0 to fulu, avoid decoding a state of 1 GB next to the node.
const (
	headerSlotOffset = 8 + 32 + 8 + 16
	sszOffsetSize    = 4
)

func finalizedOffset() int {
	cfg := params.BeaconConfig()
	return headerSlotOffset + 112 + // latest_block_header
		2*int(cfg.SlotsPerHistoricalRoot)*32 + // block_roots, state_roots
		sszOffsetSize + 72 + sszOffsetSize + 8 + // historical_roots, eth1_data, eth1_data_votes, eth1_deposit_index
		2*sszOffsetSize + // validators, balances
		int(cfg.EpochsPerHistoricalVector)*32 + int(cfg.EpochsPerSlashingsVector)*8 + // randao_mixes, slashings
		2*sszOffsetSize + // epoch attestations or epoch participation
		1 + 2*40 // justification_bits, previous_justified_checkpoint, current_justified_checkpoint
}

func stateHeaderSlot(b []byte) (primitives.Slot, error) {
	if len(b) < headerSlotOffset+8 {
		return 0, fmt.Errorf("state of %d bytes is too short", len(b))
	}
	return primitives.Slot(binary.LittleEndian.Uint64(b[headerSlotOffset:])), nil
}

func eraFinalized(t *testing.T, f *era.File) *ethpb.Checkpoint {
	b, err := f.State()
	require.NoError(t, err)
	cp, err := stateFinalized(b)
	require.NoError(t, err)
	return cp
}

func stateFinalized(b []byte) (*ethpb.Checkpoint, error) {
	off := finalizedOffset()
	if len(b) < off+40 {
		return nil, fmt.Errorf("state of %d bytes is too short", len(b))
	}
	return &ethpb.Checkpoint{
		Epoch: primitives.Epoch(binary.LittleEndian.Uint64(b[off:])),
		Root:  bytes.Clone(b[off+8 : off+40]),
	}, nil
}

type headInfo struct {
	slot  primitives.Slot
	root  [32]byte
	block interfaces.ReadOnlySignedBeaconBlock
}

func headBlock(t *testing.T, ef []*era.File, k uint64, boundary primitives.Slot) headInfo {
	slot := boundary
	b, err := ef[k+1].Block(boundary)
	require.NoError(t, err)
	if b == nil {
		s := ef[k].BlockSlots()
		require.NotEqual(t, 0, len(s), "no block in the last era")
		slot = s[len(s)-1]
		b, err = ef[k].Block(slot)
		require.NoError(t, err)
	}
	blk, err := decodeBlock(b)
	require.NoError(t, err)
	root, err := blk.Block().HashTreeRoot()
	require.NoError(t, err)
	return headInfo{slot: slot, root: root, block: blk}
}

func decodeBlock(b []byte) (interfaces.ReadOnlySignedBeaconBlock, error) {
	cf, err := detect.FromBlock(b)
	if err != nil {
		return nil, fmt.Errorf("detect block fork: %w", err)
	}
	blk, err := cf.UnmarshalBeaconBlock(b)
	if err != nil {
		return nil, fmt.Errorf("decode block: %w", err)
	}
	return blk, nil
}

func checkPayloadMethod(head interfaces.ReadOnlySignedBeaconBlock, calls map[string]int) error {
	if head.Version() < version.Bellatrix {
		return nil
	}
	payload, err := head.Block().Body().Execution()
	if err != nil {
		return fmt.Errorf("head payload: %w", err)
	}
	empty, err := consensusblocks.IsEmptyExecutionData(payload)
	if err != nil {
		return fmt.Errorf("head payload: %w", err)
	}
	if empty {
		return nil
	}
	method := map[int]string{
		version.Bellatrix: "engine_newPayloadV1",
		version.Capella:   "engine_newPayloadV2",
		version.Deneb:     "engine_newPayloadV3",
		version.Electra:   "engine_newPayloadV4",
		version.Fulu:      "engine_newPayloadV4",
	}[head.Version()]
	if method == "" {
		return fmt.Errorf("no engine_newPayload version known for %s", version.String(head.Version()))
	}
	if calls[method] == 0 {
		return fmt.Errorf("the head block is %s but the node never called %s", version.String(head.Version()), method)
	}
	return nil
}

type node struct {
	cmd     *exec.Cmd
	api     string
	logPath string
	exited  chan struct{}
	waitErr error

	headSlot  primitives.Slot
	logOffset int64
}

func freePort(t *testing.T, network string) string {
	if network == "udp" {
		c, err := net.ListenPacket("udp", "127.0.0.1:0")
		require.NoError(t, err)
		defer func() { _ = c.Close() }()
		return strconv.Itoa(c.LocalAddr().(*net.UDPAddr).Port)
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	defer func() { _ = l.Close() }()
	return strconv.Itoa(l.Addr().(*net.TCPAddr).Port)
}

func startNode(t *testing.T, bin, dir, peerAddr, elURL string, extra []string) *node {
	secret := make([]byte, 32)
	_, err := rand.Read(secret)
	require.NoError(t, err)
	jwt := filepath.Join(dir, "jwt.hex")
	require.NoError(t, os.WriteFile(jwt, []byte(hex.EncodeToString(secret)), 0o600))
	httpPort := freePort(t, "tcp")
	args := append([]string{
		"--accept-terms-of-use",
		"--datadir=" + filepath.Join(dir, "beacon"),
		"--disable-log-colors",
		"--no-discovery",
		"--peer=" + peerAddr,
		"--min-sync-peers=1",
		"--p2p-local-ip=127.0.0.1",
		"--p2p-tcp-port=" + freePort(t, "tcp"),
		"--p2p-udp-port=" + freePort(t, "udp"),
		"--p2p-quic-port=" + freePort(t, "udp"),
		"--rpc-port=" + freePort(t, "tcp"),
		"--http-port=" + httpPort,
		"--disable-monitoring",
		"--execution-endpoint=" + elURL,
		"--jwt-secret=" + jwt,
		// One peer serves all blocks. With the default limits the node asks it for 64 blocks per 30 s.
		"--block-batch-limit=128",
		"--block-batch-limit-burst-factor=1000",
	}, extra...)
	logPath := filepath.Join(dir, "beacon.log")
	logFile, err := os.Create(logPath) // #nosec G304
	require.NoError(t, err)
	cmd := exec.Command(bin, args...) // #nosec G204
	cmd.Stdout, cmd.Stderr = logFile, logFile
	require.NoError(t, cmd.Start())
	n := &node{cmd: cmd, api: "http://127.0.0.1:" + httpPort, logPath: logPath, exited: make(chan struct{})}
	go func() {
		n.waitErr = cmd.Wait()
		_ = logFile.Close()
		close(n.exited)
	}()
	t.Cleanup(n.stop)
	t.Logf("Node pid %d, log %s, flags %s", cmd.Process.Pid, logPath, strings.Join(args, " "))
	return n
}

func (n *node) stop() {
	select {
	case <-n.exited:
		return
	default:
	}
	_ = n.cmd.Process.Signal(os.Interrupt)
	select {
	case <-n.exited:
	case <-time.After(stopTimeout):
		_ = n.cmd.Process.Kill()
		<-n.exited
	}
}

// poll ignores errors, because the node API starts late.
func (n *node) poll() {
	var s struct {
		Data struct {
			HeadSlot string `json:"head_slot"`
		} `json:"data"`
	}
	if err := getJSON(n.api+"/eth/v1/node/syncing", &s); err == nil {
		if v, err := strconv.ParseUint(s.Data.HeadSlot, 10, 64); err == nil {
			n.headSlot = primitives.Slot(v)
		}
	}
}

func (n *node) headRoot() ([32]byte, error) {
	var h struct {
		Data struct {
			Root string `json:"root"`
		} `json:"data"`
	}
	if err := getJSON(n.api+"/eth/v1/beacon/headers/head", &h); err != nil {
		return [32]byte{}, err
	}
	b, err := hex.DecodeString(strings.TrimPrefix(h.Data.Root, "0x"))
	if err != nil || len(b) != 32 {
		return [32]byte{}, fmt.Errorf("head root %q is not 32 hex bytes", h.Data.Root)
	}
	return [32]byte(b), nil
}

func (n *node) newErrorLines() []string {
	f, err := os.Open(n.logPath)
	if err != nil {
		return nil
	}
	defer func() { _ = f.Close() }()
	if _, err := f.Seek(n.logOffset, io.SeekStart); err != nil {
		return nil
	}
	var lines []string
	r := bufio.NewReader(f)
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			break
		}
		n.logOffset += int64(len(line))
		if errorLine.MatchString(line) && !isBenign(line) {
			lines = append(lines, strings.TrimSpace(line))
		}
	}
	return lines
}

func isBenign(line string) bool {
	for _, re := range benignErrors {
		if re.MatchString(line) {
			return true
		}
	}
	return false
}

func (n *node) tail() string {
	b, err := os.ReadFile(n.logPath)
	if err != nil {
		return err.Error()
	}
	lines := strings.Split(strings.TrimRight(string(b), "\n"), "\n")
	return strings.Join(lines[max(0, len(lines)-tailLines):], "\n")
}

// Two states of one fork are equal exactly when their SSZ bytes are equal.
func compareState(n *node, f *era.File) error {
	want, err := f.State()
	if err != nil {
		return fmt.Errorf("read era state: %w", err)
	}
	req, err := http.NewRequest(http.MethodGet, fmt.Sprintf("%s/eth/v2/debug/beacon/states/%d", n.api, f.StateSlot()), nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/octet-stream")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return fmt.Errorf("get node state: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
		return fmt.Errorf("get node state: %s: %s", resp.Status, b)
	}
	// The extra byte detects a longer node state.
	got := make([]byte, len(want)+1)
	read, err := io.ReadFull(resp.Body, got)
	if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) {
		return fmt.Errorf("read node state: %w", err)
	}
	got = got[:read]
	if bytes.Equal(got, want) {
		return nil
	}
	return fmt.Errorf("the node state differs from the era file state: %s", describeDiff(got, want))
}

func describeDiff(got, want []byte) string {
	at := 0
	for at < len(got) && at < len(want) && got[at] == want[at] {
		at++
	}
	msg := fmt.Sprintf("%d bytes, want %d bytes, first difference at byte %d", len(got), len(want), at)
	gotRoot, gerr := stateRoot(got)
	wantRoot, werr := stateRoot(want)
	if gerr != nil || werr != nil {
		return msg + fmt.Sprintf(", roots not computed: %v", errors.Join(gerr, werr))
	}
	return msg + fmt.Sprintf(", root %#x, want %#x", gotRoot, wantRoot)
}

func stateRoot(b []byte) ([32]byte, error) {
	st, err := detect.UnmarshalState(b)
	if err != nil {
		return [32]byte{}, err
	}
	return st.HashTreeRoot(context.Background())
}

func getJSON(url string, v any) error {
	resp, err := http.Get(url) // #nosec G107
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%s: %s", url, resp.Status)
	}
	return json.NewDecoder(resp.Body).Decode(v)
}
