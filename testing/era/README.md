# Mainnet era files

The `testing/era` package reads mainnet era files in tests.
A test can use it to send real mainnet blocks and states to Prysm code.
A test that uses this package comes in a later change.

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
