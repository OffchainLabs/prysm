# Mainnet era files

The `testing/era` package reads mainnet era files in tests.
A test can use it to send real mainnet blocks and states to Prysm code.
The sync test in `testing/era/sync` uses it to sync the beacon-chain binary from era files.

## Why

- Few nodes run old-fork code. Checkpoint sync is the recommended start. #13020 proposed sync from genesis as a non-default path, and #15328 tracks its deprecation.
- #15329 (remove the pre-Electra deposit code) shows that the end-to-end tests must then start from a recent fork. After that, no live test runs the old forks.
- #17811 asks for a test that proves Prysm can still sync from the origin. Mainnet history is the real data for such a test.

## Era files

An era file follows the [e2store era format](https://github.com/eth-clients/e2store-format-specs/blob/main/formats/era.md).
An era is 8192 slots. File N holds the blocks of slots [(N-1)×8192, N×8192) and the state at slot N×8192.

## Get era files

The only host is `https://mainnet.era.nimbus.team/`. File names have the form `mainnet-<5-digit era>-<8 hex digits>.era`.
The host has no checksum files. Treat a downloaded file as untrusted data.

`make testdata era` picks a start era N and downloads files N to N+K+1.

- Set `era=N` to fix N. Without it, the tool reads N from the `ERA` environment variable. When `ERA` is empty, the tool picks a random N.
- Set `count=K` to set K (default 1). K must be 1 to 16.
- Set `fork` (`phase0` to `fulu`) to pick a random N inside one fork.
- Set `boundary=1` with `fork` (`phase0` to `electra`) to pick the N whose last step crosses into the next fork. This runs the fork upgrade. A random N inside one fork never runs it. `era=N` overrides `boundary`.
- Set `dir` to change the directory. The default is `third_party/testdata/era`, which git ignores and `make clean` removes.

For a random N, era N+K+1 is at least 16 eras older than the latest era. So its blocks are outside the 16-era sidecar retention window.
In GitHub Actions, the tool writes `ERA_N` and `ERA_K` to `$GITHUB_ENV` and one line to `$GITHUB_STEP_SUMMARY`.

```sh
make testdata era era=1
```

## Reader API

| Call | Result |
|---|---|
| `era.Open(path)` | An open `*era.File`. It reads the slot indices only. |
| `StateSlot()` | The slot of the era state. |
| `BlockSlots()` | The slots that hold a block, in increasing order. |
| `Block(slot)` | The SSZ bytes of the signed block. It returns nil and no error for an empty slot. |
| `State()` | The SSZ bytes of the era state. |
| `Close()` | Closes the file. |

The reader seeks to one block or to the state, so it does not load a whole file.
It checks every offset and length from the file against the file size, and it limits the decompressed size. A `File` is not safe for concurrent use.

## Download cost

- Eras 1, 2 and 3 are about 19 MB each.
- A recent era file is 0.5 to 1 GB.
- The tool skips a file that already has the size that the server reports. The log line for that file then has `cached=true`.
- A transfer fails when it receives less than 12 MB in one minute. The tool tries each file 3 times.

## Sync test

`TestSyncMainnetEra` in `testing/era/sync` runs the `beacon-chain` binary as a user runs it. The binary has no change for the test.
The node syncs mainnet history from era files. Then the test compares the node state with the era file state.

### What the test runs

- The binary: flag parsing, node wiring and all services, as in production.
- Checkpoint sync from files (`--checkpoint-state`, `--checkpoint-block`), or the embedded genesis for era 0.
- Initial sync: batch import up to the finalized epoch of the peer, then import of one block at a time up to the head of the peer.
- The p2p wire: the Status handshake, Ping, MetaData, `beacon_blocks_by_range/2`, the ssz_snappy encoding and the fork digest of each block.
- The engine API client: JWT, `engine_exchangeCapabilities`, `engine_newPayloadV1` to `engine_newPayloadV4`, and `eth_getBlockByHash` for the terminal proof-of-work block.
- The Beacon API: `/eth/v1/node/syncing`, `/eth/v1/beacon/headers/head` and `/eth/v2/debug/beacon/states/{slot}`.

### What the test replaces

- Peers: one libp2p peer in the test process (`testing/era/peer`) serves the era blocks. It has no gossip and no discovery.
- The execution client: a mock in the test process (`testing/era/mockel`) checks each payload and answers `VALID`. It does not execute payloads.
- The wall-clock gap: the node runs at the current wall-clock fork. The peer sends the fork digest of the node in its Status.

### Run the test

1. Download era files N to N+K+1. For example, for N=0 and K=2:
   `make testdata era era=0 count=2 dir=$HOME/era`
2. Build the binary:
   `go build -o $HOME/beacon-chain ./cmd/beacon-chain`
3. Run the test:

```sh
PRYSM_ERA_DIR=$HOME/era PRYSM_BEACON_BINARY=$HOME/beacon-chain PRYSM_ERA_NUMBER=0 PRYSM_ERA_COUNT=2 \
  go test ./testing/era/sync -run TestSyncMainnetEra -v -count=1 -timeout 0
```

- The test skips when `PRYSM_ERA_DIR` or `PRYSM_BEACON_BINARY` is not set.
- `PRYSM_ERA_NUMBER` sets the start era N. It is required. `make testdata era` logs the N that it picks as `start=N`.
- `PRYSM_ERA_COUNT` sets the number K of eras to sync (default 1).
- Set `PRYSM_ERA_WORK_DIR` to keep the node data directory and the node log `beacon.log`. Without it, the test deletes them.
- Run one node at a time. A recent era needs about 13 GB of memory for the node and the test.
- On a failure, the test gives the era, the slot that the node reached, the command to repeat the run and the last 60 lines of the node log.

The node starts from the state of era N. The peer serves the blocks after the origin block, up to and including the block at the first slot of era N+K+1.
The node must reach the slot and the root of the last block that the peer serves. The test does not wait for the end of initial sync, because the node always tries to sync up to the wall-clock slot.

### Checks

- Head: the node head must be the last block that the peer serves. The node checks the state root of each block when it imports the block.
- Era-end state: for each era, the node state at the era state slot must equal the era file state, byte for byte. The test reads the node state as SSZ from `/eth/v2/debug/beacon/states/{slot}`. This check is independent of the state root check of the node. It also covers an empty first slot of an era, where the state comes from slot processing and can include a fork upgrade.
- Payloads: the mock execution client checks each `engine_newPayload` call. The number of parameters and the payload fields must match the method version. The payload must hash to its block hash, with the versioned hashes, the parent beacon block root and the execution requests. When the head block has a payload, the node must have used the method of its fork.
- Requests: each `beacon_blocks_by_range` request must have a count from 1 to `MAX_REQUEST_BLOCKS_DENEB` and a step of 1.
- Progress: the head must move at least once in 10 minutes. A missing block stops the head, and the node logs no error for it.
- Node log: a line at ERROR, FATAL or PANIC level fails the test. The test reads the log until it stops the node. The benign lines below do not fail the test.

### Benign error lines

| Log line | Cause |
|---|---|
| `execution: Unable to retrieve latest execution client header` | The mock does not answer `eth_getBlockByNumber`. If it answered, a node before Electra would also read deposit logs with `eth_getLogs`. |
| `blockchain: Unable to get blob KZG commitments error=BlobKzgCommitments is not supported for <fork>` | The node logs this for each block before Deneb that it imports one at a time. This is a defect in the node log. |
| `blockchain: Unable to log debug block payload data error=gas limit should not be 0` | The node logs this for each Bellatrix block before the merge that it imports one at a time. This is a defect in the node log. |

### Test workarounds

- Start-up race: the node dials its `--peer` before its sync service adds the handshake handler. Then the node never sends Status on that connection. The peer closes a connection that sends no Status in 8 seconds. The node then dials the peer again. In every run, the first connection had no Status.
- Rate limit: one peer serves all blocks. The test sets `--block-batch-limit=128 --block-batch-limit-burst-factor=1000`. With the default values, the node asks one peer for 64 blocks every 30 seconds.
- Origin from two forks: when the first slot of era N is empty, the latest block of the era N state is the last block of era N-1. In eras 758 and 1607, that block is from the fork before the fork of the state. The node cannot load such a pair, because it decodes the checkpoint block with the fork of the checkpoint state. The test then applies the first block of era N+1 to the era N state in the test process. That block and its post-state are the origin. So any N can be a start era, which `make testdata era fork=...` can pick.

### Known gaps

- The mock does not execute payloads. The test does not run `INVALID`, `SYNCING` or `ACCEPTED` answers.
- The mock makes up the total difficulty of the terminal proof-of-work block and its parent. The test does not check the real values.
- The eras are outside the sidecar retention window. The node does not ask for blobs or data columns.
- The node stays in initial sync. The test does not run gossip, attestations, the validator API, block proposal or backfill.
- One peer serves all blocks. The test does not run bad peers, reorgs or peer scoring.
- The node runs at the wall-clock fork. A result can change over time without a code change.

### Cost

Measured on an Apple M-series laptop with 18 cores. On the `ubuntu-4` CI runner, a job with K=1 takes 10 to 24 minutes, and the node uses up to about 12 GiB of memory.

| Start era N | K | Forks of the synced blocks | Time to the head | Node peak RSS |
|---|---|---|---|---|
| 0 | 2 | phase0, from genesis | 1 min | 0.6 GB |
| 289 | 1 | phase0, then the first altair block | 3 min | 2.1 GB |
| 565 | 2 | altair, then bellatrix before the merge | 8 min | 3.6 GB |
| 573 | 1 | bellatrix with the merge block | 4.5 min | 3.2 GB |
| 757 | 1 | bellatrix, then the empty first capella slot | 6 min | 4.1 GB |
| 758 | 1 | capella, origin from two forks | 7.5 min | 5.0 GB |
| 1052 | 1 | capella, then the first deneb block | 10 min | 8.2 GB |
| 1421 | 1 | deneb, then the first electra block | 12 min | 11.7 GB |
| 1606 | 1 | electra, then the empty first fulu slot | 11 min | 10.9 GB |
| 1607 | 1 | fulu, origin from two forks | 10 min | 11.3 GB |
| 1900 | 1 | fulu | 9 min | 12.4 GB |

- The start-up race adds 8 seconds to each run.
- Each era-end state check takes less than 2 seconds.
- The test process needs about 1 GB for a recent era. When the origin comes from two forks, it decodes the state and needs about 3 GB.
- The node log of a run is about 35 KB. The data directory of a recent era is about 2 GB.

The workflow `.github/workflows/era-sync.yml` runs one job per fork each night, with K=1. On Sunday, each job except `fulu` starts one era before the next fork, so the last block crosses into that fork.
