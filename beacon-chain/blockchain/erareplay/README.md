# Mainnet era replay test

`TestReplayMainnetEra` replays one era (8192 slots) of mainnet history through a real `blockchain.Service`.
It compares the resulting state roots with the roots that mainnet recorded.
Its purpose is to catch a change that breaks the processing of blocks from old forks.

## Get era files

The host is `https://mainnet.era.nimbus.team/`. File names have the form `mainnet-<5-digit era>-<8 hex digits>.era`.
To replay era N, download the files of eras N and N+1. Also download era N+2 to check the era boundary transition.
Eras 1, 2 and 3 are about 19 MB each:

```sh
mkdir -p /tmp/era && cd /tmp/era
for f in mainnet-00001-40cf2f3c.era mainnet-00002-74a3850f.era mainnet-00003-76b05bfe.era; do
  curl --fail -O "https://mainnet.era.nimbus.team/$f"
done
```

The host has no checksum files. A corrupt file makes the test fail.

## Run

```sh
PRYSM_ERA_DIR=/tmp/era PRYSM_ERA_NUMBER=1 go test ./beacon-chain/blockchain/erareplay/ -run TestReplayMainnetEra -v -count=1 -timeout 0
```

| Knob | Effect |
|---|---|
| `PRYSM_ERA_DIR` | Directory with the era files. The test skips when it is not set. |
| `PRYSM_ERA_NUMBER` | Era N to replay. When it is not set, the test picks a random N with files N and N+1 present and logs the seed. |
| `-short` | Imports only the first 4 epochs and relies on the per-block state root checks. |

If a batch fails, the test prints the era, the slot range of the batch, the error and how to repeat the run.
The Bazel target has the `manual` tag, so `bazel test //...` does not run it.

## What it checks

- The origin is the state of era N plus its latest block, saved with `SaveOrigin`.
  That block is at slot N*8192 (in the file of era N+1) unless the slot is empty.
- Every block of era N+1 goes through `ReceiveBlockBatch` with real signature checks and a per-block `state_root` check.
- The state root at the last slot of era N+1 must match `state_roots` in the era N+1 state. This root also covers `block_roots`.
- The era boundary transition is checked only if the boundary slot is empty or the file of era N+2 is present.
  Then the full state root must match the era N+1 state.

## Limits

- Execution payloads are not validated. The engine answers SYNCING to every payload.
- The test has no blob or data column sidecars. The sidecar retention window is 4096 epochs (16 eras).
  The test fails before import if a block it imports is inside that window.
- If the era N state and its latest block are in different forks, the test skips. Era 1607 is an example.

## Cost

Measured on an 18-core Apple machine:

- Era 1: about 40 s and 0.8 GB RSS.
- A recent era (1300, 1606, 1900): 11 to 16 minutes and up to about 10 GB RSS.
- Files of recent eras are 0.5 to 1 GB each.

## Nightly

`.github/workflows/era-replay.yml` replays a random era every night. To repeat a failed era, run the workflow with `workflow_dispatch` and set `era`.
