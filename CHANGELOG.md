# Changelog

All notable changes to this project will be documented in this file.

The format is based on Keep a Changelog, and this project adheres to Semantic Versioning.

## [v7.5.0](https://github.com/OffchainLabs/prysm/compare/v7.4.0...v7.5.0) - 2026-12-28

This release is mandatory for all mainnet, Sepolia and Hoodi beacon nodes and validator clients. It contains two scheduled changes:

- From epoch 501248 on mainnet (2027-01-07 06:27:35 UTC), 373880 on Sepolia and 148672 on Hoodi, blocks that contain attester slashings are invalid. Prysm rejects them over gossip, never imports them and does not pack attester slashings in the blocks it proposes. Attester slashings received over gossip are ignored from the same epoch. A node on an earlier release keeps accepting such blocks and can follow a different chain. Update before 2027-01-07.
- Gloas (Glamsterdam) is scheduled on mainnet at epoch 505600 (2027-01-26 14:40:23 UTC). Mainnet operators must also run an execution client release that schedules Amsterdam on mainnet.

**Downgrade warning for validator clients.** If your wallet password contains a non-ASCII character, for example an accented letter such as the `ü` in `Müller-12345`, a Korean character or some Japanese characters, you may not be able to roll back to v7.4.0 or earlier. This release fixes keystore password normalization so that these characters are preserved, where earlier versions dropped the accent. v7.5.0 still opens wallets saved by earlier versions. But once v7.5.0 saves the wallet, which happens when the wallet is created or a key is imported or deleted, earlier versions report a wrong wallet password although the password is correct, and the validator client does not start. Wallets with ASCII-only passwords are not affected. If you hit this, return to v7.5.0, which still opens the wallet. [[Issue]](https://github.com/OffchainLabs/prysm/issues/18171) [[PR]](https://github.com/OffchainLabs/prysm/pull/17969)

Validator client operators should also note two changes:

- A proposer settings file or URL that sets a graffiti longer than 32 bytes is now rejected. Before, the graffiti was truncated at proposal time. Check your proposer settings before updating.
- Keystores that use the `xor` cipher can no longer be imported.

`GET /eth/v1/beacon/blob_sidecars/{block_id}` now answers 400 for Gloas and later blocks. If your tooling calls it, switch to `/eth/v1/beacon/blobs/{block_id}`.

Release highlights:

- Gloas is scheduled on mainnet at epoch 505600. [[PR]](https://github.com/OffchainLabs/prysm/pull/18084)
- Blocks containing attester slashings are rejected from a per-network epoch, through the hidden `--reject-attester-slashings` flag, enabled by default. ([[PR]](https://github.com/OffchainLabs/prysm/pull/18004), [[PR]](https://github.com/OffchainLabs/prysm/pull/18127))
- Initial sync: the sync target is capped at the current slot, so peers claiming a head one slot ahead can no longer keep the node syncing ([[PR]](https://github.com/OffchainLabs/prysm/pull/17925)), and a node restarted during sync no longer skips blocks kept in the DB or stalls on a head whose payload was not imported ([[PR]](https://github.com/OffchainLabs/prysm/pull/17926), [[PR]](https://github.com/OffchainLabs/prysm/pull/17735)).
- Next-epoch gRPC attester, proposer, sync committee and PTC duties are served from the current epoch state instead of running an epoch transition for each request. [[PR]](https://github.com/OffchainLabs/prysm/pull/18085)
- gRPC `GetSyncCommitteeDuties` returns the correct committee for an epoch in the next sync committee period ([[PR]](https://github.com/OffchainLabs/prysm/pull/18049)), and next-period sync subnets are registered relative to the current epoch ([[PR]](https://github.com/OffchainLabs/prysm/pull/17995)).
- The block of a gossiped attestation for an unknown block is requested as soon as the attestation is verified, instead of waiting for another block to be imported. [[PR]](https://github.com/OffchainLabs/prysm/pull/17858)
- Validator client: submissions return as soon as one beacon node accepts them, so a slow or unreachable node no longer delays them ([[PR]](https://github.com/OffchainLabs/prysm/pull/17629)), and attestation data whose source epoch is after its target epoch is never signed ([[PR]](https://github.com/OffchainLabs/prysm/pull/18076)).
- New `--enable-data-column-cache-snapshot` flag saves the data column filesystem cache at graceful shutdown and loads it at the next startup ([[PR]](https://github.com/OffchainLabs/prysm/pull/17762)), and the cache warm-up reads up to 16 epoch directories in parallel ([[PR]](https://github.com/OffchainLabs/prysm/pull/18056)).
- Gloas: gossip validation of execution payload envelopes, builder bids and payload attestations follows the latest spec. See the Changed and Fixed sections below.
- Credentials are masked in the builder URL, checkpoint sync URL and proposer settings URL written to the logs. [[PR]](https://github.com/OffchainLabs/prysm/pull/17904)
- Consensus spec is updated to v1.7.0-beta.5 ([[PR]](https://github.com/OffchainLabs/prysm/pull/17999)), go-libp2p to v0.55.0 with GossipSub v0.20.0 ([[PR]](https://github.com/OffchainLabs/prysm/pull/18114)) and blst to v0.3.17 ([[PR]](https://github.com/OffchainLabs/prysm/pull/18072)).

### Added

- Added the optional `payload_status` field to the `GET /eth/v2/debug/beacon/heads` response struct. Prysm omits it from its responses. [[PR]](https://github.com/OffchainLabs/prysm/pull/18027)
- Heze: Implement EIP-8015 (Remove `deposit` and `eth1data` fields). [[PR]](https://github.com/OffchainLabs/prysm/pull/17779)
- Implement EIP-8365 (disallow new 0x00 validators): from the Heze fork, pending deposits that would create a new validator with BLS (`0x00`) withdrawal credentials are skipped. Top-ups to existing validators, including validators created earlier in the same epoch, are unaffected. Heze is not yet scheduled on any network. [[PR]](https://github.com/OffchainLabs/prysm/pull/17679)
- `--enable-data-column-cache-snapshot` flag: write the data column filesystem cache to disk at graceful shutdown, and load it at the next startup instead of walking the whole data column storage. [[PR]](https://github.com/OffchainLabs/prysm/pull/17762)
- Added hidden `--reject-attester-slashings` flag, enabled by default, that treats blocks from the Gloas fork onwards containing attester slashings as invalid: they are rejected over gossip, never imported, and attester slashings are never packed in proposed blocks. Attester slashings received over gossip are ignored from Gloas onwards. [[PR]](https://github.com/OffchainLabs/prysm/pull/18004)
- Schedule the Gloas fork on mainnet at epoch 505600 (2027-01-26 14:40:23 UTC). [[PR]](https://github.com/OffchainLabs/prysm/pull/18084)

### Changed

- Reject proposer settings files and URLs that set a graffiti longer than 32 bytes instead of truncating it at proposal time. [[PR]](https://github.com/OffchainLabs/prysm/pull/18030)
- Reject `GET /eth/v1/beacon/blob_sidecars/{block_id}` for Gloas and later blocks with 400. Use `/eth/v1/beacon/blobs/{block_id}` instead. [[PR]](https://github.com/OffchainLabs/prysm/pull/18029)
- Beacon API validator status now uses the validator's balance, not its effective balance, to choose between `withdrawal_possible` and `withdrawal_done`. [[PR]](https://github.com/OffchainLabs/prysm/pull/17987)
- Bump consensus spec to v1.7.0-beta.5. [[PR]](https://github.com/OffchainLabs/prysm/pull/17999)
- Fast confirmation computes the committee weight precisely and counts pending parent support in the empty slot discount. [[PR]](https://github.com/OffchainLabs/prysm/pull/17999)
- Slot component durations round to the nearest millisecond. [[PR]](https://github.com/OffchainLabs/prysm/pull/17999)
- Log validator registrations for pubkeys not yet in the validator set at debug level, not one warning per key per epoch. [[PR]](https://github.com/OffchainLabs/prysm/pull/17904)
- Log blobs still missing at slot end as a warning, the same as the data column path. [[PR]](https://github.com/OffchainLabs/prysm/pull/17904)
- Log broadcast peer searches that time out at debug level, not as errors. [[PR]](https://github.com/OffchainLabs/prysm/pull/17904)
- Do not log errors that are also returned: the checkpoint sync origin block commitment error and light client RPC rate-limit failures. [[PR]](https://github.com/OffchainLabs/prysm/pull/17904)
- Implement consensus-specs#5803: Ignore execution payload bids a proposer cannot select. [[PR]](https://github.com/OffchainLabs/prysm/pull/18043)
- Accept up to one gossip execution payload bid per staked ETH from each builder for the same slot and parent, instead of only the first bid. Balance pending withdrawal does not count. [[PR]](https://github.com/OffchainLabs/prysm/pull/18042)
- Read up to 16 epoch directories in parallel during the data column filesystem cache warm-up. Before, the warm-up read one epoch directory at a time. [[PR]](https://github.com/OffchainLabs/prysm/pull/18056)
- Validator client: when no beacon node is ready, log why (unreachable, syncing, optimistic because the execution client is not synced, or not ready) instead of always logging "No responsive beacon node found". With several REST endpoints, each endpoint is checked and logged on its own. [[PR]](https://github.com/OffchainLabs/prysm/pull/17669)
- Logs show shortened roots and hashes in one form, `0x34c0e0a6b7c8...` (first 6 bytes), and full ones with a `0x` prefix. [[PR]](https://github.com/OffchainLabs/prysm/pull/18066)
- Update blst to v0.3.17. [[PR]](https://github.com/OffchainLabs/prysm/pull/18072)
- Beacon node: Aggregate gossip subscription and unsubscription logs. [[PR]](https://github.com/OffchainLabs/prysm/pull/18080)
- Build the `DataColumnSidecarsByRoot` response validators once per request instead of once per response chunk. [[PR]](https://github.com/OffchainLabs/prysm/pull/18073)
- Reduce the block retention period at Gloas. [[PR]](https://github.com/OffchainLabs/prysm/pull/18055)
- Lower the default `--builder-bid-timeout`, the time the beacon node waits for a Gloas execution payload bid from the builder API, from 600ms to 500ms. [[PR]](https://github.com/OffchainLabs/prysm/pull/18121)
- Updated go-libp2p to v0.55.0, GossipSub to v0.20.0, and quic-go to v0.67.0. [[PR]](https://github.com/OffchainLabs/prysm/pull/18114)
- Bump consensus spec tests to v1.7.0 so they match the consensus spec config version. [[PR]](https://github.com/OffchainLabs/prysm/pull/18122)
- Gloas block bodies that carry deposits now fail to decode, matching the spec limit of 0. [[PR]](https://github.com/OffchainLabs/prysm/pull/18122)
- `--reject-attester-slashings` now applies from the new `ATTESTER_SLASHINGS_DISABLED_EPOCH` config value instead of the Gloas fork epoch: epoch 501248 on mainnet, 373880 on Sepolia and 148672 on Hoodi. A network that does not set it, including a chain config file that omits it, never applies it. [[PR]](https://github.com/OffchainLabs/prysm/pull/18127)

### Removed

- Remove import support for keystores that use the `xor` cipher. [[PR]](https://github.com/OffchainLabs/prysm/pull/17969)
- Remove the `Skipping non-active status key.` debug log from the validator client. [[PR]](https://github.com/OffchainLabs/prysm/pull/18063)

### Fixed

- Keymanager API: `DELETE /eth/v1/validator/{pubkey}/gas_limit` and `DELETE /eth/v1/validator/{pubkey}/graffiti` answer 204 when no value was set for the key, instead of 404. [[PR]](https://github.com/OffchainLabs/prysm/pull/17985)
- `GET /eth/v1/beacon/headers`: apply the `slot` filter together with `parent_root` instead of ignoring it. [[PR]](https://github.com/OffchainLabs/prysm/pull/17989)
- `GET /eth/v1/beacon/states/{state_id}/committees`: return 400 for an epoch more than one epoch after the state epoch, whose shuffling the state cannot determine yet. [[PR]](https://github.com/OffchainLabs/prysm/pull/17997)
- Ignore another execution payload envelope for an already imported payload, so an engine error on it no longer deletes the stored envelope. [[PR]](https://github.com/OffchainLabs/prysm/pull/17952)
- Cap the initial sync target at the current slot, so peers claiming a head one slot ahead can no longer keep the node syncing. [[PR]](https://github.com/OffchainLabs/prysm/pull/17925)
- Remove disconnected peers from the backfill column-fetch peer cache. [[PR]](https://github.com/OffchainLabs/prysm/pull/18001)
- Answer `DataColumnSidecarsByRange` and `DataColumnSidecarsByRoot` requests for a column index of `NUMBER_OF_COLUMNS` or more with `InvalidRequest` instead of `ServerError`. [[PR]](https://github.com/OffchainLabs/prysm/pull/17959)
- Serve each requested data column once in `DataColumnSidecarsByRange` responses when the request repeats a column index. [[PR]](https://github.com/OffchainLabs/prysm/pull/17958)
- Request the block of a gossiped attestation or aggregate for an unknown block as soon as it is verified against its target state, instead of waiting for another block to be imported. [[PR]](https://github.com/OffchainLabs/prysm/pull/17858)
- Update `go-eth2-wallet-encryptor-keystorev4` to v1.4.1 to fix password normalization for EIP-2335 keystores. Prysm preserves characters that the previous normalization could drop, such as the dots in `Müller`. If the first decryption attempt fails, Prysm retries with the previous normalization. [[PR]](https://github.com/OffchainLabs/prysm/pull/17969)
- **Downgrade note.** If you add or remove a key after upgrading, Prysm saves an updated `all-accounts.keystore.json`. On downgrade, the earlier version can open that file only if both versions normalize your wallet password the same way. Passwords with accented letters, Korean characters and some Japanese characters are affected; ASCII-only passwords are not. See [#18171](https://github.com/OffchainLabs/prysm/issues/18171). [[PR]](https://github.com/OffchainLabs/prysm/pull/17969)
- Reject sync committee subscriptions with a `sync_committee_indices` value outside the sync committee. [[PR]](https://github.com/OffchainLabs/prysm/pull/17960)
- Record a payload attestation as seen during gossip validation, so a second message from the same validator for the same slot is ignored. [[PR]](https://github.com/OffchainLabs/prysm/pull/18026)
- Block and sync committee rewards APIs: compute the rewards on the post-state of the block's parent, advanced to the block's slot, instead of the state of the block at the previous slot. [[PR]](https://github.com/OffchainLabs/prysm/pull/17967)
- Fire the `execution_payload_gossip` event for an execution payload envelope published through the API. [[PR]](https://github.com/OffchainLabs/prysm/pull/18024)
- Count an execution payload envelopes by range request against the peer's rate limit when the request is accepted, instead of after each envelope is sent. [[PR]](https://github.com/OffchainLabs/prysm/pull/18036)
- Mark a gossip execution payload bid as seen only after all checks pass, as the spec does. A bid that fails a transient `[IGNORE]` check can now be re-validated. [[PR]](https://github.com/OffchainLabs/prysm/pull/17923)
- Fixed a race in the state-diff anchor cache where a reader could memoize a replaced anchor, so later diffs were computed against a stale anchor. [[PR]](https://github.com/OffchainLabs/prysm/pull/17920)
- Mask credentials in the builder URL logged at start-up, in the checkpoint sync URL logged for `--genesis-beacon-api-url`, and in the proposer settings URL. [[PR]](https://github.com/OffchainLabs/prysm/pull/17904)
- Log the failing trusted peer, not the whole trusted peer list, when its address cannot be resolved. [[PR]](https://github.com/OffchainLabs/prysm/pull/17904)
- Light client updates now carry the genesis block as the finalized header when the genesis block is finalized at a later epoch. Before, Prysm failed to create the update. [[PR]](https://github.com/OffchainLabs/prysm/pull/18038)
- Fixed a valid execution payload envelope being dropped at the first Gloas slot when it arrived before its block was imported. [[PR]](https://github.com/OffchainLabs/prysm/pull/18037)
- Skip aggregates whose signature is the point at infinity. [[PR]](https://github.com/OffchainLabs/prysm/pull/18040)
- Fix a goroutine leak in the `payload_attributes` SSE event when the stream drops the reader or its context ends before the result is read. [[PR]](https://github.com/OffchainLabs/prysm/pull/17622)
- Reject a gossiped payload attestation for a slot before the Gloas fork. [[PR]](https://github.com/OffchainLabs/prysm/pull/18046)
- Reject a gossip aggregate with a wrong aggregation bits length even when an aggregate for the same data was seen before. Before, the length mismatch in the seen check caused an IGNORE. [[PR]](https://github.com/OffchainLabs/prysm/pull/18039)
- Ignore partial column messages with an unknown group ID version instead of penalizing the sender. [[PR]](https://github.com/OffchainLabs/prysm/pull/18039)
- Reject a gossiped execution payload envelope or payload attestation for a block that failed validation, instead of queueing it. [[PR]](https://github.com/OffchainLabs/prysm/pull/18045)
- Fixed gRPC `GetSyncCommitteeDuties` returning the wrong sync committee for an epoch in the next sync committee period. The committee was read from a state that had already crossed the period boundary. [[PR]](https://github.com/OffchainLabs/prysm/pull/18049)
- Accept gossip bids that build on the parent payload when the head block's payload has not been received. [[PR]](https://github.com/OffchainLabs/prysm/pull/18035)
- Sync committee duties: register the subnets of the next sync committee period for the period after the current epoch, not after the requested epoch. [[PR]](https://github.com/OffchainLabs/prysm/pull/17995)
- Skip a blob file whose block root is already cached under another epoch during the blob cache warm-up, instead of stopping the warm-up and leaving later blobs uncached. [[PR]](https://github.com/OffchainLabs/prysm/pull/18021)
- Reject keystores whose `pubkey` field does not match their secret key, or whose secret key is invalid, when importing them into a local wallet. [[PR]](https://github.com/OffchainLabs/prysm/pull/17961)
- Implement consensus-specs#5821: Add payload consistency checks to envelope gossip validation. [[PR]](https://github.com/OffchainLabs/prysm/pull/18044)
- Prevent the beacon node from crashing when blob pruning returns an error: `blobPruner.notify` now logs it instead of dereferencing a nil `pruneSummary`. [[PR]](https://github.com/OffchainLabs/prysm/pull/18032)
- Verify the `--weak-subjectivity-checkpoint` when regular block processing advances finality, not only at startup and after batch sync. [[PR]](https://github.com/OffchainLabs/prysm/pull/17949)
- Accept a weak subjectivity checkpoint whose epoch starts with an empty slot, where the checkpoint root is the last block before that slot. [[PR]](https://github.com/OffchainLabs/prysm/pull/18020)
- The gRPC health endpoint reports a synced but optimistic beacon node as "node is optimistic" instead of "node is syncing". [[PR]](https://github.com/OffchainLabs/prysm/pull/17669)
- Send the genesis execution block hash as the safe hash before the first justification on a network with Gloas at genesis. Before, the safe hash was zero and besu rejected the forkchoice state. [[PR]](https://github.com/OffchainLabs/prysm/pull/17688)
- Validator client refuses to sign attestation data whose source epoch is after its target epoch. [[PR]](https://github.com/OffchainLabs/prysm/pull/18076)
- Fix `--enable-discovery-reboot`: reuse the local node and its DB across listener reboots, refuse a reboot after the listener is closed, and release the UDP port and node DB when creating the discovery listener fails. [[PR]](https://github.com/OffchainLabs/prysm/pull/18068)
- Eliminate a data race on the skip slot cache disabled flag. [[PR]](https://github.com/OffchainLabs/prysm/pull/16184)
- Gossip attestations and aggregates are checked against the bad block cache by their beacon block root and target root only. [[PR]](https://github.com/OffchainLabs/prysm/pull/18078)
- By-range RPC handlers stop serving further batches once the request context is done. [[PR]](https://github.com/OffchainLabs/prysm/pull/18074)
- Serve next-epoch gRPC attester, proposer, sync committee and PTC duties from the current epoch state instead of running an epoch transition for each request. [[PR]](https://github.com/OffchainLabs/prysm/pull/18085)
- Reject a `DataColumnSidecarsByRange` response that repeats a column index within a slot. [[PR]](https://github.com/OffchainLabs/prysm/pull/18077)
- Return from `PostSSZWithFallback` as soon as one beacon node accepts the write instead of waiting for every node, so a slow or unreachable node no longer delays validator client submissions. [[PR]](https://github.com/OffchainLabs/prysm/pull/17629)
- Skip proposer boost instead of failing the forkchoice insert when the dependent root lookup fails, which broke initial sync batches that finalize and reach the current slot. [[PR]](https://github.com/OffchainLabs/prysm/pull/17953)
- Ignore Gloas payload-present attestations on gossip while the attested payload is still optimistic. [[PR]](https://github.com/OffchainLabs/prysm/pull/17574)
- Initial sync now applies stored execution payload envelopes for blocks that forkchoice has not imported with their payload. A node restarted from such a head no longer stalls. [[PR]](https://github.com/OffchainLabs/prysm/pull/17735)
- Fast confirmation reads the equivocation score of the honest FFG support from the pulled-up head state, like the committee weight. [[PR]](https://github.com/OffchainLabs/prysm/pull/18019)
- When the execution client has no payload body for a requested block (for instance after it pruned its history), answer `BeaconBlocksByRange` with `ResourceUnavailable` instead of `ServerError` and skip the block in `BeaconBlocksByRoot`, logging at debug level instead of error. [[PR]](https://github.com/OffchainLabs/prysm/pull/18113)
- Preserve the stored execution payload envelope when execution validation fails during single-envelope replay. [[PR]](https://github.com/OffchainLabs/prysm/pull/18108)
- Give gossip messages longer than the maximum compressed size the invalid snappy message ID, so an over-long re-encoding of a block no longer shares the block's message ID. [[PR]](https://github.com/OffchainLabs/prysm/pull/17928)
- Treat a block as already processed during initial sync only if fork choice has it, so a block kept in the DB across a restart is imported again instead of skipped. [[PR]](https://github.com/OffchainLabs/prysm/pull/17926)
- Fork choice no longer counts Gloas payload-present attestations whose execution payload is unknown, matching the `is_payload_verified` check in `validate_on_attestation` (https://github.com/ethereum/consensus-specs/pull/4918). [[PR]](https://github.com/OffchainLabs/prysm/pull/17481)
- Remove the slot processing fallback from the payload attestation state lookup, which repeated epoch transitions while the head was still in the previous epoch. [[PR]](https://github.com/OffchainLabs/prysm/pull/18126)

## [v7.4.0](https://github.com/OffchainLabs/prysm/compare/v7.3.3...v7.4.0) - 2026-12-07

Hoodi operators running v7.3.3 must update now. This release is mandatory for all Hoodi beacon nodes and validator clients. It must be running before Gloas (Glamsterdam) activates at epoch 143616 (2026-12-15 19:12:24 UTC). v7.3.3 schedules the fork at the correct epoch but uses the earlier upgrade logic. This release applies the updated consensus spec. Hoodi operators must also run an execution client release that schedules Amsterdam on Hoodi at the same time.

For other networks this is a small maintenance release with bug fixes for block production, the sync committee cache, the slasher, the rewards APIs, the light client server and the validator client's Web3Signer and keymanager handling.

The non-standard Beacon API endpoint `/prysm/v1/beacon/blobs`, deprecated since Fulu, is removed. If your tooling calls it, switch to the standard blobs endpoint before updating.

Release highlights:

- Gloas fork upgrade follows the latest spec: builders are onboarded only from deposits with builder withdrawal credentials, and the fork slot's payload availability is unset. [[PR]](https://github.com/OffchainLabs/prysm/pull/18000)
- Block production no longer deletes attestations from the pool when they could still be included in a later block. [[PR]](https://github.com/OffchainLabs/prysm/pull/17825)
- The sync committee cache no longer overwrites entries for consecutive sync committee periods across skipped slots. [[PR]](https://github.com/OffchainLabs/prysm/pull/17835)
- Validator client: the web UI login URL with its auth token is no longer written to the logs ([[PR]](https://github.com/OffchainLabs/prysm/pull/17831)), Web3Signer sign requests for keys outside the client's key set are refused ([[PR]](https://github.com/OffchainLabs/prysm/pull/17951)), and the keymanager API refuses the zero fee recipient address ([[PR]](https://github.com/OffchainLabs/prysm/pull/17984)).
- Slasher surround slashings are no longer rejected by the slashing pool. [[PR]](https://github.com/OffchainLabs/prysm/pull/17950)
- Rewards API fixes for attestation rewards, block rewards and the sync aggregate proposer reward. See the Fixed section below.
- The deprecated `/prysm/v1/beacon/blobs` endpoint is removed. [[PR]](https://github.com/OffchainLabs/prysm/pull/17948)

### Changed

- Gloas fork onboards builders only from deposits with builder withdrawal credentials and unsets the fork slot payload availability. [[PR]](https://github.com/OffchainLabs/prysm/pull/18000)
- Read only the effective balance in `BaseRewardWithTotalBalance`, instead of building a full read-only validator. [[PR]](https://github.com/OffchainLabs/prysm/pull/17914)

### Removed

- Remove the `/prysm/v1/beacon/blobs` endpoint, deprecated since Fulu. [[PR]](https://github.com/OffchainLabs/prysm/pull/17948)
- Rolled back the FOCIL (EIP-7805) types and config from [#17741](https://github.com/OffchainLabs/prysm/pull/17741). [[PR]](https://github.com/OffchainLabs/prysm/pull/17993)

### Fixed

- Block production no longer deletes attestations from the pool when they could still be included in a later block, or when the requested slot is ahead of the clock. Found by the Anthropic OSS scanner. [[PR]](https://github.com/OffchainLabs/prysm/pull/17825)
- Key the sync committee cache by the state's slot instead of the latest block header's slot, so entries for consecutive sync committee periods no longer overwrite each other when the header does not change across skipped slots. Discovered by Anthropic's OSS Scanner. [[PR]](https://github.com/OffchainLabs/prysm/pull/17835)
- The validator web UI login URL, which contains the auth token, is now printed to the console instead of being written to the logs, so it no longer reaches the log files or the log stream endpoint. Discovered by Anthropic's OSS Scanner. [[PR]](https://github.com/OffchainLabs/prysm/pull/17831)
- Refuse Web3Signer sign requests for public keys outside the validator client's key set. [[PR]](https://github.com/OffchainLabs/prysm/pull/17951)
- Keymanager API: `POST /eth/v1/validator/{pubkey}/feerecipient` refuses the zero fee recipient address with 400. [[PR]](https://github.com/OffchainLabs/prysm/pull/17984)
- Put the surrounding attestation first in slasher surround slashings, so the slashing pool no longer rejects them as not slashable. [[PR]](https://github.com/OffchainLabs/prysm/pull/17950)
- Return an explicit error when an API client's GET response exceeds its configured maximum body size instead of silently returning a truncated body. [[PR]](https://github.com/OffchainLabs/prysm/pull/17900)
- Stop the blob storage cache from mixing epochs under one block root. [[PR]](https://github.com/OffchainLabs/prysm/pull/17948)
- Attestation rewards API: apply justification, finalization and inactivity score updates before computing the rewards, as epoch processing does. [[PR]](https://github.com/OffchainLabs/prysm/pull/17966)
- Block rewards API: process proposer slashings before attester slashings, so a validator covered by both is rewarded once. [[PR]](https://github.com/OffchainLabs/prysm/pull/17965)
- Credit the sync aggregate proposer reward seat by seat, as in `process_sync_aggregate`, so the penalty of a proposer that misses its own seat saturates at the right balance. [[PR]](https://github.com/OffchainLabs/prysm/pull/17964)
- Keep light client updates cached for retry when migration to cold storage fails. [[PR]](https://github.com/OffchainLabs/prysm/pull/17883)
- Light client server: consider an update for the best update of a period only when its signature slot is in the period of its attested header. [[PR]](https://github.com/OffchainLabs/prysm/pull/17963)

## [v7.3.3](https://github.com/OffchainLabs/prysm/compare/v7.3.2...v7.3.3) - 2026-12-03

This release schedules the Gloas (Glamsterdam) fork on Hoodi at epoch 143616 (2026-12-15 19:12:24 UTC). **It is a mandatory update for all Hoodi beacon nodes and validator clients, and must be running before the fork.** Hoodi operators also need an execution client release that schedules Amsterdam on Hoodi at the same time. There are no fork scheduling changes for mainnet or Sepolia.

For other networks this is a maintenance release with bug fixes for block gossip validation, block production, the attestation and slashing pools, data column storage, light-client P2P and the validator client's minimal slashing protection database.

The beacon node now computes the execution block hash of payloads received over gossip itself and rejects blocks and Gloas payload envelopes whose hash does not match, without waiting for the execution client. The check is on by default. `--disable-gossip-block-hash-check` turns it off.

Several beacon node metrics change type from summary to histogram: `db_beacon_state_reading_milliseconds`, `db_beacon_state_saving_milliseconds`, `replay_blocks_milliseconds`, `replay_to_slot_milliseconds`, `save_state_to_cold_milliseconds`, `on_block_processing_milliseconds` and `chain_service_processing_milliseconds`. Dashboards and alerts that select these by the `quantile` label need to switch to `histogram_quantile` over the `_bucket` series.

Release highlights:

- Hoodi Gloas fork scheduled at epoch 143616 (2026-12-15 19:12:24 UTC). [[PR]](https://github.com/OffchainLabs/prysm/pull/17939)
- Execution block hashes of gossiped blocks and payload envelopes are verified locally; mismatches are rejected. [[PR]](https://github.com/OffchainLabs/prysm/pull/17786)
- A block with an unknown parent is requested from the best peers only when it descends from a block by the proposer the head state expects. Otherwise the parent is requested from the peer that referenced it, and that peer is downscored if it does not serve it. [[PR]](https://github.com/OffchainLabs/prysm/pull/17871)
- Block production packs slashings on a copy of the head state instead of the shared head state. [[PR]](https://github.com/OffchainLabs/prysm/pull/17857)
- Sync aggregates in proposed blocks no longer drop sync committee messages because of a pool contribution for a different block root. [[PR]](https://github.com/OffchainLabs/prysm/pull/17872)
- Memory: expired fork choice attestations are pruned from the pool ([[PR]](https://github.com/OffchainLabs/prysm/pull/17873)), and committees no longer keep the whole shuffled validator list alive ([[PR]](https://github.com/OffchainLabs/prysm/pull/17606)).
- Blocks with voluntary exits or slashings are processed without walking the whole validator set on Electra and later. [[PR]](https://github.com/OffchainLabs/prysm/pull/17868)
- Gossiped slashings: validators are marked seen before pool insertion, and attester slashings are checked for slashability before signature verification. See the Fixed section below.
- Gloas: gossiped payload envelopes are bounded by a transaction count derived from the parent gas limit. [[PR]](https://github.com/OffchainLabs/prysm/pull/17940)
- New metrics for state migration, state diffs, archive regeneration and backfill progress. See the Added section below.

### Added

- Schedule the Gloas fork on Hoodi at epoch 143616 (2026-12-15 19:12:24 UTC). [[PR]](https://github.com/OffchainLabs/prysm/pull/17939)
- Verify the execution block hash of payloads received over gossip locally and reject payloads whose hash does not match. The check can be turned off with `--disable-gossip-block-hash-check`. [[PR]](https://github.com/OffchainLabs/prysm/pull/17786)
- Reject gossiped execution payload envelopes whose transaction count exceeds the limit implied by the parent payload gas limit. [[PR]](https://github.com/OffchainLabs/prysm/pull/17940)
- Archive regeneration and backfill progress metrics. [[PR]](https://github.com/OffchainLabs/prysm/pull/17891)
- `migrate_to_cold_*`, `stategen_archive_pending`, and `stategen_load_state_milliseconds` metrics. [[PR]](https://github.com/OffchainLabs/prysm/pull/17892)
- Migration latency is recorded for successful, non-no-op calls; failed calls increment `migrate_to_cold_failures_total`. [[PR]](https://github.com/OffchainLabs/prysm/pull/17892)
- State-diff metrics for writes, reads, anchor cache, startup, pruning, hot snapshots and errors. [[PR]](https://github.com/OffchainLabs/prysm/pull/17893)

### Changed

- Do not walk all validators with `ExitInformation` for Electra and later blocks with voluntary exits or slashings. Slashings now read the total active balance from the cache. [[PR]](https://github.com/OffchainLabs/prysm/pull/17868)
- Ignore proposer preferences on long forks. [[PR]](https://github.com/OffchainLabs/prysm/pull/17787)
- `replay_blocks_milliseconds`, `replay_to_slot_milliseconds`, `save_state_to_cold_milliseconds`, `on_block_processing_milliseconds`, and `chain_service_processing_milliseconds` are now histograms; `replay_blocks_count` covers all replay paths. [[PR]](https://github.com/OffchainLabs/prysm/pull/17892)
- The two `db_beacon_state_*` summaries are now histograms. [[PR]](https://github.com/OffchainLabs/prysm/pull/17893)
- The `state_diff_get_anchor_state_*` histograms use millisecond buckets. [[PR]](https://github.com/OffchainLabs/prysm/pull/17893)
- `StateBySlotFromDiffTree` reports a missing level-0 snapshot as state not found. [[PR]](https://github.com/OffchainLabs/prysm/pull/17893)
- `archive_regenerated_through_slot` is now also set on resume. [[PR]](https://github.com/OffchainLabs/prysm/pull/17891)

### Fixed

- Request a missing block from the best peers if it is an ancestor of a block from the proposer expected by the head state. Otherwise, request it only from the peer that referenced it, and downscore that peer if it does not serve it. [[PR]](https://github.com/OffchainLabs/prysm/pull/17871)
- Block production no longer applies pending slashings to the shared head state. [[PR]](https://github.com/OffchainLabs/prysm/pull/17857)
- Build the block's sync aggregate without dropping sync committee messages whose bit is set in a pool contribution for a different block root. [[PR]](https://github.com/OffchainLabs/prysm/pull/17872)
- Prune expired fork choice attestations from the attestation pool, so attestations for blocks the node never imports no longer stay in memory until restart. [[PR]](https://github.com/OffchainLabs/prysm/pull/17873)
- `ComputeCommittee` now copies the committee out of the shuffled validator list instead of returning a sub-slice, which kept the whole per-validator array (~9 MB on Hoodi, ~19 MB on mainnet) alive for every committee a caller held. [[PR]](https://github.com/OffchainLabs/prysm/pull/17606)
- Reject a block batch during initial sync when the first block's parent is a stored block at or below the finalized slot that is not the finalized root. Before, the batch skipped the finalized-descendant check and ran the state transition from that old state. [[PR]](https://github.com/OffchainLabs/prysm/pull/17856)
- Check whether a gossiped block is from a finalized slot or builds on a canonical parent from before the justified checkpoint before hashing it, so these cheap ignore checks no longer wait behind the block hash. [[PR]](https://github.com/OffchainLabs/prysm/pull/17902)
- Check whether a gossiped attester slashing's validators are already slashed before verifying its signatures, as proposer slashing validation does. [[PR]](https://github.com/OffchainLabs/prysm/pull/17896)
- Mark a gossiped attester slashing's validators as seen before inserting it into the pool, so later slashings for those validators are ignored even when the pool already holds one. [[PR]](https://github.com/OffchainLabs/prysm/pull/17888)
- Mark a gossiped proposer slashing's proposer as seen before inserting it into the pool, so later slashings for that proposer are ignored even when the pool already holds one. [[PR]](https://github.com/OffchainLabs/prysm/pull/17861)
- Read and send each data column sidecar once per identifier in `DataColumnSidecarsByRoot` responses, even when the identifier lists the same column index more than once. [[PR]](https://github.com/OffchainLabs/prysm/pull/17895)
- Return early from data column `Get` when nothing is stored for the root, instead of first creating a per-root file mutex that stays until a later prune clears them all. [[PR]](https://github.com/OffchainLabs/prysm/pull/17894)
- Fixed a panic when validating an execution payload envelopes by range response for a request whose start slot plus count overflows. [[PR]](https://github.com/OffchainLabs/prysm/pull/17859)
- Minimal slashing protection database: a `null` entry in `signed_blocks` of an imported EIP-3076 file no longer stops the import of later blocks for that key, and a `null` entry in `signed_attestations` no longer panics. [[PR]](https://github.com/OffchainLabs/prysm/pull/17869)
- Return the decode error from the remote web3signer client's response unmarshalling. A shadowed variable made it return `nil` on malformed responses, so `GetPublicKeys` reported zero public keys and no error. [[PR]](https://github.com/OffchainLabs/prysm/pull/17321)
- Fixed light client bootstrap P2P requests being reset before reaching the handler, because the request type lacked SSZ decoding. [[PR]](https://github.com/OffchainLabs/prysm/pull/17885)
- Fixed light client bootstrap P2P requests returning ServerError instead of ResourceUnavailable when the bootstrap is missing. [[PR]](https://github.com/OffchainLabs/prysm/pull/17885)
- Fixed light client updates-by-range P2P requests being reset before reaching the handler, because the request type lacked SSZ decoding. [[PR]](https://github.com/OffchainLabs/prysm/pull/17885)
- Reject light-client updates-by-range requests whose period-to-epoch conversion or end period overflows. [[PR]](https://github.com/OffchainLabs/prysm/pull/17884)
- Fix Gloas light client gossip timing. [[PR]](https://github.com/OffchainLabs/prysm/pull/17886)

## [v7.3.2](https://github.com/OffchainLabs/prysm/compare/v7.3.1...v7.3.2) - 2026-11-18

This release has no fork scheduling changes. It is a maintenance release with bug fixes and hardening for the beacon node and the validator client on all networks, along with continued Gloas, light-client and backfill work. We recommend that mainnet operators update their beacon nodes and validator clients to this release.

Partial data columns are disabled by default again: `--disable-partial-data-columns` now defaults to `true`, so data columns are gossiped as full columns unless you opt in. To keep cell-level dissemination, set `--disable-partial-data-columns=false`.

The non-standard Beacon API endpoint `/eth/v1/beacon/states/{state_id}/validator_count` is removed. If your tooling calls it, switch to the standard validators endpoints before updating.

Several fixes in this release come from reports by Anthropic's OSS Scanner, an automated security review of open source code. We thank Anthropic for these reports. They cover validator client slashing protection, RPC and gossip input validation, and ways the beacon node or validator client could stall. [[PR]](https://github.com/OffchainLabs/prysm/pull/17818) [[PR]](https://github.com/OffchainLabs/prysm/pull/17819) [[PR]](https://github.com/OffchainLabs/prysm/pull/17820) [[PR]](https://github.com/OffchainLabs/prysm/pull/17822) [[PR]](https://github.com/OffchainLabs/prysm/pull/17823) [[PR]](https://github.com/OffchainLabs/prysm/pull/17828) [[PR]](https://github.com/OffchainLabs/prysm/pull/17829) [[PR]](https://github.com/OffchainLabs/prysm/pull/17830) [[PR]](https://github.com/OffchainLabs/prysm/pull/17832) [[PR]](https://github.com/OffchainLabs/prysm/pull/17834) [[PR]](https://github.com/OffchainLabs/prysm/pull/17838) [[PR]](https://github.com/OffchainLabs/prysm/pull/17860)

Release highlights:

- Partial data columns (cell-level PeerDAS dissemination) are off by default. `--disable-partial-data-columns=false` turns them back on. [[PR]](https://github.com/OffchainLabs/prysm/pull/17810)
- Log streaming can no longer freeze the process. Before, a client of the validator client's `/v2/validator/health/logs/validator/stream` endpoint or the beacon node's gRPC `Health/StreamBeaconLogs` that stopped reading blocked every log call, which stopped duties and ignored SIGTERM. [[PR]](https://github.com/OffchainLabs/prysm/pull/17838)
- Sync committee messages submitted through the REST and gRPC APIs are validated (slot, validator index, committee membership and signature) before broadcast, and invalid messages return 400 instead of being gossiped. [[PR]](https://github.com/OffchainLabs/prysm/pull/17792)
- Validator client slashing protection: `SaveAttestationForPubKey` returns only after that attestation's record is written, the validator client refuses to sign a block or attestation data returned for another slot than the duty slot, and `slashing-protection-history import` creates the database when none exists. [[PR]](https://github.com/OffchainLabs/prysm/pull/17834) [[PR]](https://github.com/OffchainLabs/prysm/pull/17820) [[PR]](https://github.com/OffchainLabs/prysm/pull/17700)
- REST validator client with multiple beacon nodes: wait for sync, the doppelganger check and aggregation no longer depend on the first beacon node being synced. [[PR]](https://github.com/OffchainLabs/prysm/pull/17806)
- Backfill fixes: backfill completes when the last batches arrive out of order, requests again the blocks a peer left out of a `BlocksByRange` response, and skips peers whose earliest available slot is too high. [[PR]](https://github.com/OffchainLabs/prysm/pull/17635) [[PR]](https://github.com/OffchainLabs/prysm/pull/17808) [[PR]](https://github.com/OffchainLabs/prysm/pull/17770)
- Data column sidecar verification shares the expected proposer computation across all sidecars of a block instead of retrieving a verifying state for each one. [[PR]](https://github.com/OffchainLabs/prysm/pull/17776)
- P2P hardening: gossip messages with an oversized snappy length claim, block and data column RPC responses with the wrong fork context bytes, and data column sidecars from future slots are rejected. See the Fixed section below.
- Twelve fixes from reports by Anthropic's OSS Scanner. See the list above and the Fixed section below.
- An unresponsive MEV relay can no longer block the beacon node from starting: builder status checks have a 10 second timeout. [[PR]](https://github.com/OffchainLabs/prysm/pull/17832)
- IPv6: the node advertises `tcp6`/`quic6` in its ENR and reads those ports from peers with an IPv6 address. [[PR]](https://github.com/OffchainLabs/prysm/pull/17740)
- Gloas: light-client support, execution payload envelope backfill and Beacon API fixes. See the Added and Fixed sections below.
- `go-libp2p` v0.51.0 and `go-libp2p-pubsub` v0.19.0. [[PR]](https://github.com/OffchainLabs/prysm/pull/17769)
- Go 1.26.10, which fixes CVE-2026-111943. [[PR]](https://github.com/OffchainLabs/prysm/pull/17746)

### Added

- Gloas block gossip validation rejects blocks with a non-empty deposits list, as the spec requires. [[PR]](https://github.com/OffchainLabs/prysm/pull/17715)
- Support Gloas light-client header construction and upgrading pre-Gloas block headers with normalized execution block hash proofs. [[PR]](https://github.com/OffchainLabs/prysm/pull/17672)
- FOCIL: Add the EIP-7805 inclusion list types and config, and the Heze execution payload bid with `inclusion_list_bits`. [[PR]](https://github.com/OffchainLabs/prysm/pull/17741)
- Support Gloas light-client update and bootstrap construction, including fork-boundary handling and update ranking. [[PR]](https://github.com/OffchainLabs/prysm/pull/17753)
- Support storing and retrieving Gloas light client updates and bootstraps with the existing sync committee deduplication format. [[PR]](https://github.com/OffchainLabs/prysm/pull/17755)
- Support Gloas light-client JSON responses with execution block hashes and Gloas proof branches. [[PR]](https://github.com/OffchainLabs/prysm/pull/17772)
- Local Gloas execution block hash computation (`executionBlockHashGloas`) via geth's `ExecutableDataToBlockNoHash`, enabling EL-free verification of backfilled execution payload envelopes against the bid's committed block hash. [[PR]](https://github.com/OffchainLabs/prysm/pull/17676)
- `SaveBlindedExecutionPayloadEnvelope` DB method with typed inserted/byte-identical/conflict outcomes, plus the exported `BlindEnvelope` helper. [[PR]](https://github.com/OffchainLabs/prysm/pull/17674)
- `Env` retention span in `das.CurrentNeeds` bounding envelope backfill to `max(gloasStart, MIN_EPOCHS_FOR_BLOCK_REQUESTS floor)`; it never inherits `--backfill-oldest-slot`. [[PR]](https://github.com/OffchainLabs/prysm/pull/17675)
- Backfill Gloas execution payload envelopes: a new `batchSyncEnvelopes` stage fetches envelopes by range for revealed slots in each batch, verifies them statelessly (origin-state key snapshot with a `BUILDER_INDEX_SELF_BUILD` proposer-key path and a builder-registry `deposit_epoch` gate, block/bid binding, batched BLS over `DOMAIN_BEACON_BUILDER`, and a locally computed execution block hash checked against the bid, with no EL dependency), and persists them blinded alongside the blocks. [[PR]](https://github.com/OffchainLabs/prysm/pull/17394)
- Metrics: `backfill_envelopes_download_count`, `backfill_envelopes_verified_count`, `backfill_envelope_slots_skipped` (by reason: `sig_unverifiable`, `peer_exhausted`, `tail_unresolved`, `db_failed`), and `backfill_envelope_conflicts_kept`. [[PR]](https://github.com/OffchainLabs/prysm/pull/17394)

### Changed

- Use the read-only head state when validating attester and proposer slashings from gossip. [[PR]](https://github.com/OffchainLabs/prysm/pull/17716)
- Stop reading a blocks-by-range response after the requested number of blocks, or `MAX_REQUEST_BLOCKS`, and return the blocks read so far. [[PR]](https://github.com/OffchainLabs/prysm/pull/17717)
- Replace the per-fork state constructors `state_native.InitializeFromProto[Unsafe]<Fork>` with the generic `state_native.New` and `state_native.NewUnsafe`. Replace the per-fork `state_native.ProtobufBeaconState<Fork>` extractors with the generic `state_native.ContainerFrom`. [[PR]](https://github.com/OffchainLabs/prysm/pull/17659)
- Rename `BeaconState.ToProto` and `BeaconState.ToProtoUnsafe` to `ToContainer` and `ToContainerUnsafe`. They return the hand-written state container, not a protobuf message. [[PR]](https://github.com/OffchainLabs/prysm/pull/17666)
- Updated `go-libp2p` to `v0.51.0` and `go-libp2p-pubsub` to `v0.19.0`. [[PR]](https://github.com/OffchainLabs/prysm/pull/17769)
- `validator slashing-protection-history import` now creates the validator database in `--datadir` when none exists, so the history can be imported on a new machine before the validator first starts. [[PR]](https://github.com/OffchainLabs/prysm/pull/17700)
- Use randomized aggregation in gossip batch signature verification. [[PR]](https://github.com/OffchainLabs/prysm/pull/17763)
- Partial data columns (cell-level PeerDAS dissemination) are now disabled by default: `--disable-partial-data-columns` defaults to `true`. Use `--disable-partial-data-columns=false` to enable them. [[PR]](https://github.com/OffchainLabs/prysm/pull/17810)
- Share the expected proposer computation across all data column sidecars of a block, instead of retrieving a verifying state for each sidecar. [[PR]](https://github.com/OffchainLabs/prysm/pull/17776)
- Validator client: refuse to sign a block or attestation data that the beacon node returned for another slot than the duty slot. [[PR]](https://github.com/OffchainLabs/prysm/pull/17820)
- Validator client: when the complete slashing protection database prunes old proposals or attestations, raise the EIP-3076 lowest signed slot / source / target watermarks to the pruning cutoff. [[PR]](https://github.com/OffchainLabs/prysm/pull/17820)
- Validator client: compute signature domains locally with the gRPC transport, as the REST transport already does. [[PR]](https://github.com/OffchainLabs/prysm/pull/17818)
- Cache one aggregate public key per beacon committee when the committee cache is filled. [[PR]](https://github.com/OffchainLabs/prysm/pull/17799)
- Ignore, instead of reject, `voluntary_exit` gossip when the validator has already initiated exit or has pending partial withdrawals. [[PR]](https://github.com/OffchainLabs/prysm/pull/17798)
- Check the `voluntary_exit` gossip exit epoch against the wall clock, with the `MAXIMUM_GOSSIP_CLOCK_DISPARITY` allowance, instead of the head state epoch. [[PR]](https://github.com/OffchainLabs/prysm/pull/17798)

### Removed

- Remove dead `!go1.20` fallback in `bytesutil` and `go1.18` build tags on fuzz tests. `go.mod` requires Go 1.26. [[PR]](https://github.com/OffchainLabs/prysm/pull/17797)

### Fixed

- Builder circuit breaker no longer erases relay associations observed while inactive builders are being dropped. [[PR]](https://github.com/OffchainLabs/prysm/pull/17714)
- Web3signer: Return the status-specific error (400, 404, 412 slashing protection, 500) and log the failed request again. A failed request dump no longer replaces the error or leaks the response body. [[PR]](https://github.com/OffchainLabs/prysm/pull/17708)
- Fixed the Gloas shared field reference count (14 to 13) to match the fields the Gloas state shares. [[PR]](https://github.com/OffchainLabs/prysm/pull/17710)
- Remove support for `/eth/v1/beacon/states/{state_id}/validator_count` which is a non-standard Beacon API. [[PR]](https://github.com/OffchainLabs/prysm/pull/16525)
- Make `committee_index` optional for `GET /eth/v1/validator/attestation_data` at every fork, as the Beacon API spec marks it deprecated and not required. [[PR]](https://github.com/OffchainLabs/prysm/pull/17718)
- From Gloas onwards, the SSE `payload_attributes` event encodes `PayloadAttributesV4`, which includes `slot_number` and `target_gas_limit`. [[PR]](https://github.com/OffchainLabs/prysm/pull/17720)
- Encode `ptc_window` in the Gloas beacon state JSON as an array of arrays of validator indices, as the beacon API spec defines. [[PR]](https://github.com/OffchainLabs/prysm/pull/17719)
- Verify payload attestation message signatures before broadcasting in the `POST /eth/v1/beacon/pool/payload_attestations` handler and the gRPC `SubmitPayloadAttestation` endpoint, instead of only checking that the signature bytes parse. [[PR]](https://github.com/OffchainLabs/prysm/pull/17363)
- `--suggested-gas-limit` now sets the default gas limit when `--proposer-settings-file` or `--proposer-settings-url` loads a version 2 settings file. Before, a v2 source dropped the flag and the validator client used the network default gas limit. The flag also overrides per-key gas limits, as it does for version 1 files. [[PR]](https://github.com/OffchainLabs/prysm/pull/17725)
- Send the `voluntary_exit` operation event when a voluntary exit is submitted through the REST API, to match the gRPC path. [[PR]](https://github.com/OffchainLabs/prysm/pull/17711)
- Data column sidecar fetching skips peers whose chain state is unknown instead of failing the whole request. [[PR]](https://github.com/OffchainLabs/prysm/pull/17728)
- Send the `attestation` operation event when a validator client submits an aggregate through the REST or gRPC API, to match the gossip path. The validator monitor now also sees these aggregates. [[PR]](https://github.com/OffchainLabs/prysm/pull/17713)
- Add nil checks to the block JSON converters for all forks (phase0 through Heze) so a missing `Eth1Data`, `SyncAggregate` or `SignedExecutionPayloadBid` in a Gloas/Heze block body, or a `null` entry in `deposits` or `execution_payload.withdrawals`, returns a decode error instead of panicking. [[PR]](https://github.com/OffchainLabs/prysm/pull/17737)
- `POST /eth/v1/validator/duties/ptc/{epoch}` returns 400 for the Gloas fork epoch until the fork is within `MAXIMUM_GOSSIP_CLOCK_DISPARITY`, instead of 200 with empty duties. [[PR]](https://github.com/OffchainLabs/prysm/pull/17743)
- Reject data column sidecars received over RPC whose context bytes do not match the fork of the sidecar's slot. [[PR]](https://github.com/OffchainLabs/prysm/pull/17736)
- Ignore a gossiped sync committee contribution only when a seen contribution already has all of its aggregation bits, per the Altair p2p spec. Before, Prysm ignored any contribution whose bits overlapped a seen one. [[PR]](https://github.com/OffchainLabs/prysm/pull/17745)
- Fixed backfill never completing when the last two batches download out of order and import in one pass. [[PR]](https://github.com/OffchainLabs/prysm/pull/17635)
- Validator client: without `--keymanager-token-file`, write the Keymanager API auth token to the wallet directory set with `--wallet-dir`, instead of always to the default wallet directory. [[PR]](https://github.com/OffchainLabs/prysm/pull/17750)
- Ask for the block of an attestation with an unknown block root from the peers that sent us such attestations. [[PR]](https://github.com/OffchainLabs/prysm/pull/17754)
- Close an outbound connection that was skipped because the peer disconnected less than a second ago. [[PR]](https://github.com/OffchainLabs/prysm/pull/17758)
- `GET /eth/v1/node/peers/{peer_id}` no longer returns a 500 for peers without an ENR, such as static peers. [[PR]](https://github.com/OffchainLabs/prysm/pull/17758)
- Use Gloas light-client types for P2P gossip decoding and topic mappings from the Gloas fork onward. [[PR]](https://github.com/OffchainLabs/prysm/pull/17773)
- Return one blob per requested versioned hash from `GET /eth/v1/beacon/blobs/{block_id}` when a block repeats a commitment, using the first matching index, per beacon-APIs#676. [[PR]](https://github.com/OffchainLabs/prysm/pull/17802)
- `validator accounts voluntary-exit` and `prysmctl validator exit`: Detect the network from the beacon node to print the right beaconcha.in tracking URLs (e.g. `hoodi.beaconcha.in` on Hoodi), instead of relying on the `--<network>` flag. No URL is printed on networks not tracked by beaconcha.in. [[PR]](https://github.com/OffchainLabs/prysm/pull/17759)
- `validator accounts voluntary-exit` and `prysmctl validator exit`: Return an error instead of panicking when the beacon node genesis cannot be retrieved. [[PR]](https://github.com/OffchainLabs/prysm/pull/17759)
- Improved proposer filtering of attestations and payload attestations. [[PR]](https://github.com/OffchainLabs/prysm/pull/17805)
- Fixed the `--disable-ephemeral-log-file` usage text: the debug log file is capped by size (250 MB, with one backup kept), not by 24 hours. [[PR]](https://github.com/OffchainLabs/prysm/pull/17807)
- Validate sync committee messages submitted through `POST /eth/v1/beacon/pool/sync_committees` and the gRPC `SubmitSyncMessage` before broadcast. Prysm now checks the slot, the validator index, sync committee membership, and the signature, and returns 400 with per-index failures for invalid messages instead of gossiping them. [[PR]](https://github.com/OffchainLabs/prysm/pull/17792)
- hdiff: `ApplyDiff` now rejects a diff whose prefix-drop index (pending deposits, pending partial withdrawals, pending consolidations, builder pending withdrawals) or builder index exceeds the source length, instead of panicking with a slice-bounds error or appending nil builders. [[PR]](https://github.com/OffchainLabs/prysm/pull/17784)
- Accept light-client gossip across fork boundaries using the attested header's fork digest. [[PR]](https://github.com/OffchainLabs/prysm/pull/17801)
- Stop logging `Could not notify event feed of new chain head{_v2}` errors right after a checkpoint sync, while the head is still in the origin epoch. [[PR]](https://github.com/OffchainLabs/prysm/pull/17815)
- REST validator client with multiple beacon nodes: wait for sync no longer blocks when the first beacon node is syncing and another one is synced. [[PR]](https://github.com/OffchainLabs/prysm/pull/17806)
- REST validator client with multiple beacon nodes: the doppelganger check no longer fails when the first beacon node is syncing and another one is synced. [[PR]](https://github.com/OffchainLabs/prysm/pull/17806)
- REST validator client with multiple beacon nodes: aggregation no longer fails when the first beacon node is optimistic and another one is synced and not optimistic. [[PR]](https://github.com/OffchainLabs/prysm/pull/17806)
- REST validator client with multiple beacon nodes: the doppelganger check uses the head of a synced beacon node instead of the head of the first beacon node. [[PR]](https://github.com/OffchainLabs/prysm/pull/17806)
- REST validator client with multiple beacon nodes: the doppelganger liveness check prefers a beacon node reporting a validator as live, instead of the first beacon node to answer. [[PR]](https://github.com/OffchainLabs/prysm/pull/17806)
- Register light-client P2P RPC handlers on Deneb and later forks when light-client support is enabled, and retain them across fork transitions. [[PR]](https://github.com/OffchainLabs/prysm/pull/17821)
- Backfill: request again the blocks a peer left out at the beginning of a `BlocksByRange` response, instead of stalling until a restart. [[PR]](https://github.com/OffchainLabs/prysm/pull/17808)
- Return an error from `slots.StartTime` when a slot's start time overflows `time.Duration`, instead of wrapping around to a time in the past. `slots.SinceSlotStart` now uses the same check. [[PR]](https://github.com/OffchainLabs/prysm/pull/17822)
- Walk ancestors with a loop instead of recursion when `Ancestor` falls back to the DB, so stack use no longer grows with the number of blocks walked. [[PR]](https://github.com/OffchainLabs/prysm/pull/17823)
- Fix a nil pointer panic when serving a `BeaconBlocksByRange` request that starts at slot 0 after `--beacon-db-pruning` deleted the genesis block. [[PR]](https://github.com/OffchainLabs/prysm/pull/17817)
- PTC duties `dependent_root` for the Gloas fork epoch is now the block root at `compute_start_slot_at_epoch(epoch) - 1`, per [beacon-APIs#671](https://github.com/ethereum/beacon-APIs/pull/671). This also fixes a genesis root returned when `GLOAS_FORK_EPOCH` is 1. [[PR]](https://github.com/OffchainLabs/prysm/pull/17785)
- gRPC `GetPTCDuties` rejects the Gloas fork epoch until the fork, the same as the REST endpoint. [[PR]](https://github.com/OffchainLabs/prysm/pull/17785)
- Honor `--enable-light-client=false` instead of enabling light-client support whenever the flag is present. [[PR]](https://github.com/OffchainLabs/prysm/pull/17824)
- Do not send by range requests (blocks, payload envelopes, blob and data column sidecars) to peers whose advertised earliest available slot is above the requested start slot. [[PR]](https://github.com/OffchainLabs/prysm/pull/17770)
- Derive the node ID from the private key, so it is correct before the discovery listener starts and when discovery is disabled. Previously, at startup, the node briefly subscribed to the data column sidecar subnets of the all-zero node ID. [[PR]](https://github.com/OffchainLabs/prysm/pull/17816)
- Reject data column sidecars from future slots in `ReceiveDataColumns`, so they can't move the storage pruning horizon past current data. [[PR]](https://github.com/OffchainLabs/prysm/pull/17830)
- Remove the signature from the debug log of attestations refused by slashing protection. [[PR]](https://github.com/OffchainLabs/prysm/pull/17819)
- Log streaming no longer blocks the logger. Previously, a client of the validator client's `/v2/validator/health/logs/validator/stream` endpoint or of the beacon node's gRPC `Health/StreamBeaconLogs` that stopped reading made every log call wait forever. The process froze: duties stopped, gRPC calls timed out and SIGTERM was ignored. Now, a log line is dropped for a client whose buffer is full. [[PR]](https://github.com/OffchainLabs/prysm/pull/17838)
- Reject gossip messages whose snappy header claims a decoded length larger than the message can expand to. [[PR]](https://github.com/OffchainLabs/prysm/pull/17840)
- Return from `SaveAttestationForPubKey` only after the flush that writes that attestation's slashing protection record, instead of after any batch flush. [[PR]](https://github.com/OffchainLabs/prysm/pull/17834)
- `--api-timeout`: set the default to `0` (no timeout), matching what the beacon node already does when the flag is not set. [[PR]](https://github.com/OffchainLabs/prysm/pull/17842)
- Add a 10 second timeout to the builder (MEV relay) status checks made at start-up and while polling, so an unresponsive relay can no longer block the beacon node from starting. Discovered by Anthropic's OSS Scanner. [[PR]](https://github.com/OffchainLabs/prysm/pull/17832)
- `--min-builder-to-local-difference`: fix the usage string, which was a copy of `--min-builder-bid`'s. The builder bid has to exceed the local block value by at least this many Gwei. [[PR]](https://github.com/OffchainLabs/prysm/pull/17845)
- Release the RPC rate limiter's lock before replying to a rate-limited peer, and set a write deadline on that reply. [[PR]](https://github.com/OffchainLabs/prysm/pull/17828)
- Reject block RPC responses whose context bytes are not the fork digest of the block's slot. [[PR]](https://github.com/OffchainLabs/prysm/pull/17829)
- Make the validator client's startup retry loop observe a cancelled context immediately instead of waiting out the full reconnect backoff first. [[PR]](https://github.com/OffchainLabs/prysm/pull/17597)
- Slashing protection export no longer returns empty data when a key has attestations but no proposer history, so keymanager DELETE `/eth/v1/keystores` no longer returns `"null"` slashing protection. [[PR]](https://github.com/OffchainLabs/prysm/pull/17837)
- Skip the missing block index cleanup when a slot range read finds no missing blocks, so `Blocks` no longer commits an empty BoltDB write transaction on every by-range query. [[PR]](https://github.com/OffchainLabs/prysm/pull/17860)
- Read the `tcp6`/`quic6` ENR ports when a peer's selected address is IPv6. [[PR]](https://github.com/OffchainLabs/prysm/pull/17740)
- Advertise `tcp6`/`quic6` in our own ENR when the node has an IPv6 address. [[PR]](https://github.com/OffchainLabs/prysm/pull/17740)

### Security

- Upgrade to Go 1.26.10 to fix CVE-2026-111943 ([Go issue 82345](https://go.dev/issue/82345)). [See golang changelog](https://go.dev/doc/devel/release#go1.26.10). [[PR]](https://github.com/OffchainLabs/prysm/pull/17746)

## [v7.3.1](https://github.com/OffchainLabs/prysm/compare/v7.3.0...v7.3.1) - 2026-10-22

This is a patch release with a single PR to unschedule Hoodi testnet Glamsterdam fork activation. Mainnet operators do not need to update to this release if they are running v7.3.0 already.

For more information about Hoodi testnet fork activation delay, please read the [Ethereum Foundation blog post](https://blog.ethereum.org/2026/10/22/glamsterdam-hoodi-delay) on this topic.

### Changed

- Unschedule the Gloas fork on Hoodi, per https://github.com/eth-clients/hoodi/pull/33. [[PR]](https://github.com/OffchainLabs/prysm/pull/17760)

## [v7.3.0](https://github.com/OffchainLabs/prysm/compare/v7.2.1...v7.3.0) - 2026-10-16

This release schedules the Gloas fork on Hoodi at epoch 132352 (2026-10-26 17:42:48 UTC), with a 200M gas limit from the fork. Hoodi operators must update their beacon nodes and validator clients before then.

On networks that have forked into Gloas, beacon nodes and validator clients must be upgraded together. The V1 `GetExecutionPayloadEnvelope` and `PublishExecutionPayloadEnvelope` gRPC endpoints now return `FAILED_PRECONDITION`, so an older validator client cannot sign envelopes against this beacon node. Pre-Gloas networks are unaffected.

This release also includes fixes that apply to mainnet. We recommend that mainnet operators update their beacon nodes to this release.

Release highlights:

- Gloas fork on Hoodi at epoch 132352, with a 200M gas limit schedule entry. [[PR]](https://github.com/OffchainLabs/prysm/pull/17650)
- Validator client duty-aware shutdown: on SIGINT/SIGTERM the validator client waits up to 8 seconds for the current slot's rewarded duties to finish. A second interrupt stops immediately. `--disable-duty-aware-shutdown` turns it off. [[PR]](https://github.com/OffchainLabs/prysm/pull/17616)
- `--enable-archive` runs the beacon node as an archive node. It backfills blocks to `--archive-origin-state` (genesis by default) and regenerates every historical state. [[PR]](https://github.com/OffchainLabs/prysm/pull/17292)
- Checkpoint sync from an unfinalized checkpoint. [[PR]](https://github.com/OffchainLabs/prysm/pull/17559)
- Gloas builder circuit breaker per direct connection endpoint, with new `--builder-*` failure and blacklist flags. [[PR]](https://github.com/OffchainLabs/prysm/pull/17540)
- New Beacon API endpoints for Gloas: `ptc`, `proposer_preferences`, `builder_pending_withdrawals` and `builder_pending_payments`. See the Added section below.
- P2P fixes. See the Fixed section below.
- `--dev`, `--holesky`, the terminal total difficulty and block hash override flags, and several flag aliases are deprecated. They still work. [[PR]](https://github.com/OffchainLabs/prysm/pull/17686)
- Consensus spec v1.7.0-beta.4. [[PR]](https://github.com/OffchainLabs/prysm/pull/17664)

### Added

- Add `beacon_payload_gas_limit` and `beacon_payload_gas_used` metrics, set from each received execution payload (block body before Gloas, payload envelope from Gloas). [[PR]](https://github.com/OffchainLabs/prysm/pull/17634)
- Log the gas utilization in the `Synced execution payload envelope` log. [[PR]](https://github.com/OffchainLabs/prysm/pull/17634)
- Validator client: duty-aware shutdown. On SIGINT/SIGTERM, postpone the shutdown until the rewarded duties (attestation, sync committee message, block proposal) of the current slot are done, and either at least 3 seconds are left before the next slot or the next slot has no rewarded duty, so that a quick restart does not miss any rewarded duty. The shutdown is postponed by at most 8 seconds. A second interrupt stops immediately. Use `--disable-duty-aware-shutdown` to opt out. [[PR]](https://github.com/OffchainLabs/prysm/pull/17616)
- Broadcast a pending block on the fork digest of its own slot instead of the current fork's, so a block resolved from the pending queue after a fork transition is not sent on a topic where peers cannot decode it. [[PR]](https://github.com/OffchainLabs/prysm/pull/17543)
- Support for checkpoint syncing from an unfinalized checkpoint. [[PR]](https://github.com/OffchainLabs/prysm/pull/17559)
- Added `GET /eth/v1/beacon/states/{state_id}/builder_pending_withdrawals` and `GET /eth/v1/beacon/states/{state_id}/builder_pending_payments` Beacon API endpoints for Gloas states ([beacon-APIs#655](https://github.com/ethereum/beacon-APIs/pull/655)). [[PR]](https://github.com/OffchainLabs/prysm/pull/17627)
- Gloas builder circuit breaker now tracks which builder indices each direct connection endpoint serves. [[PR]](https://github.com/OffchainLabs/prysm/pull/17540)
- New beacon flags `--builder-allowed-failures`, `--builder-critical-failures`, `--builder-blacklist-period`, `--builder-critical-blacklist-period`, `--builder-relay-blacklist-period`, `--builder-failure-backoff-period` and `--builder-critical-failed-builders`. [[PR]](https://github.com/OffchainLabs/prysm/pull/17540)
- New `--disable-builder-relay-circuit-breaker` flag to turn endpoint tracking off, and `builder_relays_banned_count` / `builder_collateral_blacklisted_count` metrics. [[PR]](https://github.com/OffchainLabs/prysm/pull/17540)
- From Gloas onwards, the SSE `block` event includes `builder_index` and `block_hash` from the block's execution payload bid, per beacon-APIs#641. [[PR]](https://github.com/OffchainLabs/prysm/pull/17628)
- Add `safe_block_hash` and `finalized_block_hash` to the `payload_attributes` SSE event from Gloas onwards, per [beacon-APIs #638](https://github.com/ethereum/beacon-APIs/pull/638). [[PR]](https://github.com/OffchainLabs/prysm/pull/17640)
- Add `GET /eth/v1/beacon/states/{state_id}/ptc` endpoint returning the payload timeliness committee for a slot, with JSON and SSZ responses, per [beacon-APIs #657](https://github.com/ethereum/beacon-APIs/pull/657). [[PR]](https://github.com/OffchainLabs/prysm/pull/17641)
- `--enable-archive` turns the node into an archive node: it backfills blocks down to `--archive-origin-state` (genesis by default) and regenerates every historical state into the state-diff tree. Implies `--enable-state-diff` and `--enable-backfill`. [[PR]](https://github.com/OffchainLabs/prysm/pull/17292)
- Custom types for more compact representation (marshaled ssz byte slice) of ExecutionPayload.Transactions. [[PR]](https://github.com/OffchainLabs/prysm/pull/17584)
- `GetExecutionPayloadEnvelopeV2` and `PublishExecutionPayloadEnvelopeV2` gRPC endpoints using these new types. [[PR]](https://github.com/OffchainLabs/prysm/pull/17584)
- Schedule the Gloas fork on Hoodi at epoch 132352 (2026-10-26 17:42:48 UTC) with a 200M gas limit schedule entry. [[PR]](https://github.com/OffchainLabs/prysm/pull/17650)
- Add `HEZE_FORK_VERSION` and `HEZE_FORK_EPOCH` config placeholders for the Heze fork, set to far-future on all networks, so upcoming Heze features (EIP-7805, EIP-8015, EIP-8365) can be gated on the fork epoch. [[PR]](https://github.com/OffchainLabs/prysm/pull/17678)
- Added `GET /eth/v1/beacon/proposer_preferences` Beacon API endpoint to retrieve known signed proposer preferences ([beacon-APIs#659](https://github.com/ethereum/beacon-APIs/pull/659)). [[PR]](https://github.com/OffchainLabs/prysm/pull/17638)

### Changed

- `BeaconState*` (Phase0 through Gloas), `HistoricalBatch`, `SigningData`, `ForkData`, `DepositMessage` and `PowBlock` in `proto/prysm/v1alpha1` are now hand-written SSZ structs and no longer implement `proto.Message`. Use `.Copy()` and `equality.DeepEqual` instead of `proto.Clone` and `proto.Equal`. On-disk and wire formats are unchanged. [[PR]](https://github.com/OffchainLabs/prysm/pull/17535)
- `StateSummary`, `PendingAttestation` and `SyncAggregatorSelectionData` moved out of the deleted `beacon_state.proto` into `beacon_core_types.proto`, `attestation.proto` and `sync_committee.proto` (same Go package, field numbers and wire format). [[PR]](https://github.com/OffchainLabs/prysm/pull/17535)
- Request Gloas builder-API execution payload bids in parallel with the local payload. [[PR]](https://github.com/OffchainLabs/prysm/pull/17607)
- Fall back to the best of the builder-API bid and the cached P2P bid when the local payload is unavailable during a Gloas proposal. [[PR]](https://github.com/OffchainLabs/prysm/pull/17607)
- Align `data_column_sidecars_by_range` batch sizing with the blocks and blob sidecars by range handlers. [[PR]](https://github.com/OffchainLabs/prysm/pull/17631)
- Reworded the validator client warning for builders with no `max_execution_payment` to state the default of 0 and that their bids may lose to the local payload. [[PR]](https://github.com/OffchainLabs/prysm/pull/17630)
- Consolidate the Gloas envelope-matching helpers into `BlockBuiltOnParentEnvelope`. The initial-sync fetcher consistency check now also requires the envelope's beacon block root to equal the block's parent root. [[PR]](https://github.com/OffchainLabs/prysm/pull/17541)
- Replace the per-call `Broadcasted data column sidecars` debug log with a `Broadcasted data column sidecars summary` log, aggregated per block root and emitted once no column was broadcast for this root during 100 ms. [[PR]](https://github.com/OffchainLabs/prysm/pull/17642)
- Decode gossiped beacon blocks under the block validation lock. [[PR]](https://github.com/OffchainLabs/prysm/pull/17647)
- Decode gossiped execution payload envelopes under a validation lock. [[PR]](https://github.com/OffchainLabs/prysm/pull/17647)
- Remove the experimental status of the `--enable-state-diff` flag. [[PR]](https://github.com/OffchainLabs/prysm/pull/17657)
- `ExecutionPayloadGloas.transactions` is now a `ProgressiveTransactionList` under a new protobuf field tag; tag 14 is reserved. Any external code that imports ExecutionPayload and interacts with the Transactions field expecting a [][]byte will need to be updated. [[PR]](https://github.com/OffchainLabs/prysm/pull/17584)
- Note: Validator clients and beacon nodes must be upgraded together on networks that have forked into Gloas networks; pre-Gloas networks are unaffected. The V1 `GetExecutionPayloadEnvelope` and `PublishExecutionPayloadEnvelope` gRPC endpoints now return `FAILED_PRECONDITION`. A validator client that still calls them predates the new encoding and would otherwise sign envelopes with an empty transaction list. [[PR]](https://github.com/OffchainLabs/prysm/pull/17584)
- Remove the `MAX_DATA_COLUMN_SIDECAR_SIZE` and `MAX_PARTIAL_DATA_COLUMN_SIDECAR_SIZE` presets dropped by the spec. [[PR]](https://github.com/OffchainLabs/prysm/pull/17532)
- Prettify `--help`. [[PR]](https://github.com/OffchainLabs/prysm/pull/17689)
- Bump consensus spec to v1.7.0-beta.4. [[PR]](https://github.com/OffchainLabs/prysm/pull/17664)
- Doppelganger: Remove the `enable-doppelganger` feature flag warning, log the startup check at info level, and log its duration when done. [[PR]](https://github.com/OffchainLabs/prysm/pull/17696)
- Update gossip payload envelope signature verification. [[PR]](https://github.com/OffchainLabs/prysm/pull/17652)

### Deprecated

- Deprecate the `--dev` beacon node flag. It still works, and is now listed in the deprecated section of the help. [[PR]](https://github.com/OffchainLabs/prysm/pull/17686)
- Deprecate the beacon node flag aliases `--subscribe-all-data-subnets`, `--enable-experimental-backfill`, `--extend-blob-retention-epoch` and `--max-goroutines`. They still work, and are now listed in the deprecated section of the help. [[PR]](https://github.com/OffchainLabs/prysm/pull/17686)
- Deprecate the `--holesky` flag, as the Holesky testnet has been shut down. It still works, and is now listed in the deprecated section of the beacon node and validator client help. [[PR]](https://github.com/OffchainLabs/prysm/pull/17686)
- Deprecate the `--terminal-total-difficulty-override`, `--terminal-block-hash-override` and `--terminal-block-hash-epoch-override` flags, as the merge is complete. They still work, and are now listed in the deprecated section of the help. [[PR]](https://github.com/OffchainLabs/prysm/pull/17686)

### Removed

- `proto/prysm/v1alpha1/beacon_state.proto` and the unused `CheckPtInfo` message. [[PR]](https://github.com/OffchainLabs/prysm/pull/17535)
- Removed the `tools/beacon-fuzz` state map generator. It only existed to package beacon states for the Fuzzit service, which shut down in 2020, and nothing in the repository used it. [[PR]](https://github.com/OffchainLabs/prysm/pull/17582)
- Removed the `tools/unencrypted-keys-gen` and `tools/interop/convert-keys` interop key tools. The validator no longer accepts the unencrypted keys JSON they produced, and the interop keymanager was removed in #17164. [[PR]](https://github.com/OffchainLabs/prysm/pull/17583)

### Fixed

- REST validator client: no longer drop an attestation or a sync committee message when no beacon node answers before the attestation due time. A slow answer is now used instead of no answer at all. [[PR]](https://github.com/OffchainLabs/prysm/pull/17620)
- Do not treat a missing signing root as the all-zero signing root when converting a minimal slashing protection database into a complete one, or when exporting proposal history. [#17516](https://github.com/OffchainLabs/prysm/issues/17516). [[PR]](https://github.com/OffchainLabs/prysm/pull/17522)
- Do not blacklist a public key when an EIP-3076 interchange file lists the same attestation twice without a signing root, or when the same file is imported twice. [#17516](https://github.com/OffchainLabs/prysm/issues/17516). [[PR]](https://github.com/OffchainLabs/prysm/pull/17522)
- Apply the `MAXIMUM_GOSSIP_CLOCK_DISPARITY` allowance to Gloas payload attestation, bid, and proposer preferences gossip slot checks. [[PR]](https://github.com/OffchainLabs/prysm/pull/17576)
- Fix `GetAttestationData` returning the pre-import head root with the post-import payload bit when a request arrives during block import. [[PR]](https://github.com/OffchainLabs/prysm/pull/17633)
- Validator client: at the first slot of an epoch, the duties of the slot used the deadline of the last slot of the epoch instead of the deadline of the slot. [[PR]](https://github.com/OffchainLabs/prysm/pull/17637)
- Checkpoint sync no longer makes justified == finalized. [[PR]](https://github.com/OffchainLabs/prysm/pull/17559)
- `SaveOrigin` now verifies that the origin block matches the origin state's `latest_block_header` rather than trusting the pair. [[PR]](https://github.com/OffchainLabs/prysm/pull/17559)
- Trim whitespace when parsing `Accept` header media types for SSZ responses, so types listed after a comma and space (e.g. `application/json;q=0, application/octet-stream`) are no longer ignored. [[PR]](https://github.com/OffchainLabs/prysm/pull/17651)
- Update execution payload envelopes by-range request handling. [[PR]](https://github.com/OffchainLabs/prysm/pull/17655)
- Settle the builder payment before processing the parent execution requests. [[PR]](https://github.com/OffchainLabs/prysm/pull/17661)
- Backfill no longer gets stuck on a Gloas block whose payload is empty: data availability is not checked for columns that were never downloaded. [[PR]](https://github.com/OffchainLabs/prysm/pull/17632)
- Backfill no longer gets stuck when the last block of a batch is a Gloas block with an empty payload: whether its payload was revealed is now decided once its child is known. [[PR]](https://github.com/OffchainLabs/prysm/pull/17632)
- Clear every pending builder payment of a slashed proposer from both slashing paths. [[PR]](https://github.com/OffchainLabs/prysm/pull/17662)
- Stop emitting a `chain_reorg` event, log and metrics when a post-Gloas head is re-saved for the same block root because its payload status flipped between empty and full. [[PR]](https://github.com/OffchainLabs/prysm/pull/17534)
- Use the target epoch's shuffling dependent root to decide whether the head state can validate an attestation, so previous-epoch and next-epoch attestations on a compatible branch no longer fall back to state regeneration. [[PR]](https://github.com/OffchainLabs/prysm/pull/17649)
- Read the head state under the same lock as the head root in `GetAttestationData`. [[PR]](https://github.com/OffchainLabs/prysm/pull/17654)
- Build on the empty payload when the PTC majority votes the parent's blob data unavailable. [[PR]](https://github.com/OffchainLabs/prysm/pull/17537)
- Update data column sidecar gossip validation. [[PR]](https://github.com/OffchainLabs/prysm/pull/17653)
- Update `proposer_preferences` gossip validation. [[PR]](https://github.com/OffchainLabs/prysm/pull/17656)
- Update RPC request size checks. [[PR]](https://github.com/OffchainLabs/prysm/pull/17660)
- Fix existing data column files not being indexed by the warm cache on Windows. [[PR]](https://github.com/OffchainLabs/prysm/pull/17615)
- Update partial data column header validation. [[PR]](https://github.com/OffchainLabs/prysm/pull/17685)
- Subtract same-payload withdrawals from the builder balance in the builders sweep. [[PR]](https://github.com/OffchainLabs/prysm/pull/17663)
- Enforce LMD/FFG vote consistency for block and pool attestations before applying them to fork choice. [[PR]](https://github.com/OffchainLabs/prysm/pull/17539)
- Initial sync now marks a Gloas block's payload as present only after it verifies that block's payload envelope. A batch with an envelope that matches none of its blocks is rejected. [[PR]](https://github.com/OffchainLabs/prysm/pull/17566)
- REST validator client: pad or truncate the block graffiti to 32 bytes. Before, graffiti from proposer settings or the keymanager API that was not 32 bytes caused a 400 and a missed proposal. [[PR]](https://github.com/OffchainLabs/prysm/pull/17693)
- Reject graffiti longer than 32 bytes in the keymanager API `POST /eth/v1/validator/{pubkey}/graffiti` with status 400. Before, the value was stored and then truncated or rejected at proposal time. [[PR]](https://github.com/OffchainLabs/prysm/pull/17695)
- REST validator client: request sync committee duties for the epoch of `slot + 1`, so that the last slot of a sync committee period uses the next committee, the same as gRPC. [[PR]](https://github.com/OffchainLabs/prysm/pull/17699)
- Validator client over the REST API now signs voluntary exits with the Capella fork version after Deneb (EIP-7044). Before, the beacon node rejected these exits with "signature did not verify". [[PR]](https://github.com/OffchainLabs/prysm/pull/17692)

## [v7.2.1](https://github.com/OffchainLabs/prysm/compare/v7.2.0...v7.2.1) - 2026-10-05

This release focuses on Gloas builder configuration in the validator client. If you are testing Gloas builders, update to this release so your builder auth configuration is read correctly: proposer settings files now take builder `auth_data` and `builder_pubkeys` as 0x-hex, matching the keymanager API, instead of base64.

Partial data columns are now on by default: data columns are gossiped at the cell level, so nodes can send and receive the cells they have instead of whole columns. To fall back to full column gossip, use `--disable-partial-data-columns`. `--partial-data-columns` is deprecated and has no effect.

This release also adds the Sepolia `GAS_LIMIT_SCHEDULE`, so validators default to a 200M gas limit from the Sepolia Gloas fork (epoch 353024, October 6, 2026, 13:53:36 UTC). This needs no action. To use a different gas limit, set `gas_limit` in your proposer settings, set it through the keymanager API, or use `--suggested-gas-limit`.

Release highlights:

- Partial data columns (cell-level PeerDAS dissemination) are on by default. `--disable-partial-data-columns` turns them off. `--partial-data-columns` is deprecated and has no effect. [[PR]](https://github.com/OffchainLabs/prysm/pull/17545)
- Proposer settings files take builder `auth_data` and `builder_pubkeys` (renamed from `pubkeys`) as 0x-hex instead of base64, matching the keymanager API. Review your builder settings before updating. [[PR]](https://github.com/OffchainLabs/prysm/pull/17593)
- The default builder `auth_data` is derived from the builder URL's hostname instead of the full URL, per builder-specs#168. Builder URLs without a hostname are rejected. [[PR]](https://github.com/OffchainLabs/prysm/pull/17511)
- New validator client flags `--builder-urls`, `--builder-min-bid`, `--builder-boost-factor` and `--builder-max-execution-payment` configure Gloas builders for all validators. Builder auth data can be appended to a URL as a `#0x...` hex fragment. [[PR]](https://github.com/OffchainLabs/prysm/pull/17519)
- `--builder-bid-timeout` on the beacon node sets how long to wait for builder bids. The default wait is now 600ms, up from 300ms. [[PR]](https://github.com/OffchainLabs/prysm/pull/17551)
- Sepolia `GAS_LIMIT_SCHEDULE`: 200M gas limit at epoch 353024. `--suggested-gas-limit` now also applies from Gloas on, where it overrides the schedule. [[PR]](https://github.com/OffchainLabs/prysm/pull/17609) [[PR]](https://github.com/OffchainLabs/prysm/pull/17519)
- Gloas fixes, including block production for the first Gloas block and historical state replay when hierarchical diffs are missing. See the Fixed section below.

### Added

- Added support for Gloas Partial Columns. [[PR]](https://github.com/OffchainLabs/prysm/pull/17348)
- Add `--builder-bid-timeout` flag to the beacon node, making the time spent waiting for execution payload bids from builder relays configurable. Only effective from the Gloas fork onward. [[PR]](https://github.com/OffchainLabs/prysm/pull/17551)
- Gloas-compatible light-client proof generation for progressive SSZ containers. [[PR]](https://github.com/OffchainLabs/prysm/pull/17506)
- Validator client flags `--builder-urls`, `--builder-min-bid`, `--builder-boost-factor` and `--builder-max-execution-payment` to configure Gloas builders for all validators from the command line. Builder auth data can be appended to a URL as a `#0x...` hex fragment. Before Gloas a non-empty `--builder-urls` list also enables builder registration. Default builder settings, from these flags or a settings file, apply per run; a restart without them does not carry them over from the validator DB. [[PR]](https://github.com/OffchainLabs/prysm/pull/17519)
- Gloas: reject proposer preferences whose dependent block is after the shuffling dependent slot. [[PR]](https://github.com/OffchainLabs/prysm/pull/17484)
- Add Gloas light-client protobuf and SSZ types, wrappers, and fork-specific branch accessors. [[PR]](https://github.com/OffchainLabs/prysm/pull/17558)
- Sepolia `GAS_LIMIT_SCHEDULE`: 200M gas limit at epoch 353024 (Gloas fork), matching eth-clients/sepolia. [[PR]](https://github.com/OffchainLabs/prysm/pull/17609)

### Changed

- Derive the default builder `auth_data` from the builder URL's hostname instead of the full URL bytes, per builder-specs#168. [[PR]](https://github.com/OffchainLabs/prysm/pull/17511)
- Reject builder URLs without a hostname (`https://:8080`) or with a non-ASCII one. Internationalized hostnames must be punycode-encoded. [[PR]](https://github.com/OffchainLabs/prysm/pull/17511)
- Marshal states directly behind their DB version key when saving, removing one full copy of the state bytes per save. [[PR]](https://github.com/OffchainLabs/prysm/pull/17518)
- Return 400 instead of 500 from `GET /eth/v1/beacon/blinded_blocks/{block_id}` for Gloas blocks, and from `GET /eth/v3/validator/blocks/{slot}` for Gloas slots, per beacon-APIs#651. [[PR]](https://github.com/OffchainLabs/prysm/pull/17549)
- Increase the default Gloas builder bid wait from 300ms to 600ms. [[PR]](https://github.com/OffchainLabs/prysm/pull/17551)
- `GetFeeRecipientByPubKey` now reads the proposer preferences cache instead of the beacon DB. `PrepareBeaconProposer` has written to that cache rather than the DB for some time, so the endpoint returned the default fee recipient on any node that never ran an older Prysm. [[PR]](https://github.com/OffchainLabs/prysm/pull/17515)
- Cell-level dissemination for PeerDAS data columns (partial data columns) is now enabled by default. Use `--disable-partial-data-columns` to fall back to full column gossip. [[PR]](https://github.com/OffchainLabs/prysm/pull/17545)
- Deprecated `--partial-data-columns`; partial data columns are now the default, so the flag is a no-op. [[PR]](https://github.com/OffchainLabs/prysm/pull/17545)
- Reuse cached level-zero state-diff snapshots when their slot matches the requested snapshot, avoiding a database read. [[PR]](https://github.com/OffchainLabs/prysm/pull/17561)
- `--suggested-gas-limit` sets the default gas limit from the Gloas fork onward as well, where it overrides the network gas limit schedule (EIP-8261); remove the flag to follow the schedule. The validator client warns at startup when the flag is set on a network with Gloas scheduled, and when the value exceeds the highest scheduled gas limit. Like the builder defaults, the default gas limit applies per run. [[PR]](https://github.com/OffchainLabs/prysm/pull/17519)
- Made state diff cache anchors slot aware, so it's possible to identify slot missmatch before decompressing. [[PR]](https://github.com/OffchainLabs/prysm/pull/17573)
- Updated `go-libp2p-pubsub` to `v0.18.0`. [[PR]](https://github.com/OffchainLabs/prysm/pull/17579)
- Avoid rescanning appended values in multi-value slices by using cached per-object lengths. [[PR]](https://github.com/OffchainLabs/prysm/pull/17591)
- Skip payloads the execution client no longer has when serving Gloas execution payload envelopes by root instead of failing the whole request. [[PR]](https://github.com/OffchainLabs/prysm/pull/17526)
- Use EL validation instead of forkchoice for optimistic status of incoming payload. [[PR]](https://github.com/OffchainLabs/prysm/pull/17600)
- Refreshed `.well-known/security.txt`: the security contact is now prysm@offchainlabs.com, two stale PGP keys were removed, and an `Expires` field was added as required by RFC 9116. [[PR]](https://github.com/OffchainLabs/prysm/pull/17611)
- Check required hierarchical diff records before loading full snapshots to avoid repeated large decodes while searching for available historical states. [[PR]](https://github.com/OffchainLabs/prysm/pull/17590)

### Deprecated

- `--disable-registration-cache` is deprecated and now has no effect. The validator registration cache is always used; registrations are no longer persisted to the beacon DB. [[PR]](https://github.com/OffchainLabs/prysm/pull/17515)

### Removed

- Removed the unreachable validator registration and fee recipient beacon DB paths: `RegistrationByValidatorID`, `SaveRegistrationsByValidatorIDs`, `FeeRecipientByValidatorID`, `SaveFeeRecipientsByValidatorIDs`, and the `registration` and `fee-recipient` buckets. [[PR]](https://github.com/OffchainLabs/prysm/pull/17515)
- Removed the `tools/eth1exporter` address balance Prometheus exporter. It was unrelated to beacon chain eth1data handling, had no build, CI, or deployment wiring outside a manual Bazel image target, and defaulted to the retired Holesky endpoint. [[PR]](https://github.com/OffchainLabs/prysm/pull/17581)

### Fixed

- Join every data column topic before broadcasting a proposal's columns, so partial columns on topics the proposer is not subscribed to are actually sent instead of silently reaching no peers. [[PR]](https://github.com/OffchainLabs/prysm/pull/17348)
- Use `PROPOSER_REORG_CUTOFF_BPS` instead of a hardcoded 2s cutoff when deciding to orphan a late head. [[PR]](https://github.com/OffchainLabs/prysm/pull/17538)
- Serve the chain tip's execution payload envelope in `ExecutionPayloadEnvelopesByRange` responses when fork choice selects the tip's full payload variant, per the `PAYLOAD_STATUS_FULL` head condition of consensus-specs#5608. [[PR]](https://github.com/OffchainLabs/prysm/pull/17533)
- The validator client REST server now returns 404 for unknown paths (including unknown `/api/*` paths) instead of an empty 200 when the web UI is disabled. [[PR]](https://github.com/OffchainLabs/prysm/pull/17548)
- Return `204 No Content` from keymanager `DELETE /eth/v1/validator/{pubkey}/graffiti` on success, as required by the keymanager API spec. [[PR]](https://github.com/OffchainLabs/prysm/pull/17547)
- Initialize the finalized dependent root from the startup anchor block's parent root. [[PR]](https://github.com/OffchainLabs/prysm/pull/17536)
- gRPC `GetDuties` and `GetDutiesV2` read dependent roots from the state used for duties, including history before the checkpoint-sync anchor, without forkchoice lookups. [[PR]](https://github.com/OffchainLabs/prysm/pull/17536)
- Fix Windows cross-compilation with Bazel by passing target platform settings to SSZ code generation. [[PR]](https://github.com/OffchainLabs/prysm/pull/17565)
- `--max-health-checks` now exits the validator on the configured number of consecutive failed health checks instead of one check later. Setting `--max-health-checks=1` exits on the first failed check. [[PR]](https://github.com/OffchainLabs/prysm/pull/17570)
- Accept late previous-fork attestations on the current fork's attestation subnet topic. [[PR]](https://github.com/OffchainLabs/prysm/pull/17562)
- Reject Builder-API bids whose block hash equals the parent block hash. [[PR]](https://github.com/OffchainLabs/prysm/pull/17556)
- Apply block-carried PTC votes to every seat the voter holds and skip votes for a block from an earlier slot. [[PR]](https://github.com/OffchainLabs/prysm/pull/17555)
- Reject Gloas data column sidecars by root whose slot does not match the block. [[PR]](https://github.com/OffchainLabs/prysm/pull/17557)
- Reject PTC lookups and payload attestations for pre-Gloas slots at the fork epoch. [[PR]](https://github.com/OffchainLabs/prysm/pull/17531)
- Enforce execution request and payload withdrawal count limits when validating execution payload envelopes. [[PR]](https://github.com/OffchainLabs/prysm/pull/17445)
- Synchronize proposer settings snapshot reads with runtime updates in the validator client. [[PR]](https://github.com/OffchainLabs/prysm/pull/17569)
- Reject Gloas blocks on gossip whose bid does not build on the parent's execution head. [[PR]](https://github.com/OffchainLabs/prysm/pull/17575)
- REST validator client with several beacon nodes: prefer a beacon node that saw the payload when producing a payload attestation. [[PR]](https://github.com/OffchainLabs/prysm/pull/17585)
- REST validator client with several beacon nodes: a lagging beacon node no longer downgrades the tracked head from full to empty. [[PR]](https://github.com/OffchainLabs/prysm/pull/17585)
- Proposer settings files now take builder `auth_data` and `builder_pubkeys` (renamed from `pubkeys`) as 0x-hex instead of base64, matching the keymanager API. [[PR]](https://github.com/OffchainLabs/prysm/pull/17593)
- Keymanager API `GET /eth/v1/validator/{pubkey}/gas_limit` now returns the scheduled network gas limit from Gloas on when the validator has no gas limit of its own, matching what the validator client signs. [[PR]](https://github.com/OffchainLabs/prysm/pull/17601)
- Do not use background context in upgradeToGloas. [[PR]](https://github.com/OffchainLabs/prysm/pull/17608)
- Fix block production for the first Gloas block when its payload ID is not cached. [[PR]](https://github.com/OffchainLabs/prysm/pull/17610)
- Replay historical states from an earlier available state when required hierarchical diffs or snapshots are missing, without treating corrupt records as missing or skipping required ancestors. [[PR]](https://github.com/OffchainLabs/prysm/pull/17590)
- Ignore cached anchors for empty hierarchical diff levels without skipping required ancestor diffs. [[PR]](https://github.com/OffchainLabs/prysm/pull/17590)

## [v7.2.0](https://github.com/OffchainLabs/prysm/compare/v7.1.8...v7.2.0) - 2026-09-25

This release schedules the Gloas fork on the Sepolia testnet at epoch 353024 (October 6, 2026, 13:53:36 UTC). Sepolia operators are required to update to v7.2.0 before the fork, and must also run an execution client that supports the corresponding Amsterdam fork on Sepolia. Gloas is not yet scheduled for Hoodi or mainnet; operators of those networks are encouraged to update per their regular update cadence.

**Sepolia gas limit:** the Sepolia Gloas configuration published upstream on September 24 adds an EIP-8261 `GAS_LIMIT_SCHEDULE` entry that raises the network gas limit to 200M at the fork. That entry landed after this release was cut and is **not included in v7.2.0**, so validators on this release default to a 60M gas limit in their Gloas proposer preferences. Sepolia validators who want to propose with a 200M gas limit must set it explicitly at the option level: add `"gas_limit": "200000000"` to `default_config` (or to a key under `proposer_config`) in a version 2 proposer settings file loaded with `--proposer-settings-file` or `--proposer-settings-url`, or set it through the keymanager API with `POST /eth/v1/validator/{pubkey}/gas_limit`. An explicitly configured gas limit is honored as configured. Note that `--suggested-gas-limit` only applies to pre-Gloas mev-boost registrations and has no effect after the fork. A follow-up release will include the schedule.

Release highlights:

- Gloas fork scheduled on Sepolia at epoch 353024 (October 6, 2026, 13:53:36 UTC). [[PR]](https://github.com/OffchainLabs/prysm/pull/17512)
- Validator client support for Gloas builders: version 2 proposer settings, per-key builder configuration through the keymanager API, the Gloas builder REST endpoints, remote signing (web3signer) of Gloas blocks and a builder circuit breaker. `--with-builder`, `--enable-builder` and `--suggested-gas-limit` only produce legacy (pre-Gloas) mev-boost content and are deprecated.
- Proposer settings loaded from `--proposer-settings-file` or `--proposer-settings-url` now reject unknown keys; review your proposer settings before updating. [[PR]](https://github.com/OffchainLabs/prysm/pull/17498)
- Active-active REST validator client: with `--enable-beacon-rest-api` and several `--beacon-rest-api-provider` nodes, the validator client uses the best suited connected beacon node instead of failing over from a single active node. [[PR]](https://github.com/OffchainLabs/prysm/pull/17075)
- Web3Signer public keys can be polled from the remote signer with `--validators-external-signer-poll-interval`, and keys are tracked per source. [[PR]](https://github.com/OffchainLabs/prysm/pull/17229)
- The fast confirmation rule, behind the `--enable-fast-confirmation` flag. [[PR]](https://github.com/OffchainLabs/prysm/pull/17122)
- The EF bootstrap nodes for mainnet, Sepolia and Hoodi are replaced with the NodeOps bootnode fleet. [[PR]](https://github.com/OffchainLabs/prysm/pull/17474)
- Performance: SSZ marshalling and hash tree roots are now generated by `methodical-ssz`, hashtree is updated to v0.2.6, per-element hash tree roots of large SSZ lists are computed in parallel, and the state-diff (hdiff) path uses sparse validator diffs with less transient memory.
- go-libp2p updated to v0.50.0. [[PR]](https://github.com/OffchainLabs/prysm/pull/17528)
- Numerous bug fixes, including a checkpoint-synced node with `--enable-state-diff` and `--beacon-db-pruning` failing to restart, Electra attestation packing by marginal proposer reward, and beacon API endpoints returning the correct `finalized` flag and `404` instead of `500` for unknown states. See the Fixed section below.

### Added

- progressive merkleization of beacon state. [[PR]](https://github.com/OffchainLabs/prysm/pull/16861)
- Support SSZ-encoded request bodies (`Content-Type: application/octet-stream`) for the `POST /eth/v2/beacon/pool/attestations` endpoint (Electra and later). [[PR]](https://github.com/OffchainLabs/prysm/pull/17234)
- progressive merkleization for expected withdrawals. [[PR]](https://github.com/OffchainLabs/prysm/pull/16885)
- progressive merkleization for builder pending withdrawals. [[PR]](https://github.com/OffchainLabs/prysm/pull/16887)
- progressive merkleization for builders. [[PR]](https://github.com/OffchainLabs/prysm/pull/16896)
- Log when sending FCU with payload attributes on late blocks and trigger an SSE event for the attributes. [[PR]](https://github.com/OffchainLabs/prysm/pull/17262)
- Enforce Web3Signer users to set flags correctly on startup. [[PR]](https://github.com/OffchainLabs/prysm/pull/17226)
- Add AttestationGloas. [[PR]](https://github.com/OffchainLabs/prysm/pull/17258)
- Added IndexedAttestationGloas | AttesterSlashingGloas and replaced usage in codebase. [[PR]](https://github.com/OffchainLabs/prysm/pull/17305)
- Cache the progressive Merkle tree for the Gloas beacon state and its validator/balance field tries, so a hash tree root after a small mutation recomputes only the affected subtrees. [[PR]](https://github.com/OffchainLabs/prysm/pull/17306)
- version guards for beacon state progressive HTR. [[PR]](https://github.com/OffchainLabs/prysm/pull/17336)
- Bash script for automating the version upgrade process. [[PR]](https://github.com/OffchainLabs/prysm/pull/15992)
- Support the optional EIP-8261 `GAS_LIMIT_SCHEDULE` config as the epoch-based default and recommended maximum gas limit for gloas proposer preferences. [[PR]](https://github.com/OffchainLabs/prysm/pull/17339)
- `--builder-header-timeout`: makes the builder `getHeader` timeout (`BUILDER_PROPOSAL_DELAY_TOLERANCE`, previously hardcoded to 1s) configurable. Must be greater than 0. Only effective up to the Fulu fork. [[PR]](https://github.com/OffchainLabs/prysm/pull/17283)
- `--disable-graffiti-client-append` beacon node flag, to stop appending consensus and execution client version information to the block graffiti. [[PR]](https://github.com/OffchainLabs/prysm/pull/17341)
- Record Gloas data column KZG proof verification time in the existing `beacon_kzg_verification_data_column_batch_milliseconds` histogram. [[PR]](https://github.com/OffchainLabs/prysm/pull/17346)
- Accept SSZ (`application/octet-stream`) request bodies on `POST /eth/v2/validator/aggregate_and_proofs`. The body is decoded as the SSZ `List[SignedAggregateAndProof]`, fork-versioned by the `Eth-Consensus-Version` header. [[PR]](https://github.com/OffchainLabs/prysm/pull/17318)
- Expose `CONFIRMATION_BYZANTINE_THRESHOLD`, `MAX_SIGNED_AGGREGATE_AND_PROOF_SIZE`, `MAX_ATTESTER_SLASHING_SIZE`, `MAX_DATA_COLUMN_SIDECAR_SIZE`, `MAX_PARTIAL_DATA_COLUMN_SIDECAR_SIZE` and `MAX_SIGNED_EXECUTION_PAYLOAD_BID_SIZE` in the `/eth/v1/config/spec` beacon API endpoint. [[PR]](https://github.com/OffchainLabs/prysm/pull/17357)
- `execution_payload_value` field and `Eth-Execution-Payload-Value` header in the `produceBlockV4` response, per [ethereum/beacon-APIs#631](https://github.com/ethereum/beacon-APIs/pull/631). [[PR]](https://github.com/OffchainLabs/prysm/pull/17362)
- `tools/genception`, a `GOPACKAGESDRIVER` that answers `go/packages` queries from a Bazel-supplied package inventory, so code generators that load types through `go/packages` can run inside the Bazel sandbox. [[PR]](https://github.com/OffchainLabs/prysm/pull/17307)
- Validator client: keys added through a keymanager reload are now held out of duties until a doppelganger check clears them (behind `--enable-doppelganger`). [[PR]](https://github.com/OffchainLabs/prysm/pull/17285)
- Gloas builder circuit breaker: blacklist builders that win an auction but never reveal the payload. [[PR]](https://github.com/OffchainLabs/prysm/pull/17294)
- The REST VC now submits `POST /eth/v2/validator/aggregate_and_proofs` with an SSZ request body, falling back to JSON when the beacon node rejects SSZ. [[PR]](https://github.com/OffchainLabs/prysm/pull/17355)
- Add `GET`/`POST`/`DELETE /eth/v1/validator/{pubkey}/builders` keymanager endpoints for per-key builder configuration (keymanager-APIs #88). The endpoints respond 501 on networks without a scheduled gloas fork, where builder configuration cannot take effect. [[PR]](https://github.com/OffchainLabs/prysm/pull/17261)
- Per-validator `validator_failed_envelope_submissions` metric counting failed self-build envelope submissions (omitted under `--disable-account-metrics`). [[PR]](https://github.com/OffchainLabs/prysm/pull/17391)
- Prune the state-diff tree along with the rest of the historical data when `--beacon-db-pruning` is enabled. [[PR]](https://github.com/OffchainLabs/prysm/pull/17289)
- `--submit-blacklisted-builder-bids` hidden feature flag to skip the builder circuit breaker check in `SubmitSignedExecutionPayloadBid`, so a blacklisted builder can still broadcast its bid for testing that peers do not propagate it. [[PR]](https://github.com/OffchainLabs/prysm/pull/17419)
- Support POST on `/eth/v4/validator/blocks/{slot}` with a `BuilderConfig` body and return the winning builder in the `Eth-Builder-Url` response header, per beacon-APIs #630. [[PR]](https://github.com/OffchainLabs/prysm/pull/17392)
- Add `POST /eth/v1/validator/builder_preferences` to forward per-builder preference entries to their builders. [[PR]](https://github.com/OffchainLabs/prysm/pull/17392)
- Read the `Eth-Builder-Url` request header in the block publishing endpoints to submit the signed block to the winning builder. [[PR]](https://github.com/OffchainLabs/prysm/pull/17392)
- Add `--validators-external-signer-poll-interval` (alias: `--remote-signer-poll-interval`) to periodically poll the public keys from the remote signer public-keys URL. Defaults to `0` (disabled). [[PR]](https://github.com/OffchainLabs/prysm/pull/17229)
- Connect the REST validator client to the Gloas builder endpoints: block requests carry the `BuilderConfig` via POST, the `Eth-Builder-Url` header is read from block production and echoed on publish, and builder preferences are submitted to `POST /eth/v1/validator/builder_preferences`. [[PR]](https://github.com/OffchainLabs/prysm/pull/17397)
- Validator client now supports remote signing (web3signer) of Gloas blocks and the new Gloas signing types: builder request auth, execution payload envelope, payload attestation message, and proposer preferences. [[PR]](https://github.com/OffchainLabs/prysm/pull/16852)
- Add a `fast_confirmation` event topic to `/eth/v1/events`, emitted after every run of the fast confirmation rule. [[PR]](https://github.com/OffchainLabs/prysm/pull/17122)
- Introduce progressiveStateSchema for gloas and later forks. [[PR]](https://github.com/OffchainLabs/prysm/pull/17358)
- Reject execution payload bids whose `block_hash` equals their `parent_block_hash`, on gossip and in `process_execution_payload_bid`. [[PR]](https://github.com/OffchainLabs/prysm/pull/17382)
- Add `execution.WithRPCClientDialer` option allowing an embedding process to supply the execution node RPC client (e.g. one backed by `rpc.DialInProc`) instead of dialing the configured HTTP endpoint. [[PR]](https://github.com/OffchainLabs/prysm/pull/17334)
- Gloas: ignore proposer preferences whose proposal slot is before the fork. [[PR]](https://github.com/OffchainLabs/prysm/pull/17483)
- Gloas: ignore an execution payload bid whose builder the parent's payload exits. [[PR]](https://github.com/OffchainLabs/prysm/pull/17482)
- Implement the `POST /eth/v1/beacon/states/{state_id}/builders` beacon API endpoint (`getStateBuilders`), returning the Gloas builder registry filterable by builder IDs (pubkeys or indices) and statuses (`pending`, `active`, `exited`). [[PR]](https://github.com/OffchainLabs/prysm/pull/17491)
- Add proof generation for Gloas states and progressive containers. [[PR]](https://github.com/OffchainLabs/prysm/pull/17444)
- Gloas: add the dependent root check to proposer preferences gossip validation. [[PR]](https://github.com/OffchainLabs/prysm/pull/17485)
- Log at debug level when a Gloas builder answers a bid request with no bid. [[PR]](https://github.com/OffchainLabs/prysm/pull/17494)
- Add last payload at forkchoice setup. [[PR]](https://github.com/OffchainLabs/prysm/pull/17508)
- Deliver payload-availability notifications to gRPC validator clients so PTC votes can be submitted before the deadline. Older beacon nodes retain deadline-based voting with an explicit compatibility warning. [[PR]](https://github.com/OffchainLabs/prysm/pull/17500)
- Schedule the Gloas fork on Sepolia at epoch 353024 (2026-10-06 13:53:36 UTC). [[PR]](https://github.com/OffchainLabs/prysm/pull/17512)

### Changed

- E2E fork transition evaluators now poll `GET /eth/v2/beacon/blocks/head` over the beacon API instead of opening a gRPC `StreamBlocksAltair` stream, and share a single helper across all six forks. [[PR]](https://github.com/OffchainLabs/prysm/pull/17267)
- Construct Web3Signer keymanager directly from its config instead of temporary in-memory wallet. [[PR]](https://github.com/OffchainLabs/prysm/pull/17219)
- Reorg weak late blocks even on slot 31. [[PR]](https://github.com/OffchainLabs/prysm/pull/17257)
- Allow builders to bid on multiple branches, deduplicate bids per `(slot, parent_block_hash, parent_block_root)` and only accept bids compatible with the head view. [[PR]](https://github.com/OffchainLabs/prysm/pull/17288)
- Implement the active-active validator client: Using the `--enable-beacon-rest-api` flag, if multiple beacon nodes are provided in the `--beacon-rest-api-provider` flag, then the validator client will use the best suited connected beacon node to attest, participate in sync committees and propose blocks. This replaces the previous active-passive connection scheme, where only one beacon node was used at a time and the validator client failed over to another one only when the active node became unavailable. [[PR]](https://github.com/OffchainLabs/prysm/pull/17075)
- Added `proto/prysm/wrappers` holding the hash-tree-root helpers that take concrete proto types, so `encoding/ssz` can shed its dependency on the generated proto packages. [[PR]](https://github.com/OffchainLabs/prysm/pull/17304)
- Removed the proto-typed hash-tree-root helpers from `encoding/ssz`; `proto/prysm/wrappers` is now their only home and `encoding/ssz` no longer imports the generated proto packages. [[PR]](https://github.com/OffchainLabs/prysm/pull/17304)
- Compute per-element hash tree roots in parallel for large SSZ lists, and read the feature config atomically instead of under a mutex. [[PR]](https://github.com/OffchainLabs/prysm/pull/17317)
- optimize recomputeProgressiveOverlay hashing. [[PR]](https://github.com/OffchainLabs/prysm/pull/17330)
- The REST VC now caches SSZ request-body support per beacon node host and endpoint for a day, so submissions to an endpoint that previously rejected SSZ skip straight to JSON instead of paying a failed SSZ round trip on every call. [[PR]](https://github.com/OffchainLabs/prysm/pull/17256)
- Add v2 proposer settings (`"version": 2`) for configuring gloas builders; see the keymanager-APIs specification for the schema. [[PR]](https://github.com/OffchainLabs/prysm/pull/17261)
- Proposer settings sources without a `version` are treated as version 2 when they contain v2 builder fields. [[PR]](https://github.com/OffchainLabs/prysm/pull/17261)
- In v2 proposer settings, a nonempty `builders` list opts a key into mev-boost registration before the gloas fork, and an explicit empty list opts it out. [[PR]](https://github.com/OffchainLabs/prysm/pull/17261)
- v1 builder settings are not migrated to v2: at the gloas fork fee recipients and graffiti carry over, while v1 builder content — including its gas limits — is dropped and replaced with defaults, with a warning. Gas limits apply post-fork only when explicitly set at the option level, so validators follow future chain-default gas limit increases unless they opt out. [[PR]](https://github.com/OffchainLabs/prysm/pull/17261)
- The gas-limit keymanager API writes the option-level gas limit and no longer requires an enabled builder; deleting a gas limit unsets it (following the chain default) instead of pinning the current default value. Builder registration resolves fee recipients and participation independently, so a key with an enabled builder and only a default fee recipient now registers. [[PR]](https://github.com/OffchainLabs/prysm/pull/17261)
- Setting a fee recipient, gas limit, or graffiti no longer snapshots `default_config`'s builder settings onto that key; the key keeps following the default as it changes. [[PR]](https://github.com/OffchainLabs/prysm/pull/17261)
- Renamed Gloas builder API request auth and preferences types to their unversioned spec names, and the bid request now requires the signed request auth body and always sends `Date-Milliseconds` and `X-Timeout-Ms`. [[PR]](https://github.com/OffchainLabs/prysm/pull/17372)
- Block requests now carry resolved builder entries (url, auth, pubkeys, limits) instead of bare request auths, request auths sign the entry's auth data rather than its URL, and the beacon node routes builder requests by the entry url. [[PR]](https://github.com/OffchainLabs/prysm/pull/17373)
- Rename the unreleased per-key builder keymanager endpoints from `/eth/v1/validator/{pubkey}/builders` to `/eth/v1/validator/{pubkey}/builder_config`, matching the merged keymanager-APIs #88 specification. [[PR]](https://github.com/OffchainLabs/prysm/pull/17379)
- Builder bid selection enforces the per-entry limits and builder pubkey binding from the block request. [[PR]](https://github.com/OffchainLabs/prysm/pull/17374)
- SSZ marshalling, unmarshalling and hash tree roots are now generated by `methodical-ssz` instead of `fastssz`. Generated code is emitted as a mainnet/minimal pair per target, driven by per-package `*.yaml` configs. [[PR]](https://github.com/OffchainLabs/prysm/pull/17308)
- Both codegen paths (Bazel `ssz_methodical` and `//build/gen`) stamp the `//go:build (!)minimal` constraint via methodical's `--go-build-constraint` flag, making their output byte-identical; the drift check no longer masks build-constraint differences. [[PR]](https://github.com/OffchainLabs/prysm/pull/17308)
- stream hdiff validator comparisons. [[PR]](https://github.com/OffchainLabs/prysm/pull/17396)
- Gloas spec tests moved into their own `mainnet/gloas` and `minimal/gloas` packages, and `download_spectests.bzl` can now take spec test data from a local directory or tarball instead of downloading a release. [[PR]](https://github.com/OffchainLabs/prysm/pull/17309)
- Validator client now forces stateless block production (Gloas and later) when it is configured with several beacon nodes, since only the node that built a block can reveal its execution payload. An explicit `--stateless=false` is ignored in this setup with a warning. [[PR]](https://github.com/OffchainLabs/prysm/pull/17390)
- Move out compression mechanism from locked section of state diff cache getter/setter. [[PR]](https://github.com/OffchainLabs/prysm/pull/17406)
- Validator client now submits Gloas builder preferences on the same schedule as proposer preferences — once per upcoming proposal slot instead of every slot, with re-pushes on restart, beacon host switch, and duty change. [[PR]](https://github.com/OffchainLabs/prysm/pull/17386)
- Per-URL builder clients no longer follow HTTP redirects, per the beacon-APIs builder URL requirements. [[PR]](https://github.com/OffchainLabs/prysm/pull/17392)
- An empty SSZ request body on the proposer preferences and payload attestation endpoints now returns `No data submitted` instead of an SSZ list-size error. [[PR]](https://github.com/OffchainLabs/prysm/pull/17399)
- Per-index decode failure messages are no longer prefixed per endpoint: SSZ failures read `could not decode SSZ message: …`, JSON failures carry the converter error alone. [[PR]](https://github.com/OffchainLabs/prysm/pull/17399)
- Use `ReadOnlyBeaconState` when it's enough (`handleEpochBoundary` / `PtcLookupState` / `GetAttestationData`). [[PR]](https://github.com/OffchainLabs/prysm/pull/17424)
- Use read-only states in caches (`CheckpointStateCache` & `SyncCommitteeHeadStateCache`). [[PR]](https://github.com/OffchainLabs/prysm/pull/17425)
- Use read-only states in validator duties RPC. [[PR]](https://github.com/OffchainLabs/prysm/pull/17430)
- The config spec key `DOMAIN_REQUEST_AUTH` is now `DOMAIN_BUILDER_REQUEST_AUTH`, in both the `/eth/v1/config/spec` response and custom config YAML files. [[PR]](https://github.com/OffchainLabs/prysm/pull/17432)
- Serve next-epoch attestation target states from the head state instead of running an epoch transition under the forkchoice lock. [[PR]](https://github.com/OffchainLabs/prysm/pull/17441)
- Web3Signer public keys are now tracked per source (flag, public-keys URL, key file) with the validating set as their union, so one source can no longer overwrite another's keys. [[PR]](https://github.com/OffchainLabs/prysm/pull/17326)
- `GET /eth/v1/remotekeys` marks keys owned by the key file as deletable instead of read-only. [[PR]](https://github.com/OffchainLabs/prysm/pull/17326)
- `POST /eth/v1/remotekeys` returns `error` instead of `imported` when `--validators-external-signer-key-file` is not set, since the keys would not be persisted. [[PR]](https://github.com/OffchainLabs/prysm/pull/17326)
- `DELETE /eth/v1/remotekeys` removes matching key-file entries even when the key is still provided by the flag or public-keys URL, and returns `error` explaining that the key continues validating through that source. Existing deployments should remove stale flag or URL keys copied into their key file by earlier versions. [[PR]](https://github.com/OffchainLabs/prysm/pull/17326)
- `--validators-external-signer-key-file` no longer has the flag and URL keys written into it at startup. Those keys still validate, they are just owned by their own source instead of being adopted by the file across a restart. [[PR]](https://github.com/OffchainLabs/prysm/pull/17326)
- `--validators-external-signer-poll-interval` is no longer ignored when a key file is configured. A poll now only replaces the URL's own keys, so it can run alongside the key file watcher. [[PR]](https://github.com/OffchainLabs/prysm/pull/17326)
- Store epoch-precompute validators and Altair attestation deltas as value slices (`[]precompute.Validator`, `[]altair.AttDelta`) instead of slices of per-validator heap-allocated pointers, eliminating roughly two heap objects per validator per epoch transition. [[PR]](https://github.com/OffchainLabs/prysm/pull/17438)
- Wait-for-activation retries now wait for the next beacon node health probe to report healthy, replacing the linear backoff sleep of up to 60 seconds. [[PR]](https://github.com/OffchainLabs/prysm/pull/17369)
- `POST /eth/v1/validator/{pubkey}/graffiti` now responds with `202 Accepted` instead of `200 OK`. [[PR]](https://github.com/OffchainLabs/prysm/pull/17449)
- The validator client now warns at startup when per-key proposer settings saved in the validator DB (including changes made through the keymanager API) are replaced by the configured `--proposer-settings-file`/`--proposer-settings-url`, listing the dropped and overridden keys. [[PR]](https://github.com/OffchainLabs/prysm/pull/17455)
- Bound every length-prefixed collection count in hdiff decoding before allocation, so a corrupt diff returns an error instead of panicking. [[PR]](https://github.com/OffchainLabs/prysm/pull/17470)
- Check malformed snappy compression before decompressing via `DecodedLen`, so decoder doesn't allocate implausibly excessive memory. [[PR]](https://github.com/OffchainLabs/prysm/pull/17470)
- Replace the EF bootstrap nodes for mainnet, sepolia and hoodi with the NodeOps bootnode fleet. [[PR]](https://github.com/OffchainLabs/prysm/pull/17474)
- Proposer settings loaded from `--proposer-settings-file` or `--proposer-settings-url` now reject unknown keys, the internal `builders_set` marker, and `version` values above 2 instead of silently ignoring them. A misspelled key such as `fee_recipent` used to fall back to the default fee recipient without any log; it is now a startup error. The legacy v1 `relays` key is still accepted and ignored. [[PR]](https://github.com/OffchainLabs/prysm/pull/17498)
- Changed ApplyValidatorsDiff to use sparse per-index updates rather than rebuilding the whole registry. [[PR]](https://github.com/OffchainLabs/prysm/pull/17507)
- Update hashtree to v0.2.6. [[PR]](https://github.com/OffchainLabs/prysm/pull/17542)

### Deprecated

- `--with-builder` generates legacy (pre-gloas) mev-boost builder settings, which are discontinued at the gloas fork; the command now warns when the flag is used. [[PR]](https://github.com/OffchainLabs/prysm/pull/17261)
- `--enable-builder` and `--suggested-gas-limit` produce only legacy (pre-gloas) content: they still drive mev-boost registrations before the fork, but never override v2 proposer settings or the gas limit schedule, and warn that they have no effect after gloas. An explicitly configured gas limit below the scheduled network gas limit is honored with a once-per-epoch warning. [[PR]](https://github.com/OffchainLabs/prysm/pull/17261)

### Removed

- Removed the validator client's `StreamBlocksAltair` implementations (`beacon-api` polling shim and `grpc-api` passthrough). The method was not part of `validator/client/iface` and had no callers. [[PR]](https://github.com/OffchainLabs/prysm/pull/17267)
- Removed `BeaconBlockConverter` and its mock from `validator/client/beacon-api`. Its four `ConvertREST*BlockToProto` methods were only reachable from `StreamBlocksAltair`. [[PR]](https://github.com/OffchainLabs/prysm/pull/17267)
- Removed `beacon_block_proto_helpers.go`. Ten of its fourteen helpers died with the converter; the rest duplicated `structs.Attestation.ToConsensus()`, which the two aggregate-selection call sites now use directly. [[PR]](https://github.com/OffchainLabs/prysm/pull/17267)
- Removed the unused reference counter on the validator pubkey to index map. [[PR]](https://github.com/OffchainLabs/prysm/pull/17286)
- Remove the active-passive connection scheme in the REST validator client, in favor of the new active-active connection scheme. [[PR]](https://github.com/OffchainLabs/prysm/pull/17075)
- Removed the 39-method `iface.Validator` interface and its hand-written `testutil.FakeValidator` double. The runner, service and health monitor now take the concrete `*validator`, and `validator/rpc` declares the 7-method `ValidatorService` interface it actually consumes. [[PR]](https://github.com/OffchainLabs/prysm/pull/17337)
- Remove the unused `relays` field from the builder config; a settings file that still contains it is unaffected. [[PR]](https://github.com/OffchainLabs/prysm/pull/17261)
- The GET variant of `/eth/v4/validator/blocks/{slot}`: per the beacon-APIs spec the produce request is POST-only and always carries a `BuilderConfig` body. [[PR]](https://github.com/OffchainLabs/prysm/pull/17397)
- Removed the unused `SetProposerSettings` from the validator RPC `ValidatorService` interface, `ValidatorService`, and `validator`; all writers go through `UpdateProposerSettings`. [[PR]](https://github.com/OffchainLabs/prysm/pull/17450)
- Removed the hidden `--disable-progressive-ssz` feature flag. Gloas (EIP-7688) mandates progressive merkleization and the generated SSZ code never honored the flag, so toggling it only produced roots matching neither the spec nor the bounded build. [[PR]](https://github.com/OffchainLabs/prysm/pull/17517)
- Removed the `--//tools:disable_progressive_merkleization` Bazel flag. `SSZ_PROGRESSIVE=0 make gen ssz` remains the single codegen escape hatch for the bounded merkleization form. [[PR]](https://github.com/OffchainLabs/prysm/pull/17517)
- Removed the dead eth1-driven pre-genesis chain-start path from the execution service (`ProcessChainStart`, `ChainStartFetcher`, `statefeed.ChainStarted`, `IsValidGenesisState`) and reserved its `ETH1ChainData`/`ChainStartData` proto fields; the genesis state is always loaded before services start since #15470. [[PR]](https://github.com/OffchainLabs/prysm/pull/17523)

### Fixed

- Don't block Gloas block import on missing data column sidecars. DA is checked on the payload envelope. [[PR]](https://github.com/OffchainLabs/prysm/pull/17232)
- Stop downscoring and disconnecting honest peers when a data column sidecar response references a block the node does not hold locally (a forked/behind node would otherwise self-isolate); recovery fetches now request columns by root. [[PR]](https://github.com/OffchainLabs/prysm/pull/17231)
- Include the underlying error in the `genesis provider failed` warning log, so failures such as a misconfigured checkpoint sync URL are visible instead of surfacing later as a generic `genesis state has not been initialized` error. [[PR]](https://github.com/OffchainLabs/prysm/pull/17259)
- Validator monitor: use `continue` instead of `break` when skipping validators with no recorded performance, so a single validator without data no longer suppresses the "Aggregated performance since launch" log for all other monitored validators. [[PR]](https://github.com/OffchainLabs/prysm/pull/17272)
- Sync committee aggregators now filter pool messages by the root they voted for instead of current head. [[PR]](https://github.com/OffchainLabs/prysm/pull/17277)
- Redact beacon node endpoints in validator client health check and event stream logs. [[PR]](https://github.com/OffchainLabs/prysm/pull/17284)
- Fix `p2p_topic_peer_count` rendering data column sidecar topics with an unfilled format verb (`data_column_sidecar_%!d(MISSING)`) instead of the column subnet index. [[PR]](https://github.com/OffchainLabs/prysm/pull/17254)
- Fixed a checkpoint-synced beacon node using `--enable-state-diff` and `--beacon-db-pruning` failing to restart with `state-diff database corrupted`. [[PR]](https://github.com/OffchainLabs/prysm/pull/17287)
- Weak subjectivity checkpoint verification now requires the root to be in the finalized canonical chain instead of accepting any stored block in the epoch's slot range. [[PR]](https://github.com/OffchainLabs/prysm/pull/17295)
- Mark validator, balance and builder state fields dirty even when the enclosing setter returns early with an error. [[PR]](https://github.com/OffchainLabs/prysm/pull/17303)
- Validator client (post-Gloas split duties only): fixed a regression where fetching next-epoch duties at the epoch boundary blocked duty performance (attestations/proposals); next-epoch duties are now fetched in the background. [[PR]](https://github.com/OffchainLabs/prysm/pull/17268)
- REST VC now falls back to JSON on `415 Unsupported Media Type` — the code a beacon node actually returns when it rejects an SSZ request body — instead of on `406 Not Acceptable`. [[PR]](https://github.com/OffchainLabs/prysm/pull/17311)
- REST VC's SSZ publish requests now send `Accept: application/json`. Publish endpoints never produce SSZ response bodies, so preferring `application/octet-stream` was spec-noise that could draw a spurious `406` from servers with naive `Accept`/q-value parsing. [[PR]](https://github.com/OffchainLabs/prysm/pull/17311)
- Derive `SECONDS_PER_SLOT` from `SLOT_DURATION_MS` (and vice versa) when a chain config file sets only one of them, and reject a file that sets both to contradictory values. [[PR]](https://github.com/OffchainLabs/prysm/pull/17335)
- Recover initial sync when the head is on a bad fork by exploring alternative branches below the network finalized slot and fetching payload envelopes for the recovered branch. [[PR]](https://github.com/OffchainLabs/prysm/pull/17324)
- Validator client: keys the beacon node cannot evaluate yet (e.g. deposits pending) no longer block startup or pass unchecked; they are held out of duties and re-checked once per epoch until they can be evaluated (behind `--enable-doppelganger`). [[PR]](https://github.com/OffchainLabs/prysm/pull/17285)
- Validator client: an epoch with no eligible validating keys no longer leaves the duty schedule uninitialized, which previously produced a role-lookup error log every slot. [[PR]](https://github.com/OffchainLabs/prysm/pull/17285)
- Validator client (REST): a doppelganger check whose keys are all absent from the beacon state now returns cleanly instead of failing on the liveness request, matching the gRPC path (behind `--enable-doppelganger`). [[PR]](https://github.com/OffchainLabs/prysm/pull/17285)
- Reject gossip blocks whose slot is not higher than their parent's slot. [[PR]](https://github.com/OffchainLabs/prysm/pull/17352)
- Gate builder payment weight on the attester having no prior participation flags to prevent double-counting under target equivocation. [[PR]](https://github.com/OffchainLabs/prysm/pull/17365)
- Fix the minimal slashing protection database decoding unset builder settings fields as explicit zero values; both validator DB backends now read the same stored settings identically. [[PR]](https://github.com/OffchainLabs/prysm/pull/17261)
- Remove the remaining Eth1 bridge deposit transition from Fulu as per consensus-specs#4704. [[PR]](https://github.com/OffchainLabs/prysm/pull/17359)
- Use the Gloas attestation deadline (`ATTESTATION_DUE_BPS_GLOAS`) for fork choice block timeliness after the Gloas fork. [[PR]](https://github.com/OffchainLabs/prysm/pull/17368)
- Cold state migration no longer builds a state-diff boundary state from a block that was reorged out. Neither the db nor the epoch boundary state cache drops a block that merely lost fork choice, so a boundary slot whose nearest populated slot held only an orphan, or whose cache entry named a reorged sibling, replayed that orphan into the persisted state. [[PR]](https://github.com/OffchainLabs/prysm/pull/17371)
- PTC attestations are now produced during the first two epochs. The shuffling check compared a dependent root that falls back to the origin block root against one that reports the zero root until the first finalization, so it never matched before epoch 2. [[PR]](https://github.com/OffchainLabs/prysm/pull/17377)
- Fixed beacon node endpoints such as the default `127.0.0.1:4000` being logged as `[invalid endpoint]` in validator client failover logs. [[PR]](https://github.com/OffchainLabs/prysm/pull/17388)
- Execution payload envelope publishing now selects the beacon node's precomputed data column sidecars by envelope root, and reuses them when the locally built envelope is published with blob data, skipping redundant verification and recomputation. [[PR]](https://github.com/OffchainLabs/prysm/pull/17391)
- Validator client now records the proposal log and metrics for an accepted Gloas block even when the follow-up envelope publish fails. [[PR]](https://github.com/OffchainLabs/prysm/pull/17391)
- Gossip blocks building on the empty parent are no longer rejected when the parent's revealed payload was invalid, only blocks whose bid builds on the invalid payload are rejected. [[PR]](https://github.com/OffchainLabs/prysm/pull/17389)
- Return `404` instead of `500` when a state ID cannot be resolved to a state root on `GET /eth/v1/beacon/states/{state_id}/root` and `POST /prysm/v1/beacon/states/{state_id}/query` (e.g. no block at the requested slot, slot in the future, missing genesis/finalized/justified block). An unparseable state ID on those endpoints now returns `400` instead of `500`. [[PR]](https://github.com/OffchainLabs/prysm/pull/17402)
- Return `404` instead of `500` on every state-fetching endpoint when the requested slot is in the future. [[PR]](https://github.com/OffchainLabs/prysm/pull/17402)
- Include the underlying reason in the `State not found` error message so callers can tell a skipped slot from a pruned one. [[PR]](https://github.com/OffchainLabs/prysm/pull/17402)
- Bounded the payload envelope wait on missing data columns in the by-root recovery and pending envelope paths, and fetch missing columns before requesting the envelope. [[PR]](https://github.com/OffchainLabs/prysm/pull/17403)
- fix sync committee duties for validators that exit during an active sync committee period. [[PR]](https://github.com/OffchainLabs/prysm/pull/17395)
- Report the correct `finalized` flag on the state-based beacon API endpoints (`/eth/v1/beacon/states/{state_id}/root`, `/fork`, `/randao`, `/committees`, `/sync_committees`, `/finality_checkpoints`, `/validators`, `/validator_balances`, `/validator_identities`, `/pending_consolidations`, `/pending_deposits`, `/pending_partial_withdrawals`, `/proposer_lookahead`, `/eth/v2/debug/beacon/states/{state_id}` and `/prysm/v1/beacon/states/{state_id}/validator_count`). [[PR]](https://github.com/OffchainLabs/prysm/pull/17401)
- fixed an oversight where a larger slice is retained in state diff cache than needed. [[PR]](https://github.com/OffchainLabs/prysm/pull/17227)
- Advance the cold-state migration cursor even when the epoch boundary cache has no state for the finalized root, so migration keeps progressing on freshly started nodes and during long non-finalization. [[PR]](https://github.com/OffchainLabs/prysm/pull/17345)
- Accept `skip_randao_verification` with an empty value (`?skip_randao_verification`) in `/eth/v3/validator/blocks/{slot}` and `/eth/v4/validator/blocks/{slot}`, as specified by the Beacon API; `=true` is still accepted. [[PR]](https://github.com/OffchainLabs/prysm/pull/17413)
- Verify a bid's gas limit against the payload identified by `bid.parent_block_hash` instead of the parent block's own payload, so bids that build on the parent's parent payload (empty parent) are no longer rejected with "bid gas limit is incompatible with parent and target". [[PR]](https://github.com/OffchainLabs/prysm/pull/17405)
- Persist the execution payload envelope before emitting the `execution_payload_available` event so that `GET /eth/v1/beacon/execution_payload_envelopes/{block_id}` no longer returns 404 for consumers reacting to the event; the envelope is removed again if execution validation fails. [[PR]](https://github.com/OffchainLabs/prysm/pull/17418)
- Set `BUILDER_WITHDRAWAL_PREFIX` to `0xB0`. [[PR]](https://github.com/OffchainLabs/prysm/pull/17310)
- Release the read lock on the no-keys early return in the remote web3signer keymanager's `DeletePublicKeys`, which previously deadlocked all subsequent key updates. [[PR]](https://github.com/OffchainLabs/prysm/pull/17319)
- A JSON `null` element in a beacon REST list submission (attestations, aggregates, proposer preferences, payload attestations) no longer panics the handler and drops the connection; it is reported as a per-index failure. [[PR]](https://github.com/OffchainLabs/prysm/pull/17399)
- `POST /eth/v2/beacon/pool/attestations` now reports per-index failures against the submitted list instead of a compacted one, so a request mixing bad and good attestations no longer labels every failure `index: 0`. [[PR]](https://github.com/OffchainLabs/prysm/pull/17399)
- Skip the blocking data availability wait when importing a slot whose gossip window has closed, so a node whose head has fallen behind can catch up instead of stalling a full slot duration per block. [[PR]](https://github.com/OffchainLabs/prysm/pull/17429)
- Drain pending Gloas data columns before the pending payload envelope in the pending blocks queue, so the envelope's availability check sees the columns already gossiped for that root. [[PR]](https://github.com/OffchainLabs/prysm/pull/17429)
- Fix a data race in the REST validator client: the attester and proposer duty fetches for an epoch ran concurrently but assigned the same `err` variable, so one goroutine could observe the other's error. This could report a proposer failure as an attester failure, or drop an attester error and then panic on the nil response. [[PR]](https://github.com/OffchainLabs/prysm/pull/17422)
- Reduced transient memory usage when hdiff saves a beacon state against its anchor. [[PR]](https://github.com/OffchainLabs/prysm/pull/17427)
- Builder entries loaded from proposer settings files, URLs, or the validator database are now checked against the spec size and format limits at startup; invalid entries are dropped with a warning instead of failing block production requests. [[PR]](https://github.com/OffchainLabs/prysm/pull/17397)
- Serialize local keymanager account store mutations to fix a data race between keystore file reloads and keymanager API imports/deletions. [[PR]](https://github.com/OffchainLabs/prysm/pull/17439)
- Initialize the keymanager once per validator runner instead of on every beacon-node connection retry, which leaked a key watcher goroutine (web3signer URL poller or wallet/file watcher) and a duplicate accounts-changed subscription per retry. (fixes #17426). [[PR]](https://github.com/OffchainLabs/prysm/pull/17435)
- `WaitForActivation` no longer recurses on every retry and epoch, which kept its tracing span open and grew the stack for the whole wait. [[PR]](https://github.com/OffchainLabs/prysm/pull/17369)
- Extended the REST validator client's payload attestation data read window past the PTC due mark, so the read no longer ends at the instant the beacon node finalizes the data. [[PR]](https://github.com/OffchainLabs/prysm/pull/17457)
- `--suggested-fee-recipient` is now applied as the default fee recipient when `--proposer-settings-file`/`--proposer-settings-url` is also set but the settings source has no `default_config`; previously the flag was silently dropped and validators not listed in the file were registered with the burn address. [[PR]](https://github.com/OffchainLabs/prysm/pull/17454)
- Fix `GetValidatorQueue` sorting the activation and exit queues by queue position instead of validator index, which returned misordered `ActivationPublicKeys`, `ActivationValidatorIndices`, `ExitPublicKeys` and `ExitValidatorIndices`. [[PR]](https://github.com/OffchainLabs/prysm/pull/17442)
- Attach the execution service's RPC client only after chain ID validation succeeds, so a failed reconnection attempt no longer replaces a working client with a closed one or leaks the previous client. [[PR]](https://github.com/OffchainLabs/prysm/pull/17334)
- Add missing `BeaconStateGloas` case to `saveStatesEfficientInternal` so Gloas states can be saved when `--enable-historical-state-representation` is enabled. [[PR]](https://github.com/OffchainLabs/prysm/pull/17472)
- Validator client now keeps slashing protection records up to date for keys added while it is running, instead of only at startup. [[PR]](https://github.com/OffchainLabs/prysm/pull/17411)
- Return the confirmed block's payload hash as the safe execution block hash even when it is zero (pre-merge, genesis in spec tests) instead of falling back to the unrealized justified hash. [[PR]](https://github.com/OffchainLabs/prysm/pull/17467)
- Gloas: when no full ancestor is left in forkchoice, resolve the payload a block builds on to the tree root's bid `parent_block_hash` instead of zero. [[PR]](https://github.com/OffchainLabs/prysm/pull/17467)
- Fixed a nil-pointer panic in the backfill worker pool when retrying a batch whose blob/column sync construction failed after block verification (e.g. a `CustodyGroupCount` error in `newColumnSync`). [[PR]](https://github.com/OffchainLabs/prysm/pull/17235)
- Encode the SSZ response of `GET /eth/v1/debug/beacon/data_column_sidecars/{block_id}` as an SSZ list of variable-size elements (4-byte offsets followed by the elements) instead of plain concatenation, per [beacon-APIs#633](https://github.com/ethereum/beacon-APIs/pull/633). [[PR]](https://github.com/OffchainLabs/prysm/pull/17320)
- Regenerate attestation pre-states one at a time so competing targets no longer load full states concurrently. [[PR]](https://github.com/OffchainLabs/prysm/pull/17456)
- Keep Gloas builder API connections warm between proposals so bid requests reuse an established TLS session. [[PR]](https://github.com/OffchainLabs/prysm/pull/17493)
- Fork-choice spectests decode `attester_slashing` steps as `AttesterSlashingElectra` from Electra on, and the spectest chain service is given the slashing, voluntary exit and BLS-to-execution pools that blocks prune after a slashing is inserted. [[PR]](https://github.com/OffchainLabs/prysm/pull/17487)
- Make initial-sync retry and peer polling waits cancellable so shutdown does not wait for the polling interval. [[PR]](https://github.com/OffchainLabs/prysm/pull/17460)
- Cache certain pending deposit signatures pre Gloas fork. [[PR]](https://github.com/OffchainLabs/prysm/pull/17440)
- Remove the quadratic `is_pending_validator` rescan from the Gloas fork upgrade. [[PR]](https://github.com/OffchainLabs/prysm/pull/17440)
- Stop rescanning the builder registry from index 0 on every insert during the Gloas fork upgrade. [[PR]](https://github.com/OffchainLabs/prysm/pull/17440)
- Fixed a nil-pointer panic in backfill's `batch.columnsNeeded` for batches with no column work (all blocks pre-Fulu or outside the column retention window): the wrapper called the promoted `(*columnBatch).needed` on the nil embedded `columnBatch` instead of the guarded `(*columnSync).columnsNeeded`. [[PR]](https://github.com/OffchainLabs/prysm/pull/17496)
- Pack Electra attestations by marginal proposer reward. The proposer used to score each candidate on-chain aggregate against the pre-block state in isolation and then take the best `MAX_ATTESTATIONS_ELECTRA`, which filled blocks with aggregates whose votes were already counted by an earlier attestation in the same block, or by an already-imported block. Candidates are now picked by what they add on top of the ones already picked, and packing stops once nothing left adds a vote. [[PR]](https://github.com/OffchainLabs/prysm/pull/17416)
- Serialize the builder `version` field as a decimal string in beacon API responses, matching the spec's `Uint8` type, instead of a hex string. [[PR]](https://github.com/OffchainLabs/prysm/pull/17491)
- Accept beacon API `POST` requests with an empty body and no `Content-Type` header instead of rejecting them with `415 Unsupported Media Type`, so endpoints with an optional request body work with e.g. `curl -X POST`. [[PR]](https://github.com/OffchainLabs/prysm/pull/17491)
- Derive the justified and finalized checkpoint epoch persisted by `SaveOrigin` from the origin state slot instead of the origin block slot, so checkpoint sync records the correct epoch when the checkpoint epoch's first slot is empty. [[PR]](https://github.com/OffchainLabs/prysm/pull/17492)
- PTC members now request the payload attestation data again at the payload attestation deadline when the first request comes back before it. [[PR]](https://github.com/OffchainLabs/prysm/pull/17468)
- Cancel background sidecar parent-block and payload-envelope requests when the sync service stops, and stop retrying canceled requests. [[PR]](https://github.com/OffchainLabs/prysm/pull/17462)
- Apply the response timeout to the complete parent-block and payload-envelope response reads for each attempt, preserving retries when an individual request times out. [[PR]](https://github.com/OffchainLabs/prysm/pull/17462)
- Fork choice: skip equivocating (slashed) validators when crediting parked payload-present votes to a newly inserted Gloas full payload node. [[PR]](https://github.com/OffchainLabs/prysm/pull/17479)
- Cancel gossip publishing promptly while waiting for topic peers. [[PR]](https://github.com/OffchainLabs/prysm/pull/17459)
- Builder client errors for an unexpected HTTP status now report the received and expected statuses instead of claiming a 200 was not received. [[PR]](https://github.com/OffchainLabs/prysm/pull/17495)
- Keep the last known good peer chain state when a status message fails validation. [[PR]](https://github.com/OffchainLabs/prysm/pull/17509)
- Serve available Gloas payload envelopes by root even when they predate the serving node's finalized epoch. [[PR]](https://github.com/OffchainLabs/prysm/pull/17499)
- Report the beacon node's own error instead of `context deadline exceeded` when a retrying REST request runs out of time. Callers can now tell an expected response such as `204 No Content` from a real failure, rather than logging both as errors. [[PR]](https://github.com/OffchainLabs/prysm/pull/17510)
- Fixed clientstats metrics scraping compatibility with newer Prometheus dependencies. [[PR]](https://github.com/OffchainLabs/prysm/pull/17528)
- Fix Gloas checkpoint sync stalling and repeatedly downscoring peers when the checkpoint origin's payload is withheld. Preserve the origin's data columns when its payload is revealed so forward sync can process it. [[PR]](https://github.com/OffchainLabs/prysm/pull/17458)
- Validate execution payload envelopes against the latest block header slot so a checkpoint state advanced through empty slots accepts its origin envelope. [[PR]](https://github.com/OffchainLabs/prysm/pull/17458)
- Report which execution block is missing instead of `missing required field 'parentHash'` when the execution client returns null during Gloas payload reconstruction. [[PR]](https://github.com/OffchainLabs/prysm/pull/17525)
- Cap queued self-built execution payload envelopes at one per valid proposer per slot. [[PR]](https://github.com/OffchainLabs/prysm/pull/17433)

## [v7.1.8](https://github.com/OffchainLabs/prysm/compare/v7.1.7...v7.1.8) - 2026-07-27

This is a highly recommended patch release containing multiple bug fixes improving the handling of early attestations for better inclusion. Several other bugfixes and ux improvements are also included. Some highlights:
 - libp2p bug fixed, improving network-wide propagation of early attestations. [[PR]](https://github.com/OffchainLabs/prysm/pull/17123)
 - Bug fix enabling validator clients using grpc to make timely attestations (resolving notification stream connection issues).
 - Builder client now automatically falls back to JSON when a remote builder rejects SSZ requests (415/406), so builders without SSZ support (e.g. Commit Boost) work without needing `--disable-builder-ssz`.
 - Numerous UX / quality of life improvements (see Added and Changed sections below).
 - Miscellanious small bugfixes (see the Fixed section below)
 - And of course, changes related to the upcoming gloas fork, including support for partial data columns (more efficient blob networking) and progressive merkleization.

### Added

- Gate the `--distributed` validator client flag when used without the REST API being enabled. [[PR]](https://github.com/OffchainLabs/prysm/pull/17151)
- Added shorter flag aliases: `--beacon-rest`, `--beacon-grpc`, and `--enable-rest`. [[PR]](https://github.com/OffchainLabs/prysm/pull/17159)
- Add `GET /prysm/v1/node/custody` endpoint exposing the node's data column custody state: custody group count, custody groups and columns, earliest available slot, supernode/semi-supernode status, and backfill progress. [[PR]](https://github.com/OffchainLabs/prysm/pull/17144)
- Builder client now automatically falls back to JSON when a remote builder rejects SSZ requests (415/406), so builders without SSZ support (e.g. Commit Boost) work without needing `--disable-builder-ssz`. Covers `GetHeader`, `RegisterValidator`, `SubmitBlindedBlock`, `SubmitBlindedBlockPostFulu`, and the Gloas `GetExecutionPayloadBid` and `SubmitBuilderPreferences` endpoints. Once a builder rejects SSZ, the client uses JSON for the remainder of its lifetime. [[PR]](https://github.com/OffchainLabs/prysm/pull/17137)
- Reorg late payloads in Gloas behind the `--reorg-late-payloads` flag when the PTC did not reach timeliness consensus. [[PR]](https://github.com/OffchainLabs/prysm/pull/16933)
- progressive merklization functions in the ssz package. [[PR]](https://github.com/OffchainLabs/prysm/pull/16847)
- progressive SSZ merkleization for Gloas beacon state. [[PR]](https://github.com/OffchainLabs/prysm/pull/16860)
- hidden, experimental beacon node flag `--enable-progressive-ssz` to. [[PR]](https://github.com/OffchainLabs/prysm/pull/16860)

### Changed

- GET /eth/v1/validator/payload_attestation_data/{slot} now returns 204 instead of 503 when no block has been seen for the requested slot, per ethereum/beacon-APIs#612. [[PR]](https://github.com/OffchainLabs/prysm/pull/16851)
- Setting `--beacon-rest-api-provider` now implicitly enables the beacon REST API, so `--enable-beacon-rest-api` is optional. [[PR]](https://github.com/OffchainLabs/prysm/pull/17159)
- Changed the `producePayloadAttestationData` endpoint to take `slot` as a query parameter instead of a path parameter, per the latest beacon-APIs spec. [[PR]](https://github.com/OffchainLabs/prysm/pull/17155)
- Verify the proposer signature of by-root blocks before adding them to the pending queue. [[PR]](https://github.com/OffchainLabs/prysm/pull/17172)
- Removed the blinded execution payload envelope publish flow in favor of publishing the full signed envelope or envelope contents, per beacon-APIs #624. [[PR]](https://github.com/OffchainLabs/prysm/pull/17181)
- Envelope publish endpoint now returns after broadcast, moving local import off the RPC path. [[PR]](https://github.com/OffchainLabs/prysm/pull/17198)
- Updated geth to v1.17.4. [[PR]](https://github.com/OffchainLabs/prysm/pull/17019)
- Updated `go-libp2p-pubsub` to `v0.17.0`, which allows republishing a previously seen but never delivered message (e.g. an attestation ignored because its block had not arrived yet). [[PR]](https://github.com/OffchainLabs/prysm/pull/17123)
- Reduce the Gloas Engine API get-payload timeout to 300 milliseconds. [[PR]](https://github.com/OffchainLabs/prysm/pull/17212)
- `--max-builder-consecutive-missed-slots` and `--max-builder-epoch-missed-slots` help text: Reports the mainnet config value as the default instead of a hardcoded, false and unused values. [[PR]](https://github.com/OffchainLabs/prysm/pull/17211)
- Validator client now retries only the failed next-epoch duties independently instead of re-pulling every duty, making duty updates resilient to transient beacon node errors. [[PR]](https://github.com/OffchainLabs/prysm/pull/17036)
- Upgrading to go 1.26.5 with security and bugfixes: [see golang changelog](https://go.dev/doc/devel/release#go1.26.5). [[PR]](https://github.com/OffchainLabs/prysm/pull/17230)

### Deprecated

- `--interop-num-validators`, `--interop-start-index`, `--interop-eth1data-votes` and `--interop-write-ssz-state-transitions` are now hidden no-ops. Use [ethereum-package](https://github.com/ethpandaops/ethereum-package) for interop/devnet testing. [[PR]](https://github.com/OffchainLabs/prysm/pull/17164)

### Removed

- Removed the interop keymanager, mocked eth1 data votes, the SSZ state-transition dump helpers (`tools/extractor`), and the `interop` chain-config preset. [[PR]](https://github.com/OffchainLabs/prysm/pull/17164)
- Unused `data_column_obtained_via_el_count` metric that was never recorded. [[PR]](https://github.com/OffchainLabs/prysm/pull/17216)

### Fixed

- Fixed flaky pending attestation bucket tests by asserting on specific log messages instead of exact global log counts. [[PR]](https://github.com/OffchainLabs/prysm/pull/17154)
- Reset the self-build envelope signature failure budget every slot instead of tying it to a prune path that rarely runs. [[PR]](https://github.com/OffchainLabs/prysm/pull/17104)
- Set the bid gas limit on full forkchoice nodes restored via `MarkFullNode`, so bid validation no longer sees a zero parent gas limit after a restart. [[PR]](https://github.com/OffchainLabs/prysm/pull/17093)
- Fail the block data column availability check during initial sync instead of waiting indefinitely, so checkpoint sync no longer stalls when a block's custody columns are missing. [[PR]](https://github.com/OffchainLabs/prysm/pull/17152)
- Ignore Gloas data column sidecars from a future slot before queueing, preventing pending entries that are never pruned. [[PR]](https://github.com/OffchainLabs/prysm/pull/17157)
- Wait for the clock before starting the pending Gloas columns pruning routine to avoid a nil clock panic on startup. [[PR]](https://github.com/OffchainLabs/prysm/pull/17168)
- Apply the Gloas cross-fork state-diff pending_deposits against the anchor's pre-upgrade list, fixing a panic and state corruption when builder deposits are onboarded at the Fulu to Gloas fork with `--enable-state-diff`. [[PR]](https://github.com/OffchainLabs/prysm/pull/17158)
- Re-verify builder deposit signatures when an in-batch index reuse evicts a pubkey. [[PR]](https://github.com/OffchainLabs/prysm/pull/17111)
- Stop downscoring peers when pending Gloas data columns are pruned for a block root this node has not imported. [[PR]](https://github.com/OffchainLabs/prysm/pull/17170)
- Validator client now restarts its beacon event stream after a fallback host switch or after the stream dies. Previously the stream stayed bound to the old beacon node until a full restart, silently stopping head and payload-availability events — and with them reorg-triggered proposer-preference resubmission — even though the rest of the client kept working against the new node. [[PR]](https://github.com/OffchainLabs/prysm/pull/17120)
- A replaced event stream is now stopped and drained before its successor starts, so two streams can never feed the validator client's event loop concurrently, and a stream shutdown can no longer close the shared events channel out from under its replacement. [[PR]](https://github.com/OffchainLabs/prysm/pull/17120)
- Fail payload reconstruction in Gloas if correctness cannot be guaranteed. [[PR]](https://github.com/OffchainLabs/prysm/pull/17174)
- Validator client with the beacon REST API now fetches proposer duties from the v2 endpoint post-Gloas, so its dependent root is fork-aware and consistent with attester duties. [[PR]](https://github.com/OffchainLabs/prysm/pull/17171)
- Guard against a nil block dereference in Gloas execution payload envelope and data column gossip validation. [[PR]](https://github.com/OffchainLabs/prysm/pull/17184)
- Do not queue blocks that arrive earlier than the max clock disparity. Also move HTR computation after the timestamp check. [[PR]](https://github.com/OffchainLabs/prysm/pull/17167)
- Reject future-slot execution payload envelopes fetched by root and enforce pending caps, preventing an unbounded pending-envelope memory exhaustion. [[PR]](https://github.com/OffchainLabs/prysm/pull/17176)
- Remote web3signer keymanager: `NewKeymanager` now waits for the key-file watcher to initialize before returning and fails startup immediately if the watcher cannot be initialized, key-update notifications are sent without holding the keymanager lock, and keys are reloaded from the key file when the watcher recovers from a failure. This prevents a startup race, a potential lock-ordering deadlock, and a stale flag-only key set after watcher recovery. [[PR]](https://github.com/OffchainLabs/prysm/pull/17188)
- Clarified `validator accounts exit` prompts and final log message when `--exit-json-output-dir` is set: signed exits are only written to files and are not broadcast, so the messaging no longer implies validators were exited. [[PR]](https://github.com/OffchainLabs/prysm/pull/17177)
- Fix a panic in `GET /eth/v1/beacon/blobs/{block_id}` when a `versioned_hashes` filter matches a commitment that appears more than once in the block. [[PR]](https://github.com/OffchainLabs/prysm/pull/17199)
- Clear the attestation data cache when the head is updated. [[PR]](https://github.com/OffchainLabs/prysm/pull/17143)
- Validator now skips payload attestation with an info log instead of an error when no block exists for the slot. [[PR]](https://github.com/OffchainLabs/prysm/pull/17202)
- Use saturating arithmetic when computing the effective bid value during Gloas bid selection. [[PR]](https://github.com/OffchainLabs/prysm/pull/17207)
- A next-epoch duty fetch failure no longer disrupts the validator's current-epoch duties. [[PR]](https://github.com/OffchainLabs/prysm/pull/17036)
- Mark pending payload envelopes as seen only after successful import so transient failures can be retried. [[PR]](https://github.com/OffchainLabs/prysm/pull/17206)
- Skip unusable static peer ENRs without discarding other valid peer addresses. [[PR]](https://github.com/OffchainLabs/prysm/pull/17192)
- Count each PTC vote once in `forkchoice_ptc_vote_count` instead of on every re-application. [[PR]](https://github.com/OffchainLabs/prysm/pull/17214)
- Increment `new_payload_*_node_count` metrics on the Gloas payload envelope path. [[PR]](https://github.com/OffchainLabs/prysm/pull/17213)
- Accept execution payload bids building on the parent's empty branch, fixing valid bid rejections after a missed payload reveal. [[PR]](https://github.com/OffchainLabs/prysm/pull/17217)
- PTC payload attestation now reports blob data availability from the data column store instead of forkchoice payload insertion. [[PR]](https://github.com/OffchainLabs/prysm/pull/17222)
- `beacon_execution_payload_envelope_invalid_total` no longer counts internal processing failures, only invalid envelopes. [[PR]](https://github.com/OffchainLabs/prysm/pull/17215)

## [v7.1.7](https://github.com/prysmaticlabs/prysm/compare/v7.1.6...v7.1.7) - 2026-07-13

This patch release focuses on Beacon API interoperability, validator-client resilience, and a broad round of Gloas (ePBS) correctness and stability improvements.

Release highlights:

- **Gloas and builder APIs**: Added external builder bid selection and per-builder maximum execution payments, improved payload bid and attestation validation, and strengthened missing-payload and data-column recovery paths.
- **Partial data columns**: Drop messages for unsubscribed topics before SSZ decoding, preventing large partial messages for non-custodied subnets from blocking the shared gossip loop. [[PR]](https://github.com/prysmaticlabs/prysm/pull/17074)
- **Beacon API and validator client**: Added SSZ support for proposer preferences, payload attestations, and validator balances; switched REST validator clients to `head_v2` with automatic legacy fallback; and added replacement hints for removed routes.
- **Resilience and failover**: Re-push proposer preferences after beacon-node failover, retry failed submissions, accelerate unknown-parent recovery, and prevent startup, REST-handler, builder-registry, and peer-address edge-case failures.
- **Database startup recovery**: Prevent a startup panic when the database returns a nil head block without an error; Prysm now logs the invalid head and starts fork choice from the finalized checkpoint instead. [[PR]](https://github.com/prysmaticlabs/prysm/pull/17087)
- **Operator experience**: Reduced noisy beacon-node and validator-client logs, added clearer Gloas bid-selection and envelope-publication diagnostics, documented ordered REST endpoint failover, and improved error reporting for invalid P2P IP configuration.

### Added

- Accept SSZ (`application/octet-stream`) request bodies on `POST /eth/v1/validator/proposer_preferences`, matching beacon-APIs #608. [[PR]](https://github.com/prysmaticlabs/prysm/pull/17054)
- Add `max_execution_payment` to the proposer builder config, the maximum execution-layer payment a proposer will accept from a Gloas builder. [[PR]](https://github.com/prysmaticlabs/prysm/pull/17061)
- Submit per-builder proposer preferences and signed request auths from the validator client ahead of Gloas proposals, and forward the matching request auth in the block request. [[PR]](https://github.com/prysmaticlabs/prysm/pull/17063)
- Queue payload attestations received before their beacon block and process them once the block arrives. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16909)
- Pull execution payload bids from external builders during Gloas block production, select the best of self-build, P2P, and Builder-API bids, and submit the signed block back to the winning builder. [[PR]](https://github.com/prysmaticlabs/prysm/pull/17067)
- Added SSZ (`application/octet-stream`) response support to GET and POST `/eth/v1/beacon/states/{state_id}/validator_balances` (beacon-APIs #622). [[PR]](https://github.com/prysmaticlabs/prysm/pull/17077)
- Add a proactive request for the payload if we haven't seen it by the payload time. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16904)
- `make build [<bin>...] [flags=...]`: Build Prysm binaries without Bazel. [[PR]](https://github.com/prysmaticlabs/prysm/pull/17007)
- `make run <bin> [flags=...] [-- <args>]`: Build and run a Prysm binary without Bazel. [[PR]](https://github.com/prysmaticlabs/prysm/pull/17007)
- Add `ConnectionCounter` to the REST connection provider and `ConnectionGeneration` to the validator client interface, exposing a monotonic counter that advances on each beacon-node fallback switch (the gRPC provider already had `ConnectionCounter`). [[PR]](https://github.com/prysmaticlabs/prysm/pull/17066)
- Respond with `410 Gone` and a message naming the replacement route when a Beacon API route that was removed from the spec (e.g. `GET /eth/v1/beacon/blocks/{block_id}`, `POST /eth/v1/beacon/pool/attestations`, `GET /eth/v2/validator/blocks/{slot}`) is requested, instead of a bare `404 Not Found`. [[PR]](https://github.com/prysmaticlabs/prysm/pull/17133)

### Changed

- Validator client submits proposer preferences as SSZ by default, falling back to JSON if the beacon node returns 415. [[PR]](https://github.com/prysmaticlabs/prysm/pull/17054)
- Validator client submits payload attestations as SSZ by default, falling back to JSON if the beacon node returns 415. [[PR]](https://github.com/prysmaticlabs/prysm/pull/17064)
- Validator client requests `payload_attestation_data` as SSZ, decoding either an SSZ or JSON response. [[PR]](https://github.com/prysmaticlabs/prysm/pull/17064)
- Retain `BuilderConfig` (relays, enabled, max execution payment) when upgrading proposer settings from v1 to v2 instead of dropping it. [[PR]](https://github.com/prysmaticlabs/prysm/pull/17061)
- Request a block's unknown parent by root immediately on gossip arrival instead of waiting for the pending-blocks queue tick. [[PR]](https://github.com/prysmaticlabs/prysm/pull/17057)
- REST Validator client now subscribes to the `head_v2` beacon API event by default instead of the deprecated `head` event. If the beacon node does not support `head_v2` (it rejects the subscription with HTTP 400), the validator client automatically falls back to the legacy `head` event, so it keeps working against older beacon nodes with no behavior change. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16980)
- The payload_attributes event no longer includes parent_block_number from the gloas fork onwards. [[PR]](https://github.com/prysmaticlabs/prysm/pull/17037)
- Document that `--beacon-rest-api-provider` accepts comma-separated endpoints for ordered failover. [[PR]](https://github.com/prysmaticlabs/prysm/pull/17084)
- Cleaned up Gloas proposer flow logs: consistent verbs, `self-build` builder index rendering, single bid selection line with source and gwei value, and publish duration on envelope reveal. [[PR]](https://github.com/prysmaticlabs/prysm/pull/17082)
- Consolidated validator client submission logs: sync committee messages, sync contributions, and payload attestations are now summarized as one info line per distinct submission content per slot (with range-compressed validator indices), and the previous per-validator success logs were downgraded to debug level. [[PR]](https://github.com/prysmaticlabs/prysm/pull/17083)
- Run `isAggregator` check concurrently in `validator.subscribeToSubnets` method body. [[PR]](https://github.com/prysmaticlabs/prysm/pull/17085)
- `make gen`: Cache generation inputs to skip re-generating files that are already up to date. [[PR]](https://github.com/prysmaticlabs/prysm/pull/17007)
- Ignore instead of reject execution payload bids whose fee recipient does not match proposer preferences. [[PR]](https://github.com/prysmaticlabs/prysm/pull/17128)
- Update C-KZG to `v2.1.8`. [[PR]](https://github.com/prysmaticlabs/prysm/pull/17150)

### Removed

- Remove the unused top-level `max_execution_payment` proposer-option field in favor of the per-builder `BuilderConfig.max_execution_payment`. [[PR]](https://github.com/prysmaticlabs/prysm/pull/17061)
- Removed proposer index cache. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16582)

### Fixed

- Accept SSZ (`application/octet-stream`) request bodies on `POST /eth/v1/beacon/pool/payload_attestations`. The handler already decoded SSZ, but the route only registered JSON so SSZ submissions were rejected with 415. [[PR]](https://github.com/prysmaticlabs/prysm/pull/17064)
- Allow SSZ responses on `GET /eth/v1/beacon/pool/payload_attestations`. The handler already supported SSZ, but the route's Accept negotiation only allowed JSON, making the SSZ response unreachable. [[PR]](https://github.com/prysmaticlabs/prysm/pull/17064)
- Request the data column sidecars needed to validate a payload envelope when we do not already have them. [[PR]](https://github.com/prysmaticlabs/prysm/pull/17070)
- Ignore execution payload bids that cannot be verified against the current head state instead of rejecting them. [[PR]](https://github.com/prysmaticlabs/prysm/pull/17044)
- Return `execution_optimistic` correctly for reward APIs (block, attestation, sync committee). [[PR]](https://github.com/prysmaticlabs/prysm/pull/16526)
- Emit the correct `parent_block_hash` in the Gloas `payload_attributes` SSE event by carrying the exact hash sent to the engine, so it matches for a full head instead of reporting the parent's hash. [[PR]](https://github.com/prysmaticlabs/prysm/pull/17071)
- avoid panic when event stream request creation fails [#16234](https://github.com/OffchainLabs/prysm/pull/16234). [[PR]](https://github.com/prysmaticlabs/prysm/pull/16234)
- Stop logging skipped `payload_attributes` events for past proposal slots as an `ERROR` ("received an event it was unable to handle") in the beacon node event stream. The `errPayloadAttributeExpired` skip is now excused like `errNotRequested`, removing high-volume noise under ePBS. The `event_type` log field now prints the event type (`%T`) instead of dumping the full event struct. [[PR]](https://github.com/prysmaticlabs/prysm/pull/17069)
- Fixed the attestation rewards API `ideal_rewards` response for Electra compounding validators with effective balances above 32 ETH. [[PR]](https://github.com/prysmaticlabs/prysm/pull/17076)
- Submit the signed block to the winning builder even when local block processing fails after broadcast. [[PR]](https://github.com/prysmaticlabs/prysm/pull/17079)
- Drop partial data column messages for unsubscribed topics before the SSZ decode so the shared gossip loop is not head-of-line-blocked. [[PR]](https://github.com/prysmaticlabs/prysm/pull/17074)
- Recover from nil headblock in db at startup. [[PR]](https://github.com/prysmaticlabs/prysm/pull/17087)
- Accept builder preference submissions without the `--http-mev-relay` flag, gloas builders are dialed per URL from the request auth. [[PR]](https://github.com/prysmaticlabs/prysm/pull/17078)
- Drain pending Gloas data column sidecars on block processing so columns gossiped back for our own proposed block are imported and the payload is marked available. [[PR]](https://github.com/prysmaticlabs/prysm/pull/17059)
- Fix race condition for reading `host` in REST `handler`. [[PR]](https://github.com/prysmaticlabs/prysm/pull/17092)
- Correctly populate attestation data (`FromAttData`) when logging in VC. [[PR]](https://github.com/prysmaticlabs/prysm/pull/17081)
- Notify the execution engine of the head per imported batch during Gloas initial sync. [[PR]](https://github.com/prysmaticlabs/prysm/pull/17109)
- Treat nil builder registry entries as reusable slots in `builderInsertionIndex` instead of panicking. [[PR]](https://github.com/prysmaticlabs/prysm/pull/17096)
- Compute the validator client's mid-slot submission delay from `SLOT_DURATION_MS` instead of `SECONDS_PER_SLOT`. [[PR]](https://github.com/prysmaticlabs/prysm/pull/17098)
- Ignore instead of reject queued payload envelopes and payload attestations whose signatures fail against a possibly divergent head state. [[PR]](https://github.com/prysmaticlabs/prysm/pull/17103)
- Surface undefined execution engine errors from gloas forkchoice updates instead of returning a nil payload ID that callers read as not proposing. [[PR]](https://github.com/prysmaticlabs/prysm/pull/17094)
- Return deep copies from the payload attestation pool so later aggregation cannot mutate attestations already handed to block building. [[PR]](https://github.com/prysmaticlabs/prysm/pull/17099)
- Apply fork choice PTC votes and enforce the current-slot check for payload attestations submitted via the REST pool endpoint. [[PR]](https://github.com/prysmaticlabs/prysm/pull/17100)
- Order the Gloas branch before Fulu in the gossip block topic mapping so the epoch cascade returns the right block type. [[PR]](https://github.com/prysmaticlabs/prysm/pull/17114)
- Hold the state lock in `QueueBuilderPaymentForSlot` and route builder pending withdrawal appends through one copy-on-write path. [[PR]](https://github.com/prysmaticlabs/prysm/pull/17095)
- Guard the startup head block with `blocks.BeaconBlockIsNil` before use: `BeaconDB.Block` returns a nil block with no error when the root is not found, so the previous inner-block nil check still segfaulted the node at startup. [[PR]](https://github.com/prysmaticlabs/prysm/pull/17110)
- Count PTC votes from duplicated validators (consensus-specs#5222): a validator sampled into the payload timeliness committee multiple times now has its vote recorded at every position it occupies, not only at `ptc.index(validator_index)`. Un-skips the corresponding `on_payload_attestation_message` fork choice spec tests. [[PR]](https://github.com/prysmaticlabs/prysm/pull/17028)
- Verify submitted execution payload bids with the gossip rules and record them in the local highest-bid cache before broadcasting. [[PR]](https://github.com/prysmaticlabs/prysm/pull/17101)
- Fix `execution_optimistic` decision for attestation rewards API: use ancestor so that block root is guaranteed inside DB. [[PR]](https://github.com/prysmaticlabs/prysm/pull/17112)
- Treat an ENR port value of `0` as absent when building dial addresses, so peers advertising a zero port are no longer dialed at `/tcp/0`. [[PR]](https://github.com/prysmaticlabs/prysm/pull/17116)
- Re-push proposer preferences when the validator client connects to a different beacon node. The submitted-slot dedup cache survives runner restarts and beacon-node fallback switches, so a freshly connected node previously received no preferences for slots already marked submitted. A new runner (initial connect / health recovery) now propagates `forceFullPush` to the proposer-preference build, and a beacon-node connection change forces a full re-push. The change is detected via a monotonic connection counter (`ValidatorClient.ConnectionGeneration`, implemented by each transport client from its own connection provider) rather than the host string, so a round-robin bounce (host0 → host1 → host0) that replaces the connection is still caught. The switch signal is only consumed once a push is confirmed, and proposer preferences and builder registrations are tracked independently, so a failed re-push to the new node is retried on later slots. [[PR]](https://github.com/prysmaticlabs/prysm/pull/17066)
- Retry failed proposer-preference submissions: a batch whose submission fails releases its dedup-cache reservations so the per-slot rebuild resubmits it, covering both the regular push and the reorg resubmission path. [[PR]](https://github.com/prysmaticlabs/prysm/pull/17066)
- Detach the proposer-preference submission from the slot context so it can no longer be cancelled before the mid-slot submit delay elapses (matching the builder-preference submission). [[PR]](https://github.com/prysmaticlabs/prysm/pull/17066)
- Return an error for an invalid `--p2p-local-ip` or `--p2p-host-ip` instead of silently ignoring it. [[PR]](https://github.com/prysmaticlabs/prysm/pull/17117)
- Wrapped the `payload_attestation_message` SSE event in the `version`/`data` envelope to match the beacon-APIs spec. [[PR]](https://github.com/prysmaticlabs/prysm/pull/17145)
- Stopped serving data column sidecars of empty slots in the by range RPC handler, matching the canonical payload chain semantics of the execution payload envelopes by range handler. [[PR]](https://github.com/prysmaticlabs/prysm/pull/17089)

## [v7.1.6](https://github.com/prysmaticlabs/prysm/compare/v7.1.5...v7.1.6) - 2026-07-01

This patch release contains targeted gossip-validation, sync, and operator-facing improvements, alongside continued Gloas (ePBS), PeerDAS/data-column, builder API, and performance work from the release candidate.

Release highlights:

- **Gloas and builder APIs**: Continued Gloas block-production separation, stateless Gloas gRPC support, builder execution request types, builder API clients, proposer preferences, execution payload bid events, and payload-attestation handling.
- **Beacon API and operator polish**: Added SSZ-QL proof and length-query support, improved event-subscription error reporting, and introduced the `--postpone-shutdown-for-proposals` flag to defer graceful shutdown around upcoming proposal duties.
- **PeerDAS and data columns**: Improved pending-column handling, sidecar validation, RPC reconstruction paths, rebroadcast behavior, bounded availability waits for Gloas data columns, and cell-level data column dissemination via the `--partial-data-columns` flag.
- **Stability and performance**: Reduced allocations in randomness, KZG, and fork-choice paths; bounded Engine API capability growth; fixed trusted-peer address handling; and improved sync behavior around payload requests and unavailable payloads.

To learn more about how `--partial-data-columns` save bandwidth by exchanging selected cells and proofs, see [Prysm docs](https://prysm.offchainlabs.com/docs/learn/concepts/partial-columns)

Operators are encouraged to update to this release as soon as practical.

### Added

- Add `--postpone-shutdown-for-proposals` flag. When set, a graceful shutdown signal (SIGINT/SIGTERM, e.g. Ctrl-C on Linux) is postponed while a validator controlled by a connected validator client still has a block proposal duty in the current or next epoch. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16895)
- Added optional Merkle proof support to the SSZ-QL BeaconBlock query endpoint. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16345)
- `FieldTrie`: Add `ProveField` that returns leaf and proof for given field index. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16955)
- Emit the `execution_payload_bid` event on the beacon node event stream when a builder bid is received from gossip; the topic was previously subscribable but never produced. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16963)
- Add Gloas builder API protobuf types and the request-auth signature domain. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16977)
- Use Partial Messages for Data Column Gossip. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16733)
- Add the Gloas builder API HTTP client and the proposer-settings max_execution_payment field. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16984)
- Add the `SubmitBuilderPreferences` validator RPC, forwarding proposer builder preferences to the configured builder and caching the per-validator max execution payment. [[PR]](https://github.com/prysmaticlabs/prysm/pull/17005)
- SSZ-QL: support `len()` queries on the BeaconState and BeaconBlock query endpoints, returning the runtime length of a List (element count) or Bitlist (bit count) as an 8-byte little-endian value. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16967)
- Add `GetExecutionPayloadBid` and `SubmitSignedBeaconBlock` to the beacon node builder service, wrapping the Gloas builder API client and selecting the per-builder request auth. [[PR]](https://github.com/prysmaticlabs/prysm/pull/17006)
- Fire an `execution_payload_bid` event when POSTing to `/eth/v1/beacon/execution_payload_bids`. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16979)
- Gloas: reject `execution_payload_bid` gossip when the builder version is not `PAYLOAD_BUILDER_VERSION`, the blob KZG commitment count exceeds the per-slot limit, or `prev_randao` does not match the RANDAO mix. [[PR]](https://github.com/prysmaticlabs/prysm/pull/17011)
- Builder execution requests (EIP-8282): builders are onboarded and exited via `BuilderDepositRequest`/`BuilderExitRequest` in the Gloas `ExecutionRequests`, replacing the deposit-credential and voluntary-exit onboarding paths. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16972)
- Use the `HasBlobs` Engine API to quickly advertise missing cells. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16774)
- hot state db for state diff. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16808)
- Gossip-level validation (slot, bid consistency, builder signature) on `POST /eth/v1/beacon/execution_payload_envelopes` for the default and `broadcast_validation=gossip` levels; failures return 400 and the envelope is not broadcast. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16960)
- `broadcast_validation=gossip` on the block publish endpoints now verifies the proposer signature before broadcast (previously a no-op); the default level is unchanged. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16960)
- Gloas block production falls back to a cached P2P execution payload bid when the local EL self-build is unavailable. [[PR]](https://github.com/prysmaticlabs/prysm/pull/17042)
- gRPC support for the `--stateless` gloas self-build path (previously REST-only), serving both. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16943)
- Add a NextSlotStateReadOnly interface to allow read-only access to the next slot state. [[PR]](https://github.com/prysmaticlabs/prysm/pull/17055)
- `SubscribedValidatorsCache` tracks attached validators via `beacon_committee_subscriptions` for CGC and `validating()` computation, but has prepare_beacon_proposer populating in case of using an old validator client. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16767)
- `validator_indices` field on `CommitteeSubnetsSubscribeRequest` (gRPC): a flat list of attached validators, independent of the (slot, committee) subnet dedup, so the BN cache tracks every attached validator. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16767)

### Changed

- Check the network size up front when computing subnet topic scoring params, replacing the per-subnet "rate is 0" warning spam with a single debug line that includes the active and required validator counts. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16954)
- proposer settings no longer recognize the builder option post gloas and introduces a new gas_limit option for proposer preferences, supported per validator and in the default config. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16762)
- the builder gas_limit and the new top-level gas_limit are independent signals: relay registrations keep reading builder.gas_limit pre-gloas, while proposer preferences read only the top-level gas_limit (falling back to the default config, then the chain default). [[PR]](https://github.com/prysmaticlabs/prysm/pull/16762)
- gas limit keymanager endpoint continues to update gas limit on a per validator basis post gloas. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16762)
- v1 proposer settings files remain supported without modification: a deprecation warning is logged on gloas-scheduled networks and settings are upgraded automatically in the validator client at the gloas fork, promoting builder gas limits to the top level unless one is already set. Settings already on v2 are never rewritten. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16762)
- During initial sync, check execution payload envelope data column availability synchronously and fail if columns are missing instead of blocking. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16994)
- Double the global per-peer RPC rate limit (5 → 10 req/s, burst 10 → 20). [[PR]](https://github.com/prysmaticlabs/prysm/pull/16780)
- Builder API requests and responses now use SSZ encoding by default. Use `--disable-builder-ssz` to fall back to JSON. [[PR]](https://github.com/prysmaticlabs/prysm/pull/17022)
- Deprecated `--enable-builder-ssz` (alias `--builder-ssz`); SSZ is now the default for builder setups, so the flag is a no-op. [[PR]](https://github.com/prysmaticlabs/prysm/pull/17022)
- Optimize deterministic randomness helpers to reduce runtime overhead and allocations in `crypto/random`. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16695)
- Update consensus spec tests to `v1.7.0-alpha.11`, aligning Gloas with the release: split `ExecutionRequests` into a Gloas-specific `ExecutionRequestsGloas` (with builder requests) leaving Electra/Fulu at three fields, add `BuilderPendingPayment.proposer_index`, validate execution payload bids against `state.slot`/`PAYLOAD_BUILDER_VERSION`, and set `MAX_BUILDER_DEPOSIT_REQUESTS_PER_PAYLOAD` to 256. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16972)
- Remove the unused builder deposit-signature prefetch path (`DepositSig` cache, `prefetchDepositSignatures`, and `BatchVerifyDepositRequestSignatures`), dead since Gloas stopped onboarding builders via the validator deposit path. [[PR]](https://github.com/prysmaticlabs/prysm/pull/17012)
- Batch-verify builder deposit request signatures in `ProcessBuilderDepositRequests` instead of one BLS verification per request. [[PR]](https://github.com/prysmaticlabs/prysm/pull/17031)
- Split Gloas and pre-Gloas block production into separate `buildBlockGloas` and `buildBlockFulu` paths. [[PR]](https://github.com/prysmaticlabs/prysm/pull/17040)
- Avoid a redundant 128 KiB blob copy and heap allocation in the KZG batch verification path by copying each blob directly into the preallocated destination. [[PR]](https://github.com/prysmaticlabs/prysm/pull/17039)
- Avoid cloning a slice just to count it in the Gloas fork-choice best-descendant walk: `updateBestDescendantConsensusNode` and `tips` now use a `hasConsensusChildren` helper instead of `len(allConsensusChildren(...))`, removing a per-node heap allocation. [[PR]](https://github.com/prysmaticlabs/prysm/pull/17048)
- CGC and `validating()` source their attached-validator set from `SubscribedValidatorsCache` instead of `ProposerPreferencesCache`. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16767)
- FCU payload attribute builders fall back to `--suggested-fee-recipient` when no signed preference is cached. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16767)
- `prepare_beacon_proposer` (REST + gRPC) is a no-op post-Gloas; the VC stops calling it post-Gloas. `SignedProposerPreferences` replaces it. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16767)
- REST `beacon_committee_subscriptions` sends one `BeaconCommitteeSubscription` per active validator (no longer deduped by subnet) so the BN cache tracks every attached validator. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16767)
- Move peer-scoring of invalid block signatures to the gossip caller. [[PR]](https://github.com/prysmaticlabs/prysm/pull/17052)

### Removed

- Deprecate legacy `--http-modules` flag. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16973)
- Deprecate legacy `--enable-db-backup-webhook`, `--slasher-rpc-provider`, and `--slasher-tls-cert` flags. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16997)
- tracked validator cache and prefer to use proposer preferences cache and subscribed validators cache. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16767)

### Fixed

- Skip payload attribute computation while the node is syncing, gated inside `getPayloadAttribute`. Computing attributes with a state far behind the wall clock processed thousands of slots per block, slowing sync to ~0.1 blocks/s. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16951)
- Emit the `proposer_preferences` SSE event for locally submitted preferences, not only those received over gossip. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16962)
- Validator client now surfaces a connection error when the beacon node rejects an event subscription with a non-200 status (e.g. HTTP 400 for an unsupported topic), instead of silently treating the error body as an empty event stream and dropping the subscription without any indication. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16965)
- Make `FullBeatsEmpty` fork-agnostic so pre-gloas heads report a full payload consistently across all head update paths. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16958)
- `IsOptimisticForRoot` now recovers the validated checkpoint's state summary using the checkpoint root instead of the queried block's root, so the optimism slot comparison is correct. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16969)
- Key the payload ID cache by parent payload status so a head empty/full flip cannot return a stale payload ID. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16959)
- Emit the `payload_attributes` SSE event after the Gloas fork; it previously stopped at the fork boundary because the Gloas forkchoice-update path did not fire it. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16964)
- Set bid KZG commitments on Gloas data columns during the data availability check so column verification can proceed during sync and backfill. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16988)
- Seed bid KZG commitments on Gloas data column sidecars during by-root sync verification so column verification can proceed. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16992)
- Downscore peers per invalid pending Gloas data column and penalize columns queued for block roots that never become known, preventing penalty-free flooding of the pending column queue. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16936)
- Increment the `builder_exits_processed_total` metric when a builder exit is initiated. The counter was defined but never incremented, so it always reported zero. [[PR]](https://github.com/prysmaticlabs/prysm/pull/17008)
- Ignore payload attestation gossip when the state cannot resolve the slot's payload timeliness committee, instead of rejecting the sender. [[PR]](https://github.com/prysmaticlabs/prysm/pull/17020)
- Recover payload insertion on forkchoice if available on db. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16981)
- Bound the data-column availability wait to one slot during batch sync, so unavailable columns error and retry instead of stalling import. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16978)
- Initial sync no longer requests data column sidecars for payload-absent Gloas slots, which previously wedged sync on `respondedSidecars=0`. Columns are now requested by revealed payload envelopes instead of the bid's `blob_kzg_commitments`. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16976)
- Resolve the payload attestation committee against the slot-covering state so lagging nodes don't drop valid votes. [[PR]](https://github.com/prysmaticlabs/prysm/pull/17021)
- Basic-auth credentials in beacon node REST/gRPC endpoint URLs are now masked in logs and error messages instead of being printed in plaintext. [[PR]](https://github.com/prysmaticlabs/prysm/pull/17024)
- Backfill now seeds Gloas data column sidecars with their block's bid KZG commitments before validation, so Gloas columns no longer fail with `errNotFuluDataColumn`. [[PR]](https://github.com/prysmaticlabs/prysm/pull/17029)
- Do not republish Gloas data column sidecars as partial columns. [[PR]](https://github.com/prysmaticlabs/prysm/pull/17030)
- Downscore a Gloas data column forwarder at most once per orphaned block root instead of once per column. [[PR]](https://github.com/prysmaticlabs/prysm/pull/17032)
- Re-broadcast pending Gloas data column sidecars once their block arrives and deferred validation passes. [[PR]](https://github.com/prysmaticlabs/prysm/pull/17001)
- Fixed `engine_exchangeCapabilities` requesting an ever-growing list of engine methods. Fork-specific endpoints were appended to a shared slice on every execution client reconnect, causing the "Connected execution client does not support some requested engine methods" warning to grow unbounded with duplicate entries. [[PR]](https://github.com/prysmaticlabs/prysm/pull/17004)
- Fix panic when adding a trusted peer using a multiaddr with no transport address. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16757)
- Fixed off by one at fork on init-sync. [[PR]](https://github.com/prysmaticlabs/prysm/pull/17049)
- Fix error when `notifyNewHead(V2)Event` is called with zero head slot. [[PR]](https://github.com/prysmaticlabs/prysm/pull/17058)
- Ensure we read and write correctly to the seen cache for Gloas data columns. [[PR]](https://github.com/prysmaticlabs/prysm/pull/17053)
- Ensure we attempt to reconstruct Gloas data columns when a validated data column side car comes in. [[PR]](https://github.com/prysmaticlabs/prysm/pull/17053)

## [v7.1.5](https://github.com/OffchainLabs/prysm/compare/v7.1.4...v7.1.5) - 2026-06-16

This release is dominated by Gloas (ePBS) fork development, alongside broad performance and memory optimizations, additional Beacon API event and endpoint support, and a round of gossip-validation and concurrency hardening.

Release highlights:

- **Gloas (ePBS)**: End-to-end stateful self-build, execution payload envelope production and processing over REST/SSZ (including blinded envelopes), payload attestation (PTC) duties wired through fork choice and the validator client, execution payload bid gossip validation, EIP-8045, and a new Gloas-aware `GET /eth/v2/debug/fork_choice` dump endpoint.
- **Beacon API**: New `execution_payload`, `execution_payload_gossip`, and `head_v2` event topics ([beacon-APIs #588](https://github.com/ethereum/beacon-APIs/pull/588)/[#590](https://github.com/ethereum/beacon-APIs/pull/590)), a `proposer_preferences` endpoint and SSE topic, and payload-attestation data/pool endpoints.
- **Performance & memory**: Validator-list endpoints now stream via `ValidatorsReadOnlySeq` instead of materializing all ~2.3M validators, builder lookups use an O(1) pubkey→index map, the committee cache updates asynchronously, and several allocation hot paths were trimmed.
- **Hardening**: Exact gossip subnet-topic matching, BLS signature verification on the REST attestation submission path, proposer-index and data-column sidecar bounds checks, and reclaiming per-peer rate-limiter memory on disconnect.
- **Concurrency**: Fixed several data races around head state and a TOCTOU in `stategen`, plus a concurrent map iteration fatal in the data-availability wait.
- **hdiff state storage**: Snappy-compressed full-state snapshots and new save-state duration metrics and logs.
- **Dependencies**: Updated to Go 1.26.4 and go-libp2p v0.44.0.
- **Client identification**: The commit-hash block graffiti now uses Prysm's correct two-letter client code `PM` instead of the stale `PR`. Prysm already advertised `PM` everywhere else — the Engine API (`engine_getClientVersionV1`) and the Beacon API (`GET /eth/v2/node/version`) — so this only fixes the graffiti, bringing it in line with the rest of Prysm and the code registered in the [Ethereum client identification spec](https://github.com/ethereum/execution-apis/blob/main/src/engine/identification.md#clientcode) (e.g. `…GEabcdPMe4f6`). The change takes effect when the graffiti info is refreshed.

There are no known security issues in this release. Operators can update at their convenience.

### Added

- github workflow to check generated go files. [[PR]](https://github.com/OffchainLabs/prysm/pull/16829)
- GET /eth/v1/validator/payload_attestation_data/{slot}. [[PR]](https://github.com/OffchainLabs/prysm/pull/16306)
- POST & GET /eth/v1/beacon/pool/payload_attestations. [[PR]](https://github.com/OffchainLabs/prysm/pull/16306)
- Add `helpers.BatchVerifyDepositRequestSignatures` with divide-and-conquer recovery on batch verify failure. [[PR]](https://github.com/OffchainLabs/prysm/pull/16810)
- Add `save_state_to_cold_milliseconds` metric and log the duration of saving a state to the DB during migration to cold. [[PR]](https://github.com/OffchainLabs/prysm/pull/16849)
- snappy compression for saving full state snapshots in hdiff. [[PR]](https://github.com/OffchainLabs/prysm/pull/16858)
- save state duration metrics and logs for hdiff. [[PR]](https://github.com/OffchainLabs/prysm/pull/16859)
- Reject gossiped execution payload bids whose slot is not greater than the slot of their parent block. [[PR]](https://github.com/OffchainLabs/prysm/pull/16877)
- Ignore gossiped payload attestations whose referenced block is not at `data.slot`. [[PR]](https://github.com/OffchainLabs/prysm/pull/16878)
- New Gloas-aware fork-choice dump endpoint `GET /eth/v2/debug/fork_choice` that emits one entry per `(root, payload_status)` tuple (PENDING / EMPTY / FULL) and exposes PTC attester counts on the PENDING entry. [[PR]](https://github.com/OffchainLabs/prysm/pull/16862)
- `backfill`: Log the start of the backfill at INFO level. [[PR]](https://github.com/OffchainLabs/prysm/pull/16883)
- `backfill`: Log a periodic INFO summary of backfill progress. [[PR]](https://github.com/OffchainLabs/prysm/pull/16883)
- Added `execution_payload_gossip` event emission as per [beacon-APIs#588](https://github.com/ethereum/beacon-APIs/pull/588/). [[PR]](https://github.com/OffchainLabs/prysm/pull/16893)
- Implemented EIP 8045. [[PR]](https://github.com/OffchainLabs/prysm/pull/16857)
- Add `execution_payload` event support as per [beacon-APIs#588](https://github.com/ethereum/beacon-APIs/pull/588/). [[PR]](https://github.com/OffchainLabs/prysm/pull/16894)
- Debug log when ignoring a payload envelope whose slot is not the current slot. [[PR]](https://github.com/OffchainLabs/prysm/pull/16905)
- Check that the block has the same shuffling before applying PB. [[PR]](https://github.com/OffchainLabs/prysm/pull/16846)
- adding /eth/v1/validator/proposer_preferences POST endpoint. [[PR]](https://github.com/OffchainLabs/prysm/pull/16835)
- adding `proposer_preferences` SSE event topic on /eth/v1/events. [[PR]](https://github.com/OffchainLabs/prysm/pull/16835)
- REST validator client now implements `PayloadAttestationData` and `SubmitPayloadAttestation` against the beacon node `/eth/v1/validator/payload_attestation_data/{slot}` and `/eth/v1/beacon/pool/payload_attestations` endpoints (previously returned "not implemented"). [[PR]](https://github.com/OffchainLabs/prysm/pull/16856)
- SSZ support for GET and POST of execution payload envelope and envelope contents. [[PR]](https://github.com/OffchainLabs/prysm/pull/16818)
- `broadcast_validation` query parameter on POST execution payload envelope. [[PR]](https://github.com/OffchainLabs/prysm/pull/16818)
- Spec-wire `WireBlindedExecutionPayloadEnvelope` types and `Eth-Execution-Payload-Blinded`. [[PR]](https://github.com/OffchainLabs/prysm/pull/16818)
- `202` response on POST execution payload envelope when the envelope is broadcast. [[PR]](https://github.com/OffchainLabs/prysm/pull/16818)
- `ProduceBlockV4` returns only the beacon block when the produced block uses an. [[PR]](https://github.com/OffchainLabs/prysm/pull/16818)
- Cache deposit request signature verdicts keyed by execution requests root. [[PR]](https://github.com/OffchainLabs/prysm/pull/16812)
- Hook up `payload_attestation_message` steps and PTC vote checks in Gloas fork choice spec tests. [[PR]](https://github.com/OffchainLabs/prysm/pull/16934)
- Add `head_v2` event support to the beacon node event stream ([beacon-APIs#590](https://github.com/ethereum/beacon-APIs/pull/590)). The legacy `head` event is kept for backward compatibility. [[PR]](https://github.com/OffchainLabs/prysm/pull/16930)

### Changed

- Replace linear scan in `BuilderIndexByPubkey` with an O(1) pubkey→index map on the state. [[PR]](https://github.com/OffchainLabs/prysm/pull/16813)
- Update `go-libp2p` to `v0.44.0`. [[PR]](https://github.com/OffchainLabs/prysm/pull/16804)
- Update `go-libp2p-mplex` to `v0.11.0`. [[PR]](https://github.com/OffchainLabs/prysm/pull/16804)
- Update signature batch. [[PR]](https://github.com/OffchainLabs/prysm/pull/16837)
- `/eth/v1/beacon/states/{state_id}/validators`: Avoid full validators list (~2.3M on mainnet) materialization by iterating over validators via `ValidatorsReadOnlySeq`. [[PR]](https://github.com/OffchainLabs/prysm/pull/16838)
- `/eth/v1/beacon/states/{state_id}/validator_identities` (JSON response): Avoid full validators list (~2.3M on mainnet) materialization by iterating over validators via `ValidatorsReadOnlySeq`. [[PR]](https://github.com/OffchainLabs/prysm/pull/16838)
- `/eth/v1/beacon/states/{state_id}/validator_identities` (SSZ response): Avoid full validators list (~2.3M on mainnet) materialization by iterating over validators via `ValidatorsReadOnlySeq`. [[PR]](https://github.com/OffchainLabs/prysm/pull/16838)
- `/eth/v1/beacon/states/{state_id}/validator_count`: Avoid full validators list (~2.3M on mainnet) materialization by iterating over validators via `ValidatorsReadOnlySeq`. [[PR]](https://github.com/OffchainLabs/prysm/pull/16838)
- `/prysm/v1/validators/head/active_set_changes`: Avoid full validators list (~2.3M on mainnet) materialization by iterating over validators via `ValidatorsReadOnlySeq`. [[PR]](https://github.com/OffchainLabs/prysm/pull/16838)
- `/healthz` endpoint: Compute an average of the goroutine count instead of an instant value. [[PR]](https://github.com/OffchainLabs/prysm/pull/16815)
- Reject and downscore peers that serve Fulu data column sidecars whose embedded `SignedBlockHeader` does not match the locally held beacon block. [[PR]](https://github.com/OffchainLabs/prysm/pull/16855)
- `ActiveValidatorIndices` and `ActiveValidatorCount`: Update committe cache async. [[PR]](https://github.com/OffchainLabs/prysm/pull/16814)
- Forkchoice now tracks distinct PTC attesters via a shared voted-mask bitfield; repeat votes from the same committee index overwrite the previous vote. [[PR]](https://github.com/OffchainLabs/prysm/pull/16862)
- Updated go to 1.26.4. [[PR]](https://github.com/OffchainLabs/prysm/pull/16891)
- Run the data availability check concurrently with payload verification and EL validation when processing execution payload envelopes. [[PR]](https://github.com/OffchainLabs/prysm/pull/16899)
- Add tracing spans to epoch processing (`core.state.ProcessEpoch`, `fulu.ProcessEpoch`), committee shuffling (`helpers.ShuffledIndices`), the committee cache (`committeeCache.AddCommitteeShuffledList`) and `blockChain.updateCachesPostBlockProcessing`. [[PR]](https://github.com/OffchainLabs/prysm/pull/16871)
- Avoid one interface boxing per validator in `validatorsReadOnlyVal` and `ValidatorsReadOnlySeq`, and per public key in `AggregateKeyFromIndices` and `ApplyToEveryValidator`, to reduce allocations. [[PR]](https://github.com/OffchainLabs/prysm/pull/16871)
- Adjust timing for emitting `execution_payload_available` by refactoring `ReceiveExecutionPayloadEnvelope`. [[PR]](https://github.com/OffchainLabs/prysm/pull/16894)
- Tracer now honors `OTEL_SERVICE_NAME` and `OTEL_RESOURCE_ATTRIBUTES`, and emits `service.instance.id` from `--tracing-process-name` (legacy `process_name` attribute retained for backward compatibility). [[PR]](https://github.com/OffchainLabs/prysm/pull/16882)
- PTC members submit payload attestations as soon as the `execution_payload_available` event fires. [[PR]](https://github.com/OffchainLabs/prysm/pull/16906)
- validator client begins to call new separate endpoints for duties post gloas instead of get duties v2. [[PR]](https://github.com/OffchainLabs/prysm/pull/16421)
- Gloas: request parent payload envelopes by root in parallel with parent blocks when filling pending-block gaps. [[PR]](https://github.com/OffchainLabs/prysm/pull/16908)
- Thread context through envelope `VerifySignature` instead of `context.TODO()`. [[PR]](https://github.com/OffchainLabs/prysm/pull/16935)
- Change Prysm client code into `"PM"` as per [identification document](https://github.com/ethereum/execution-apis/blob/main/src/engine/identification.md#clientcode). [[PR]](https://github.com/OffchainLabs/prysm/pull/16937)
- `GET /eth/v1/validator/execution_payload_envelope/{slot}` →. [[PR]](https://github.com/OffchainLabs/prysm/pull/16818)
- Stateful self-build now works end to end: the validator client fetches the blinded. [[PR]](https://github.com/OffchainLabs/prysm/pull/16818)
- `POST /eth/v1/beacon/execution_payload_envelopes` body shape is now selected by. [[PR]](https://github.com/OffchainLabs/prysm/pull/16818)
  - `true` → `SignedBlindedExecutionPayloadEnvelope` (stateful — BN reconstructs. [[PR]](https://github.com/OffchainLabs/prysm/pull/16818)
  - `false` → `SignedExecutionPayloadEnvelopeContents` (stateless — body carries. [[PR]](https://github.com/OffchainLabs/prysm/pull/16818)
- Pluralized gloas execution payload endpoint paths to match the REST naming. [[PR]](https://github.com/OffchainLabs/prysm/pull/16818)
- Check `shouldOverrideFCU` before computing payload attributes in `saveHeadIfNeeded`, avoiding expensive part. [[PR]](https://github.com/OffchainLabs/prysm/pull/16952)

### Fixed

- Run the `(slot, builder_index)` dedup before BLS signature verification in `validateExecutionPayloadBidGossip`. Duplicates of an already-seen bid now short-circuit without running `VerifySignature`. [[PR]](https://github.com/OffchainLabs/prysm/pull/16832)
- Cap Gloas data column sidecar cell count by `MaxBlobsPerBlockAtEpoch` at pending-queue admission, and require `KzgProofs` length to match `Column`. [[PR]](https://github.com/OffchainLabs/prysm/pull/16831)
- Fixed Gloas genesis block reconstruction so the body's `signed_execution_payload_bid.message` mirrors `state.latest_execution_payload_bid`, matching the body root committed to in `state.latest_block_header`. Without this, Prysm built a divergent genesis block (different `block_root` / `body_root` from other clients) and the validator client failed to propose at slot 1 with "parent root … does not match the latest block header signing root in state". Also initializes `parent_execution_requests` so the body's SSZ hash tree root can be computed. [[PR]](https://github.com/OffchainLabs/prysm/pull/16821)
- Correct `UpdateHead` doc comment: callers must not hold the forkchoice lock; the function acquires it internally. [[PR]](https://github.com/OffchainLabs/prysm/pull/16841)
- Avoid mutating the live head state when computing the Gloas late payload attribute. [[PR]](https://github.com/OffchainLabs/prysm/pull/16836)
- Clear the origin checkpoint block root pointer in `DeleteHistoricalDataBeforeSlot` when the origin block has been pruned, so `OriginCheckpointBlockRoot` no longer returns a dangling root. [[PR]](https://github.com/OffchainLabs/prysm/pull/16834)
- don't use statebyroot for proposer preferences gossip validation. [[PR]](https://github.com/OffchainLabs/prysm/pull/16830)
- Guard against nil `LatestExecutionPayloadBid` and `SignedExecutionPayloadBid.Message` to prevent panics in Gloas envelope processing and sync logging. [[PR]](https://github.com/OffchainLabs/prysm/pull/16845)
- Use `HeadSlot()` in `computePayloadWithdrawals` instead of reading `s.head.slot` directly, to avoid a data race with `setHead`. [[PR]](https://github.com/OffchainLabs/prysm/pull/16840)
- Protect `s.head.full` write in `postPayloadTasks` with `headLock` to avoid a data race with `setHead` and concurrent readers. [[PR]](https://github.com/OffchainLabs/prysm/pull/16839)
- `/prysm/v1/validators/head/active_set_changes`: `ActivatedValidatorIndices` now returns only validators activated in the requested epoch (previously it returned all active validators). [[PR]](https://github.com/OffchainLabs/prysm/pull/16838)
- Removed unneeded parameter. [[PR]](https://github.com/OffchainLabs/prysm/pull/16863)
- Match gossip subnet topics exactly so an attestation, blob, or sync committee message cannot be accepted on a wrong subnet whose topic shares a prefix. [[PR]](https://github.com/OffchainLabs/prysm/pull/16872)
- Verify attestation BLS signatures in the beacon API submission path before adding them to the pool. [[PR]](https://github.com/OffchainLabs/prysm/pull/16879)
- Fixed honest reorg feature in Gloas. [[PR]](https://github.com/OffchainLabs/prysm/pull/16890)
- fixed a TOCTOU race in `stategen.latestAncestor` where a concurrent `SaveFinalizedState` between `isFinalizedRoot` and `FinalizedState` could return a finalized state belonging to a different block root than the one requested. [[PR]](https://github.com/OffchainLabs/prysm/pull/16881)
- Gloas: prime the engine for `current_slot+1` after processing a payload envelope, instead of `envelope.slot+1` which is stale when the payload arrives late. [[PR]](https://github.com/OffchainLabs/prysm/pull/16910)
- Reject and penalize gossip beacon blocks with an out-of-range proposer index. [[PR]](https://github.com/OffchainLabs/prysm/pull/16917)
- Fix concurrent map iteration and write fatal in the data-column/blob data-availability wait by logging the slot-end warning from the wait loop instead of a timer goroutine. [[PR]](https://github.com/OffchainLabs/prysm/pull/16919)
- Reclaim per-peer RPC rate-limiter leaky buckets on disconnect to prevent unbounded memory growth from connection churn. [[PR]](https://github.com/OffchainLabs/prysm/pull/16916)
- Fix `POST` `/eth/v1/beacon/states/{state_id}/validator_balances` and `validator_identities` to accept empty body and array. [[PR]](https://github.com/OffchainLabs/prysm/pull/16523)
- Bound peer-reported `HeadSlot` and only raise the peer-status score denominator from validated statuses. [[PR]](https://github.com/OffchainLabs/prysm/pull/16915)
- Drop same-slot payload-present attestations in fork choice `ProcessAttestation`, matching `validate_on_attestation`. [[PR]](https://github.com/OffchainLabs/prysm/pull/16941)
- Re-enforce `validate_on_attestation`'s same-slot index-0 rule in `OnAttestation`, so pool and pending-queue attestation replays cannot credit a same-slot payload-present vote to the full node. [[PR]](https://github.com/OffchainLabs/prysm/pull/16942)
- Only send a PTC attestation if the current slot's block has canonical shuffling. [[PR]](https://github.com/OffchainLabs/prysm/pull/16946)
- Validate data-column sidecar column/commitment/proof counts against the per-slot blob limit when fetching sidecars by range or by root. [[PR]](https://github.com/OffchainLabs/prysm/pull/16918)

## [v7.1.4](https://github.com/prysmaticlabs/prysm/compare/v7.1.3...v7.1.4) - 2026-05-22

This is a maintenance release with significant progress on the Gloas implementation alongside important production fixes and performance improvements. There are no known security issues in this release. Operators may update at their convenience.

Release highlights:

- **Gloas fork progress**: PTC (payload timeliness committee) duties, payload attestation pool and gossip, proposer preferences, execution payload bid processing, builder voluntary exit handling, data column sidecar validation, observability metrics, and block proposing with P2P bids are all wired up in preparation for upcoming devnet testing.
- **Memory optimization**: Validator state representation compacted from ~264 to ~128 bytes per validator, saving ~300–450 MB of heap on mainnet (~2.2M validators). This also reduces GC pressure.
- **Sync committee duties fix**: Eliminated expensive state replays when computing sync committee members for the current period, which previously caused periodic CPU spikes ([#16686](https://github.com/OffchainLabs/prysm/issues/16686)).
- **Missed attestation fix**: Newly-activated validators no longer miss their first attestation when using `--enable-beacon-rest-api` ([#16723](https://github.com/OffchainLabs/prysm/issues/16723)).
- **Monitor indices fix**: Corrected head, source, and target reporting when using the `--monitor-indices` flag ([#16801](https://github.com/OffchainLabs/prysm/issues/16801)).
- **Crash fix**: Resolved a nil panic in `fetchOriginSidecars` when the origin checkpoint block has been pruned from the DB ([#16824](https://github.com/OffchainLabs/prysm/issues/16824)).
- **State diffs (experimental)**: `--enable-state-diff` now supports reconstructing caches from DB via hdiff nodes. This feature is experimental and not yet recommended for production use.

### Added

- added gloas support for updated index in attestation data for gRPC and rest endpoints. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16391)
- Add payload timeliness committee (PTC) attestation pool. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16486)
- Add gRPC endpoints for PTC payload attestation: PayloadAttestationData and SubmitPayloadAttestation. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16487)
- support for calling `getBeaconStateV2` using pre-payload state root. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16466)
- Added PTC duty support in DutiesV2 (`ptc_slot`) end-to-end, including assignment computation, role wiring, logging, and tests. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16489)
- Validator client PTC duty actions such as signing, and publishing ptc attestations, APIs are stubbed out in this PR. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16407)
- Add a handler for missing payloads. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16460)
- Various modification to UpdateHead and Execution Engine paths to adapt them to Gloas. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16459)
- replaces stub with call to grpc payload attestation apis. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16504)
- payload_attestation_message event triggered on grpc and gossip message received. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16506)
- Add initial Gloas observability metrics across forkchoice, blockchain, sync, payload attestation pool, validator RPC, validator client, core/gloas, and state-native. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16519)
- gRPC endpoints for attester, proposer, and sync duties. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16416)
- Add Gloas signed proposer preferences gossip topic, verification, cache, and P2P subscription. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16537)
- Gloas builder voluntary exit handling logic. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16527)
- Add gRPC endpoint `SubmitSignedProposerPreferences` for validators to broadcast proposer preferences. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16538)
- Add Gloas execution payload bid gossip topic, verification, caches, and P2P subscription. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16539)
- proposer preferences call from validator client for gloas. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16548)
- Added support for hdiff nodes to reconstruct caches from db. Use `--enable-state-diff` to test this feature. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16389)
- Use highest execution payload bid cache to select P2P bid over self-build when proposing Gloas blocks. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16577)
- Add `--disable-log-colors` flag to beacon-chain and validator to suppress ANSI color codes in log output, useful when redirecting logs to a file or pipe. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16574)

### Changed

- Use `InitializeFromProtoUnsafeXXX` instead of `InitializeFromProtoXXX` when possible. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16420)
- Performance improvement in state (MarshalSSZ): use copy() instead of byte-by-byte loop in BlockRoots, RandaoMixes, and HistoricalRoots. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16483)
- Wire payload attestation pool into sync service and improve gossip subscriber with nil checks, structured logging, and pool insertion. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16492)
- Implement payload attestation packing in block proposer: retrieve from pool, filter by parent slot and block root, sort deterministically, and include in Gloas blocks. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16493)
- Remove unnecessary memory allocation while encoding in JSON at `GetBeaconStateV2`. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16485)
- Removed next epoch lookahead from PTC duties. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16517)
- Refactor Gloas `data_column_sidecar` gossip validation into dedicated sync and verification paths, verify against `bid.blob_kzg_commitments`, and dedupe by `(beacon_block_root, index)`. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16515)
- Return nil error when ignoring already-seen data column sidecars during gossip validation to reduce log noise. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16536)
- Replace `multi_value_slice.Slice[*ethpb.Validator]` by `multi_value_slice.Slice[stateutil.CompactValidator]` to reduce memory usage. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16535)
- Correct log in VerifyBlobKZGProofBatch. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16552)
- `StateByRootIfCachedNoCopy` now also checks the epoch boundary state cache. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16511)
- Use `state.ReadOnlyBeaconState` instead of state.BeaconState when possible. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16511)
- gRPC for proposer preferences takes in an array in the request instead of just 1 item. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16554)
- Include git commit hash in `/eth/v1/node/version` response. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16541)
- Fix `ExecutionPayloadEnvelopesByRange` to only serve canonical payloads by walking the `ParentBlockHash` chain backward from a successor block. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16553)
- Add `ParentBlockHash` field to `BlindedExecutionPayloadEnvelope` proto to enable the backward walk without loading full blocks. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16553)
- Add block hash indexing for `BlindedExecutionPayloadEnvelope` in DB. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16553)
- Pre-allocate validatorKeys slice in insertValidatorHashes. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16558)
- changed grpc GetDutiesV2 to return proposer duties post fulu via the endpoint. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16564)
- `GetSyncCommitteeDuties` now fetches the state at the current epoch for current and next-period requests to avoid expensive state replays. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16688)
- `getFCUArgs`: skip payload attribute computation when not in regular sync, since the FCU is never sent to the engine in that case. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16721)
- Update go-ethereum to v1.17.3. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16775)
- `pingHandler`: Use service context instead of background context. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16802)
- `monitor`: Move the `Processed aggregated attestation` log to debug. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16802)
- Lower log level from `Error` to `Debug` when the committee cache cannot be updated in `ActiveValidatorIndices`. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16816)

### Fixed

- Fix file descriptor leaks in `CopyFile`: close both source and destination files with deferred close. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16480)
- Fix unclosed HTTP response bodies and file descriptors in E2E test infrastructure. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16481)
- Allow `GET /eth/v1/beacon/execution_payload_envelope/{block_root}` to resolve standard beacon block IDs such as slots and `head`, instead of requiring only a hex block root. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16495)
- payload attestation should only need to consume on insert. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16503)
- Fix spurious "Head changed due to attestations" log firing every tick for pre-Gloas (Fulu) blocks. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16508)
- changed /eth/v1/beacon/execution_payload_envelope/{block_root} to /eth/v1/beacon/execution_payload_envelope/{block_id} defined in beacon apis. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16521)
- Fix `TestProcessPendingDepositsMultiplesSameDeposits` to properly test that duplicate pending deposits for the same key top up a single validator instead of creating duplicates. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16529)
- Fix forkchoice balance underflow when attestation slot changes across epochs for the same head block. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16520)
- Use read-only validator accessor in IsPayloadTimelyCommittee. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16530)
- Prevent spurious `full=true` head at the Fulu→Gloas fork boundary when the first Gloas block has an empty payload variant. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16510)
- Proposer uses correct payload content lookup root to retrieve pre-state in Gloas. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16496)
- Reject or ignore index-1 attestations when the execution payload for the attested block is invalid or has not been seen. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16559)
- Fix forkchoice safe/finalized hash to use canonical payload status instead of blindly preferring the full node. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16556)
- Fix forkchoice balance underflow caused by f.balances drifting when justified balances change between vote rotations. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16560)
- Validator Client halts duties until selection call is finished in DV. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16509)
- Record payload id in the cache. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16563)
- Fix logging level bug for non-text formats. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16567)
- Fix flaky `TestVerifyConnectivity` by using a local TCP listener instead of an external Google IP. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16575)
- Fix Gloas payload attributes to use `PayloadExpectedWithdrawals` from state when parent block is empty, preventing withdrawal mismatch errors in execution payload envelope verification. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16566)
- Invert `execution_payment` gossip validation for `execution_payload_bid` to correctly reject bids with non-zero `execution_payment`. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16565)
- fix fall back case for head even on previousDutyDependentRoot equal to zero hash. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16576)
- Fixed StateByRoot to behave correctly on Gloas. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16482)
- Fixed missed first attestation for newly-activated validators when the validator client runs with `--enable-beacon-rest-api`. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16726)
- Fix correct head, source and target behaviour when using the `--monitor-indices` flag. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16802)
- Fix nil interface panic in `fetchOriginSidecars` when the origin checkpoint block has been pruned from the DB. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16825)

## [v7.1.3](https://github.com/prysmaticlabs/prysm/compare/v7.1.2...v7.1.3) - 2026-03-18

This release brings extensive Gloas (next fork) groundwork, a major logging infrastructure overhaul, and numerous performance optimizations across the beacon chain. A security update to go-ethereum v1.16.8 is also included.

Release highlights:

- **Gloas fork preparation**: Builder registry, bid processing, payload attestation, proposer slashing, slot processing, block API endpoints, and duty timing intervals are all wired up.
- **Logging revamp**: New ephemeral debug logfile (24h retention, enabled by default), per-package loggers with CI enforcement, per-hook verbosity control (`--log.vmodule`), and a version banner at startup.
- **Performance**: Forkchoice updates moved to background, post-Electra attestation data cached per slot, parallel data column cache warmup, reduced heap allocations in SSZ marshaling and `MixInLength`, and proposer preprocessing behind a feature flag.
- **Validator client**: gRPC fallback now matches the REST API implementation — both connect only to fully synced nodes. The gRPC health endpoint returns an error on syncing/optimistic status.
- **Security**: go-ethereum updated to v1.16.8; fixed an authentication bypass on `/v2/validator/*` endpoints.
- **State storage**: Initial support for the `hdiff` state-diff feature — migration-to-cold and DB initialization are now available behind feature flags.

There are no known security issues in this release. Operators can update at their convenience.

### Added

- Use the head state to validate attestations for the previous epoch if head is compatible with the target checkpoint. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16109)
- Added separate logrus hooks for handling the formatting and output of terminal logs vs log-file logs, instead of the. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16102)
- Batch publish data columns for faster data propogation. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16183)
- `--disable-get-blobs-v2` flag. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16155)
- Update spectests to v1.7.0-alpha.0. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16219)
- Added basic Gloas builder support (`Builder` message and `BeaconStateGloas` `builders`/`next_withdrawal_builder_index` fields). [[PR]](https://github.com/prysmaticlabs/prysm/pull/16164)
- Added an ephemeral debug logfile that for beacon and validator nodes that captures debug-level logs for 24 hours. It. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16108)
- Add a feature flag to pass spectests with low validator count. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16231)
- Add feature flag `--enable-proposer-preprocessing` to process the block and verify signatures before proposing. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15920)
- Add `ProofByFieldIndex` to generalize merkle proof generation for `BeaconState`. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15443)
- Update spectests to v1.7.0-alpha-1. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16246)
- Add feature flag to use hashtree instead of gohashtre. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16216)
- Migrate to cold with the hdiff feature. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16049)
- Adding basic fulu fork transition support for mainnet and minimal e2e tests (multi scenario is not included). [[PR]](https://github.com/prysmaticlabs/prysm/pull/15640)
- `commitment_count_in_gossip_processed_blocks` gauge metric to track the number of blob KZG commitments in processed beacon blocks. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16254)
- Add Gloas latest execution bid processing. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15638)
- Added shell completion support for `beacon-chain` and `validator` CLI tools. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16245)
- add pending payments processing and quorum threshold, plus spectests and state hooks (rotate/append). [[PR]](https://github.com/prysmaticlabs/prysm/pull/15655)
- Add slot processing with execution payload availability updates. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15730)
- Implement modified proposer slashing for gloas. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16212)
- Added missing beacon config in fulu so that the presets don't go missing in /eth/v1/config/spec beacon api. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16170)
- Close opened file in data_column.go. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16274)
- Flag `--log.vmodule` to set per-package verbosity levels for logging. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16272)
- Added a version log at startup to display the version of the build. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16283)
- gloas block return support for /eth/v2/beacon/blocks/{block_id} and /eth/v1/beacon/blocks/{block_id}/root endpoints. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16278)
- Add Gloas process payload attestation. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15650)
- Initialize db with state-diff feature flag. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16203)
- Gloas-specific timing intervals for validator attestation, aggregation, and sync duties. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16291)
- Added new proofCollector type to ssz-query. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16177)
- Added README for maintaining specrefs. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16302)
- The ability to download the nightly reference tests from a specific day. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16298)
- Set beacon node options after reading the config file. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16320)
- Implement finalization-based eviction for `CheckpointStateCache`. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16458)

### Changed

- Performance improvement in ProcessConsolidationRequests: Use more performance HasPendingBalanceToWithdraw instead of PendingBalanceToWithdraw as no need to calculate full total pending balance. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16189)
- Extend `httperror` analyzer to more functions. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16186)
- Do not check block signature on state transition. [[PR]](https://github.com/prysmaticlabs/prysm/pull/14820)
- Notify the engine about forkchoice updates in the background. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16149)
- Use a separate context when updating the slot cache. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16209)
- Data column sidecars cache warmup: Process in parallel all sidecars for a given epoch. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16207)
- Use lookahead to validate data column sidecar proposer index. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16202)
- Summarize DEBUG log corresponding to incoming via gossip data column sidecar. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16210)
- Added a log.go file for every important package with a logger variable containing a `package` field set to the package. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16059)
- Added a CI check to ensure every important package has a log.go file with the correct `package` field. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16059)
- Changed the log formatter to use this `package` field instead of the previous `prefix` field. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16059)
- Replaced `time.Sleep` with `require.Eventually` polling in tests to fix flaky behavior caused by race conditions between goroutines and assertions. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16217)
- changed IsHealthy check to IsReady for validator client's interpretation from /eth/v1/node/health, 206 will now return false as the node is syncing. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16167)
- Performance improvement in state (MarshalSSZTo): use copy() instead of byte-by-byte loop which isn't required. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16222)
- Moved verbosity settings to be configurable per hook, rather than just globally. This allows us to control the. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16106)
- updated go ethereum to 1.16.7. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15640)
- Use dependent root and target root to verify data column proposer index. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16250)
- post electra we now call attestation data once per slot and use a cache for subsequent requests. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16236)
- Avoid unnessary heap allocation while calling MixInLength. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16251)
- Log commitments instead of indices in missingCommitError. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16258)
- Added some defensive checks to prevent overflows in block batch requests. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16227)
- gRPC health endpoint will now return an error on syncing or optimistic status showing that it's unavailable. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16294)
- Sample PTC per committee to reduce allocations. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16293)
- gRPC fallback now matches rest api implementation and will also check and connect to only synced nodes. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16215)
- Improved node fallback logs. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16316)
- Improved integrations with ethspecify so specrefs can be used throughout the codebase. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16304)
- Fixed the logging issue described in #16314. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16322)

### Removed

- removed github.com/MariusVanDerWijden/FuzzyVM and github.com/MariusVanDerWijden/tx-fuzz due to lack of support post 1.16.7, only used in e2e for transaction fuzzing. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15640)
- Remove unused `delay` parameter from `fetchOriginDataColumnSidecars` function. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16262)
- Batching of KZG verification for incoming via gossip data column sidecars. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16240)
- `--disable-get-blobs-v2` flag from help. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16265)
- gRPC resolver for load balancing, the new implementation matches rest api's so we should remove the resolver so it's handled the same way for consistency. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16215)

### Fixed

- avoid panic when fork schedule is empty [#16175](https://github.com/OffchainLabs/prysm/pull/16175). [[PR]](https://github.com/prysmaticlabs/prysm/pull/16175)
- Fix validation logic for `--backfill-oldest-slot`, which was rejecting slots newer than 1056767. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16173)
- Don't call trace.WithMaxExportBatchSize(trace.DefaultMaxExportBatchSize) twice. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16211)
- When adding the `--[semi-]supernode` flag, update the ealiest available slot accordingly. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16230)
- fixed broken and old links to actual. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15856)
- stop SlotIntervalTicker goroutine leaks [#16241](https://github.com/OffchainLabs/prysm/pull/16241). [[PR]](https://github.com/prysmaticlabs/prysm/pull/16241)
- Fix `prysmctl testnet generate-genesis` to use the timestamp from `--geth-genesis-json-in` when `--genesis-time` is not explicitly provided. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16239)
- Prevent authentication bypass on direct `/v2/validator/*` endpoints by enforcing auth checks for non-public routes. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16226)
- Fixed a typo: AggregrateDueBPS -> AggregateDueBPS. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16194)
- Fixed a bug in `hack/check-logs.sh` where untracked files were ignored. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16287)
- Fix hashtree release builds. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16288)
- Fix Bazel build failure on macOS x86_64 (darwin_amd64) (adds missing assembly stub to hashtree patch). [[PR]](https://github.com/prysmaticlabs/prysm/pull/16281)
- a potential race condition when switching hosts quickly and reconnecting to same host on an old connection. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16316)
- Fixed a bug where `cmd/beacon-chain/execution` was being ignored by `hack/gen-logs.sh` due to a `.gitignore` rule. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16328)

### Security

- Update go-ethereum to v1.16.8. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16252)

## [v7.1.2](https://github.com/prysmaticlabs/prysm/compare/v7.1.1...v7.1.2) - 2026-01-07

Happy new year! This patch release is very small. The main improvement is better management of pending attestation aggregation via [PR 16153](https://github.com/OffchainLabs/prysm/pull/16153).

### Added

- `primitives.BuilderIndex`: SSZ `uint64` wrapper for builder registry indices. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16169)

### Changed

- the /eth/v2/beacon/pool/attestations and /eth/v1/beacon/pool/sync_committees now returns a 503 error if the node is still syncing, the rest api is also working in a similar process to gRPC broadcasting immediately now. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16152)
- `validateDataColumn`: Remove error logs. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16157)
- Pending aggregates: When multiple aggregated attestations only differing by the aggregator index are in the pending queue, only process one of them. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16153)

### Fixed

- Fix the missing fork version object mapping for Fulu in light client p2p. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16151)
- Do not process slots and copy states for next epoch proposers after Fulu. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16168)

## [v7.1.1](https://github.com/prysmaticlabs/prysm/compare/v7.1.0...v7.1.1) - 2025-12-18

Release highlights:

- Fixed potential deadlock scenario in data column batch verification
- Improved processing and metrics for cells and proofs

We are aware of [an issue](https://github.com/OffchainLabs/prysm/issues/16160) where Prysm struggles to sync from an out of sync state. We will have another release before the end of the year to address this issue.

Our postmortem document from the December 4th mainnet issue has been published on our [documentation site](https://prysm.offchainlabs.com/docs/misc/mainnet-postmortems/)

### Added

- Track the dependent root of the latest finalized checkpoint in forkchoice. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16103)
- Proposal design document to implement graffiti. Currently it is empty by default and the idea is to have it of the form GE168dPR63af. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15983)
- Add support for detecting and logging per address reachability via libp2p AutoNAT v2. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16100)
- Static analyzer that ensures each `httputil.HandleError` call is followed by a `return` statement. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16134)
- Prometheus histogram `cells_and_proofs_from_structured_computation_milliseconds` to track computation time for cells and proofs from structured blobs. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16115)
- Prometheus histogram `get_blobs_v2_latency_milliseconds` to track RPC latency for `getBlobsV2` calls to the execution layer. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16115)

### Changed

- Optimise migratetocold by not doing brute force for loop. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16101)
- e2e sync committee evaluator now skips the first slot after startup, we already skip the fork epoch for checks here, this skip only applies on startup, due to altair always from 0 and validators need to warm up. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16145)
- Run `ComputeCellsAndProofsFromFlat` in parallel to improve performance when computing cells and proofs. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16115)
- Run `ComputeCellsAndProofsFromStructured` in parallel to improve performance when computing cells and proofs. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16115)

### Removed

- Unnecessary copy is removed from Eth1DataHasEnoughSupport. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16118)

### Fixed

- Incorrect constructor return type [#16084](https://github.com/OffchainLabs/prysm/pull/16084). [[PR]](https://github.com/prysmaticlabs/prysm/pull/16084)
- Fixed possible race when validating two attestations at the same time. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16105)
- Fix missing return after version header check in SubmitAttesterSlashingsV2. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16126)
- Fix deadlock in data column gossip KZG batch verification when a caller times out preventing result delivery. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16141)
- Fixed replay state issue in rest api caused by attester and sync committee duties endpoints. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16136)
- Do not error when committee has been computed correctly but updating the cache failed. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16142)
- Prevent blocked sends to the KZG batch verifier when the caller context is already canceled, avoiding useless queueing and potential hangs. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16144)

## [v7.1.0](https://github.com/prysmaticlabs/prysm/compare/v7.0.0...v7.1.0) - 2025-12-10

This release includes several key features/fixes. If you are running v7.0.0 then you should update to v7.0.1 or later and remove the flag `--disable-last-epoch-targets`. 

Release highlights:

- Backfill is now supported in Fulu. Backfill from checkpoint sync now supports data columns. Run with `--enable-backfill` when using checkpoint sync.
- A new node configuration to custody enough data columns to reconstruct blobs. Use flag `--semi-supernode` to custody at least 50% of the data columns.
- Critical fixes in attestation processing.

A post mortem doc with full details on the mainnet attestation processing issue from December 4th is expected in the coming days. 

### Added

- add fulu support to light client processing. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15995)
- Record data column gossip KZG batch verification latency in both the pooled worker and fallback paths so the `beacon_kzg_verification_data_column_batch_milliseconds` histogram reflects gossip traffic, annotated with `path` labels to distinguish the sources. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16018)
- Implement Gloas state. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15611)
- Add initial configs for the state-diff feature. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15903)
- Add kv functions for the state-diff feature. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15903)
- Add supported version for fork versions. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16030)
- prometheus metric `gossip_attestation_verification_milliseconds` to track attestation gossip topic validation latency. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15785)
- Integrate state-diff into `State()`. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16033)
- Implement Gloas fork support in consensus-types/blocks with factory methods, getters, setters, and proto handling. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15618)
- Integrate state-diff into `HasState()`. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16045)
- Added `--semi-supernode` flag to custody half of a super node's datacolumn requirements but allowing for reconstruction for blob retrieval. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16029)
- Data column backfill. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15580)
- Backfill metrics for columns: backfill_data_column_sidecar_downloaded, backfill_data_column_sidecar_downloaded_bytes, backfill_batch_columns_download_ms, backfill_batch_columns_verify_ms. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15580)
- prometheus summary `gossip_data_column_sidecar_arrival_milliseconds` to track data column sidecar arrival latency since slot start. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16099)

### Changed

- Improve readability in slashing import and remove duplicated code. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15957)
- Use dependent root instead of target when possible. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15996)
- Changed `--subscribe-all-data-subnets` flag to `--supernode` and aliased `--subscribe-all-data-subnets` for existing users. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16012)
- Use explicit slot component timing configs. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15999)
- Downgraded log level from INFO to DEBUG on PrepareBeaconProposer updated fee recipients. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15998)
- Change the logging behaviour of Updated fee recipients to only log count of validators at Debug level and all validator indices at Trace level. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15998)
- Stop emitting payload attribute events during late block handling when we are not proposing the next slot. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16026)
- Initialize the `ExecutionRequests` field in gossip block map. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16047)
- Avoid redundant WithHttpEndpoint when JWT is provided. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16032)
- Removed dead slot parameter from blobCacheEntry.filter. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16021)
- Added log prefix to the `genesis` package. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16075)
- Added log prefix to the `params` package. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16075)
- `WithGenesisValidatorsRoot`: Use camelCase for log field param. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16075)
- Move `Origin checkpoint found in db` from WARN to INFO, since it is the expected behaviour. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16075)
- backfill metrics that changed name and/or histogram buckets: backfill_batch_time_verify -> backfill_batch_verify_ms, backfill_batch_time_waiting -> backfill_batch_waiting_ms, backfill_batch_time_roundtrip -> backfill_batch_roundtrip_ms, backfill_blocks_bytes_downloaded -> backfill_blocks_downloaded_bytes, backfill_batch_time_verify -> backfill_batch_verify_ms, backfill_batch_blocks_time_download -> backfill_batch_blocks_download_ms, backfill_batch_blobs_time_download -> backfill_batch_blobs_download_ms, backfill_blobs_bytes_downloaded -> backfill_blocks_downloaded_bytes. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15580)
- Move the "Not enough connected peers" (for a given subnet) from WARN to DEBUG. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16087)
- `blobsDataFromStoredDataColumns`: Ask the use to use the `--supernode` flag and shorten the error mesage. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16097)
- Introduced flag `--ignore-unviable-attestations` (replaces and deprecates `--disable-last-epoch-targets`) to drop attestations whose target state is not viable; default remains to process them unless explicitly enabled. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16094)

### Removed

- Remove validator cross-client from end-to-end tests. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16025)
- `NUMBER_OF_COLUMNS` configuration (not in the specification any more, replaced by a preset). [[PR]](https://github.com/prysmaticlabs/prysm/pull/16073)
- `MAX_CELLS_IN_EXTENDED_MATRIX` configuration (not in the specification any more). [[PR]](https://github.com/prysmaticlabs/prysm/pull/16073)

### Fixed

- Nil check for block if it doesn't exist in the DB in fetchOriginSidecars. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16006)
- Fix proposals progress bar count [#16020](https://github.com/OffchainLabs/prysm/pull/16020). [[PR]](https://github.com/prysmaticlabs/prysm/pull/16020)
- Move `BlockGossipReceived` event to the end of gossip validation. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16031)
- Fix state diff repetitive anchor slot bug. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16037)
- Check the JWT secret length is exactly 256 bits (32 bytes) as per Engine API specification. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15939)
- http_error_count now matches the other cases by listing the endpoint name rather than the actual URL requested. This improves metrics cardinality. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16055)
- Fix array out of bounds in static analyzer. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16058)
- fixes E2E tests to be able to start from Electra genesis fork or future forks. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16048)
- Use head state to validate attestations for old blocks if they are compatible. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16095)

## [v7.0.1](https://github.com/prysmaticlabs/prysm/compare/v7.0.0...v7.0.1) - 2025-12-08

This patch release contains 4 cherry-picked changes to address the mainnet attestation processing issue from 2025-12-04. Operators are encouraged to update to this release as soon as practical. As of this release, the feature flag `--disable-last-epoch-targets` has been deprecated and can be safely removed from your node configuration. 

A post mortem doc with full details is expected to be published later this week.

### Changed

- Move the "Not enough connected peers" (for a given subnet) from WARN to DEBUG. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16087)
- Use dependent root instead of target when possible. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15996)
- Introduced flag `--ignore-unviable-attestations` (replaces and deprecates `--disable-last-epoch-targets`) to drop attestations whose target state is not viable; default remains to process them unless explicitly enabled. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16094)

### Fixed

- Use head state to validate attestations for old blocks if they are compatible. [[PR]](https://github.com/prysmaticlabs/prysm/pull/16095)


## [v7.0.0](https://github.com/prysmaticlabs/prysm/compare/v6.1.4...v7.0.0) - 2025-11-10

This is our initial mainnet release for the Ethereum mainnet Fulu fork on December 3rd, 2025. All operators MUST update to v7.0.0 or later release prior to the fulu fork epoch `411392`. See the [Ethereum Foundation blog post](https://blog.ethereum.org/2025/11/06/fusaka-mainnet-announcement) for more information on Fulu.

Other than the mainnet fulu fork schedule, there are a few callouts in this release:
- `by-epoch` blob storage format is the default for new installations. Users that haven't migrated will see a warning to migrate to the new format. Existing deployments may set `--blob-storage-layout=by-epoch` to perform the migration.
- Several deprecated flags have been deleted! Please review the "removed" section of this changelog carefully. If you are referencing a removed flag, Prysm will not start! All of these flags had no effect for at least one release.
- Several deprecated API endpoints have been deleted. Please review the "removed" section of this changelog carefully. 
- Backfill is not supported in Fulu. This is expected to be fixed in the next release and should be delivered prior to the mainnet activation fork.
- The builder default gas limit is raised from `45000000` (45 MGas) to `60000000` (60 MGas).
- Several bug fixes and improvements.

### Added

- Allow custom headers in validator client HTTP requests. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15884)
- Metric to track data columns recovered from execution layer. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15924)
- Metrics: Add count of peers per direction and type (inbound/outbound), (TCP/QUIC). [[PR]](https://github.com/prysmaticlabs/prysm/pull/15922)
- `p2p_subscribed_topic_peer_total`: Reset to avoid dangling values. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15922)
- Add `p2p_minimum_peers_per_subnet` metric. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15922)
- Added GeneralizedIndicesFromPath function to calculate the GIs for a given sszInfo object and a PathElement. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15873)
- Add Gloas protobuf definitions with spec tests and SSZ serialization support. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15601)
- Fulu fork epoch for mainnet configurations set for December 3, 2025, 09:49:11pm UTC. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15975)
- Added BPO schedules for December 9, 2025, 02:21:11pm UTC and January 7, 2026, 01:01:11am UTC. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15975)

### Changed

- Updated consensus spec tests to v1.6.0-beta.1 with new hashes and URL template. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15918)
- Use the `by-epoch' blob storage layout by default and log a warning to users who continue to use the flat layout, encouraging them to switch. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15904)
- Update go-netroute to `v0.3.0`. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15934)
- Introduced Path type for SSZ-QL queries and updated PathElement (removed Length field, kept Index) enforcing that len queries are terminal (at most one per path). [[PR]](https://github.com/prysmaticlabs/prysm/pull/15935)
- Changed length query syntax from `block.payload.len(transactions)` to `len(block.payload.transactions)`. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15935)
- Update `go-netroute` to `v0.4.0`. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15949)
- Updated consensus spec tests to v1.6.0-beta.2. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15960)
- Updated go bitfield from prysmaticlabs to offchainlabs. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15968)
- Bump builder default gas limit from `45000000` (45 MGas) to `60000000` (60 MGas). [[PR]](https://github.com/prysmaticlabs/prysm/pull/15979)
- Use head state for block pubsub validation when possible. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15972)
- updated consensus spec to 1.6.0 from 1.6.0-beta.2. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15975)
- Upgrade Prysm v6 to v7. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15989)
- Use head state readonly when possible to validate data column sidecars. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15977)

### Removed

- log mentioning removed flag `--show-deposit-data`. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15926)
- Remove Beacon API endpoints that were deprecated in Electra: `GET /eth/v1/beacon/deposit_snapshot`, `GET /eth/v1/beacon/blocks/{block_id}/attestations`, `GET /eth/v1/beacon/pool/attestations`, `POST /eth/v1/beacon/pool/attestations`, `GET /eth/v1/beacon/pool/attester_slashings`, `POST /eth/v1/beacon/pool/attester_slashings`, `GET /eth/v1/validator/aggregate_attestation`, `POST /eth/v1/validator/aggregate_and_proofs`, `POST /eth/v1/beacon/blocks`, `POST /eth/v1/beacon/blinded_blocks`, `GET /eth/v1/builder/states/{state_id}/expected_withdrawals`. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15962)
- Deprecated flag `--enable-optional-engine-methods` has been removed. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15986)
- Deprecated flag `--disable-build-block-parallel` has been removed. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15986)
- Deprecated flag `--disable-reorg-late-blocks` has been removed. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15986)
- Deprecated flag `--disable-optional-engine-methods` has been removed. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15986)
- Deprecated flag `--disable-aggregate-parallel` has been removed. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15986)
- Deprecated flag `--enable-eip-4881` has been removed. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15986)
- Deprecated flag `--disable-eip-4881` has been removed. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15986)
- Deprecated flag `--enable-verbose-sig-verification` has been removed. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15986)
- Deprecated flag `--enable-debug-rpc-endpoints` has been removed. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15986)
- Deprecated flag `--beacon-rpc-gateway-provider` has been removed. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15986)
- Deprecated flag `--disable-grpc-gateway` has been removed. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15986)
- Deprecated flag `--enable-experimental-state` has been removed. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15986)
- Deprecated flag `--enable-committee-aware-packing` has been removed. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15986)
- Deprecated flag `--interop-genesis-time` has been removed. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15986)
- Deprecated flag `--interop-num-validators` has been removed (from beacon-chain only; still available in validator client). [[PR]](https://github.com/prysmaticlabs/prysm/pull/15986)
- Deprecated flag `--enable-quic` has been removed. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15986)
- Deprecated flag `--attest-timely` has been removed. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15986)
- Deprecated flag `--disable-experimental-state` has been removed. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15986)
- Deprecated flag `--p2p-metadata` has been removed. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15986)

### Fixed

- Remove `Reading static P2P private key from a file.` log if Fulu is enabled. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15913)
- `blobSidecarByRootRPCHandler`: Do not serve a sidecar if the corresponding block is not available. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15933)
- `dataColumnSidecarByRootRPCHandler`: Do not serve a sidecar if the corresponding block is not available. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15933)
- Fix incorrect version used when sending attestation version in Fulu. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15950)
- Changed the behavior of topic subscriptions such that only topics that require the active validator count will compute that value. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15955)
- Added a Mutex to the computation of active validator count during topic subscription to avoid a race condition where multiple goroutines are computing the same work. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15955)
- `RODataColumnsVerifier.ValidProposerSignature`: Ensure the expensive signature verification is only performed once for concurrent requests for the same signature data. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15954)
- use filepath for path operations (clean, join, etc.) to ensure correct behavior on Windows. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15953)
- Fix #15969: Handle addition overflow in `/eth/v1/beacon/rewards/attestations/{epoch}`. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15970)
- `SidecarProposerExpected`: Add the slot in the single flight key. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15976)
- Ensures the rate limitation is respected for by root blob and data column sidecars requests. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15981)
- Use head only if its compatible with target for attestation validation. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15965)
- Backfill disabled if checkpoint sync origin is after fulu fork due to lack of DataColumnSidecar support in backfill. To track the availability of fulu-compatible backfill please watch https://github.com/OffchainLabs/prysm/issues/15982. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15987)
- `SidecarProposerExpected`: Use the correct value of proposer index in the singleflight group. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15993)

## [v6.1.4](https://github.com/prysmaticlabs/prysm/compare/v6.1.3...v6.1.4) - 2025-10-24

This release includes a bug fix affecting block proposals in rare cases, along with an important update for Windows users running post-Fusaka fork.

### Added

- SSZ-QL: Add endpoints for `BeaconState`/`BeaconBlock`. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15888)
- Add native state diff type and marshalling functions. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15250)
- Update the earliest available slot after pruning operations in  beacon chain database pruner. This ensures the P2P layer accurately knows which historical data is available after pruning, preventing nodes from advertising or attempting to serve data that has been pruned. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15694)

### Fixed

- Correctly advertise (in ENR and beacon API) attestation subnets when using `--subscribe-all-subnets`. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15880)
- `randomPeer`: Return if the context is cancelled when waiting for peers. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15876)
- Improve error message when the byte count read from disk when reading a data column sidecars is lower than expected. (Mostly, because the file is truncated.). [[PR]](https://github.com/prysmaticlabs/prysm/pull/15881)
- Delete the genesis state file when --clear-db / --force-clear-db is specified. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15883)
- Fix sync committee subscription to use subnet indices instead of committee indices. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15885)
- Fixed metadata extraction on Windows by correctly splitting file paths. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15899)
- `VerifyDataColumnsSidecarKZGProofs`: Check if sizes match. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15892)
- Fix recoverStateSummary to persist state summaries in stateSummaryBucket instead of stateBucket (#15896). [[PR]](https://github.com/prysmaticlabs/prysm/pull/15896)
- `updateCustodyInfoInDB`: Use `NumberOfCustodyGroups` instead of `NumberOfColumns`. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15908)
- Sync committee uses correct state to calculate position. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15905)

## [v6.1.3](https://github.com/prysmaticlabs/prysm/compare/v6.1.2...v6.1.3) - 2025-10-20

This release has several important beacon API and p2p fixes.

### Added

- Add Grandine to P2P known agents. (Useful for metrics). [[PR]](https://github.com/prysmaticlabs/prysm/pull/15829)
- Delegate sszInfo HashTreeRoot to FastSSZ-generated implementations via SSZObject, enabling roots calculation for generated types while avoiding duplicate logic. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15805)
- SSZ-QL: Use `fastssz`'s `SizeSSZ` method for calculating the size of `Container` type. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15864)
- SSZ-QL: Access n-th element in `List`/`Vector`. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15767)

### Changed

- Do not verify block data when calculating rewards. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15819)
- Process pending attestations after pending blocks are cleared. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15824)
- updated web3signer to 25.9.1. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15832)
- Gracefully handle submit blind block returning 502 errors. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15848)
- Improve returning individual message errors from Beacon API. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15835)
- SSZ-QL: Clarify `Size` method with more sophisticated `SSZType`s. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15864)

### Fixed

- Use service context and continue on slasher attestation errors (#15803). [[PR]](https://github.com/prysmaticlabs/prysm/pull/15803)
- block event probably shouldn't be sent on certain block processing failures, now sends only on successing processing Block is NON-CANONICAL, Block IS CANONICAL but getFCUArgs FAILS, and Full success. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15814)
- Fixed web3signer e2e, issues caused due to a regression on old fork support. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15832)
- Do not mark blocks as invalid from ErrNotDescendantOfFinalized. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15846)
- Fixed [#15812](https://github.com/OffchainLabs/prysm/issues/15812): Gossip attestation validation incorrectly rejecting attestations that arrive before their referenced blocks. Previously, attestations were saved to the pending queue but immediately rejected by forkchoice validation, causing "not descendant of finalized checkpoint" errors. Now attestations for missing blocks return `ValidationIgnore` without error, allowing them to be properly processed when their blocks arrive. This eliminates false positive rejections and prevents potential incorrect peer downscoring during network congestion. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15840)
- Mark the block as invalid if it has an invalid signature. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15847)
- Display error messages from the server verbatim when they are not encoded as `application/json`. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15860)
- `HasAtLeastOneIndex`: Check the index is not too high. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15865)
- Fix `/eth/v1/beacon/blob_sidecars/` beacon API is the fulu fork epoch is set to the far future epoch. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15867)
- `dataColumnSidecarsByRangeRPCHandler`: Gracefully close the stream if no data to return. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15866)
- `VerifyDataColumnSidecar`: Check if there is no too many commitments. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15859)
- `WithDataColumnRetentionEpochs`: Use `dataColumnRetentionEpoch` instead of `blobColumnRetentionEpoch`. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15872)
- Mark epoch transition correctly on new head events. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15871)
- reject committee index >= committees_per_slot in unaggregated attestation validation. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15855)
- Decreased attestation gossip validation batch deadline to 5ms. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15882)

## [v6.1.2](https://github.com/prysmaticlabs/prysm/compare/v6.1.1...v6.1.2) - 2025-10-10

This release has several important fixes to improve Prysm's peering, stability, and attestation inclusion on mainnet and all testnets. All node operators are encouraged to update to this release as soon as practical for the best mainnet performance.

### Added

- Added a 1 minute timeout on PruneAttestationOnEpoch operations to prevent very large bolt transactions. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15746)
- Added expected delay before broadcasting light client p2p messages. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15776)

### Changed

- Replaced reflect.TypeOf with reflect.TypeFor. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15627)
- Bazel builds with `--config=release` now properly apply `--strip=always` to strip debug symbols from the release assets. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15774)
- Add sources for compute_fork_digest to specrefs. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15699)
- Aggregate logs when broadcasting data column sidecars (one per root instead of one per sidecar). [[PR]](https://github.com/prysmaticlabs/prysm/pull/15748)
- `c-kzg-4844`: Update from `v2.1.1` to `v2.1.5`. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15708)
- Process pending attestations as soon as the block arrives. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15791)
- Compare received LC messages over gossipsub with locally computed ones before forwarding. Also no longer save updates. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15783)
- Optimize pending attestation processing by adding batching. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15801)

### Removed

- removed unused configs and hides prysm specific configs from `/eth/v1/config/spec` endpoint. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15797)

### Fixed

- SSZ-QL: Support nested `List` type (e.g., `ExecutionPayload.Transactions`). [[PR]](https://github.com/prysmaticlabs/prysm/pull/15725)
- Fixing Unsupported config field kind; value forwarded verbatim errors for type string. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15773)
- fix /eth/v1/config/spec endpoint to properly skip omitted values. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15777)
- Fix ProduceSyncCommitteeContribution not returning error when committee index is out of range. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15770)
- adding in improvements to getduties v2, replaces helpers.PrecomputeCommittees() ( exepensive ) with CommitteeAssignments. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15784)
- Avoid unnecessary calls to `ExitInformation()`. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15764)
- `inclusionProofKey`: Include the commitments in the key. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15795)
- Do not reject peers if they have a mismatched version|digest when the next for epoch is FAR_FUTURE_EPOCH. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15798)
- Don't include entries in the fork schedule if their epoch is set to far future epoch. Avoids reporting next_fork_version == <unscheduled fork>. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15799)
- Wait for custody info to be initialized before querying them. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15804)
- fixes level=error msg="Could not clean up dirty states" error="OriginBlockRoot: not found in db" prefix=state-gen error when starting in kurtosis. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15808)
- Correctly clear disconnected peers from `connected_libp2p_peers` and `connected_libp2p_peers_average_scores`. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15807)
- `buildStatusFromStream`: Respond `statusV2` only if Fulu is enabled. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15818)
- Send our real earliest available slot when sending a Status request post Fulu instead of `0`. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15818)
- switch to built-in min/max. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15817)
- `findPeersWithSubnets`: If the filter function returns an error for a given peer, log an error and skip the peer instead of aborting the whole function. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15815)
- `computeIndicesByRootByPeer`: If the loop returns an error for a given peer, log an error and skip the peer instead of aborting the whole function. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15815)
- Fixed issue #15738 where separate goroutines assume sole responsibility for topic registration. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15779)

## [v6.1.0](https://github.com/prysmaticlabs/prysm/compare/v6.0.5...v6.1.0) and [v6.1.1](https://github.com/prysmaticlabs/prysm/compare/v6.1.0...v6.1.1) - 2025-09-26

This release has support for Fusaka testnets as well as many mainnet improvements. Testnet operators are required to updated prior to the testnet fork date. See [PR #15721](https://github.com/OffchainLabs/prysm/pull/15721).

Mainnet operators are encouraged to update per their regular update cadence. 

Note: This release was re-issued as v6.1.1 to distribute release assets without debug symbols. See issue [#15760](https://github.com/OffchainLabs/prysm/issues/15760).

#### Noteworthy improvements, changes and bugfixes:
- The `--disable-experimental-state` beacon-node flag has been removed, marking the full graduation of the [Copy-on-write design](https://hackmd.io/zlTJ6Qe_RiueT3y2R77BvA) for BeaconState fields, which reduces the memory overhead of keeping multiple BeaconStates in RAM for block processing. Congrats @rkapka!
- The behavior set by the `--attest_timely` flag is now on by default, with the flag itself deprecated.
- GetDutiesV2 introduced, lowering duty request latency and beacon-node load. Multiple other improvements and bugfixes have been made to harden the validator run loop.
- New validator flag `--max-health-checks` configures a validator to switch to a fallback beacon node after the given number of health check failures.
- Improvements to rest-mode validator, defaulting to SSZ where available and adding SSZ support to more Beacon API endpoints.
- Beacon API now honors the gzip content-encoding header.
- Log timestamps now include milliseconds.
- Full fusaka support for testnets! 

**Special thanks to external contributors!**: @Alleysira, @KaloyanTanev, @rose2221

[1] To override this limit, use the validator flag `--suggested-gas-limit` or set the `builder.gas_limit` setting in your [proposer settings file](https://prysm.offchainlabs.com/docs/configure-prysm/fee-recipient/#advanced-configure-mev-builder-and-gas-limit).


### Added

- PeerDAS: Add `CustodyInfo` in `BeaconNode`. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15378)
- GetDutiesV2 gRPC function, removes committee list from duties, replaced with committee length, validator committee index. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15273)
- Add SSZ support for two attestation APIs: `/eth/v1/validator/attestation_data` and. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15377)
- Added feature flag for validator client to use get duties v2. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15380)
- PeerDAS: Implement DAS. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15367)
- `verifyBlobCommitmentCount`: Print max allowed blob count in error message. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15386)
- Data column support for beacon api event end point. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15387)
- Implement EIP-7917: Stable proposer lookahead. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15129)
- Implement `dataColumnSidecarByRootRPCHandler`. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15405)
- New ssz-only flag for validator client to enable calling rest apis in SSZ, starting with get block endpoint. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15390)
- Implement `dataColumnSidecarsByRangeRPCHandler`. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15421)
- Add SSZ support for `submitPoolAttestationsV2` beacon API. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15422)
- New `StatusV2` proto message. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15423)
- Implement `SendDataColumnSidecarsByRangeRequest`. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15430)
- Implement `SendDataColumnSidecarsByRootRequest`. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15430)
- Implement beacon API blob sidecar enpoint for Fulu. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15436)
- PeerDAS: Implement the new Fulu Metadata. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15440)
- PeerDAS: Implement reconstruction. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15454)
- Implement engine method `GetBlobsV2`. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15469)
- Implement execution `ReconstructDataColumnSidecars`, which reconstruct data column sidecars from data fetched from the execution layer. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15469)
- new `--batch-verifier-limit` flag to configure max number of signatures to batch verify on gossip. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15467)
- `disable-attest-timely` flag to disable attest timely. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15410)
- Added `max-health-checks` flag that sets the maximum times the validator tries to check the health of the beacon node before timing out. 0 or a negative number is indefinite. (the default is 0). [[PR]](https://github.com/prysmaticlabs/prysm/pull/15401)
- Add method `VersionToForkEpochMap()` to the `BeaconChainConfig` in the `params` package. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15482)
- Add log capitalization analyzer and apply changes across codebase. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15452)
- Slot aware cache for seen data column gossip p2p to reduce memory usages. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15477)
- **Gzip Compression for Beacon API:**. [[PR]](https://github.com/prysmaticlabs/prysm/pull/14982)
- Implement data column sidecars reconstruction with data retrieved from the execution client when receiving a block via gossip. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15483)
- Add support for parsing and handling `ExecutionPayloadAndBlobsBundleV2`. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15503)
- Added new PRYSM_API_OVERRIDE_ACCEPT environment variable to override ssz accept header as a replacement to flag. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15433)
- Implements the `/eth/v1/beacon/states/{state_id}/proposer_lookahead` beacon api endpoint. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15525)
- Added new metadata fields (attnets,syncnets,custody_group_count) to `/eth/v1/node/identity`. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15506)
- Add BLOB_SCHEDULE field to `/eth/v1/config/spec` endpoint response to expose blob scheduling configuration for networks. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15485)
- Add timing metric `publish_block_v2_duration_milliseconds` to measure processing duration of the `PublishBlockV2` beacon API endpoint. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15539)
- Add Fulu case for `saveStatesEfficientInternal`. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15553)
- Support for fusaka `nfd` enr field, and changes to the semantics of the eth2 field. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15501)
- Implement post-Fulu MEV-boost protocol changes where relays only return status codes for blinded block submissions. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15486)
- Added fulu block support to StreamBlocksAltair. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15583)
- All outbound HTTP requests from the validator client now include a custom `User-Agent` header in the format `Prysm/<name>/<version>`. This enhances observability and enables upstream systems to correctly identify Prysm validator clients by their name and version. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15574)
- Fixes [#15435](https://github.com/OffchainLabs/prysm/issues/15435). [[PR]](https://github.com/prysmaticlabs/prysm/pull/15574)
- Data columns syncing for Fusaka. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15564)
- Added specification references which map spec to implementation. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15592)
- Warm data columns storage cache at start. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15629)
- Add `--data-column-path` flag. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15629)
- Initialize package for SSZ Query Language. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15588)
- In FetchDataColumnSidecars, after retrieving sidecars from peers, if still some sidecars are missing for a given root and if a reconstruction is possible (combining sidecars already retrieved from peers and sidecars in the storage), then reconstruct missing sidecars instead of trying to fetch the missing ones from peers. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15593)
- Fulu block proposal changes for beacon api and gRPC. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15628)
- Retry to fetch origin data column sidecars when starting from a checkpoint. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15634)
- Aggregate and pack sync committee messages into blocks. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15608)
- Support `List` type for SSZ-QL. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15637)
- Configured the beacon node to seek peers when we have validator custody requirements. If one or more validators are connected to the beacon node, then the beacon node should seek a diverse set of peers such that broadcasting to all data column subnets for a block proposal is more efficient. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15654)
- SSZ-QL: Add element information for `Vector` type. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15668)
- SSZ-QL: Support multi-dimensional tag parsing. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15668)
- Added more metadata for debug logs when initial sync requests fail for "invalid data returned from peer" errors. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15674)
- Adding Fulu types for web3signer. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15498)
- Added erigon/caplin to known p2p agent strings. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15678)
- Add Fulu fork transition tests for mainnet and minimal configurations. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15666)
- Fulu proposer lookahead epoch processing tests for mainnet and minimal configurations. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15667)
- Populate sszInfo of variable-length fields in AnalyzeObjects. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15676)
- KZG proof batch verification for data column gossip validation. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15617)
- Added flag `--p2p-colocation-whitelist` to accept CIDRs which will bypass the p2p colocation restrictions. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15685)
- Fulu spec tests coverage for covering the general package. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15682)
- Implemented syncing in a disjoint network with respect to data column sidecars subscribed by peers. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15644)
- Add retry logic when GetBlobsV2 is called. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15520)
- Call GetBlobsV2 as soon as we receive the first data column sidecar or block. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15520)
- Added new post fulu /eth/v1/beacon/blobs/{block_id} endpoint. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15610)
- SSZ-QL: Handle `Bitlist` and `Bitvector` types. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15704)
- Adding `/eth/v1/debug/beacon/data_column_sidecars/{block_id}` endpoint. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15701)
- Support Fulu genesis block. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15652)
- Update spectests to 1.6.0-beta.0. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15741)

### Changed

- `parseIndices`: Return `[]int` instead of `[]uint64`. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15386)
- Reclaim memory manually in some tests that fuzz the beacon state. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15395)
- when REST api is enabled the get Block api defaults to requesting and receiving SSZ instead of JSON, JSON is the fallback. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15390)
- Remove "invalid" from logs for incoming blob sidecar that is missing parent or out of range slot. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15428)
- In `TopicFromMessage`: Do not assume anymore that all Fulu specific topic are V3 only. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15423)
- `readChunkedDataColumnSidecar`: Add `validationFunctions` parameter and add tests. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15423)
- Put the initiation of LC Store behind the `enable-light-client` flag. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15464)
- default batch signature verification limit increased from 50 to 1000. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15467)
- Increase mainnet DefaultBuilderGasLimit from 36M to 45M. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15455)
- Attest timely is now default. `attest-timely` flag is now deprecated. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15410)
- Move data col reconstruction log to a more accurate place in the code. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15475)
- Makes the multivalue slice permanent in the state and removes old paths. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15414)
- Previously, we optimistically believed the beacon node was healthy and tried to get chain start, but now we do a health check at the start. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15401)
- Optimize proposer inclusion proof calcuation by pre caching subtries. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15473)
- Move setter/getter functions for LC Bootstrap into LcStore for a unified interface. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15476)
- Changed `enable-duties-v2` to `disable-duties-v2` to default to using duties v2. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15445)
- Changed `uint64` genesis time to use `time.Time`. Also did some refactoring and cleanup that was enabled by these changes. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15419)
- Add milliseconds to log timestamps. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15496)
- Move setter/getter functions for LC Updates into LcStore for a unified interface. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15488)
- Change LC Bootstrap logic to only save bootstraps on finalized checkpoints instead of every block. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15497)
- Update links to consensus-specs to point to `master` branch. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15523)
- changed from in-memory to persistent discv5 db to keep local node information persistent for the key to keep the ENR sequence number deterministic when restarting. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15519)
- Fix some nits associated with data column sidecar verification. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15521)
- Include state root in StateNotFoundError for better debugging of consensus validation failures. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15533)
- when shutting down the sync service we now send p2p goodbye messages in parallel to maxmimize changes of propogating goodbyes to all peers before an unsafe shutdown. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15542)
- Do not compare liveness response with LH in e2e Beacon API evaluator. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15556)
- Moved the broadcast and event notifier logic for saving LC updates to the store function. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15540)
- Fixed the issue with broadcasting more than twice per LC Finality update, and the if-case bug. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15540)
- Separated the finality update validation rules for saving and broadcasting. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15540)
- Update validator custody to the latest specification, including the new status message. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15532)
- Beacon api optimize validator lookup for large batch request size. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15558)
- Check pending block is in forkchoice before importing pending attestation. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15547)
- Redesign the pending attestation queue. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15024)
- Replaced hardcoded `grpc-gateway-port` with `flags.HTTPServerPort.Name` in `testing/endtoend/components/validator.go`, resolving an inline TODO for improved flag consistency. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15236)
- Refactor `htrutil.go` by removing redundant codes. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15453)
- Improved sync unaggregated attestation cache key outside of lock path. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15572)
- Move aggregated attestation cache key generation outside of critical locks to improve performance. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15579)
- Renamed various variables/functions to be more clear. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15529)
- Update consensus spec to v1.6.0-alpha.4 and implement data column support for forkchoice spectests. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15590)
- Reject incoming connections when the fork schedule of the connecting peer (parsed from their ENR) has a matching next_fork_epoch, but mismatched next_fork_version or nfd (next fork digest). [[PR]](https://github.com/prysmaticlabs/prysm/pull/15604)
- Update gohashtree to v0.0.5-beta. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15619)
- Updated consensus spec from v1.6.0-alpha.4 to v1.6.0-alpha.5 with adjusted minimal config parameters. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15621)
- Changed old atomic functions to new atomic.Int for safer and clearer code. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15625)
- Start from justified checkpoint by default. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15636)
- Updated consensus spec from v1.6.0-alpha.5 to v1.6.0-alpha.6. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15658)
- Updated outdated documentation links for Web3Signer and Why Bazel. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15631)
- changed validatorpb.SignRequest_AggregateAttestationAndProof signing type to use AggregateAttestationAndProofV2 on web3signer. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15498)
- Pre-calculate exit epoch, churn and active balance before processing slashings to reduce CPU load. [[PR]](https://github.com/prysmaticlabs/prysm/pull/14990)
- Switching default of validator client rest call for submit block from JSON to SSZ. Fallback json will be attempted. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15645)
- Deprecated and added error to /prysm/v1/beacon/blobs endpoint for post Fulu fork. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15643)
- Upgraded gossipsub to v0.14.2 and libp2p to v0.39.1. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15677)
- Prysm will now downscore peers that return invalid block_by_range responses. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15686)
- Filtering peers for data column subnets: Added a one-epoch slack to the peer’s head slot view. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15644)
- Fetching data column sidecars: If not all requested sidecars are available for a given root, return the successfully retrieved ones along with a map indicating which could not be fetched. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15644)
- Fetching origin data column sidecars: If only some sidecars are fetched, save the retrieved ones and retry fetching the missing ones on the next attempt. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15644)
- Renamed the `--enable-experimental-backfill` flag to `--enable-backfill` to signal that it is more mature. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15690)
- Restrict best LC update collection to canonical blocks. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15585)
- PeerDAS: Wait for a random delay, then reconstruct data column sidecars and immediately reseed instead of immediately reconstructing, waiting and then reseeding. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15705)
- Clarified misleading log messages in beacon-chain/rpc/service gRPC module. [[PR]](https://github.com/prysmaticlabs/prysm/pull/13063)
- Broadcast block then sidecars, instead block and sidecars concurrently. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15720)
- Broadcast and receive sidecars in concurrently, instead sequentially. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15720)
- Changed blst dependency from `http_archive` to `go_repository` so that gazelle can keep it in sync with go.mod. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15709)
- Updated go to v1.25.1. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15641)
- Updated rules_go to v0.57.0. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15641)
- Updated protobuf to 28.3. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15641)
- Set Fulu fork epochs for Holesky, Hoodi, and Sepolia testnets. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15721)
- Improve logging of data column sidecars. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15728)
- Updated go.mod to v1.25.1. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15740)

### Deprecated

- Deprecated `p2p-metadata` flag. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15554)

### Removed

- Removed //tools/eth1voting tool. This is no longer needed as the beacon chain no longer uses eth1data voting since Electra. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15415)
- Remove deposit count from sync new block log. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15420)
- Unused `DataColumnIdentifier` proto message. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15423)
- Validator client will no longer need to call the canonical head api. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15480)
- Partially reverting pr #15390 removing the `ssz-only` debug flag until there is a real usecase for the flag. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15433)

### Fixed

- Added regression test for [PR 15369](https://github.com/OffchainLabs/prysm/pull/15369). [[PR]](https://github.com/prysmaticlabs/prysm/pull/15379)
- Added missing `meta` field to the response of the endpoint `/eth/v1/node/peers` to align with the Beacon API spec (#15370). [[PR]](https://github.com/prysmaticlabs/prysm/pull/15371)
- Fix blob metric name for peer count. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15412)
- Non deterministic output order of `dataColumnSidecarByRootRPCHandler`. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15441)
- Fixed the versioning bug for light client data types in the Beacon API. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15400)
- `--chain-config-file`: Do not use any more mainnet boot nodes. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15460)
- Fix panic on dutiesv2 when there is no committee assignment on the epoch. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15466)
- Allow SSZ requests for pending deposits, partial withdrawals and consolidations. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15474)
- Validator client shuts down cleanly on error instead of fatal error. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15401)
- Fixes edge case starting validator client with new validator keys starts the slot ticker too early resulting in replayed slots in the main runner loop. Fixes edge case of replayed slots when waiting for account acivations. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15479)
- DV aggregations failing first slot of the epoch. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15156)
- Skip genesis block retrieval when EIP-6110 deposit requests have started to prevent "pruned history unavailable" errors with execution clients that have pruned pre-merge data. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15494)
- Fixed lookahead initialization at the fulu fork. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15450)
- Write `Content-Encoding` header in the response properly when gzip encoding is requested. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15499)
- Subnets subscription: Avoid dynamic subscribing blocking in case not enough peers per subnets are found. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15471)
- Do not apply the gzip middleware to the event stream API. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15517)
- Fixed various reasons why a node is banned by its peers when it stops. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15505)
- Use `MinEpochsForDataColumnSidecarsRequest` in `WithinDAPeriod` when in Fulu. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15522)
- Return zero value for `Eth-Consensus-Block-Value` on error to avoid missed block proposals. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15526)
- Moved reconstruction lock to prevent unnecessary work. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15528)
- Fixed variable names, links, and typos in das core code. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15524)
- Fix builder bid version compatibility to support Electra bids with Fulu blocks. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15536)
- Fixed align submitPoolSyncCommitteeSignatures response with Beacon API specification. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15516)
- Trigger payload attribute event as soon as an early block is processed. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15541)
- Beacon-api proposer duty fulu computation. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15534)
- Fixed the max proofs in `BlobsBundleV2`. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15530)
- Prevent a race on double `ReceiveBlock`. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15565)
- Fixed [#15544](https://github.com/OffchainLabs/prysm/issues/15544): Persist metadata sequence number if it is needed (e.g., use static peer ID option or Fulu enabled). [[PR]](https://github.com/prysmaticlabs/prysm/pull/15554)
- Fix the validateConsensus endpoint handler. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15548)
- builder version check was using head block version instead of current fork's version based on slot, fixes e2e from https://github.com/OffchainLabs/prysm/commit/57e27199bdb9b3ef1af14c3374999aba5e0788a3. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15568)
- Don't submit duplicate `SignedContributionAndProof` messages. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15571)
- Genesis state, timestamp and validators root now ubiquitously available at node startup, supporting tech debt cleanup. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15470)
- Fixed a condition where the blob cache could panic when there were less than or no sidecars in the cache entry. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15581)
- Fixed endpoint response to return 404 or 400 after isOptimistic check. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15559)
- Safeguard against accidental out of bounds array access in dataColumnSidecars method. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15586)
- Fixed NewSignedBeaconBlock calls to use Block field for proper equivocation handling. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15595)
- Fixed regression in find peer functions introduced in PR#15471, where nodes with equal sequence numbers were incorrectly skipped and the peer count was incorrectly reduced when replacing nodes with higher sequence numbers. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15578)
- Fix bug where stale computed value in closure excludes newly required (eg attestation) subscriptions. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15603)
- Fix bug where arguments of fillInForkChoiceMissingBlocks were incorrectly placed. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15639)
- Fix next epoch proposer duties in Fulu by advancing the state to the beginning of the current epoch. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15642)
- Fix getBlockAttestationsV2 to return [] instead of null when data is empty. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15651)
- Fixed the issue of empty dirs not being deleted when using –blob-storage-layout=by-epoch. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15573)
- Start topic-based peer discovery before initial sync completes so that we have coverage of needed columns when range syncing. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15660)
- Fixed an off-by-one in forkchoice startup. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15684)
- mitigate potential supernode clustering due to libp2p ConnManager pruning of non-supernodes, see https://github.com/OffchainLabs/prysm/issues/15607. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15681)
- Initial sync: Do not request data column sidecars for blocks before the retention period. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15644)
- Fixed incorrect attestation data request where the assigned committee index was used after Electra, instead of 0. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15696)
- Use v2 endpoint for blinded block submission post-Fulu. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15716)
- Fixed 'justified' block support missing on blocker.Block and optimized logic between blocker.Block and blocker.Blob. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15715)
- Fix prysmctl panic when baseFee is not set in genesis.json. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15687)
- Fix getStateRandao not returning historic RANDAO mix values. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15653)
- fix race in PriorityQueue.Pop by checking emptiness under write lock. (#15726). [[PR]](https://github.com/prysmaticlabs/prysm/pull/15726)
- In P2P service start, wait for the custody info to be correctly initialized. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15732)
- `createLocalNode`: Wait before retrying to retrieve the custody group count if not present. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15735)
- Replace fmt.Printf with proper test error handling in web3signer keymanager tests, using require.NoError(t, err) instead of t.Fatalf for better error handling and debugging. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15723)
- fixed regression introduced in PR #15715 , blocker now returns an error for not found, and error handling correctly handles error and returns 404 instead of 500. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15742)
- da metric was not writing correctly because if statement on err was accidently flipped. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15743)

### Security

- Updated go to version 1.24.5. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15561)
- Updated distroless/cc-debian11 to latest to resolve CVE-2024-2961. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15562)
- Updated go to version 1.24.6. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15566)
- Updated quic-go to latest version. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15749)


## [v6.0.5](https://github.com/prysmaticlabs/prysm/compare/v6.0.4...v6.0.5) - 2025-09-26

We are releasing a patch update on top of v6.0.4 to address a stability issue with quic-go. 
All operators should update as soon as possible to v6.0.5 or later.

### Security

- Updated quic-go to latest version. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15749)

## [v6.0.4](https://github.com/prysmaticlabs/prysm/compare/v6.0.3...v6.0.4) - 2025-06-05

This release has more work on PeerDAS, and light client support. Additionally, we have a few bug fixes:
- Blob cache size now correctly set at startup.
- A fix for slashing protection history exports where the validator database was in a nested folder.
- Corrected behavior of the API call for state committees with an invalid request.
- `/bin/sh` is now symlinked to `/bin/bash` for Prysm docker images.

In the [Hoodi](https://github.com/eth-clients/hoodi) testnet, the default gas limit is raised to 60M gas. 

### Added

- Add light client mainnet spec test. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15295)
- Add support for light client req/resp domain. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15281)
- Added /bin/sh simlink to docker images. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15294)
- Added Prysm build data to otel tracing spans. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15302)
- Add light client minimal spec test support for `update_ranking` tests. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15297)
- Add fulu operation and epoch processing spec tests. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15284)
- Updated e2e Beacon API evaluator to support more endpoints, including the ones introduced in Electra. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15304)
- Data column sidecars verification methods. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15232)
- Implement data column sidecars filesystem. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15257)
- Add blob schedule support from https://github.com/ethereum/consensus-specs/pull/4277. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15272)
-  random forkchoice spec tests for fulu. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15287)
- Add ability to download nightly test vectors. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15312)
- PeerDAS: Validation pipeline for data column sidecars received via gossip. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15310)
- PeerDAS: Implement P2P. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15347)
- PeerDAS: Implement the blockchain package. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15350)

### Changed

- Update spec tests to v1.6.0-alpha.0. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15306)
- PeerDAS: Refactor the reconstruction pipeline. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15309)
- PeerDAS: `DataColumnStorage.Get` - Exit early no columns are available. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15309)
- Default hoodi testnet builder gas limit to 60M. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15361)

### Fixed

- Fix cyclical dependencies issue when using testing/util package. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15248)
- Set seen blob cache size correctly based on current slot time at start up. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15348)
- Fix `slashing-protection-history export` failing when `validator.db` is in a nested folder like `data/direct/`. (#14954). [[PR]](https://github.com/prysmaticlabs/prysm/pull/15351)
- Made `/eth/v1/beacon/states/{state_id}/committees` endpoint return `400` when slot does not belong to the specified epoch, aligning with the Beacon API spec (#15355). [[PR]](https://github.com/prysmaticlabs/prysm/pull/15356)
- Removed eager validator context cancellation that was causing validator builder registrations to fail occasionally. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15369)

## [v6.0.3](https://github.com/prysmaticlabs/prysm/compare/v6.0.2...v6.0.3) - 2025-05-21

This release has important bugfixes for users of the [Beacon API](https://ethereum.github.io/beacon-APIs/). These fixes include:
- Fixed pending consolidations endpoint to return the correct response.
- Fixed incorrect field name from pending partial withdrawals response.
- Fixed attester slashing to return an empty array instead of nil/null. 
- Fixed validator participation and active set changes endpoints to accept a `{state_id}` parameter. 

Other improvements include:
- Disabled deposit log processing routine for Electra and beyond.

Operators are encouraged to update at their own convenience.

### Added

- ssz static spec tests for fulu. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15279)
- finality and merkle proof spec tests for fulu. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15286)
- sanity and rewards spec tests for fulu. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15285)

### Changed

- Added more tracing spans to various helpers related to GetDuties. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15271)
- Disable log processing after deposit requests are activated. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15274)

### Fixed

- fixed wrong handler for get pending consolidations endpoint. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15290)
- Fixed /eth/v2/beacon/pool/attester_slashings no slashings returns empty array instead of nil. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15291)
- Fix Prysm endpoints `/prysm/v1/validators/{state_id}/participation` and `/prysm/v1/validators/{state_id}/active_set_changes` to properly handle `{state_id}`. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15245)

## [v6.0.2](https://github.com/prysmaticlabs/prysm/compare/v6.0.1...v6.0.2) - 2025-05-12

This is a patch release to fix a few important bugs. Most importantly, we have adjusted the index limit for field tries in the beacon state to better support Pectra states. This should alleviate memory issues that clients are seeing since Pectra mainnet fork.

### Added

- Enable light client gossip for optimistic and finality updates. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15220)
- Implement peerDAS core functions. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15192)
- Force duties start on received blocks. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15251)
- Added additional tracing spans for the GetDuties routine. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15258)

### Changed

- Use otelgrpc for tracing grpc server and client. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15237)
- Upgraded ristretto to v2.2.0, for RISC-V support. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15170)
- Update spec to v1.5.0 compliance which changes minimal execution requests size. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15256)
- Increase indices limit in field trie rebuilding. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15252)
- Increase sepolia gas limit to 60M. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15253)

### Fixed

- Fixed wrong field name in pending partial withdrawals was returned on state json representation, described in https://github.com/ethereum/consensus-specs/blob/dev/specs/electra/beacon-chain.md#pendingpartialwithdrawal. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15254)
- Fixed gocognit on propose block rest path. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15147)

## [v6.0.1](https://github.com/prysmaticlabs/prysm/compare/v6.0.0...v6.0.1) - 2025-05-02

This release fixes two bugs related to the `payload_attributes` [event stream](https://ethereum.github.io/beacon-APIs/#/Events/eventstream). If you are using or planning to use this endpoint, upgrading to version 6.0.1 is mandatory.  
Also, a reminder: like other Beacon API endpoints, when a node is syncing, it may return historical data as `finalized` or `head`. Until the node is fully synced to the head of the chain, you should avoid using this data, depending on your application's needs.

We currently recommend against using the `--enable-beacon-rest-api` flag on Mainnet. As you may have noticed, we put a deprecation notice on our gRPC code, in particular on gRPC-related flags. The reason for this is that we want to eventually remove gRPC and have REST HTTP as the standard way of communication between the validator client and the beacon node. That being said, the REST option is still unstable and thus marked as experimental in the flag's description (the flag is `--enable-beacon-rest-api`). Therefore we encourage everyone to keep using gRPC, which is currently the default. It is fine to test the REST option on testnets, but doing it on Mainnet can lead to missing attestations and even missing blocks.

**Updating to v6.0.0 or later is required for Pectra Mainnet!**

This patch release has a few important fixes from v6.0.0. Updating to this release is encouraged.

### Added

- `UpgradeToFulu` spectests. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15190)
- PeerDAS related KZG wrappers. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15186)
- Add light client p2p broadcaster functions. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15175)
- Added immediate broadcasting of proposer slashings when equivocating blocks are detected during block processing. [[PR]](https://github.com/prysmaticlabs/prysm/pull/14693)
- Added 2 new errors: `HeadStateErr` and `ErrCouldNotVerifyBlockHeader`. [[PR]](https://github.com/prysmaticlabs/prysm/pull/14693)
- Implement pending consolidations Beacon API endpoint. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15219)
- PeerDAS: Add needed proto files and corresponding generated code. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15187)
- Add light client p2p validator and subscriber functions. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15214)

### Changed

- Refactored internal function `reValidateSubscriptions` to `pruneSubscriptions` in `beacon-chain/sync/subscriber.go` for improved clarity, addressing a TODO comment. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15160)
- Updated geth to v1.15.9. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15216)
- Removed the slot from `UpdateDuties`. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15223)
- Update hoodie bootnodes. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15240)

### Fixed

- avoid nondeterministic default fork value when generate genesis. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15151)
- `UpgradeToFulu`. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15190)
- fixed underflow with balances in leaking edge case with expected withdrawals. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15191)
- Fixes our generated ssz files to have the correct package name. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15199)
- Fixes our blob sidecar by root request lists for electra. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15209)
- Ensure that the `payload_attributes` event has a consistent view of the head state by passing the head block in the event and using stategen to retrieve the corresponding state. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15213)
- Pass parent context to update duties when dependent roots change. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15221)
- Process slots across epoch for payload attribute event. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15228)
- extend the payload attribute computation deadline to the beginning of the proposal slot. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15230)

### Security

- Fix CVE-2025-22869. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15204)
- Fix CVE-2025-22870. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15204)
- Fix CVE-2025-22872. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15204)
- Fix CVE-2025-30204. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15204)

## [v6.0.0](https://github.com/prysmaticlabs/prysm/compare/v5.3.2...v6.0.0) - 2025-04-21

This release introduces Mainnet support for the upcoming Electra + Prague (Pectra) fork. The fork is scheduled for mainnet epoch 364032 (May 7, 2025, 10:05:11 UTC). You MUST update Prysm Beacon Node, Prysm Validator Client, and your execution layer client to the Pectra ready release prior to the fork to stay on the correct chain.

Besides Pectra, we have more light client API support, cleanups, and a few bugfixes. Please review the changelog below and update your client as soon as practical before May 7.

This release is **mandatory** for all operators before May 7.

### Added

- Implemented validator identities Beacon API endpoint. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15086)
- Add SSZ support to light client updates by range API. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15082)
- Add light client ssz types to the spec test. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15097)
- Added the ability for execution requests to be tested in e2e with electra. [[PR]](https://github.com/prysmaticlabs/prysm/pull/14971)
- Add warning messages for gas limit ranges that might be problematic. Low gas limits (≤10% of default) may cause transactions to fail, while high gas limits (>150% of default) could lead to block propagation issues. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15078)
- Add light client store object to the beacon node object. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15120)
- prysmctl option in wrapper script to generate devnet ssz. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15145)
- Add support for Electra fork epoch. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15132)

### Changed

- The validator client will no longer use the full list of committee values but instead use the committee length and validator committee index. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15039)
- Remove the header `Content-Disposition` from the `httputil.WriteSSZ` function. No `filename` parameter is needed anymore. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15092)
- Sort attestations in proposer block by reward. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15093)
- More efficient query method for stategen to retrieve blocks between a given state and the replay target block. This avoids attempting to look up blocks that are not needed for head replay queries, which may be missing due to a previous rollback bug. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15063)
- removed old web3signer metrics in favor for a universal one. [[PR]](https://github.com/prysmaticlabs/prysm/pull/14920)
- Deprecated everything related with the gRPC API. [[PR]](https://github.com/prysmaticlabs/prysm/pull/14944)
- Migrate Prysm repo to Offchain Labs organization ahead of Pectra upgrade v6. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15140)

### Deprecated

- deprecates and removes usage of the `--trace` flag and`--cpuprofile` flag in favor of just using `--pprof`. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15083)

### Removed

- Remove /eth/v1/beacon/states/head/committees call when getting duties. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15039)
- Removed unused hack scripts. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15157)
- Remove `disable-committee-aware-packing` flag. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15162)
- Remove deprecated flags for the major release. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15165)
- Removed Beacon API endpoints which have been deprecated at the Deneb fork. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15166)

### Fixed

- The `--rpc` flag will now properly enable the keymanager APIs without web. The `--web` will enable both validator api endpoints and web. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15080)
- Use latest state to pack attestation. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15113)
- Clean up dangling block index entries for blocks that were previously deleted by incomplete cleanup code. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15040)
- Fixed to use io stream instead of stream read. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15089)
- When using a DV, send all aggregations for a slot and committee. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15110)
- Fixed a bug in consolidation request processing. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15122)
- Fix State Getter for pending withdrawal balance. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15123)
- Fixed a bug in checking for attestation lengths in our block. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15134)
- Fix Committee Index Check For Aggregates. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15146)
- Fix filtering by committee index post-Electra in `ListAttestationsV2`. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15148)
- Peers giving invalid data in range syncing are now downscored. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15149)
- Adding fork guard to attestation api endpoints so that it doesn't accidentally include wrong attestation types in the pool. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15161)
- fixed underflow with balances in leaking edge case with expected withdrawals. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15191)
- Attribute block and blob issues to correct peers during range syncing. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15173)

## [v5.3.2](https://github.com/prysmaticlabs/prysm/compare/v5.3.1...v5.3.2) - 2025-03-25

This release introduces support for the `Hoodi` testnet.

Release highlights:

- Ability to run the node on the `Hoodi` tesnet. See https://blog.ethereum.org/2025/03/18/hoodi-holesky for more information about `Hoodi`.
- A new feature that allows treat certain blocks as invalid. This is especially useful when the network is split, allowing the node to discontinue following unwanted forks.

Testnet operators are required to update to this release. Without this release you will be unable to run the node on the `Hoodi` testnet.

Mainnet operators are recommended to update to this release at their regular cadence.

### Added

- enable SSZ for builder API calls. [[PR]](https://github.com/prysmaticlabs/prysm/pull/14976)
- Add Hoodi testnet flag `--hoodi` to specify Hoodi testnet config and bootnodes. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15057)
- block_gossip topic support to the beacon api event stream. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15038)
- Added a static analyzer to discourage use of panic() in Prysm. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15075)
- Add a feature flag `--blacklist-roots` to allow the node to specify blocks that will be treated as invalid. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15030)

### Changed

- changed request object for `POST /eth/v1/beacon/states/head/validators` to omit the field if empty for satisfying other clients. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15031)
- Update spec test to v1.5.0-beta.3. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15050)
- Update Gossip and RPC message limits to comply with the spec. [[PR]](https://github.com/prysmaticlabs/prysm/pull/14799)
- Return 404 instead of 500 from API when when a blob for a requested index is not found. [[PR]](https://github.com/prysmaticlabs/prysm/pull/14845)
- Save Electra orphaned attestations into attestations pool's block attestations. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15060)
- Removed redundant string conversion in `BeaconDbStater.State` to improve code clarity and maintainability. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15081)

### Fixed

- Update seen unaggregated att cache to properly handle Electra attestations. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15034)
- cosmetic fix for calling `/prysm/validators/performance` when connecting to non prysm beacon nodes and removing the 404 error log. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15062)
- Tracked validator cache: Make sure no to loose the reference. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15077)
- Fixed proposing at genesis when starting post Bellatrix. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15084)

## [v5.3.1](https://github.com/prysmaticlabs/prysm/compare/v5.3.0...v5.3.1) - 2025-03-13

This release is packed with critical fixes for **Electra** and some important fixes for mainnet too. 

The release highlights include:

- Ensure that deleting a block from the database clears its entry in the slot->root db index. This issue was causing some operators to have a bricked database, requiring a full resync. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15011)
- Updated go to go1.24.0. [[PR]](https://github.com/prysmaticlabs/prysm/pull/14969)
- Added a feature flag to sync from an arbitrary beacon block root at startup. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15000)
- Updated default gas limit from 30M to 36M. Override this with `--suggested-gas-limit=` in the validator client. [[PR]](https://github.com/prysmaticlabs/prysm/pull/14858)

Known issues in **Electra**:

- Duplicate attestations are needlessly processed. This is being addressed in [[PR]](https://github.com/prysmaticlabs/prysm/pull/15034).

Testnet operators are strongly encouraged to update to this release. There are many fixes and improvements from the Holesky upgrade incident.

Mainnet operators are recommended to update to this release at their regular cadence. 

### Added

- enable E2E for minimal and mainnet tests. [[PR]](https://github.com/prysmaticlabs/prysm/pull/14842)
- enable web3signer E2E for electra. [[PR]](https://github.com/prysmaticlabs/prysm/pull/14936)
- Enable multiclient E2E for electra. [[PR]](https://github.com/prysmaticlabs/prysm/pull/14946)
- Enable Scenario E2E tests with electra. [[PR]](https://github.com/prysmaticlabs/prysm/pull/14946)
- Add endpoint for getting pending deposits. [[PR]](https://github.com/prysmaticlabs/prysm/pull/14941)
- Add request hash to header for builder: executable data to block. [[PR]](https://github.com/prysmaticlabs/prysm/pull/14955)
- Log execution requests in each block. [[PR]](https://github.com/prysmaticlabs/prysm/pull/14956)
- Add endpoint for getting pending partial withdrawals. [[PR]](https://github.com/prysmaticlabs/prysm/pull/14949)
- Tracked validators cache: Added the `ItemCount` method. [[PR]](https://github.com/prysmaticlabs/prysm/pull/14957)
- Tracked validators cache: Added the `Indices` method. [[PR]](https://github.com/prysmaticlabs/prysm/pull/14957)
- Added deposit request testing for electra. [[PR]](https://github.com/prysmaticlabs/prysm/pull/14964)
- Added support for otel tracing transport in HTTP clients in Prysm. This allows for tracing headers to be sent with http requests such that spans between the validator and beacon chain can be connected in the tracing graph. This change does nothing without `--enable-tracing`. [[PR]](https://github.com/prysmaticlabs/prysm/pull/14972)
- Add SSZ support to light client finality and optimistic APIs. [[PR]](https://github.com/prysmaticlabs/prysm/pull/14836)
- add log to committee index when committeebits are not the expected length of 1. [[PR]](https://github.com/prysmaticlabs/prysm/pull/14993)
- Add acceptable address types for static peers. [[PR]](https://github.com/prysmaticlabs/prysm/pull/14886)
- Added a feature flag to sync from an arbitrary beacon block root at startup. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15000)

### Changed

- updates geth to 1.15.0. [[PR]](https://github.com/prysmaticlabs/prysm/pull/14842)
- Updates blst to v3.14.0 and fixes the references in our deps.bzl file. [[PR]](https://github.com/prysmaticlabs/prysm/pull/14921)
- Updated tracing exporter from jaeger to otelhttp. This should not be a breaking change. Jaeger supports otel format, however you may need to update your URL as the default otel-collector port is 4318. See the [OpenTelemtry Protocol Exporter docs](https://opentelemetry.io/docs/specs/otel/protocol/exporter/) for more details. [[PR]](https://github.com/prysmaticlabs/prysm/pull/14928)
- Don't use MaxCover for Electra on-chain attestations. [[PR]](https://github.com/prysmaticlabs/prysm/pull/14925)
- Tracked validators cache: Remove validators from the cache if not seen after 1 hour. [[PR]](https://github.com/prysmaticlabs/prysm/pull/14957)
- execution requests errors on ssz length have been improved. [[PR]](https://github.com/prysmaticlabs/prysm/pull/14962)
- deprecate beacon api endpoints based on [3.0.0 release](https://github.com/ethereum/beacon-APIs/pull/506) for electra. [[PR]](https://github.com/prysmaticlabs/prysm/pull/14967)
- Use go-cmp for printing better diffs for assertions.DeepEqual. [[PR]](https://github.com/prysmaticlabs/prysm/pull/14978)
- Reorganized beacon chain flags in `--help` text into logical sections. [[PR]](https://github.com/prysmaticlabs/prysm/pull/14959)
- `--validators-registration-batch-size`: Change default value from `0` to `200`. [[PR]](https://github.com/prysmaticlabs/prysm/pull/14981)
- Updated go to go1.24.0. [[PR]](https://github.com/prysmaticlabs/prysm/pull/14969)
- Updated gosec to v2.22.1 and golangci to v1.64.5. [[PR]](https://github.com/prysmaticlabs/prysm/pull/14969)
- Updated github.com/trailofbits/go-mutexasserts. [[PR]](https://github.com/prysmaticlabs/prysm/pull/14969)
- Updated rules_go to cf3c3af34bd869b864f5f2b98e2f41c2b220d6c9 to support go1.24.0. [[PR]](https://github.com/prysmaticlabs/prysm/pull/14969)
- Validate blob sidecar re-order signature and bad parent block. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15013)
- Updated default gas limit from 30M to 36M. [[PR]](https://github.com/prysmaticlabs/prysm/pull/14858)
- Ignore errors from `hasSeenBit` and don't pack unaggregated attestations. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15018)

### Removed

- Remove Fulu state and block. [[PR]](https://github.com/prysmaticlabs/prysm/pull/14905)
- Removed the log summarizing all started services. [[PR]](https://github.com/prysmaticlabs/prysm/pull/14958)

### Fixed

- fixed max and target blob per block from static to dynamic values. [[PR]](https://github.com/prysmaticlabs/prysm/pull/14911)
- refactored publish block and block ssz functions to fix gocognit. [[PR]](https://github.com/prysmaticlabs/prysm/pull/14913)
- refactored publish blinded block and blinded block ssz to correctly deal with version headers and sent blocks. [[PR]](https://github.com/prysmaticlabs/prysm/pull/14913)
- Only check for electra related engine methods if electra is active. [[PR]](https://github.com/prysmaticlabs/prysm/pull/14924)
- Fixed bug that breaks new blob storage layout code on Windows, caused by accidental use of platform-dependent path parsing package. [[PR]](https://github.com/prysmaticlabs/prysm/pull/14931)
- Fix E2E Process Deposit Evaluator for Electra. [[PR]](https://github.com/prysmaticlabs/prysm/pull/14933)
- Fixed the `bazel run //:gazelle` command in `DEPENDENCIES.md`. [[PR]](https://github.com/prysmaticlabs/prysm/pull/14934)
- Fix E2E Deposit Activation Evaluator for Electra. [[PR]](https://github.com/prysmaticlabs/prysm/pull/14938)
- Dedicated processing of `SingleAttestation` in the monitor service. [[PR]](https://github.com/prysmaticlabs/prysm/pull/14965)
- adding in content type and accept headers for builder API call on registration. [[PR]](https://github.com/prysmaticlabs/prysm/pull/14961)
- fixed gocognit in block conversions between json and proto types. [[PR]](https://github.com/prysmaticlabs/prysm/pull/14953)
- Lint: Fix violations of S1009: should omit nil check; len() for nil slices is defined as zero. [[PR]](https://github.com/prysmaticlabs/prysm/pull/14973)
- Lint: Fix violations of non-constant format string in call. [[PR]](https://github.com/prysmaticlabs/prysm/pull/14974)
- Fixed violations of gosec G301. This is a check that created files and directories have file permissions 0750 and 0600 respectively. [[PR]](https://github.com/prysmaticlabs/prysm/pull/14980)
- Check for the correct attester slashing type during gossip validation. [[PR]](https://github.com/prysmaticlabs/prysm/pull/14985)
- cosmetic fix for post electra validator logs displaying attestation committee information correctly. [[PR]](https://github.com/prysmaticlabs/prysm/pull/14992)
- fix inserting the wrong committee index into the seen cache for electra attestations. [[PR]](https://github.com/prysmaticlabs/prysm/pull/14998)
- Allow any block type to be unmarshaled rather than only phase0 blocks in `slotByBlockRoot`. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15008)
- Fixed pruner to not block while pruning large database by introducing batchSize. [[PR]](https://github.com/prysmaticlabs/prysm/pull/14929)
- Decompose Electra block attestations to prevent redundant packing. [[PR]](https://github.com/prysmaticlabs/prysm/pull/14896)
- Fixed use of deprecated rand.Seed. [[PR]](https://github.com/prysmaticlabs/prysm/pull/14969)
- Fixed build issue with SszGen where the go binary was not present in the $PATH. [[PR]](https://github.com/prysmaticlabs/prysm/pull/14969)
- fixed /eth/v1/config/spec displays BLOB_SIDECAR_SUBNET_COUNT,BLOB_SIDECAR_SUBNET_COUNT_ELECTRA. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15016)
- Ensure that deleting a block from the database clears its entry in the slot->root db index. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15011)
- Broadcasting BLS to execution changes should not use the request context in a go routine. Use context.Background() for the broadcasting go routine. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15019)
- /eth/v1/validator/sync_committee_contribution should check for optimistic status and return a 503 if it's optimistic. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15022)
- Fixes printing superfluous response.WriteHeader call from error in builder. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15025)
- Fixes e2e run with builder having wrong gaslimit header due to not being set on eth1 nodes. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15025)
- Fixed a bug in the event stream handler when processing payload attribute events where the timestamp and slot of the event would be based on the head rather than the current slot. [[PR]](https://github.com/prysmaticlabs/prysm/pull/14963)
- Handle unaggregated attestations when decomposing Electra block attestations. [[PR]](https://github.com/prysmaticlabs/prysm/pull/15027)

## [v5.3.0](https://github.com/prysmaticlabs/prysm/compare/v5.2.0...v5.3.0) - 2025-02-12

This release includes support for Pectra activation in the [Holesky](https://github.com/eth-clients/holesky) and [Sepolia](https://github.com/eth-clients/sepolia) testnets! The release contains many fixes for Electra that have been found in rigorous testing through devnets in the last few months.

For mainnet, we have a few nice features for you to try:

- [PR #14023](https://github.com/prysmaticlabs/prysm/pull/14023) introduces a new file layout structure for storing blobs. Rather than storing all blob root directories in one parent directory, blob root directories are organized in subdirectories by epoch. This should vastly decrease the blob cache warmup time when Prysm is starting. Try this feature with `--blob-storage-layout=by-epoch`.

Updating to this release is **required** for Holesky and Sepolia operators and it is **recommended** for mainnet users as there are a few bug fixes that apply to deneb logic.

### Added

- Added an error field to log `Finished building block`. [[PR]](https://github.com/prysmaticlabs/prysm/pull/14696)
- Implemented a new `EmptyExecutionPayloadHeader` function. [[PR]](https://github.com/prysmaticlabs/prysm/pull/14713)
- Added proper gas limit check for header from the builder. [[PR]](https://github.com/prysmaticlabs/prysm/pull/14707)
- `Finished building block`: Display error only if not nil. [[PR]](https://github.com/prysmaticlabs/prysm/pull/14722)
- Added light client feature flag check to RPC handlers. [PR](https://github.com/prysmaticlabs/prysm/pull/14736). [[PR]](https://github.com/prysmaticlabs/prysm/pull/14782)
- Added support to update target and max blob count to different values per hard fork config. [[PR]](https://github.com/prysmaticlabs/prysm/pull/14678)
- Log before blob filesystem cache warm-up. [[PR]](https://github.com/prysmaticlabs/prysm/pull/14735)
- New design for the attestation pool. [[PR]](https://github.com/prysmaticlabs/prysm/pull/14324)
- Add field param placeholder for Electra blob target and max to pass spec tests. [[PR]](https://github.com/prysmaticlabs/prysm/pull/14733)
- Light client: Add better error handling. [PR](https://github.com/prysmaticlabs/prysm/pull/14749). [[PR]](https://github.com/prysmaticlabs/prysm/pull/14782)
- Add EIP-7691: Blob throughput increase. [[PR]](https://github.com/prysmaticlabs/prysm/pull/14750)
- Trace IDONTWANT Messages in Pubsub. [[PR]](https://github.com/prysmaticlabs/prysm/pull/14778)
- Add Fulu fork boilerplate. [[PR]](https://github.com/prysmaticlabs/prysm/pull/14771)
- DB optimization for saving light client bootstraps (save unique sync committees only). [[PR]](https://github.com/prysmaticlabs/prysm/pull/14782)
- Separate type for unaggregated network attestations. [[PR]](https://github.com/prysmaticlabs/prysm/pull/14659)
- Remote signer electra fork support. [[PR]](https://github.com/prysmaticlabs/prysm/pull/14477)
- Add Electra test case to rewards API. [[PR]](https://github.com/prysmaticlabs/prysm/pull/14816)
- Update `proto_test.go` to Electra. [[PR]](https://github.com/prysmaticlabs/prysm/pull/14817)
- Update slasher service to Electra. [[PR]](https://github.com/prysmaticlabs/prysm/pull/14812)
- Builder API endpoint to support Electra. [[PR]](https://github.com/prysmaticlabs/prysm/pull/14344)
- Added protoc toolchains with a version of v25.3. [[PR]](https://github.com/prysmaticlabs/prysm/pull/14818)
- Add test cases for the eth_lightclient_bootstrap API SSZ support. [[PR]](https://github.com/prysmaticlabs/prysm/pull/14824)
- Handle `AttesterSlashingElectra` everywhere in the codebase. [[PR]](https://github.com/prysmaticlabs/prysm/pull/14823)
- Add Beacon DB pruning service to prune historical data older than MIN_EPOCHS_FOR_BLOCK_REQUESTS (roughly equivalent to the weak subjectivity period). [[PR]](https://github.com/prysmaticlabs/prysm/pull/14687)
- Nil consolidation request check for core processing. [[PR]](https://github.com/prysmaticlabs/prysm/pull/14851)
- Updated blob sidecar api endpoint for Electra. [[PR]](https://github.com/prysmaticlabs/prysm/pull/14852)
- Slashing pool service to convert slashings from Phase0 to Electra at the fork. [[PR]](https://github.com/prysmaticlabs/prysm/pull/14844)
- check to stop eth1 voting after electra and eth1 deposits stop. [[PR]](https://github.com/prysmaticlabs/prysm/pull/14835)
- WARN log message on node startup advising of the upcoming deprecation of the --enable-historical-state-representation feature flag. [[PR]](https://github.com/prysmaticlabs/prysm/pull/14856)
- Beacon API event support for `SingleAttestation` and `SignedAggregateAttestationAndProofElectra`. [[PR]](https://github.com/prysmaticlabs/prysm/pull/14855)
- Added Electra tests for `TestLightClient_NewLightClientOptimisticUpdateFromBeaconState` and `TestLightClient_NewLightClientFinalityUpdateFromBeaconState`. [[PR]](https://github.com/prysmaticlabs/prysm/pull/14783)
- New option to select an alternate blob storage layout. Rather than a flat directory with a subdir for each block root, a multi-level scheme is used to organize blobs by epoch/slot/root, enabling leaner syscalls, indexing and pruning. [[PR]](https://github.com/prysmaticlabs/prysm/pull/14023)
- Send pending att queue's attestations through the notification feed. [[PR]](https://github.com/prysmaticlabs/prysm/pull/14862)
- Prune all pending deposits and proofs in post-Electra. [[PR]](https://github.com/prysmaticlabs/prysm/pull/14829)
- Add Pectra testnet dates. (Sepolia and Holesky). [[PR]](https://github.com/prysmaticlabs/prysm/pull/14884)

### Changed

- Process light client finality updates only for new finalized epochs instead of doing it for every block. [[PR]](https://github.com/prysmaticlabs/prysm/pull/14713)
- Refactor subnets subscriptions. [[PR]](https://github.com/prysmaticlabs/prysm/pull/14711)
- Refactor RPC handlers subscriptions. [[PR]](https://github.com/prysmaticlabs/prysm/pull/14732)
- Go deps upgrade, from `ioutil` to `io`. [[PR]](https://github.com/prysmaticlabs/prysm/pull/14737)
- Move successfully registered validator(s) on builder log to debug. [[PR]](https://github.com/prysmaticlabs/prysm/pull/14735)
- Update some test files to use `crypto/rand` instead of `math/rand`. [[PR]](https://github.com/prysmaticlabs/prysm/pull/14747)
- Re-organize the content of the `*.proto` files (No functional change). [[PR]](https://github.com/prysmaticlabs/prysm/pull/14755)
- SSZ files generation: Remove the `// Hash: ...` header.[[PR]](https://github.com/prysmaticlabs/prysm/pull/14760)
- Updated Electra spec definition for `process_epoch`. [[PR]](https://github.com/prysmaticlabs/prysm/pull/14768)
- Update our `go-libp2p-pubsub` dependency. [[PR]](https://github.com/prysmaticlabs/prysm/pull/14770)
- Re-organize the content of files to ease the creation of a new fork boilerplate. [[PR]](https://github.com/prysmaticlabs/prysm/pull/14761)
- Updated spec definition electra `process_registry_updates`. [[PR]](https://github.com/prysmaticlabs/prysm/pull/14767)
- Fixed Metadata errors for peers connected via QUIC. [[PR]](https://github.com/prysmaticlabs/prysm/pull/14776)
- Updated spec definitions for `process_slashings` in godocs. Simplified `ProcessSlashings` API. [[PR]](https://github.com/prysmaticlabs/prysm/pull/14766)
- Update spec tests to v1.5.0-beta.0. [[PR]](https://github.com/prysmaticlabs/prysm/pull/14788)
- Process light client finality updates only for new finalized epochs instead of doing it for every block. [[PR]](https://github.com/prysmaticlabs/prysm/pull/14718)
- Update blobs by rpc topics from V2 to V1. [[PR]](https://github.com/prysmaticlabs/prysm/pull/14785)
- Updated geth to 1.14~. [[PR]](https://github.com/prysmaticlabs/prysm/pull/14351)
- E2e tests start from bellatrix. [[PR]](https://github.com/prysmaticlabs/prysm/pull/14351)
- Version pinning unclog after making some ux improvements. [[PR]](https://github.com/prysmaticlabs/prysm/pull/14802)
- Remove helpers to check for execution/compounding withdrawal credentials and expose them as methods. [[PR]](https://github.com/prysmaticlabs/prysm/pull/14808)
- Refactor `2006-01-02 15:04:05` to `time.DateTime`. [[PR]](https://github.com/prysmaticlabs/prysm/pull/14792)
- Updated Prysm to Go v1.23.5. [[PR]](https://github.com/prysmaticlabs/prysm/pull/14818)
- Updated Bazel version to v7.4.1. [[PR]](https://github.com/prysmaticlabs/prysm/pull/14818)
- Updated rules_go to v0.46.0. [[PR]](https://github.com/prysmaticlabs/prysm/pull/14818)
- Updated golang.org/x/tools to be compatible with v1.23.5. [[PR]](https://github.com/prysmaticlabs/prysm/pull/14818)
- CI now requires proto files to be properly formatted with clang-format. [[PR](https://github.com/prysmaticlabs/prysm/pull/14831)]. [[PR]](https://github.com/prysmaticlabs/prysm/pull/14831)
- Improved test coverage of beacon-chain/core/electra/churn.go. [[PR]](https://github.com/prysmaticlabs/prysm/pull/14837)
- Update electra spec test to beta1. [[PR]](https://github.com/prysmaticlabs/prysm/pull/14841)
- Move deposit request nil check to apply all. [[PR]](https://github.com/prysmaticlabs/prysm/pull/14849)
- Do not mark blocks as invalid on context deadlines during state transition. [[PR]](https://github.com/prysmaticlabs/prysm/pull/14838)
- Update electra core processing to not mark block bad if execution request error. [[PR]](https://github.com/prysmaticlabs/prysm/pull/14826)
- Dependency: Updated go-ethereum to v1.14.13. [[PR]](https://github.com/prysmaticlabs/prysm/pull/14872)
- improving readability on proposer settings loader. [[PR]](https://github.com/prysmaticlabs/prysm/pull/14868)
- Removes existing validator.processSlot span and adds validator.processSlot span to slotCtx. [[PR]](https://github.com/prysmaticlabs/prysm/pull/14874)
- DownloadFinalizedData has moved from the api/client package to beacon-chain/sync/checkpoint. [[PR]](https://github.com/prysmaticlabs/prysm/pull/14871)
- Updated Blob-Batch-Limit to increase to 192 for electra. [[PR]](https://github.com/prysmaticlabs/prysm/pull/14883)
- Updated Blob-Batch-Limit-Burst-Factor to increase to 3. [[PR]](https://github.com/prysmaticlabs/prysm/pull/14883)
- Changed the derived batch limit when serving blobs. [[PR]](https://github.com/prysmaticlabs/prysm/pull/14883)
- Updated go-libp2p-pubsub to v0.13.0. [[PR]](https://github.com/prysmaticlabs/prysm/pull/14890)
- Rename light client flag from `enable-lightclient` to `enable-light-client`. [[PR]](https://github.com/prysmaticlabs/prysm/pull/14887)
- Update electra spec test to beta2. [[PR]](https://github.com/prysmaticlabs/prysm/pull/14901)

### Removed

- Cleanup ProcessSlashings method to remove unnecessary argument. [[PR]](https://github.com/prysmaticlabs/prysm/pull/14762)
- Remove `/proto/eth/v2` directory. [[PR]](https://github.com/prysmaticlabs/prysm/pull/14765)
- Remove `/memsize/` pprof endpoint as it will no longer be supported in go 1.23. [[PR]](https://github.com/prysmaticlabs/prysm/pull/14351)
- Clean `TestCanUpgrade*` tests. [[PR]](https://github.com/prysmaticlabs/prysm/pull/14791)
- Remove `Copy()` from the `ReadOnlyBeaconBlock` interface. [[PR]](https://github.com/prysmaticlabs/prysm/pull/14811)
- Removed a tracing span on signature requests. These requests usually took less than 5 nanoseconds and are generally not worth tracing. [[PR]](https://github.com/prysmaticlabs/prysm/pull/14864)

### Fixed

- Added check to prevent nil pointer deference or out of bounds array access when validating the BLSToExecutionChange on an impossibly nil validator. [[PR]](https://github.com/prysmaticlabs/prysm/pull/14705)
- EIP-7691: Ensure new blobs subnets are subscribed on epoch in advance. [[PR]](https://github.com/prysmaticlabs/prysm/pull/14759)
- Fix kzg commitment inclusion proof depth minimal value. [[PR]](https://github.com/prysmaticlabs/prysm/pull/14787)
- Replace exampleIP to `96.7.129.13`. [[PR]](https://github.com/prysmaticlabs/prysm/pull/14795)
- Fixed a p2p test to reliably return a static IP through DNS resolution. [[PR]](https://github.com/prysmaticlabs/prysm/pull/14800)
- `ToBlinded`: Use Fulu struct for Fulu (instead of Electra). [[PR]](https://github.com/prysmaticlabs/prysm/pull/14797)
- fix panic with type cast on pbgenericblock(). [[PR]](https://github.com/prysmaticlabs/prysm/pull/14801)
- Prysmctl generate genesis state: fix truncation of ExtraData to 32 bytes to satisfy SSZ marshaling. [[PR]](https://github.com/prysmaticlabs/prysm/pull/14803)
- added conditional evaluators to fix scenario e2e tests. [[PR]](https://github.com/prysmaticlabs/prysm/pull/14798)
- Use `SingleAttestation` for Fulu in p2p attestation map. [[PR]](https://github.com/prysmaticlabs/prysm/pull/14809)
- `UpgradeToFulu`: Respect the specification. [[PR]](https://github.com/prysmaticlabs/prysm/pull/14821)
- `nodeFilter`: Implement `filterPeerForBlobSubnet` to avoid error logs. [[PR]](https://github.com/prysmaticlabs/prysm/pull/14822)
- Fixed deposit packing for post-Electra: early return if EIP-6110 is applied. [[PR]](https://github.com/prysmaticlabs/prysm/pull/14697)
- Fix batch process new pending deposits by getting validators from state. [[PR]](https://github.com/prysmaticlabs/prysm/pull/14827)
- Fix handling unfound block at slot. [[PR]](https://github.com/prysmaticlabs/prysm/pull/14852)
- Fixed incorrect attester slashing length check. [[PR]](https://github.com/prysmaticlabs/prysm/pull/14833)
- Fix monitor service for Electra. [[PR]](https://github.com/prysmaticlabs/prysm/pull/14853)
- add more nil checks on ToConsensus functions for added safety. [[PR]](https://github.com/prysmaticlabs/prysm/pull/14867)
- Fix electra state to safe share references on pending fields when append. [[PR]](https://github.com/prysmaticlabs/prysm/pull/14895)
- Add missing config values from the spec. [[PR]](https://github.com/prysmaticlabs/prysm/pull/14903)
- We remove the unused `rebuildTrie` assignments for fields which do not use them. [[PR]](https://github.com/prysmaticlabs/prysm/pull/14906)
- fix block api endpoint to handle blocks with the same structure but on different forks (i.e. fulu and electra). [[PR]](https://github.com/prysmaticlabs/prysm/pull/14897)
- We change how we track blob indexes during their reconstruction from the EL to prevent. [[PR]](https://github.com/prysmaticlabs/prysm/pull/14909)
- We now use the correct maximum value when serving blobs for electra blocks. [[PR]](https://github.com/prysmaticlabs/prysm/pull/14910)

### Security

- go version upgrade to 1.22.10 for CVE CVE-2024-34156. [[PR]](https://github.com/prysmaticlabs/prysm/pull/14729)
- Update golang.org/x/crypto to v0.31.0 to address CVE-2024-45337. [[PR]](https://github.com/prysmaticlabs/prysm/pull/14777)
- Update golang.org/x/net to v0.33.0 to address CVE-2024-45338. [[PR]](https://github.com/prysmaticlabs/prysm/pull/14780)

## [v5.2.0](https://github.com/prysmaticlabs/prysm/compare/v5.1.2...v5.2.0)

Updating to this release is highly recommended, especially for users running v5.1.1 or v5.1.2.
This release is **mandatory** for all validator clients using mev-boost with a gas limit increase.
Without upgrading to this release, validator clients will default to using local execution blocks
when the gas limit starts to increase.

This release has several fixes and new features. In this release, we have enabled QUIC protocol by
default, which uses port 13000 for `--p2p-quic-port`. This may be a [breaking change](https://github.com/prysmaticlabs/prysm/pull/14688#issuecomment-2516713826)
if you're using port 13000 already. This release has some improvements for raising the gas limit,
but there are [known issues](https://hackmd.io/@ttsao/prysm-gas-limit) with the proposer settings
file provided gas limit not being respected for mev-boost outsourced blocks. Signalling an increase
for the gas limit works perfectly for local block production as of this release. See [pumpthegas.org](https://pumpthegas.org) for more info on raising the gas limit on L1.

Notable features:
- Prysm can reuse blobs from the EL via engine_getBlobsV1, [potentially saving bandwidth](https://hackmd.io/@ttsao/get-blobs-early-results).
- QUIC is enabled by default. This is a UDP based networking protocol with default port 13000.

### Added

- Electra EIP6110: Queue deposit [pr](https://github.com/prysmaticlabs/prysm/pull/14430).
- Add Bellatrix tests for light client functions.
- Add Discovery Rebooter Feature.
- Added GetBlockAttestationsV2 endpoint.
- Light client support: Consensus types for Electra.
- Added SubmitPoolAttesterSlashingV2 endpoint.
- Added SubmitAggregateAndProofsRequestV2 endpoint.
- Updated the `beacon-chain/monitor` package to Electra. [PR](https://github.com/prysmaticlabs/prysm/pull/14562)
- Added ListAttestationsV2 endpoint.
- Add ability to rollback node's internal state during processing.
- Change how unsafe protobuf state is created to prevent unnecessary copies.
- Added benchmarks for process slots for Capella, Deneb, Electra.
- Add helper to cast bytes to string without allocating memory.
- Added GetAggregatedAttestationV2 endpoint.
- Added SubmitAttestationsV2 endpoint.
- Validator REST mode Electra block support.
- Added validator index label to `validator_statuses` metric.
- Added Validator REST mode use of Attestation V2 endpoints and Electra attestations.
- PeerDAS: Added proto for `DataColumnIdentifier`, `DataColumnSidecar`, `DataColumnSidecarsByRangeRequest` and `MetadataV2`.
- Better attestation packing for Electra. [PR](https://github.com/prysmaticlabs/prysm/pull/14534)
- P2P: Add logs when a peer is (dis)connected. Add the reason of the disconnection when we initiate it.
- Added a Prometheus error counter metric for HTTP requests to track beacon node requests.
- Added a Prometheus error counter metric for SSE requests.
- Save light client updates and bootstraps in DB.
- Added more comprehensive tests for `BlockToLightClientHeader`. [PR](https://github.com/prysmaticlabs/prysm/pull/14699)
- Added light client feature flag check to RPC handlers. [PR](https://github.com/prysmaticlabs/prysm/pull/14736)
- Light client: Add better error handling. [PR](https://github.com/prysmaticlabs/prysm/pull/14749)

### Changed

- Electra EIP6110: Queue deposit requests changes from consensus spec pr #3818
- reversed the boolean return on `BatchVerifyDepositsSignatures`, from need verification, to all keys successfully verified
- Fix `engine_exchangeCapabilities` implementation.
- Updated the default `scrape-interval` in `Client-stats` to 2 minutes to accommodate Beaconcha.in API rate limits.
- Switch to compounding when consolidating with source==target.
- Revert block db save when saving state fails.
- Return false from HasBlock if the block is being synced.
- Cleanup forkchoice on failed insertions.
- Use read only validator for core processing to avoid unnecessary copying.
- Use ROBlock across block processing pipeline.
- Added missing Eth-Consensus-Version headers to GetBlockAttestationsV2 and GetAttesterSlashingsV2 endpoints.
- When instantiating new validators, explicit set `Slashed` to false and move `EffectiveBalance` to match struct definition.
- Updated pgo profile for beacon chain with holesky data. This improves the profile guided
  optimizations in the go compiler.
- Use read only state when computing the active validator list.
- Simplified `ExitedValidatorIndices`.
- Simplified `EjectedValidatorIndices`.
- `engine_newPayloadV4`,`engine_getPayloadV4` are changes due to new execution request serialization decisions, [PR](https://github.com/prysmaticlabs/prysm/pull/14580)
- Fixed various small things in state-native code.
- Use ROBlock earlier in block syncing pipeline.
- Changed the signature of `ProcessPayload`.
- Only Build the Protobuf state once during serialization.
- Capella blocks are execution.
- Fixed panic when http request to subscribe to event stream fails.
- Return early for blob reconstructor during capella fork.
- Updated block endpoint from V1 to V2.
- Rename instances of "deposit receipts" to "deposit requests".
- Non-blocking payload attribute event handling in beacon api [pr](https://github.com/prysmaticlabs/prysm/pull/14644).
- Updated light client protobufs. [PR](https://github.com/prysmaticlabs/prysm/pull/14650)
- Added `Eth-Consensus-Version` header to `ListAttestationsV2` and `GetAggregateAttestationV2` endpoints.
- Updated light client consensus types. [PR](https://github.com/prysmaticlabs/prysm/pull/14652)
- Update earliest exit epoch for upgrade to electra
- Add missed exit checks to consolidation processing
- Fixed pending deposits processing on Electra.
- Modified `ListAttestationsV2`, `GetAttesterSlashingsV2` and `GetAggregateAttestationV2` endpoints to use slot to determine fork version.
- Improvements to HTTP response handling. [pr](https://github.com/prysmaticlabs/prysm/pull/14673)
- Updated `Blobs` endpoint to return additional metadata fields.
- Made QUIC the default method to connect with peers.
- Check kzg commitments align with blobs and proofs for beacon api end point.
- Revert "Proposer checks gas limit before accepting builder's bid".
- Updated quic-go to v0.48.2 .

### Deprecated

- `/eth/v1alpha1/validator/activation/stream` grpc wait for activation stream is deprecated. [pr](https://github.com/prysmaticlabs/prysm/pull/14514)
- `--interop-genesis-time` and `--interop-num-validators` have been deprecated in the beacon node as the functionality has been removed. These flags have no effect.

### Removed

- Removed finalized validator index cache, no longer needed.
- Removed validator queue position log on key reload and wait for activation.
- Removed outdated spectest exclusions for EIP-6110.
- Removed support for starting a beacon node with a deterministic interop genesis state via interop flags. Alternatively, create a genesis state with prysmctl and use `--genesis-state`. This removes about 9Mb (~11%) of unnecessary code and dependencies from the final production binary.
- Removed kzg proof check from blob reconstructor.

### Fixed

- Fixed mesh size by appending `gParams.Dhi = gossipSubDhi`
- Fix skipping partial withdrawals count.
- wait for the async StreamEvent writer to exit before leaving the http handler, avoiding race condition panics [pr](https://github.com/prysmaticlabs/prysm/pull/14557)
- Certain deb files were returning a 404 which made building new docker images without an existing
  cache impossible. This has been fixed with updates to rules_oci and bazel-lib.
- Fixed an issue where the length check between block body KZG commitments and the existing cache from the database was incompatible.
- Fix `--backfill-oldest-slot` handling - this flag was totally broken, the code would always backfill to the default slot [pr](https://github.com/prysmaticlabs/prysm/pull/14584)
- Fix keymanager API should return corrected error format for malformed tokens
- Fix keymanager API so that get keys returns an empty response instead of a 500 error when using an unsupported keystore.
- Small log improvement, removing some redundant or duplicate logs
- EIP7521 - Fixes withdrawal bug by accounting for pending partial withdrawals and deducting already withdrawn amounts from the sweep balance. [PR](https://github.com/prysmaticlabs/prysm/pull/14578)
- unskip electra merkle spec test
- Fix panic in validator REST mode when checking status after removing all keys
- Fix panic on attestation interface since we call data before validation
- corrects nil check on some interface attestation types
- temporary solution to handling electra attesation and attester_slashing events. [pr](14655)
- Diverse log improvements and comment additions.
- Validate that each committee bitfield in an aggregate contains at least one non-zero bit
- P2P: Avoid infinite loop when looking for peers in small networks.
- Fixed another rollback bug due to a context deadline.
- Fix checkpoint sync bug on holesky. [pr](https://github.com/prysmaticlabs/prysm/pull/14689)
- Fix proposer boost spec tests being flakey by adjusting start time from 3 to 2s into slot.
- Fix segmentation fault in E2E when light-client feature flag is enabled. [PR](https://github.com/prysmaticlabs/prysm/pull/14699)
- Fix `searchForPeers` infinite loop in small networks.
- Fix slashing pool behavior to enforce MaxAttesterSlashings limit in Electra version.

### Security

## [v5.1.2](https://github.com/prysmaticlabs/prysm/compare/v5.1.1...v5.1.2) - 2024-10-16

This is a hotfix release with one change.

Prysm v5.1.1 contains an updated implementation of the beacon api streaming events endpoint. This
new implementation contains a bug that can cause a panic in certain conditions. The issue is
difficult to reproduce reliably and we are still trying to determine the root cause, but in the
meantime we are issuing a patch that recovers from the panic to prevent the node from crashing.

This only impacts the v5.1.1 release beacon api event stream endpoints. This endpoint is used by the
prysm REST mode validator (a feature which requires the validator to be configured to use the beacon
api instead of prysm's stock grpc endpoints) or accessory software that connects to the events api,
like https://github.com/ethpandaops/ethereum-metrics-exporter

### Fixed

- Recover from panics when writing the event stream [#14545](https://github.com/prysmaticlabs/prysm/pull/14545)

## [v5.1.1](https://github.com/prysmaticlabs/prysm/compare/v5.1.0...v5.1.1) - 2024-10-15

This release has a number of features and improvements. Most notably, the feature flag
`--enable-experimental-state` has been flipped to "opt out" via `--disable-experimental-state`.
The experimental state management design has shown significant improvements in memory usage at
runtime. Updates to libp2p's gossipsub have some bandwidith stability improvements with support for
IDONTWANT control messages.

The gRPC gateway has been deprecated from Prysm in this release. If you need JSON data, consider the
standardized beacon-APIs.

Updating to this release is recommended at your convenience.

### Added

- Aggregate and proof committee validation for Electra.
- More tests for electra field generation.
- Light client support: Implement `ComputeFieldRootsForBlockBody`.
- Light client support: Add light client database changes.
- Light client support: Implement capella and deneb changes.
- Light client support: Implement `BlockToLightClientHeader` function.
- Light client support: Consensus types.
- GetBeaconStateV2: add Electra case.
- Implement [consensus-specs/3875](https://github.com/ethereum/consensus-specs/pull/3875).
- Tests to ensure sepolia config matches the official upstream yaml.
- `engine_newPayloadV4`,`engine_getPayloadV4` used for electra payload communication with execution client.  [pr](https://github.com/prysmaticlabs/prysm/pull/14492)
- HTTP endpoint for PublishBlobs.
- GetBlockV2, GetBlindedBlock, ProduceBlockV2, ProduceBlockV3: add Electra case.
- Add Electra support and tests for light client functions.
- fastssz version bump (better error messages).
- SSE implementation that sheds stuck clients. [pr](https://github.com/prysmaticlabs/prysm/pull/14413)
- Added GetPoolAttesterSlashingsV2 endpoint.
- Use engine API get-blobs for block subscriber to reduce block import latency and potentially reduce bandwidth.

### Changed

- Electra: Updated interop genesis generator to support Electra.
- `getLocalPayload` has been refactored to enable work in ePBS branch.
- `TestNodeServer_GetPeer` and `TestNodeServer_ListPeers` test flakes resolved by iterating the whole peer list to find
  a match rather than taking the first peer in the map.
- Passing spectests v1.5.0-alpha.4 and v1.5.0-alpha.5.
- Beacon chain now asserts that the external builder block uses the expected gas limit.
- Electra: Add electra objects to beacon API.
- Electra: Updated block publishing beacon APIs to support Electra.
- "Submitted builder validator registration settings for custom builders" log message moved to debug level.
- config: Genesis validator root is now hardcoded in params.BeaconConfig()
- `grpc-gateway-host` is renamed to http-host. The old name can still be used as an alias.
- `grpc-gateway-port` is renamed to http-port. The old name can still be used as an alias.
- `grpc-gateway-corsdomain` is renamed to http-cors-domain. The old name can still be used as an alias.
- `api-timeout` is changed from int flag to duration flag, default value updated.
- Light client support: abstracted out the light client headers with different versions.
- `ApplyToEveryValidator` has been changed to prevent misuse bugs, it takes a closure that takes a `ReadOnlyValidator` and returns a raw pointer to a `Validator`.
- Removed gorilla mux library and replaced it with net/http updates in go 1.22.
- Clean up `ProposeBlock` for validator client to reduce cognitive scoring and enable further changes.
- Updated k8s-io/client-go to v0.30.4 and k8s-io/apimachinery to v0.30.4
- Migrated tracing library from opencensus to opentelemetry for both the beacon node and validator.
- Refactored light client code to make it more readable and make future PRs easier.
- Update light client helper functions to reference `dev` branch of CL specs
- Updated Libp2p Dependencies to allow prysm to use gossipsub v1.2 .
- Updated Sepolia bootnodes.
- Make committee aware packing the default by deprecating `--enable-committee-aware-packing`.
- Moved `ConvertKzgCommitmentToVersionedHash` to the `primitives` package.
- Updated correlation penalty for EIP-7251.

### Deprecated
- `--disable-grpc-gateway` flag is deprecated due to grpc gateway removal.
- `--enable-experimental-state` flag is deprecated. This feature is now on by default. Opt-out with `--disable-experimental-state`.

### Removed

- Removed gRPC Gateway.
- Removed unused blobs bundle cache.
- Removed consolidation signing domain from params. The Electra design changed such that EL handles consolidation signature verification.
- Remove engine_getPayloadBodiesBy{Hash|Range}V2

### Fixed

- Fixed early release of read lock in BeaconState.getValidatorIndex.
- Electra: resolve inconsistencies with validator committee index validation.
- Electra: build blocks with blobs.
- E2E: fixed gas limit at genesis
- Light client support: use LightClientHeader instead of BeaconBlockHeader.
- validator registration log changed to debug, and the frequency of validator registration calls are reduced
- Core: Fix process effective balance update to safe copy validator for Electra.
- `== nil` checks before calling `IsNil()` on interfaces to prevent panics.
- Core: Fixed slash processing causing extra hashing.
- Core: Fixed extra allocations when processing slashings.
- remove unneeded container in blob sidecar ssz response
- Light client support: create finalized header based on finalizedBlock's version, not attestedBlock.
- Light client support: fix light client attested header execution fields' wrong version bug.
- Testing: added custom matcher for better push settings testing.
- Registered `GetDepositSnapshot` Beacon API endpoint.
- Fix rolling back of a block due to a context deadline.

### Security

No notable security updates.

## [v5.1.0](https://github.com/prysmaticlabs/prysm/compare/v5.0.4...v5.1.0) - 2024-08-20

This release contains 171 new changes and many of these are related to Electra! Along side the Electra changes, there
are nearly 100 changes related to bug fixes, feature additions, and other improvements to Prysm. Updating to this
release is recommended at your convenience.

⚠️ Deprecation Notice: Removal of gRPC Gateway and Gateway Flag Renaming ⚠️

In an upcoming release, we will be deprecating the gRPC gateway and renaming several associated flags. This change will
result in the removal of access to several internal APIs via REST, though the gRPC endpoints will remain unaffected. We
strongly encourage systems to transition to using the beacon API endpoints moving forward. Please refer to PR for more
details.

### Added

- Electra work
- Fork-specific consensus-types interfaces
- Fuzz ssz roundtrip marshalling, cloner fuzzing
- Add support for multiple beacon nodes in the REST API
- Add middleware for Content-Type and Accept headers
- Add debug logs for proposer settings
- Add tracing to beacon api package
- Add support for persistent validator keys when using remote signer. --validators-external-signer-public-keys and
  --validators-external-signer-key-file See the docs page for more info.
- Add AggregateKeyFromIndices to beacon state to reduce memory usage when processing attestations
- Add GetIndividualVotes endpoint
- Implement is_better_update for light client
- HTTP endpoint for GetValidatorParticipation
- HTTP endpoint for GetChainHead
- HTTP endpoint for GetValidatorActiveSetChanges
- Check locally for min-bid and min-bid-difference

### Changed

- Refactored slasher operations to their logical order
- Refactored Gwei and Wei types from math to primitives package.
- Unwrap payload bid from ExecutionData
- Change ZeroWei to a func to avoid shared ptr
- Updated go-libp2p to v0.35.2 and go-libp2p-pubsub to v0.11.0
- Use genesis block root in epoch 1 for attester duties
- Cleanup validator client code
- Old attestations log moved to debug. "Attestation is too old to broadcast, discarding it"
- Modify ProcessEpoch not to return the state as a returned value
- Updated go-bitfield to latest release
- Use go ticker instead of timer
- process_registry_updates no longer makes a full copy of the validator set
- Validator client processes sync committee roll separately
- Use vote pointers in forkchoice to reduce memory churn
- Avoid Cloning When Creating a New Gossip Message
- Proposer filters invalid attestation signatures
- Validator now pushes proposer settings every slot
- Get all beacon committees at once
- Committee-aware attestation packing

### Deprecated

- `--enable-debug-rpc-endpoints` is deprecated and debug rpc points are on by default.

### Removed

- Removed fork specific getter functions (i.e. PbCapellaBlock, PbDenebBlock, etc)

### Fixed

- Fixed debug log "upgraded stake to $fork" to only log on upgrades instead of every state transition
- Fixed nil block panic in API
- Fixed mockgen script
- Do not fail to build block when block value is unknown
- Fix prysmctl TUI when more than 20 validators were listed
- Revert peer backoff changes from. This was causing some sync committee performance issues.
- Increased attestation seen cache expiration to two epochs
- Fixed slasher db disk usage leak
- fix: Multiple network flags should prevent the BN to start
- Correctly handle empty payload from GetValidatorPerformance requests
- Fix Event stream with carriage return support
- Fix panic on empty block result in REST API
- engine_getPayloadBodiesByRangeV1 - fix, adding hexutil encoding on request parameters
- Use sync committee period instead of epoch in `createLightClientUpdate`

### Security

- Go version updated to 1.22

## [v5.0.4](https://github.com/prysmaticlabs/prysm/compare/v5.0.3...v5.0.4) - 2024-07-21

This release has many wonderful bug fixes and improvements. Some highlights include p2p peer fix for windows users,
beacon API fix for retrieving blobs older than the minimum blob retention period, and improvements to initial sync by
avoiding redundant blob downloads.

Updating to this release is recommended at your earliest convenience, especially for windows users.

### Added

- Beacon-api: broadcast blobs in the event of seen block
- P2P: Add QUIC support

### Changed

- Use slices package for various slice operations
- Initsync skip local blobs
- Use read only validators in Beacon API
- Return syncing status when node is optimistic
- Upgrade the Beacon API e2e evaluator
- Don't return error that can be internally handled
- Allow consistent auth token for validator apis
- Change example.org DNS record
- Simplify prune invalid by reusing existing fork choice store call
- use [32]byte keys in the filesystem cache
- Update Libp2p Dependencies
- Parallelize Broadcasting And Processing Each Blob
- Substantial VC cleanup
- Only log error when aggregator check fails
- Update Libp2p Dependencies
- Change Attestation Log To Debug
- update codegen dep and cleanup organization

### Deprecated

- Remove eip4881 flag (--disable-eip-4881)

### Removed

- Remove the Goerli/Prater support
- Remove unused IsViableForCheckpoint
- Remove unused validator map copy method

### Fixed

- Various typos and other cosmetic fixes
- Send correct state root with finalized event stream
- Extend Broadcast Window For Attestations
- Beacon API: Use retention period when fetching blobs
- Backfill throttling
- Use correct port for health check in Beacon API e2e evaluator
- Do not remove blobs DB in slasher.
- use time.NewTimer() to avoid possible memory leaks
- paranoid underflow protection without error handling
- Fix CommitteeAssignments to not return every validator
- Fix dependent root retrieval genesis case
- Restrict Dials From Discovery
- Always close cache warm chan to prevent blocking
- Keep only the latest value in the health channel

### Security

- Bump golang.org/x/net from 0.21.0 to 0.23.0

## [v5.0.3](https://github.com/prysmaticlabs/prysm/compare/v5.0.2...v5.0.3) - 2024-04-04

Prysm v5.0.3 is a small patch release with some nice additions and bug fixes. Updating to this release is recommended
for users on v5.0.0 or v5.0.1. There aren't many changes since last week's v5.0.2 so upgrading is not strictly required,
but there are still improvements in this release so update if you can!

### Added

- Testing: spec test coverage tool
- Add bid value metrics
- prysmctl: Command-line interface for visualizing min/max span bucket
- Explicit Peering Agreement implementation

### Changed

- Utilize next slot cache in block rewards rpc
- validator: Call GetGenesis only once when using beacon API
- Simplify ValidateAttestationTime
- Various typo / commentary improvements
- Change goodbye message from rate limited peer to debug verbosity
- Bump libp2p to v0.33.1
- Fill in missing debug logs for blob p2p IGNORE/REJECT

### Fixed

- Remove check for duplicates in pending attestation queue
- Repair finalized index issue
- Maximize Peer Capacity When Syncing
- Reject Empty Bundles

### Security

No security updates in this release.

## [v5.0.2](https://github.com/prysmaticlabs/prysm/compare/v5.0.1...v5.0.2) - 2024-03-27

This release has many optimizations, UX improvements, and bug fixes. Due to the number of important bug fixes and
optimizations, we encourage all operators to update to v5.0.2 at their earliest convenience.

In this release, there is a notable change to the default value of --local-block-value-boost from 0 to 10. This means
that the default behavior of using the builder API / mev-boost requires the builder bid to be 10% better than your local
block profit. If you want to preserve the existing behavior, set --local-block-value-boost=0.

### Added

- API: Add support for sync committee selections
- blobs: call fsync between part file write and rename (feature flag --blob-save-fsync)
- Implement EIP-3076 minimal slashing protection, using a filesystem database (feature flag
  --enable-minimal-slashing-protection)
- Save invalid block to temp --save-invalid-block-temp
- Compute unrealized checkpoints with pcli
- Add gossip blob sidecar verification ms metric
- Backfill min slot flag (feature flag --backfill-oldest-slot)
- adds a metric to track blob sig cache lookups
- Keymanager APIs - get,post,delete graffiti
- Set default LocalBlockValueBoost to 10
- Add bid value metrics
- REST VC metrics
- `startDB`: Add log when checkpoint sync.

### Changed

- Normalized checkpoint logs
- Normalize filesystem/blob logs
- Updated gomock libraries
- Use Max Request Limit in Initial Sync
- Do not Persist Startup State
- Normalize backfill logs/errors
- Unify log fields
- Do Not Compute Block Root Again
- Optimize Adding Dirty Indices
- Use a Validator Reader When Computing Unrealized Balances
- Copy Validator Field Trie
- Do not log zero sync committee messages
- small cleanup on functions: use slots.PrevSlot
- Set the log level for running on <network> as INFO.
- Employ Dynamic Cache Sizes
- VC: Improve logging in case of fatal error
- refactoring how proposer settings load into validator client
- Spectest: Unskip Merkle Proof test
- Improve logging.
- Check Unrealized Justification Balances In Spectests
- Optimize SubscribeCommitteeSubnets VC action
- Clean up unreachable code; use new(big.Int) instead of big.NewInt(0)
- Update bazel, rules_go, gazelle, and go versions
- replace receive slot with event stream
- New gossip cache size
- Use headstate for recent checkpoints
- Update spec test to official 1.4.0
- Additional tests for KZG commitments
- Enable Configurable Mplex Timeouts
- Optimize SubmitAggregateSelectionProof VC action
- Re-design TestStartDiscV5_DiscoverPeersWithSubnets test
- Add da waited time to sync block log
- add log message if in da check at slot end
- Log da block root in hex
- Log the slot and blockroot when we deadline waiting for blobs
- Modify the algorithm of updateFinalizedBlockRoots
- Rename payloadattribute Timestamps to Timestamp
- Optimize GetDuties VC action
- docker: Add bazel target for building docker tarball
- Utilize next slot cache in block rewards rpc
- Spec test coverage report
- Refactor batch verifier for sharing across packages

### Removed

- Remove unused bolt buckets
- config: Remove DOMAIN_BLOB_SIDECAR.
- Remove unused deneb code
- Clean up: remove some unused beacon state protos
- Cleaned up code in the sync package
- P2P: Simplify code

### Fixed

- Slasher: Reduce surrounding/surrounded attestations processing time
- Fix blob batch verifier pointer receiver
- db/blobs: Check non-zero data is written to disk
- avoid part path collisions with mem addr entropy
- Download checkpoint sync origin blobs in init-sync
- bazel: Update aspect-build/bazel-lib to v2.5.0
- move setting route handlers to registration from start
- Downgrade Level DB to Stable Version
- Fix failed reorg log
- Fix Data Race in Epoch Boundary
- exit blob fetching for cp block if outside retention
- Do not check parent weight on early FCU
- Fix VC DB conversion when no proposer settings is defined and add Experimental flag in the
  --enable-minimal-slashing-protection help.
- keymanager api: lowercase statuses
- Fix unrealized justification
- fix race condition when pinging peers
- Fix/race receive block
- Blob verification spectest
- Ignore Pubsub Messages Hitting Context Deadlines
- Use justified checkpoint from head state to build attestation
- only update head at 10 seconds when validating
- Use correct gossip validation time
- fix 1-worker underflow; lower default batch size
- handle special case of batch size=1
- Always Set Inprogress Boolean In Cache
- Builder APIs: adding headers to post endpoint
- Rename misspelled variable
- allow blob by root within da period
- Rewrite Pruning Implementation To Handle EIP 7045
- Set default fee recipient if tracked val fails
- validator client on rest mode has an inappropriate context deadline for events
- validator client should set beacon API endpoint in configurations
- Fix get validator endpoint for empty query parameters
- Expand Our TTL for our Message ID Cache
- fix some typos
- fix handling of goodbye messages for limited peers
- create the log file along with its parent directory if not present
- Call GetGenesis only once

### Security

- Go version has been updated from 1.21.6 to 1.21.8.

## [v5.0.1](https://github.com/prysmaticlabs/prysm/compare/v5.0.0...v5.0.1) - 2024-03-08

This minor patch release has some nice improvements over the recent v5.0.0 for Deneb. We have minimized this patch
release to include only low risk and valuable fixes or features ahead of the upcoming network upgrade on March 13th.

Deneb is scheduled for mainnet epoch 269568 on March 13, 2024 at 01:55:35pm UTC. All operators MUST update their Prysm
software to v5.0.0 or later before the upgrade in order to continue following the blockchain.

### Added

- A new flag to ensure that blobs are flushed to disk via fsync immediately after write. --blob-save-fsync

### Changed

- Enforce a lower maximum batch limit value to prevent annoying peers
- Download blobs for checkpoint sync block before starting sync
- Set justified epoch to the finalized epoch in Goerli to unstuck some Prysm nodes on Goerli

### Fixed

- Data race in epoch boundary cache
- "Failed reorg" log was misplaced
- Do not check parent weights on early fork choice update calls
- Compute unrealized justification with slashed validators
- Missing libxml dependency

### Security

Prysm version v5.0.0 or later is required to maintain participation in the network after the Deneb upgrade.

## [v5.0.0](https://github.com/prysmaticlabs/prysm/compare/v4.2.1...v5.0.0)

Behold the Prysm v5 release with official support for Deneb on Ethereum mainnet!

Deneb is scheduled for mainnet epoch 269568 on March 13, 2024 at 01:55:35pm UTC. All operators MUST update their Prysm
software to v5.0.0 or later before the upgrade in order to continue following the blockchain.

This release brings improvements to the backfill functionality of the beacon node to support backfilling blobs. If
running a beacon node with checkpoint sync, we encourage you to test the backfilling functionality and share your
feedback. Run with backfill enabled using the flag --enable-experimental-backfill.

Known Issues

- --backfill-batch-size with a value of 1 or less breaks backfill.
- Validator client on v4.2.0 or older uses some API methods that are incompatible with beacon node v5. Ensure that you
  have updated the beacon node and validator client to v4.2.1 and then upgrade to v5 or update both processes at the
  same time to minimize downtime.

### Added

- Support beacon_committee_selections
- /eth/v1/beacon/deposit_snapshot
- Docker images now have coreutils pre-installed
- da_waited_time_milliseconds tracks total time waiting for data availability check in ReceiveBlock
- blob_written, blob_disk_count, blob_disk_bytes new metrics for tracking blobs on disk
- Backfill supports blob backfilling
- Add mainnet deneb fork epoch config

### Changed

- --clear-db and --force-clear-db flags now remove blobs as well as beaconchain.db
- EIP-4881 is now on by default.
- Updates filtering logic to match spec
- Verbose signature verification is now on by default
- gossip_block_arrival_milliseconds and gossip_block_verification_milliseconds measure in
- milliseconds instead of nanoseconds
- aggregate_attestations_t1 histogram buckets have been updated
- Reduce lookahead period from 8 to 4. This reduces block batch sizes during sync to account for
- larger blocks in deneb.
- Update gohashtree to v0.0.4-beta
- Various logging improvements
- Improved operations during syncing
- Backfill starts after initial-sync is complete

### Deprecated

The following flags have been removed entirely:

- --enable-reorg-late-blocks
- --disable-vectorized-htr
- --aggregate-parallel
- --build-block-parallel
- --enable-registration-cache, disable-gossip-batch-aggregation
- --safe-slots-to-import-optimistically
- --show-deposit-data

### Removed

- Prysm gRPC slasher endpoints are removed
- Remove /eth/v1/debug/beacon/states/{state_id}
- Prysm gRPC endpoints that were marked as deprecated in v4 have been removed
- Remove /eth/v1/beacon/blocks/{block_id}

### Fixed

- Return unaggregated if no aggregated attestations available in GetAggregateAttestation
- Fix JWT auth checks in certain API endpoints used by the web UI
- Return consensus block value in wei units
- Minor fixes in protobuf files
- Fix 500 error when requesting blobs from a block without blobs
- Handle cases were EL client is syncing and unable to provide payloads
- /eth/v1/beacon/blob_sidecars/{block_id} correctly returns an error when invalid indices are requested
- Fix head state fetch when proposing a failed reorg
- Fix data race in background forkchoice update call
- Correctly return "unavailable" response to peers requesting batches before the node completes
- backfill.
- Many significant improvements and fixes to the prysm slasher
- Fixed slashing gossip checks, improves peer scores for slasher peers
- Log warning if attempting to exit more than 5 validators at a time
- Do not cache inactive public keys
- Validator exits prints testnet URLs
- Fix pending block/blob zero peer edge case
- Check non-zero blob data is written to disk
- Avoid blob partial filepath collisions with mem addr entropy

### Security

v5.0.0 of Prysm is required to maintain participation in the network after the Deneb upgrade.

## [v4.2.1](https://github.com/prysmaticlabs/prysm/compare/v4.2.0...v4.2.1) - 2024-01-29

Welcome to Prysm Release v4.2.1! This release is highly recommended for stakers and node operators, possibly being the
final update before V5.

⚠️ This release will cause failures on Goerli, Sepolia and Holeski testnets, when running on certain older CPUs without
AVX support (eg Celeron) after the Deneb fork. This is not an issue for mainnet.

### Added

- Linter: Wastedassign linter enabled to improve code quality.
- API Enhancements:
  - Added payload return in Wei for /eth/v3/validator/blocks.
  - Added Holesky Deneb Epoch for better epoch management.
- Testing Enhancements:
  - Clear cache in tests of core helpers to ensure test reliability.
  - Added Debug State Transition Method for improved debugging.
  - Backfilling test: Enabled backfill in E2E tests for more comprehensive coverage.
- API Updates: Re-enabled jwt on keymanager API for enhanced security.
- Logging Improvements: Enhanced block by root log for better traceability.
- Validator Client Improvements:
  - Added Spans to Core Validator Methods for enhanced monitoring.
  - Improved readability in validator client code for better maintenance (various commits).

### Changed

- Optimizations and Refinements:
  - Lowered resource usage in certain processes for efficiency.
  - Moved blob rpc validation closer to peer read for optimized processing.
  - Cleaned up validate beacon block code for clarity and efficiency.
  - Updated Sepolia Deneb fork epoch for alignment with network changes.
  - Changed blob latency metrics to milliseconds for more precise measurement.
  - Altered getLegacyDatabaseLocation message for better clarity.
  - Improved wait for activation method for enhanced performance.
  - Capitalized Aggregated Unaggregated Attestations Log for consistency.
  - Modified HistoricalRoots usage for accuracy.
  - Adjusted checking of attribute emptiness for efficiency.
- Database Management:
  - Moved --db-backup-output-dir as a deprecated flag for database management simplification.
  - Added the Ability to Defragment the Beacon State for improved database performance.
- Dependency Update: Bumped quic-go version from 0.39.3 to 0.39.4 for up-to-date dependencies.

### Removed

- Removed debug setting highest slot log to clean up the logging process.
- Deleted invalid blob at block processing for data integrity.

### Fixed

- Bug Fixes:
  - Fixed off by one error for improved accuracy.
  - Resolved small typo in error messages for clarity.
  - Addressed minor issue in blsToExecChange validator for better validation.
  - Corrected blobsidecar json tag for commitment inclusion proof.
  - Fixed ssz post-requests content type check.
  - Resolved issue with port logging in bootnode.
- Test Fixes: Re-enabled Slasher E2E Test for more comprehensive testing.

### Security

No security issues in this release.

## [v4.2.0](https://github.com/prysmaticlabs/prysm/compare/v4.1.1...v4.2.0) - 2024-01-11

Happy new year! We have an incredibly exciting release to kick off the new year. This release is **strongly recommended
** for all operators to update as it has many bug fixes, security patches, and features that will improve the Prysm
experience on mainnet. This release has so many wonderful changes that we've deviated from our normal release notes
format to aptly categorize the changes.

### Highlights

#### Upgrading / Downgrading Validators

There are some API changes bundled in this release that require you to upgrade or downgrade in particular order. If the
validator is updated before the beacon node, it will see repeated 404 errors at start up until the beacon node is
updated as it uses a new API endpoint introduced in v4.2.0.

:arrow_up_small:  **Upgrading**: Upgrade the beacon node, then the validator.
:arrow_down_small: **Downgrading**: Downgrade the validator to v4.1.1 then downgrade the beacon node.

#### Deneb Goerli Support

This release adds in full support for the upcoming deneb hard fork on goerli next week on January 17th.

#### Networking Parameter Changes

This release increases the default peer count to 70 from 45. The reason this is done is so that node's running
with default peer counts can perform their validator duties as expected. Users who want to use the old peer count
can add in `--p2p-max-peers=45` as a flag.

#### Profile Guided Optimization

This release has binaries built using PGO, for more information on how it works feel free to look
here: https://tip.golang.org/doc/pgo .
This allows the go compiler to build more optimized Prysm binaries using production profiles and workloads.

#### ARM Supported Docker Images

Our docker images now support amd64 and arm64 architecture! This long awaited feature is finally here for Apple Silicon
and Raspberry Pi users.

### Deneb

#### Core

- Use ROForkchoice in blob verifier
- Add Goerli Deneb Fork Epoch
- Use deneb key for deneb state in saveStatesEfficientInternal
- Initialize Inactivity Scores Correctly
- Excludes DA wait time for chain processing time
- Initialize sig cache for verification.Initializer
- Verify roblobs
- KZG Commitment inclusion proof verifier
- Merkle Proofs of KZG commitments
- Add RO blob sidecar
- Check blob index duplication for blob notifier
- Remove sidecars with invalid proofs
- Proposer: better handling of blobs bundle
- Update proposer RPC to new blob sidecar format
- Implement Slot-Dependent Caching for Blobs Bundle
- Verified roblobs

#### Networking

- Check sidecar index in BlobSidecarsByRoot response
- Use proposer index cache for blob verification
- VerifiedROBlobs in initial-sync
- Reordered blob validation
- Initialize blob storage for initial sync service
- Use verified blob for gossip checks
- Update broadcast method to use `BlobSidecar` instead of `SingedBlobSidecar`
- Remove pending blobs queue
- Reject Blob Sidecar Incorrect Index
- Check return and request lengths for blob sidecar by root
- Fix blob sidecar subnet check
- Add pending blobs queue for missing parent block
- Verify blobs that arrived from by root request
- Reject blobs with invalid parent
- Add more blob and block checks for by range
- Exit early if blob by root request is empty
- Request missing blobs while processing pending queue
- Check blob exists before requesting from peer
- Passing block as argument for sidecar validation

#### Blob Management

- Remove old blob types
- minimize syscalls in pruning routine
- Prune dangling blob
- Use Afero Walk for Pruning Blob
- Initialize blob storage without pruning
- Fix batch pruning errors
- Blob filesystem add pruning during blob write
- Blob filesystem add pruning at startup
- Ensure partial blob is deleted if there's an error
- Split blob pruning into two funcs
- Use functional options for `--blob-retention-epochs`
- Blob filesystem: delete blobs
- Fix Blob Storage Path
- Add blob getters
- Blob filesystem: Save Blobs
- Blob filesystem: prune blobs
- blobstorage: Improve mkdirall error

#### Beacon-API

- Add rpc trigger for blob sidecar event
- Do not skip mev boost in `v3` block production endpoint
- Beacon APIs: re enabling blob events
- Beacon API: update Deneb endpoints after removing blob signing
- Beacon API: fix get blob returns 500 instead of empty
- Fix bug in Beacon API getBlobs
- Fix blob_sidecar SSE payload
- fix(beacon-chain/rpc): blob_sidecar event stream handler
- Improvements to `produceBlockV3`
- Deneb: Produce Block V3 - adding consensus block value

#### Validator Client

- Validator client: remove blob signing
- Deneb - web3signer

#### Testing

- Enable Deneb For E2E Scenario Tests
- Activate deneb in E2E
- Deneb E2E

#### Miscellaneous

- Update blob pruning log
- Fix total pruned metric + add to logging
- Check kzg commitment count from builder
- Add error wrapping to blob initialization errors
- Blob filesystem metrics
- Check builder header kzg commitment
- Add more color to sending blob by range req log
- Move pruning log to after retention check
- Enhance Pruning Logs
- Rename Blob retention epoch flag
- Check that blobs count is correct when unblinding
- Log blob's kzg commmitment at sync
- Replace MAX_BLOB_EPOCHS usages with more accurate terms
- Fix comment of `BlobSidecarsBySlot`

### Core Prysm Work(Non-Deneb)

#### Core Protocol

- Only process blocks which haven't been processed
- Initialize exec payload fields and enforce order
- Add nil check for head in IsOptimistic
- Unlock forkchoice store if attribute is empty
- Make Aggregating In Parallel The Permanent Default
- Break out several helpers from `postBlockProcess`
- Don't hardcode 4 seconds in forkchoice
- Simplify fcu 4
- Remove the getPayloadAttribute call from updateForkchoiceWithExecution
- Simplify fcu 2
- Remove getPayloadAttributes from FCU call
- Simplify fcu 1
- Remove unsafe proposer indices cache
- Rewrite `ProposeBlock` endpoint
- Remove blind field from block type
- update shuffling caches before calling FCU on epoch boundaries
- Return SignedBeaconBlock from ReadOnlySignedBeaconBlock.Copy
- Use advanced epoch cache when preparing proposals
- refactor Payload Id caches
- Use block value correctly when proposing a block
- use different keys for the proposer indices cache
- Use a cache of one entry to build attestation
- Remove signed block requirement from no-verify functions
- Allow requests for old target roots
- Remove Redundant Hash Computation in Cache
- Fix FFG LMD Consistency Check (Option 2)
- Verify lmd without ancestor
- Track target in forkchoice
- Return early from ReceiveBlock if already sycned

#### Builder

- Adding builder boost factor to get block v3
- Builder API: Fix max field check on toProto function
- Add sanity checks for bundle from builder
- Update Prysm Proposer end points for Builder API
- Builder API: remove blinded blob sidecar
- Allow validators registration batching on Builder API `/eth/v1/builder/validators`

#### State-Management

- Add Detailed Multi Value Metrics
- Optimize Multivalue Slice For Trie Recomputation
- Fix Multivalue Slice Deadlock
- Set Better Slice Capacities in the State

#### Networking

- Refactor Network Config Into Main Config
- Handle potential error from newBlockRangeBatcher
- Clean Up Goodbye Stream Errors
- Support New Subnet Backbone
- Increase Networking Defaults
- Bump Up Gossip Queue Size
- Improve Gossipsub Rejection Metric
- Add Gossipsub Queue Flag
- Fix Deadlock With Subscriber Checker
- Add Additional Pubsub Metrics
- Verify Block Signatures On Insertion Into Pending Queue
- Enhance Validation for Block by Root RPC Requests
- Add a helper for max request block
- Fix Pending Queue Deadline Bug
- Add context deadline for pending queue's receive block
- Fix Pending Queue Expiration Bug
- sync only up to previous epoch on phase 1
- Use correct context for sendBatchRootRequest
- Refactor Pending Block Queue Logic in Sync Package
- Check block exists in pending queue before requesting from peer
- Set Verbosity of Goodbye Logs to Trace
- use read only head state

#### Beacon-API

_Most of the PRs here involve shifting our http endpoints to using vanilla http handlers(without the API middleware)._

- http endpoint cleanup
- Revert "REST VC: Subscribe to Beacon API events "
- proposer and attester slashing sse
- REST VC: Subscribe to Beacon API events
- Simplify error handling for JsonRestHandler
- Update block publishing to 2.4.2 spec
- Use `SkipMevBoost` properly during block production
- Handle HTTP 404 Not Found in `SubmitAggregateAndProof`
- beacon-chain/rpc: use BalanceAtIndex instead of Balances to reduce memory copy
- HTTP endpoints cleanup
- APIs: reusing grpc cors middleware for rest
- Beacon API: routes unit test
- Remove API Middleware
- HTTP validator API: beacon and account endpoints
- REST VC: Use POST to fetch validators
- HTTP handler for Beacon API events
- Move weak subjectivity endpoint to HTTP
- Handle non-JSON responses from Beacon API
- POST version of GetValidators and GetValidatorBalances
- [2/5] light client http api
- HTTP validator API: wallet endpoints
- HTTP Validator API: slashing protection import and export
- Config HTTP endpoints
- Return 404 from `eth/v1/beacon/headers` when there are no blocks
- Pool slashings HTTP endpoints
- Validator HTTP endpoints
- Debug HTTP endpoints
- HTTP validator API: health endpoints
- HTTP Validator API:  `/eth/v1/keystores`
- Allow unknown fields in Beacon API responses
- HTTP state endpoints
- HTTP Validator API: `/eth/v1/validator/{pubkey}/feerecipient`
- HTTP Validator API: `/eth/v1/validator/{pubkey}/gas_limit`
- HTTP VALIDATOR API: remote keymanager api `/eth/v1/remotekeys`
- rpc/apimiddleware: Test all paths can be created
- HTTP Beacon APIs for blocks
- HTTP VALIDATOR API: `/eth/v1/validator/{pubkey}/voluntary_exit`
- HTTP Beacon APIs: 3 state endpoints
- HTTP Beacon APIs for node
- HTTP API: `/eth/v1/beacon/pool/bls_to_execution_changes`
- Register sync subnet when fetching sync committee duties through Beacon API

#### Validator Client

- Refactor validator client help.
- `--validatorS-registration-batch-size` (add `s`)
- Validator client: Always use the `--datadir` value.
- Hook to slot stream instead of block stream on the VC
- CLI: fixing account import ux bugs
- `filterAndCacheActiveKeys`: Stop filtering out exiting validators
- Gracefully handle unknown validator index in the REST VC
- Don't fetch duties for unknown keys
- Fix Domain Data Caching
- Add `--jwt-id` flag
- Make Prysm VC compatible with the version `v5.3.0` of the slashing protections interchange tests.
- Fix handling POST requests in the REST VC
- Better error handling in REST VC
- Fix block proposals in the REST validator client
- CLEANUP: validator exit prompt
- integrate validator count endpoint in validator client

#### Build/CI Work

- Bazel 7.0.0
- Sort static analyzers, add more, fix violations
- For golangci-lint, enable all by default
- Enable mirror linter and fix findings
- Enable usestdlibvars linter and fix findings
- Fix docker image version strings in CI
- fixing sa4006
- Enable errname linter and fix findings
- Remove rules_docker, make multiarch images canonical
- Fix staticcheck violations
- Add staticchecks to bazel builds
- CI: Add merge queue events trigger for github workflows
- Update bazel and other CI improvements
- bazel: Run buildifier, general cleanup
- pgo: Enable pgo behind release flag
- pgo: remove default pprof profile
- zig: Update zig to recent main branch commit
- Enable profile guided optimization for beacon-chain
- Refactor Exported Names to Follow Golang Best Practices
- Update rules_go and gazelle to 0.42 & 0.33 (latest releases)
- Fix image deps

#### Dependency Updates

- Update go to 1.21.6
- Update Our Golang Crypto Library
- Update libp2p/go-libp2p-asn-util to v0.4.1
- Update Libp2p To v0.32.1 and Go to v1.21.5
- Bump google.golang.org/grpc from 1.53.0 to 1.56.3
- Update go to 1.20.10

#### Testing

- Enable Profiling for Long Running E2E Runs
- Fetch Goroutine Traces in E2E
- Fix Up Builder Evaluator
- Increase Blob Batch Parameters in E2E
- Uncomment e2e flakiness
- Update spectests to 1.4.0-beta.5
- Test improvement TestValidateVoluntaryExit_ValidExit
- Simplify post-evaluation in Beacon API evaluator
- Run Evaluator In the Middle Of An Epoch
- Simplify Beacon API evaluator
- Fix Optimistic Sync Evaluator
- Add test helpers to produce commitments and proofs
- Redesign of Beacon API evaluator
- Drop Transaction Count for Transaction Generator
- Add concurrency test for getting attestation state
- Add `construct_generic_block_test` to build file
- Implement Merkle proof spectests
- Remove `/node/peers/{peer_id}` from Beacon API evaluator
- Update spectest and changed minimal preset for field elements
- Better Beacon API evaluator part 1
- beacon-chain/blockchain: fix some datarace in go test
- beacon-node/rpc: fix go test datarace
- Fix Builder Testing For Multiclient Runs
- Fill state attestations
- beacon-chain/sync: fix some datarace in go test
- beacon-chain/execution: fix a data race in testcase
- Add state not found test case

#### Feature Updates

- Make New Engine Methods The Permanent Default
- Make Reorging Of Late Blocks The Permanent Default

#### Miscellaneous

- Update teku's bootnode
- fix metric for exited validator
- Fix typos
- Replace validator count with validator indices in update fee recipient log
- Log value of local payload when proposing
- Small encoding fixes on logs and http error code change
- typo fix
- Fix error string generation for missing commitments
- Increase buffer of events channel
- Fix missing testnet versions. Issue
- Update README.md
- Only run metrics for canonical blocks
- Relax file permissions check on existing directories
- forkchoice.Getter wrapper with locking wrappers
- Initialize cancellable root context in main.go
- Fix forkchoice pkg's comments grammar
- lock RecentBlockSlot
- Comment typo
- Optimize `ReplayBlocks` for Zero Diff
- Remove default value of circuit breaker flags
- Fix Withdrawals
- Remove no-op cancel func
- Update Terms of Service
- fix head slot in log
- DEPRECATION: Remove exchange transition configuration call
- fix segmentation fork when Capella for epoch is MaxUint64
- Return Error Gracefully When Removing 4881 Flag
- Add zero length check on indices during NextSyncCommitteeIndices
- Replace Empty Slice Literals with Nil Slices
- Refactor Error String Formatting According to Go Best Practices
- Fix redundant type conversion
- docs: fix typo
- Add Clarification To Sync Committee Cache
- Fix typos
- remove bad comment
- Remove confusing comment
- Log when sending FCU with payload attributes
- Fix Withdrawals Marshalling
- beacon-chain/execution: no need to reread and unmarshal the eth1Data twice

## [v4.1.1](https://github.com/prysmaticlabs/prysm/compare/v4.1.0...v4.1.1) - 2023-10-24

This patch release includes two cherry-picked changes from the develop branch to resolve critical issues that affect a
small set of users.

### Fixed

- Fix improperly registered REST API endpoint for validators using Prysm's REST API with an external builder
- Fix deadlock when using --enable-experimental-state feature

### Security

No security issues in this release.

## [v4.1.0](https://github.com/prysmaticlabs/prysm/compare/v4.0.8...v4.1.0) - 2023-08-22

- **Fundamental Deneb Support**: This release lays the foundation for Deneb support, although features like backwards
  syncing and filesystem-based blob storage are planned for Q4 2024.
- **Multi-Value Slices for Beacon State**: Implemented multi-value slices to reduce the memory footprint and optimize
  certain processing paths. This data structure allows for storing values shared between state instances more
  efficiently. This feature is controller by the `--enable-experimental-state` flag.
- **EIP-4881 Deposit Tree**: Integrated the EIP-4881 Deposit Tree into Prysm to optimize runtime block processing and
  production. This feature is controlled by a flag: `--enable-eip-4881`
- **BLST version 0.3.11**: Introduced a significant improvement to the portable build's performance. The portable build
  now features runtime detection, automatically enabling optimized code paths if your CPU supports it.
- **Multiarch Containers Preview Available**: multiarch (:wave: arm64 support :wave:) containers will be offered for
  preview at the following locations:
  - Beacon Chain: [gcr.io/prylabs-dev/prysm/beacon-chain:v4.1.0](gcr.io/prylabs-dev/prysm/beacon-chain:v4.1.0)
  - Validator: [gcr.io/prylabs-dev/prysm/validator:v4.1.0](gcr.io/prylabs-dev/prysm/validator:v4.1.0)
  - Please note that in the next cycle, we will exclusively use these containers at the canonical URLs.

### Added

#### EIP-4844:

##### Core:

- **Deneb State & Block Types**: New state and block types added specifically for Deneb.
- **Deneb Protobufs**: Protocol Buffers designed exclusively for Deneb.
- **Deneb Engine API**: Specialized API endpoints for Deneb.
- **Deneb Config/Params**: Deneb-specific configurations and parameters from the deneb-integration branch.

##### Blob Management:

- **Blob Retention Epoch Period**: Configurable retention periods for blobs.
- **Blob Arrival Gossip Metric**: Metrics for blob arrivals via gossip protocol.
- **Blob Merge Function**: Functionality to merge and validate saved/new blobs.
- **Blob Channel**: A channel dedicated to blob processing.
- **Save Blobs to DB**: Feature to save blobs to the database for subscribers.

##### Logging and Validation:

- **Logging for Blob Sidecar**: Improved logging functionalities for Blob Sidecar.
- **Blob Commitment Count Logging**: Introduced logging for blob commitment counts.
- **Blob Validation**: A feature to validate blobs.

##### Additional Features and Tests:

- **Deneb Changes & Blobs to Builder**: Deneb-specific changes and blob functionality added to the builder.
- **Deneb Blob Sidecar Events**: Blob sidecar events added as part of the Deneb release.
- **KZG Commitments**: Functionality to copy KZG commitments when using the builder block.
- **Deneb Validator Beacon APIs**: New REST APIs specifically for the Deneb release.
- **Deneb Tests**: Test cases specific to the Deneb version.
- **PublishBlockV2 for Deneb**: The `publishblockv2` endpoint implemented specifically for Deneb.
- **Builder Override & Builder Flow for Deneb**: An override for the builder and a new RPC to handle the builder flow in
  Deneb.
- **SSZ Detection for Deneb**: SSZ detection capabilities added for Deneb.
- **Validator Signing for Deneb**: Validators can now sign Deneb blocks.
- **Deneb Upgrade Function**: A function to handle the upgrade to Deneb.

#### Rest of EIPs

- **EIP-4788**: Added support for Beacon block root in the EVM.
- **EIP-7044** and **EIP-7045**: Implemented support for Perpetually Valid Signed Voluntary Exits and increased the max
  attestation inclusion slot.

#### Beacon API:

*Note: All Beacon API work is related with moving endpoints into pure HTTP handlers. This is NOT new functionality.*

##### Endpoints moved to HTTP:

- `/eth/v1/beacon/blocks` and `/eth/v1/beacon/blinded_blocks`.
- `/eth/v1/beacon/states/{state_id}/committees`.
- `/eth/v1/config/deposit_contract`.
- `/eth/v1/beacon/pool/sync_committees`.
- `/eth/v1/beacon/states/{state_id}/validators`, `/eth/v1/beacon/states/{state_id}/validators/{validator_id}`
  and `/eth/v1/beacon/states/{state_id}/validator_balances`.
- `/eth/v1/validator/duties/attester/{epoch}`, `/eth/v1/validator/duties/proposer/{epoch}`
  and `/eth/v1/validator/duties/sync/{epoch}`.
- `/eth/v1/validator/register_validator`.
- `/eth/v1/validator/prepare_beacon_proposer`.
- `/eth/v1/beacon/headers`.
- `/eth/v1/beacon/blocks/{block_id}/root`.
- `/eth/v1/validator/attestation_data`.
- `/eth/v1/validator/sync_committee_contribution`.
- `/eth/v1/beacon/genesis` and `/eth/v1/beacon/states/{state_id}/finality_checkpoints`.
- `/eth/v1/node/syncing`.
- `/eth/v1/beacon/pool/voluntary_exits`.
- `/eth/v1/beacon/headers/{block_id}` and `/eth/v1/validator/liveness/{epoch}`.

##### Miscellaneous:

- **Comma-Separated Query Params**: Support for comma-separated query parameters added to Beacon API.
- **Middleware for Query Params**: Middleware introduced for handling comma-separated query parameters.
- **Content-Type Header**: Compliance improved by adding Content-Type header to VC POST requests.
- **Node Version**: REST-based node version endpoint implemented.

#### Other additions

##### Protocol:

- **Multi-Value Slice for Beacon State**: Enhanced the beacon state by utilizing a multi-value slice.
- **EIP-4881 Deposit Tree**: EIP-4881 Deposit Tree integrated into Prysm, controlled by a feature flag.
- **New Engine Methods**: New engine methods set as the default.
- **Light Client Sync Protocol**: Initiation of a 5-part light client sync protocol.
- **Block Commitment Checks**: Functionality to reject blocks with excessive commitments added.

##### State Management:

- **Alloc More Items**: Modified beacon-node/state to allocate an additional item during appends.
- **GetParentBlockHash Helper**: Refactoring of `getLocalPayloadAndBlobs` with a new helper function for fetching parent
  block hashes.
- **RW Lock for Duties**: Read-Write lock mechanism introduced for managing validator duties.

##### Build and CI/CD Improvements:

- **Manual Build Tag**: A "manual" build tag introduced to expedite CI build times.
- **Multiarch Docker Containers**: Support for multiple architectures in Docker containers added.

##### Testing:

- **Init-Sync DA Tests**: Tests for initial sync Data Availability (DA) included.
- **Fuzz List Timeout**: Github workflow for fuzz testing now includes a timeout setting.
- **Go Fuzzing Workflow**: New Github workflow for Go fuzzing on a cron schedule.

##### Logging and Monitoring:

- **FFG-LMD Consistency Logging**: Enhanced logging for Finality Gadget LMD (FFG-LMD) consistency.
- **Validator Count Endpoint**: New endpoint to count the number of validators.

##### User Interface and Web:

- **Web UI Release**: Prysm Web UI v2.0.4 released with unspecified updates and improvements.

##### Testnet support:

- **Holesky Support**: Support for Holesky decompositions integrated into the codebase.

##### Error Handling and Responses:

- **Validation Error in ForkchoiceUpdatedResponse**: Included validation errors in fork choice update responses.
- **Wrapped Invalid Block Error**: Improved error handling for cases where an invalid block error is wrapped..

### Changed

#### General:

- **Skip MEV-Boost Flag**: Updated `GetBlock` RPC to utilize `skip mev-boost` flag.
- **Portable Version of BLST**: Transitioned to portable BLST version as default.
- **Teku Mainnet Bootnodes**: Refreshed Teku mainnet bootnodes ENRs.
- **Geth Version Updates**: Elevated geth to version v1.13.1 for additional stability and features.
- **Parallel Block Building**: Deprecated sequential block building path

#### Deneb-Specific Changes:

- **Deneb Spectests Release**: Upgraded to Deneb spectests v1.4.0-beta.2-hotfix.
- **Deneb API and Builder Cleanup**: Conducted clean-up activities for Deneb-specific API and builder.
- **Deneb Block Versioning**: Introduced changes related to Deneb produce block version 3.
- **Deneb Database Methods**: Adapted database methods to accommodate Deneb.
- **Unused Code Removal**: Eliminated an unused function and pending blobs queue.
- **Blob Sidecar Syncing**: Altered behavior when value is 0.

#### Code Cleanup and Refactor:

- **API Types Cleanup**: Reorganized API types for improved readability.
- **Geth Client Headers**: Simplified code for setting geth client headers.
- **Bug Report Template**: Revised requirements for more clarity.

#### Flags and Configuration:

- **Safe Slots to Import Flag**: Deprecated this flag for standard alignment.
- **Holesky Config**: Revised the Holesky configuration for new genesis.

#### Logging:

- **Genesis State Warning**: Will log a warning if the genesis state size is under 1KB.
- **Debug Log Removal**: Excised debug logs for cleaner output.

#### Miscellaneous:

- **First Aggregation Timing**: Default setting for first aggregation is 7 seconds post-genesis.
- **Pointer Usage**: Modified execution chain to use pointers, reducing copy operations.

#### Dependency Updates:

- **Go Version Update**: Updated to Go version 1.20.7.
- **Go Version Update**: Updated to Go version 1.20.9 for better security.
- **Various Dependencies**: Updated multiple dependencies including Geth, Bazel, rules_go, Gazelle, BLST, and go-libp2p.

### Removed

- **Remote Slashing Protection**: Eliminated the remote slashing protection feature.
- **Go-Playground/Validator**: Removed the go-playground/validator dependency from the Beacon API.
- **Revert Cache Proposer ID**: Reverted the caching of proposer ID on GetProposerDuties.
- **Go-Playground/Validator**: Removed go-playground/validator from Beacon API.
- **Reverted Cache Proposer ID**: Reversed the change that cached proposer ID on GetProposerDuties.
- **Cache Proposer ID**: Reversed the functionality that cached proposer ID on GetProposerDuties.
- **Quadratic Loops in Exiting**: Eliminated quadratic loops that occurred during voluntary exits, improving
  performance.
- **Deprecated Go Embed Rules**: Removed deprecated `go_embed` rules from rules_go, to stay up-to-date with best
  practices.
- **Alpine Images**: Removed Alpine images from the Prysm project.

### Fixed

#### Deneb-Specific Bug Fixes:

- **Deneb Builder Bid HTR**: Fixed an issue related to HashTreeRoot (HTR) in Deneb builder bid.
- **PBV2 Condition**: Corrected conditions related to PBV2.
- **Route Handler and Cleanup**: Updated the route handler and performed minor cleanups.
- **Devnet6 Interop Issues**: Resolved interoperability issues specific to Devnet6.
- **Sepolia Version**: Updated the version information for the Sepolia testnet.
- **No Blob Bundle Handling**: Rectified the handling when no blob bundle exists.
- **Blob Sidecar Prefix**: Corrected the database prefix used for blob sidecars.
- **Blob Retrieval Error**: Added specific error handling for blob retrieval from the database.
- **Blob Sidecar Count**: Adjusted metrics for accurate blob sidecar count.
- **Sync/RPC Blob Usage**: Rectified blob usage when requesting a block by root in Sync/RPC.

#### Cache Fixes:

- **Don't Prune Proposer ID Cache**: Fixed a loop erroneously pruning the proposer ID cache.
- **LastRoot Adjustment**: Altered `LastRoot` to return the head root.
- **Last Canonical Root**: Modified forkchoice to return the last canonical root of the epoch.

#### Block Processing fixes:

- **Block Validation**: Fixed an issue where blocks were incorrectly marked as bad during validation.
- **Churn Limit Helpers**: Improved churn limit calculations through refactoring.
- **Churn with 0 Exits**: Rectified a bug that calculated churn even when there were 0 exits.
- **Proposer Duties Sorting**: Resolved sorting issues in proposer duties.
- **Duplicate Block Processing**: Eliminated redundant block processing.

#### Error Handling and Logging:

- **RpcError from Core Service**: Ensured that `RpcError` is returned from core services.
- **Unhandled Error**: Enhanced error management by handling previously unhandled errors.
- **Error Handling**: Wrapped `ctx.Err` for improved error handling.
- **Attestation Error**: Optimized error management in attestation processing.

#### Test and Build Fixes:

- **Racy Tests in Blockchain**: Resolved race conditions in blockchain tests.
- **TestService_ReceiveBlock**: Modified `TestService_ReceiveBlock` to work as expected.
- **Build Issue with @com_github_ethereum_c_kzg_4844**: Resolved build issues related to this specific library.
- **Fuzz Testing**: Addressed fuzz testing issues in the `origin/deneb-integration`
- **Long-Running E2E Tests**: Fixed issues that were causing the end-to-end tests to run for an extended period.

#### Additional Fixes:

- **Public Key Copies During Aggregation**: Optimized to avoid unnecessary public key copies during aggregation.
- **Epoch Participations**: Fixed the setting of current and previous epoch participations.
- **Verify Attestations**: Resolved an attestation verification issue in proposer logic.
- **Empty JSON/YAML Files**: Fixed an issue where `prysmctl` was writing empty configuration files.
- **Generic Fixes**: Addressed various unspecified issues.
- **Phase0 Block Parsing**: Resolved parsing issues in phase0 blocks on submit.
- **Hex Handling**: Upgraded the hex handling in various modules.
- **Initial Sync PreProcessing**: Resolved an issue affecting the initial sync preprocessing.

### Security

No security updates in this release.

## [v4.0.8](https://github.com/prysmaticlabs/prysm/compare/v4.0.7...v4.0.8) - 2023-08-22

Welcome to Prysm Release v4.0.8! This release is recommended. Highlights:

- Parallel hashing of validator entries in the beacon state. This results in a faster hash tree root. ~3x reduction
- Parallel validations of consensus and execution checks. This results in a faster block verification
- Aggregate parallel is now the default. This results in faster attestation aggregation time if a node is subscribed to
  multiple beacon attestation subnets. ~3x reduction
- Better process block epoch boundary cache usages and bug fixes
- Beacon-API endpoints optimizations and bug fixes

### Added

- Optimization: parallelize hashing for validator entries in beacon state
- Optimization: parallelize consensus & execution validation when processing beacon block
- Optimization: integrate LRU cache (above) for validator public keys
- Cache: threadsafe LRU with non-blocking reads for concurrent readers
- PCLI: add deserialization time in benchmark
- PCLI: add allocation data To benchmark
- Beacon-API: GetSyncCommitteeRewards endpoint
- Beacon-API: SSZ responses for the Publishblockv2
- Beacon-API client: use GetValidatorPerformance
- Spec tests: mainnet withdrawals and bls spec tests
- Spec tests: random and fork transition spec tests
- Spec tests execution payload operation tests
- Metric: block gossip arrival time
- Metric: state regen duration
- Metric: validator is in the next sync committee
- New data structure: multi-value slice

### Changed

- Build: update Go version to 1.20.6
- Build: update hermetic_cc_toolchain
- Optimization: aggregate parallel is now default
- Optimization: do not perform full copies for metrics reporting
- Optimization: use GetPayloadBodies in Execution Engine Client
- Optimization: better nil check for reading validator
- Optimization: better cache update at epoch boundary
- Optimization: improve InnerShuffleList for shuffling
- Optimization: remove span for converting to indexed attestation`
- Beacon-API: optimize GetValidatorPerformance as POST
- Beacon-API: optimize /eth/v1/validator/aggregate_attestation
- Beacon-API: optimize /eth/v1/validator/contribution_and_proofs
- Beacon-API: optimize /eth/v1/validator/aggregate_and_proofs
- Beacon-API: use struct in beacon-chain/rpc/core to store dependencies
- Beacon-API: set CoreService in beaconv1alpha1.Server
- Beacon-API: use BlockProcessed event in certain endpoints
- Syncing: exit sync early with 0 peers to sync
- Cache: only call epoch boundary processing on canonical blocks
- Build: update server-side events dependency
- Refactor: slot tickers with intervals
- Logging: shift Error Logs To Debug
- Logging: clean up attestation routine logs

### Fixed

- Cache: update shuffling caches at epoch boundary
- Cache: committee cache correctly for epoch + 1
- Cache: use the correct context for UpdateCommitteeCache
- Cache: proposer-settings edge case for activating validators
- Cache: prevent the public key cache from overwhelming runtime
- Sync: correctly set optimistic status in the head when syncing
- Sync: use last optimistic status on batch
- Flag: adds local boost flag to main/usage
- Beacon-API: correct header for get block and get blinded block calls
- Beacon-API: GetValidatorPerformance endpoint
- Beacon-API: return correct historical roots in Capella state
- Beacon-API: use the correct root in consensus validation
- Prysm API: size of SyncCommitteeBits
- Mev-boost: builder gas limit fix default to 0 in some cases
- PCLI: benchmark deserialize without clone and init trie
- PCLI: state trie for HTR duration
- Metric: adding fix pending validators balance
- Metric: effective balance for unknown/pending validators
- Comment: comments when receiving block
- Comment: cleanups to blockchain pkg

### Security

No security updates in this release.

## [v4.0.7](https://github.com/prysmaticlabs/prysm/compare/v4.0.6...v4.0.7) - 2023-07-13

Welcome to the v4.0.7 release of Prysm! This recommended release contains many essential optimizations since v4.0.6.

Highlights:

- The validator proposal time for slot 0 has been reduced by 800ms. Writeup and PR
- The attestation aggregation time has been reduced by 400ms—roughly 75% with all subnets subscribed. Flag
  --aggregate-parallel. PR. This is only useful if running more than a dozen validator keys. The more subnets your node
  subscribe to, the more useful.
- The usage of fork choice lock has been reduced and optimized, significantly reducing block processing time. This
  results in a higher proposal and attest rate. PR
- The block proposal path has been optimized with more efficient copies and a better pruning algorithm for pending
  deposits. PR and PR
- Validator Registration cache is enabled by default, this affects users who have used webui along with mevboost. Please
  review PR for details.

Note: We remind our users that there are two versions of the cryptographic library BLST, one is "portable" and less
performant, and another is "non-portable" or "modern" and more performant. Most users would want to use the second one.
You can set the environment variable USE_PRYSM_MODERN=true when using prysm.sh. The released docker images are using the
non-portable version by default.

### Added

- Optimize multiple validator status query
- Track optimistic status on head
- Get attestation rewards API end point
- Expected withdrawals API
- Validator voluntary exit endpoint
- Aggregate atts using fixed pool of go routines
- Use the incoming payload status instead of calling forkchoice
- Add hermetic_cc_toolchain for a hermetic cc toolchain
- Cache next epoch proposers at epoch boundary
- Optimize Validator Roots Computation
- Log Finalized Deposit Insertion
- Move consensus and execution validation outside of onBlock
- Add metric for ReceiveBlock
- Prune Pending Deposits on Finalization
- GetValidatorPerformance http endpoint
- Block proposal copy Bytes Alternatively
- Append Dynamic Adding Trusted Peer Apis

### Changed

- Do not validate merge transition block after Capella
- Metric for balance displayed for public keys without validator indexes
- Set blst_modern=true to be the bazel default build
- Rename payloadHash to lastValidHash in setOptimisticToInvalid
- Clarify sync committee message validation
- Checkpoint sync ux
- Registration Cache by default

### Removed

- Disable nil payloadid log on relayers flags
- Remove unneeded helper
- Remove forkchoice call from notify new payload

### Fixed

- Late block task wait for initial sync
- Log the right block number
- Fix for keystore field name to align with EIP2335
- Fix epoch participation parsing for API
- Spec checker, ensure file does not exit or error
- Uint256 parsing for builder API
- Fuzz target for execution payload
- Contribution doc typo
- Unit test TestFieldTrie_NativeState_fieldConvertersNative
- Typo on beacon-chain/node/node.go
- Remove single bit aggregation for aggregator
- Deflake cloners_test.go
- Use diff context to update proposer cache background
- Update protobuf and protobuf deps
- Run ineffassign for all code
- Increase validator client startup proposer settings deadline
- Correct log level for 'Could not send a chunked response'
- Rrune invalid blocks during initial sync
- Handle Epoch Boundary Misses
- Bump google.golang.org/grpc from 1.40.0 to 1.53.0
- Fix bls signature batch unit test
- Fix Context Cancellation for insertFinalizedDeposits
- Lock before saving the poststate to db

### Security

No security updates in this release.

## [v4.0.6](https://github.com/prysmaticlabs/prysm/compare/v4.0.5...v4.0.6) - 2023-07-15

Welcome to v4.0.6 release of Prysm! This recommended release contains many essential optimizations since v4.0.5. Notable
highlights:

Better handling of state field trie under late block scenario. This improves the next slot proposer's proposed time
Better utilization of next slot cache under various conditions

**Important read:**

1.) We use this opportunity to remind you that two different implementations of the underlying cryptographic library
BLST exist.

- portable: supports every CPU made in the modern era
- non-portable: more performant but requires your CPU to support special instructions

Most users will want to use the "non-portable" version since most CPUs support these instructions. Our docker builds are
now non-portable by default. Most users will benefit from the performance improvements. You can run with the "portable"
versions if your CPU is old or unsupported. For binary distributions and to maintain backward compatibility with older
versions of prysm.sh or prysm.bat, users that want to benefit from the non-portable performance improvements need to add
an environment variable, like so: USE_PRYSM_MODERN=true prysm.sh beacon-chain prefix, or download the "non-portable"
version of the binaries from the github repo.

2.) A peering bug that led to nodes losing peers gradually and eventually needing a restart has been patched. Nodes
previously affected by it can remove the --disable-resource-manager flag from v4.0.6 onwards.

### Added

- Copy state field tries for late block
- Utilize next slot cache correctly under late block scenario
- Epoch boundary uses next slot cache
- Beacon API broadcast_validation to block publishing
- Appropriate Size for the P2P Attestation Queue
- Flag --disable-resource-manager to disable resource manager for libp2p
- Beacon RPC start and end block building time logs
- Prysmctl: output proposer settings
- Libp2p patch
- Handle trusted peers for libp2p
- Spec test v1.4.0-alpha.1

### Changed

- Use fork-choice store to validate sync message faster
- Proposer RPc unblind block workflow
- Restore flag disable-peer-scorer
- Validator import logs improvement
- Optimize zero hash comparisons in forkchoice
- Check peer threshold is met before giving up on context deadline
- Cleanup of proposer payload ID cache
- Clean up set execution data for proposer RPC
- Update Libp2p to v0.27.5
- Always Favour Yamux for Multiplexing
- Ignore Phase0 Blocks For Monitor
- Move hash tree root to after block broadcast
- Use next slot cache for sync committee
- Log validation time for blocks
- Change update duties to handle all validators exited check
- Ignore late message log

### Removed

- SubmitblindBlock context timeout
- Defer state feed In propose block

### Fixed

- Sandwich attack on honest reorgs
- Missing config yamls for specific domains
- Release lock before panic for feed
- Return 500 in `/eth/v1/node/peers` interface
- Checkpoint sync uses correct slot

### Security

No security updates in this release.

## [v4.0.5](https://github.com/prysmaticlabs/prysm/compare/v4.0.4...v4.0.5) - 2023-05-22

Welcome to v4.0.5 release of Prysm! This release contains many important improvements and bug fixes since v4.0.4,
including significant improvements to attestation aggregation. See @potuz's
notes [here](https://hackmd.io/TtyFurRJRKuklG3n8lMO9Q). This release is **strongly** recommended for all users.

Note: The released docker images are using the portable version of the blst cryptography library. The Prysm team will
release docker images with the non-portable blst library as the default image. In the meantime, you can compile docker
images with blst non-portable locally with the `--define=blst_modern=true` bazel flag, use the "-modern-" assets
attached to releases, or set environment variable USE_PRYSM_MODERN=true when using prysm.sh.

### Added

- Added epoch and root to "not a checkpt in forkchoice" log message
- Added cappella support for eth1voting tool
- Persist validator proposer settings in the validator db.
- Add flag to disable p2p resource management. This flag is for debugging purposes and should not be used in production
  for extended periods of time. Use this flag if you are experiencing significant peering issues.
  --disable-resource-manager

### Changed

- Improved slot ticker for attestation aggregation
- Parallel block production enabled by default. Opt out with --disable-build-block-parallel if issues are suspected with
  this feature.
- Improve attestation aggregation by not using max cover on unaggregated attestations and not checking subgroup of
  previously validated signatures.
- Improve sync message processing by using forkchoice

### Fixed

- Fixed --slasher flag.
- Fixed state migration for capella / bellatrix
- Fix deadlock when using --monitor-indices

### Security

No security updates in this release.

## [v4.0.4](https://github.com/prysmaticlabs/prysm/compare/v4.0.3...v4.0.4) - 2023-05-15

Welcome to v4.0.4 release of Prysm! This is the first full release following the recent mainnet issues and it is very
important that all stakers update to this release as soon as possible.

Aside from the critical fixes for mainnet, this release contains a number of new features and other fixes since v4.0.3.

### Added

- Feature to build consensus and execution blocks in parallel. This feature has shown a noticeable reduction (~200ms) in
  block proposal times. Enable with --build-block-parallel
- An in memory cache for validator registration can be enabled with --enable-registration-cache. See PR description
  before enabling.
- Added new linters
- Improved tracing data for builder pipeline
- Improved withdrawal phrasing in validator withdrawal tooling
- Improved blinded block error message
- Added test for future slot tolerance
- Pre-populate bls pubkey cache
- Builder API support in E2E tests

### Changed

- Updated spectests to v1.3
- Cleanup duplicated code
- Updated method signature for UnrealizedJustifiedPayloadBlockHash()
- Updated k8s.io/client-go to 0.20.0
- Removed unused method argument
- Refactored / moved some errors to different package
- Update next slot cache at an earlier point in block processing
- Use next slot cache for payload attribute
- Cleanup keymanager mock
- Update to go 1.20
- Modify InsertFinalizedDeposits signature to return an error
- Improved statefeed initialization
- Use v1alpha1 server in block production
- Updated go generated files
- Typo corrections

### Fixed

- Fixed e2e tx fuzzer nilerr lint issue
- Fixed status for pending validators with multiple deposits
- Use gwei in builder value evaluation
- Return correct error when failing to unmarshal genesis state
- Avoid double state copy in latestAncestor call
- Fix mock v1alpha1 server
- Fix committee race test
- Fix flaky validator tests
- Log correctly when the forkchoice head changed
- Filter inactive keys from mev-boost / builder API validator registration
- Save attestation to cache when calling SubmitAttestation in beacon API
- Avoid panic on nil broadcast object
- Fix initialization race
- Properly close subnet iterator
- ⚠️ Ignore untimely attestations
- Fix inverted metric
- ⚠️ Save to checkpoint cache if next state cache hits

### Security

This release contains some important fixes that improve the resiliency of Ethereum Consensus Layer.
See https://github.com/prysmaticlabs/prysm/pull/12387 and https://github.com/prysmaticlabs/prysm/pull/12398.

## [v4.0.3](https://github.com/prysmaticlabs/prysm/compare/v4.0.2...v4.0.3) - 2023-04-20

### Added

- Add REST API endpoint for beacon chain client's GetChainHead
- Add prepare-all-payloads flag
- support modifying genesis.json for capella
- Add support for engine_exchangeCapabilities
- prysmctl: Add support for writing signed validator exits to disk

### Changed

- Enable misspell linter & fix findings

### Fixed

- Fix Panic In Builder Service
- prysmctl using the same genesis func as e2e
- Check that Builder Is Configured
- Correctly use Gwei to compare builder bid value
- Fix Broken Dependency
- Deflake TestWaitForActivation_AccountsChanged
- Fix Attester Slashing Validation In Gossip
- Keymanager fixes for bad file writes
- windows: Fix build after PR 12293

### Security

No security updates in this release.

## [v4.0.2](https://github.com/prysmaticlabs/prysm/compare/v4.0.1...v4.0.2) - 2023-04-12

This release fixes a critical bug on Prysm interacting with mev-boost / relayer. You MUST upgrade to this release if you
run Prysm with mev boost and relayer, or you will be missing block proposals during the first days after the Shapella
fork while the block has bls-to-exec changes.
Post-mortem that describes this incident will be provided by the end of the week.

One of this release's main optimizations is revamping the next slot cache. It has been upgraded to be more performant
across edge case re-org scenarios. This can help with the bad head attestation vote.

Minor fixes in this release address a bug that affected certain large operators querying RPC endpoints. This bug caused
unexpected behavior and may have impacted the performance of affected operators. To resolve this issue, we have included
a patch that ensures proper functionality when querying RPC endpoints.

### Added

- CLI: New beacon node flag local-block-value-boost that allows the local block value to be multiplied by the boost
  value
- Smart caching for square root computation
- Beacon-API: Implemented Block rewards endpoint
- Beacon-API client: Implemented GetSyncStatus endpoint
- Beacon-API client: Implemented GetGenesis endpoint
- Beacon-API client: Implemented ListValidators endpoint

### Changed

- Block processing: Optimize next slot cache
- Execution-API: Used unrealized justified block hash for FCU call
- CLI: Improved voluntary exit confirmation prompt
- Unit test: Unskip API tests
- End to end test: Misc improvements
- Build: Build tag to exclude mainnet genesis from prysmctl
- Dependency: Update go-ethereum to v1.11.3
- Dependency: Update lighthouse to v4.0.1

### Fixed

- Builder: Unblind beacon block correctly with bls-to-exec changes
- Block construction: Default to local payload on error correctly
- Block construction: Default to local payload on nil value correctly
- Block processing: Fallback in update head on error
- Block processing: Add orphaned operations to the appropriate pool
- Prysm-API: Fix Deadlock in StreamChainHead
- Beacon-API: Get header error, nil summary returned from the DB
- Beacon-API: Broadcast correct slashing object

### Security

No security updates in this release.

## [v4.0.1](https://github.com/prysmaticlabs/prysm/compare/v4.0.0...v4.0.1)

This is a reissue of v4.0.0. See https://github.com/prysmaticlabs/prysm/issues/12201 for more information.

## [v4.0.0](https://github.com/prysmaticlabs/prysm/compare/v3.2.2...v4.0.0)

### Added

- Config: set mainnet capella epoch
- Validator: enable proposer to reorg late block
- Metric: bls-to-exec count in the operation pool
- Metric: pubsub metrics racer
- Metric: add late block metric
- Engine-API: Implement GetPayloadBodies
- Beacon-API: Implement GetPayloadAttribute SSE
- Prysm CLI: add experimental flags to dev mode
- Prysmctl utility: add eth1data to genesis state
- Spec test: EIP4881 spec compliance tests
- Spec test: forkchoice lock to fix flaskyness

### Changed

- Prysm: upgrade v3 to v4
- Prysm: apply goimports to generated files
- Validator: lower builder circuit breaker thresholds to 5 missed slots per epoch and updates off by 1
- Validator: reorg late block by default
- Forkchoice: cleanups
- Forkchoice: remove bouncing attack fix and strength equivocation discarding
- Forkchoice: call FCU at 4s mark if there's no new head
- Forkchoice: better locking on calls to retrieving ancestor root
- Forkchoice: stricker visibility for blockchain package access
- Block processing: optimizing validator balance retrieval by using epoch boundary cache
- Block processing: reduce FCU calls
- Block processing: increase attempted reorgs at the correct spot
- Block processing: remove duplicated bls to exec message pruning
- Block processing: skip hash tree root state when checking optimistic mode
- Prysm-API: mark GetChainHead deprecated
- Logging: add late block logs
- Logging: enhancements and clean ups
- Build: fix bazel remote cache upload
- Build: update cross compile toolchains
- Build: only build non-test targets in hack/update-go-pbs.sh
- Build: update rules_go to v0.38.1 and go_version to 1.19.7
- Build: replace bazel pkg_tar rule with canonical @rules_pkg pkg_tar
- Build: update bazel to 6.1.0
- Libp2p: updated to latest version
- Libp2p: make peer scorer permanent default
- Test: disable e2e slasher test
- CLI: derecate the following flags

### Deprecated

The following flags have been deprecated.

- disable-peer-scorer
- disable-vectorized-htr
- disable-gossip-batch-aggregation

### Removed

- Prsym remote signer
- CLI: Prater feature flag
- CLI: Deprecated flags
- Unit test: unused beacon chain altair mocks
- Validator REST API: unused endpoints

The following flags have been removed.

- http-web3provider
- enable-db-backup-webhook
- bolt-mmap-initial-size
- disable-discv5
- enable-reorg-late-blocks
- disable-attesting-history-db-cache
- enable-vectorized-htr
- enable-peer-scorer
- enable-forkchoice-doubly-linked-tree
- enable-back-pull
- enable-duty-count-down
- head-sync
- enable-gossip-batch-aggregation
- enable-larger-gossip-history
- fallback-web3provider
- disable-native-state
- enable-only-blinded-beacon-blocks
- ropsten
- interop-genesis-state
- experimental-enable-boundary-checks
- disable-back-pull
- disable-forkchoice-doubly-linked-tree

### Fixed

- Validator: startup deadline
- Prysmctl: withdrawals fork checking logic
- End-to-end test: fix flakes
- End-to-end test: fix altair transition
- Unit test: fix error message in

### Security

This release is required to participate in the Capella upgrade.

## [v3.2.2](https://github.com/prysmaticlabs/prysm/compare/v3.2.2...v3.2.1) - 2023-05-10

Gm! ☀️ We are excited to announce our release for upgrading Goerli testnet to Shanghai / Capella! 🚀

This release is MANDATORY for Goerli testnet. You must upgrade your Prysm beacon node and validator client to this
release before Shapella hard fork time epoch=162304 or UTC=14/03/2023, 10:25:36 pm.

This release is a low-priority for the mainnet.
This release is the same commit as v3.2.2-rc.3. If you are already running v3.2.2-rc.3, then you do not need to update
your client.

### Added

- Capella fork epoch
- Validator client REST implementation GetFeeRecipientByPubKey
- New end-to-end test for post-attester duties

### Changed

- Storing blind beacon block by default for new Prysm Database
- Raise the max grpc message size to a very large value by default
- Update rules docker to v0.25.0
- Update distroless base images
- Update protoc-gen-go-cast to suppress tool output
- Update deps for Capella
- Remove gRPC fallback client from validator REST API
- Prysmctl now verifies capella fork for bls to exec message change
- Core block processing cleanup
- Better locking design around forkchoice store
- Core process sync aggregate function returns reward amount
- Use Epoch boundary cache to retrieve balances
- Misc end-to-end test improvements and fixes
- Add slot number to proposal error log

### Deprecated

- Deprecate flag --interop-genesis-state

### Removed

- Remove Ropsten testnet config and feature flag

### Security

This release is required for Goerli to upgrade to Capella.

## [v3.2.1](https://github.com/prysmaticlabs/prysm/compare/v3.2.0...v3.2.1) - 2023-02-13

We are excited to announce the release of Prysm v3.2.1 🎉

This is the first release to support Capella / Shanghai. The Sepolia testnet Capella upgrade time is currently set to
2/28/2023, 4:04:48 AM UTC. The Goerli testnet and Mainnet upgrade times are still yet to be determined. In Summary:

- This is a mandatory upgrade for Sepolia nodes and validators
- This is a recommended upgrade for Goerli and Mainnet nodes and validators

There are some known issues with this release.

- mev-boost, relayer, and builder support for Capella upgrade are built in but still need to be tested. Given the lack
  of testing infrastructure, none of the clients could test this for withdrawals testnet. There may be hiccups when
  using mev-boost on the Capella upgraded testnets.

### Added

- Capella Withdrawal support
- Add Capella fork epoch for Sepolia
- Various Validator client REST implementations (Part of EPF)
- Various Beacon API additions
- Cache Fork Digest Computation to save compute
- Beacon node can bootstrap from non-genesis state (i.e bellatrix state)
- Refactor bytesutil, add support for go1.20 slice to array conversions
- Add Span information for attestation record save request
- Metric addition
- Identify invalid signature within batch verification
- Support for getting consensus values from beacon config
- EIP-4881: Spec implementation
- Test helper to generate valid bls-to-exec message
- Spec tests v1.3.0 rc.2

### Changed

- Prysm CLI utility support for exit
- Beacon API improvement
- Prysm API get block RPC
- Prysm API cleanups
- Block processing cleanup,
- Forkchoice logging improvements
- Syncing logging improvement
- Validator client set event improvement for readability and error handling
- Engine API implementation cleanups
- End to end test improvements
- Prysm CLI withdrawal ux improvement
- Better log for the block that never became head

### Removed

- Remove cache lookup and lock request for database boltdb transaction

### Fixed

- Beacon API
- Use the correct attribute if there's a payload ID cache miss
- Call FCU with an attribute on non-head block
- Sparse merkle trie bug fix
- Waiting For Bandwidth Issue While Syncing
- State Fetcher to retrieve correct epoch
- Exit properly with terminal block hash
- PrepareBeaconProposer API duplicating validator indexes when not persisted in DB
- Multiclient end-to-end
- Deep source warnings

### Security

There are no security updates in this release.

## [v3.2.0](https://github.com/prysmaticlabs/prysm/compare/v3.1.2...v3.2.0) - 2022-12-16

This release contains a number of great features and improvements as well as progress towards the upcoming Capella
upgrade. This release also includes some API changes which are reflected in the minor version bump. If you are using
mev-boost, you will need to update your prysm client to v3.2.0 before updating your mev-boost instance in the future.
See [flashbots/mev-boost#404](https://github.com/flashbots/mev-boost/issues/404) for more details.

### Added

- Support for non-english mnemonic phrases in wallet creation.
- Exit validator without confirmation prompt using --force-exit flag
- Progress on Capella and eip-4844 upgrades
- Added randao json endpoint. /eth/v1/beacon/states/{state_id}/randao
- Added liveness endpoint /eth/v1/validator/liveness/{epoch}
- Progress on adding json-api support for prysm validator
- Prysmctl can now generate genesis.ssz for forks after phase0.

### Changed

- --chain-config-file now throws an error if used concurrently with --network flag.
- Added more histogram metrics for block arrival latency times block_arrival_latency_milliseconds
- Priority queue RetrieveByKey now uses read lock instead of write lock
- Use custom types for certain ethclient requests. Fixes an issue when using prysm on gnosis chain.
- Updated forkchoice endpoint /eth/v1/debug/forkchoice (was /eth/v1/debug/beacon/forkchoice)
- Include empty fields in builder json client.
- Computing committee assignments for slots older than the oldest historical root in the beacon state is now forbidden

### Removed

- Deprecated protoarray tests have been removed

### Fixed

- Unlock pending block queue if there is any error on inserting a block
- Prysmctl generate-genesis yaml file now uses the correct format
- ENR serialization now correctly serializes some inputs that did not work previously
- Use finalized block hash if a payload ID cache miss occurs
- prysm.sh now works correctly with Mac M1 chips (it downloads darwin-arm64 binaries)
- Use the correct block root for block events api
- Users running a VPN should be able to make p2p dials.
- Several minor typos and code cleanups

### Security

- Go is updated to 1.19.4.

## [v3.1.2](https://github.com/prysmaticlabs/prysm/compare/v3.1.1...v3.1.2) - 2022-10-27

### Added

- Timestamp field to forkchoice node json responses
- Further tests to non-trivial functions of the builder service
- Support for VotedFraction in forkchoice
- Metrics for reorg distance and depths
- Support for optimistic sync spectests
- CLI flag for customizing engine endpoint timeout --engine-endpoint-timeout-seconds
- Support for lodestar identification in p2p monitoring
- --enable-full-ssz-data-logging to display debug ssz data on gossip messages that fail validation
- Progress on capella and withdrawals support
- Validator exit can be performed from prysmctl
- Blinded block support through the json API

### Changed

- Refactoring / cleanup of keymanager
- Refactoring / improvements in initial sync
- Forkchoice hardening
- Improved log warnings when fee recipient is not set
- Changed ready for merge log frequency to 1 minute
- Move log Unable to cache headers for execution client votes to debug
- Rename field in invalid pruned blocks log
- Validate checkpoint slot
- Return an error if marshaling invalid Uint256
- Fallback to uncached getPayload if timeout
- Update bazel to 5.3.0
- godocs cleanup and other cleanups
- Forkchoice track highest received root
- Metrics updated block arrival time histograms
- Log error and continue when proposer boost roots are missing
- Do not return on error during on_tick
- Do not return on error after update head
- Update default RPC HTTP timeout to 30s
- Improved fee recipient UX.
- Produce block skips mev-boost
- Builder getPayload timeout set to 3s
- Make stategen aware of forkchoice
- Increase verbosity of warning to error when new head cannot be determined when receiving an attestation
- Provide justified balances to forkchoice
- Update head continues without attestations
- Migrate historical states in another goroutine to avoid blocking block execution
- Made API middleware structs public
- Updated web UI to v2.0.2
- Default value for --block-batch-limit-burst-factor changed from 10 to 2.
- Vendored leaky bucket implementation with minor modifications

### Deprecated

- --disable-native-state flag and associated feature

### Removed

- Unused WithTimeout for builder client
- Optimistic sync candidate check
- Cleans up proto states
- Protoarray implementation of forkchoice

### Fixed

- Block fields to return a fixed sized array rather than slice
- Lost cancel in validator runner
- Release held lock on error
- Properly submit blinded blocks
- Unwanted wrapper of gRPC status errors
- Sync tests fixed and updated spectests to 1.2.0
- Prevent timeTillDuty from reporting a negative value
- Don't mark /healthz as unhealthy when mev-boost relayer is down
- Proposer index cache and slot is used for GetProposerDuties
- Properly retrieve values for validator monitoring flag from cli
- Fee recipient fixes and persistence
- Handle panic when rpc client is not yet initialized
- Improved comments and error messages
- SSL support for multiple gRPC endpoints
- Addressed some tool feedback and code complaints
- Handle unaggregated attestations in the event feed
- Prune / expire payload ID cache entries when using beacon json API
- Payload ID cache may have missed on skip slots due to incorrect key computation

### Security

- Libp2p updated to v0.22.0

## [v3.1.1](https://github.com/prysmaticlabs/prysm/compare/v3.1.0...v3.1.1) - 2022-09-09

This is another highly recommended release. It contains a forkchoice pruning fix and a gossipsub optimization. It is
recommended to upgrade to this release before the Merge next week, which is currently tracking for Wed Sept
14 (https://bordel.wtf/). Happy staking! See you on the other side!

### Fixed

- Fix memory leaks in fork choice store which leads to node becoming slower
- Improve connectivity and solves issues connecting with peers

### Security

No security updates in this release.

## [v3.1.0](https://github.com/prysmaticlabs/prysm/compare/v3.1.0...v3.0.0) - 2022-09-05

Updating to this release is highly recommended as it contains several important fixes and features for the merge. You
must be using Prysm v3 or later before Bellatrix activates on September 6th.

**Important docs links**

- [How to prepare for the merge](https://docs.prylabs.network/docs/prepare-for-merge)
- [How to check merge readiness status](https://docs.prylabs.network/docs/monitoring/checking-status)

### Added

- Add time until next duty in epoch logs for validator
- Builder API: Added support for deleting gas limit endpoint
- Added debug endpoint GetForkChoice for doubly-linked-tree
- Added support for engine API headers. --execution-headers=key=value
- New merge specific metrics. See

### Changed

- Deposit cache now returns shallow copy of deposits
- Updated go-ethereum dependency to v1.10.23
- Updated LLVM compiler version to 13.0.1
- Builder API: filter 0 bid and empty tx root responses
- Allow attestations/blocks to be received by beacon node when the nodes only optimistically synced
- Add depth and distance to CommonAncestorRoot reorg object
- Allocate slice array to expected length in several methods
- Updated lighthouse to version v3 in E2E runner
- Improved handling of execution client errors
- Updated web3signer version in E2E runner
- Improved error messages for db unmarshalling failures in ancestor state lookup
- Only updated finalized checkpoints in database if its more recent than previous checkpoint

### Removed

- Dead / unused code delete

### Fixed

- Fixed improper wrapping of certain errors
- Only log fee recipient message if changed
- Simplify ListAttestations RPC method fixes
- Fix several RPC methods to be aware of the appropriate fork
- Fixed encoding issue with builder API register validator method. fixes
- Improved blinded block handling in API. fixes
- Fixed IPC path for windows users
- Fix proposal of blinded blocks
- Prysm no longer crashes on start up if builder endpoint is not available

### Security

There are no security updates in this release.

## [v3.0.0](https://github.com/prysmaticlabs/prysm/compare/v3.0.0...v2.1.4) 2022-08-22

### Added

- Passing spectests v1.2.0-rc.3
- prysmctl: Generate genesis state via prysmctl testnet generate-genesis [command options] [arguments...]
- Keymanager: Add support for setting the gas limit via API.
- Merge: Mainnet merge epoch and TTD defined!
- Validator: Added expected wait time for pending validator activation in log message.
- Go: Prysm now uses proper versioning suffix v3 for this release. GoDocs and downstream users can now import prysm as
  expected for go projects.
- Builder API: Register validator via HTTP REST Beacon API endpoint /eth/v1/validator/register_validator
- Cross compilation support for Mac ARM64 chips (Mac M1, M2)

### Changed

- **Require an execution client** `--execution-endpoint=...`. The default value has changed to `localhost:8551` and you
  must use the jwt flag `--jwt-secret=...`. Review [the docs](https://docs.prylabs.network/docs/prepare-for-merge) for
  more information
- `--http-web3provider` has been renamed to `--execution-endpoint`. Please update your configuration
  as `--http-web3provider` will be removed in a future release.
- Insert attestations into forkchoice sooner
- Builder API: `gas_limit` changed from int to string to support JSON / YAML configs. `--suggested-gas-limit` changed
  from int to string.
- Fork choice: Improved handling of double locks / deadlocks
- Lower libp2p log level
- Improved re-org logs with additional metadata
- Improved error messages found by semgrep
- Prysm Web UI updated to release v2.0.1
- Protobuf message renaming (non-breaking changes)
- Enabled feature to use gohashtree by default. Disable with `--disable-vectorized-htr`
- Enabled fork choice doubly linked tree feature by default. Disable with `--disable-forkchoice-doubly-linked-tree`
- Remote signer: Renamed some field names to better represent block types (non-breaking changes for gRPC users, possibly
  breaking change for JSON API users)
- Builder API: require header and payload root match.
- Improved responses for json-rpc requests batching when using blinded beacon blocks.
- Builder API: Improved error messages
- Builder API: Issue warning when validator expects builder ready beacon node, but beacon node is not configured with a
  relay.
- Execution API: Improved payload ID to handle reorg scenarios

### Deprecated

- Several features have been promoted to stable or removed. The following flags are now deprecated and will be removed
  in a future
  release. `--enable-db-backup-webhook`, `--bolt-mmap-initial-size`, `--disable-discv5`, `--disable-attesting-history-db-cache`, `--enable-vectorized-htr`, `--enable-peer-scorer`, `--enable-forkchoice-doubly-linked-tree`, `--enable-duty-count-down`, `--head-sync`, `--enable-gossip-batch-aggregateion`, `--enable-larger-gossip-history`, `--fallback-web3provider`, `--use-check-point-cache`.
- Several beacon API endpoints marked as deprecated

### Removed

- Logging: Removed phase0 fields from validator performance log messages
- Deprecated slasher protos have been removed
- Deprecated beacon API endpoints
  removed: `GetBeaconState`, `ProduceBlock`, `ListForkChoiceHeads`, `ListBlocks`, `SubmitValidatorRegistration`, `GetBlock`, `ProposeBlock`
- API: Forkchoice method `GetForkChoice` has been removed.
- All previously deprecated feature flags have been
  removed. `--enable-active-balance-cache`, `--correctly-prune-canonical-atts`, `--correctly-insert-orphaned-atts`, `--enable-next-slot-state-cache`, `--enable-batch-gossip-verification`, `--enable-get-block-optimizations`, `--enable-balance-trie-computation`, `--disable-next-slot-state-cache`, `--attestation-aggregation-strategy`, `--attestation-aggregation-force-opt-maxcover`, `--pyrmont`, `--disable-get-block-optimizations`, `--disable-proposer-atts-selection-using-max-cover`, `--disable-optimized-balance-update`, `--disable-active-balance-cache`, `--disable-balance-trie-computation`, `--disable-batch-gossip-verification`, `--disable-correctly-prune-canonical-atts`, `--disable-correctly-insert-orphaned-atts`, `--enable-native-state`, `--enable-peer-scorer`, `--enable-gossip-batch-aggregation`, `--experimental-disable-boundary-checks`
- Validator Web API: Removed unused ImportAccounts and DeleteAccounts rpc options

### Fixed

- Keymanager API: Status enum values are now returned as lowercase strings.
- Misc builder API fixes
- API: Fix GetBlock to return canonical block
- Cache: Fix cache overwrite policy for bellatrix proposer payload ID cache.
- Fixed string slice flags with file based configuration

### Security

- Upgrade your Prysm beacon node and validator before the merge!

## [v2.1.4](https://github.com/prysmaticlabs/prysm/compare/v2.1.4...v2.1.3) - 2022-08-10

As we prepare our `v3` mainnet release for [The Merge](https://ethereum.org/en/upgrades/merge/), `v2.1.4` marks the end
of the `v2` era. Node operators and validators are **highly encouraged** to upgrade to release `v2.1.4` - many bug fixes
and improvements have been included in preparation for The Merge. `v3` will contain breaking changes, and will be
released within the next few weeks. Using `v2.1.4` in the meantime will give you access to a more streamlined user
experience. See our [v2.1.4 doc](https://docs.prylabs.network/docs/vnext/214-rc) to learn how to use v2.1.4 to run a
Merge-ready configuration on the Goerli-Prater network pair.

### Added

- Sepolia testnet configs `--sepolia`
- Goerli as an alias to Prater and testnet configs `--prater` or `--goerli`
- Fee recipient API for key manager
- YML config flag support for web3 signer
- Validator registration API for web3 signer
- JSON tcontent type with optional metadata
- Flashbots MEV boost support
- Store blind block (i.e block with payload header) instead of full block (i.e. block with payload) for storage
  efficiency (currently only available when the `enable-only-blinded-beacon-blocks` feature flag is enabled)
- Pcli utility support to print blinded block
- New Web v2.0 release into Prysm

### Changed

- Native state improvement is enabled by default
- Use native blocks instead of protobuf blocks
- Peer scorer is enabled by default
- Enable fastssz to use vectorized HTR hash algorithm improvement
- Forkchoice store refactor and cleanups
- Update libp2p library dependency
- RPC proposer duty is now allowed next epoch query
- Do not print traces with `log.withError(err)`
- Testnets are running with pre-defined feature flags

### Removed

- Deprecate Step Parameter from our Block By Range Requests

### Fixed

- Ignore nil forkchoice node when saving orphaned atts
- Sync: better handling of missing state summary in DB
- Validator: creates invalid terminal block using the same timestamp as payload
- P2P: uses incorrect goodbye codes
- P2p: defaults Incorrectly to using Mplex, which results in losing Teku peers
- Disable returning future state for API
- Eth1 connection API panic

### Security

There are no security updates in this release.

## [v2.1.3](https://github.com/prysmaticlabs/prysm/compare/v2.1.2...v2.1.3) - 2022-07-06

### Added

- Many fuzz test additions
- Support bellatrix blocks with web3signer
- Support for the Sepolia testnet with `--terminal-total-difficulty-override 17000000000000000`. The override flag is
  required in this release.
- Support for the Ropsten testnet. No override flag required
- JSON API allows SSZ-serialized blocks in `publishBlock`
- JSON API allows SSZ-serialized blocks in `publishBlindedBlock`
- JSON API allows SSZ-serialized requests in `produceBlockV2` and `produceBlindedBlock`
- Progress towards Builder API and MEV boost support (not ready for testing in this release)
- Support for `DOMAIN_APPLICATION_MARK` configuration
- Ignore subset aggregates if a better aggregate has been seen already
- Reinsertion of reorg'd attestations
- Command `beacon-chain generate-auth-secret` to assist with generating a hex encoded secret for engine API
- Return optimistic status to `ChainHead` related grpc service
- TTD log and prometheus metric
- Panda ascii art banner for the merge!

### Changed

- Improvements to forkchoice
- Invalid checksummed (or no checksum) addresses used for fee recipient will log a warning. fixes,
- Use cache backed `getBlock` method in several places of blockchain package
- Reduced log frequency of "beacon node doesn't have a parent in db with root" error
- Improved nil checks for state management
- Enhanced debug logs for p2p block validation
- Many helpful refactoring and cosmetic changes
- Move WARN level message about weak subjectivity sync and improve message content
- Handle connection closing for web3/eth1 nil connection
- Testing improvements
- E2E test improvements
- Increase file descriptor limit up to the maximum by default
- Improved classification of "bad blocks"
- Updated engine API error code handling
- Improved "Synced new block" message to include minimal information based on the log verbosity.
- Add nil checks for nil finalized checkpoints
- Change weak subjectivity sync to use the most recent finalized state rather than the oldest state within the current
  period.
- Ensure a finalized root can't be all zeros
- Improved db lookup of HighestSlotBlocksBelow to start from the end of the index rather than the beginning.
- Improved packing of state balances for hashtreeroot
- Improved field trie recomputation

### Removed

- Removed handling of `INVALID_TERMINAL_BLOCK` response from engine API

### Fixed

- `/eth/v1/beacon/blinded_blocks` JSON API endpoint
- SSZ handling of JSON API payloads
- Config registry fixes
- Withdrawal epoch overflows
- Race condition with blockchain service Head()
- Race condition with validator's highest valid slot accessor
- Do not update cache with the result of a cancelled request
- `validator_index` should be a string integer rather than a number integer per spec.
- Use timestamp heuristic to determine deposits to process rather than simple calculation of follow distance
- Return `IsOptimistic` in `ValidateSync` responses

### Security

There are no security updates in this release.

## [v2.1.2](https://github.com/prysmaticlabs/prysm/compare/v2.1.1...v2.1.2) - 2022-05-16

### Added

- Update forkchoice head before produce block
- Support for blst modern builds on linux amd64
- [Beacon API support](ethereum/beacon-APIs#194) for blinded block
- Proposer index and graffiti fields in Received block debug log for verbosity
- Forkchoice removes equivocating votes for weight accounting

### Changed

- Updated to Go [1.18](https://github.com/golang/go/releases/tag/go1.18)
- Updated go-libp2p to [v0.18.0](https://github.com/libp2p/go-libp2p/releases/tag/v0.18.0)
- Updated beacon API's Postman collection to 2.2.0
- Moved eth2-types into Prysm for cleaner consolidation of consensus types

### Removed

- Prymont testnet support
- Flag `disable-proposer-atts-selection-using-max-cover` which disables defaulting max cover strategy for proposer
  selecting attestations
- Flag `disable-get-block-optimizations` which disables optimization with beacon block construction
- Flag `disable-optimized-balance-update"` which disables optimized effective balance update
- Flag `disable-active-balance-cache` which disables active balance cache
- Flag `disable-balance-trie-computation` which disables balance trie optimization for hash tree root
- Flag `disable-batch-gossip-verification` which disables batch gossip verification
- Flag `disable-correctly-insert-orphaned-atts` which disables the fix for orphaned attestations insertion

### Fixed

- `end block roots don't match` bug which caused beacon node down time
- Doppelganger off by 1 bug which introduced some false-positive
- Fee recipient warning log is only disabled after Bellatrix fork epoch

### Security

There are no security updates in this release.

## [v2.1.1](https://github.com/prysmaticlabs/prysm/compare/v2.1.0...v2.1.1) - 2022-05-03

This patch release includes 3 cherry picked fixes for regressions found in v2.1.0.

View the full changelist from v2.1.0: https://github.com/prysmaticlabs/prysm/compare/v2.1.0...v2.1.1

If upgrading from v2.0.6, please review
the [full changelist](https://github.com/prysmaticlabs/prysm/compare/v2.0.6...v2.1.1) of both v2.1.0 and v2.1.1.

This release is required for users on v2.1.0 and recommended for anyone on v2.0.6.

The following known issues exist in v2.1.0 and also exist in this release.

- Erroneous warning message in validator client when bellatrix fee recipient is unset. This is a cosmetic message and
  does not affect run time behavior in Phase0/Altair.
- In Bellatrix/Kiln: Fee recipient flags may not work as expected. See for a fix and more details.

### Fixed

- Doppelganger false positives may have caused a failure to start in the validator client.
- Connections to execution layer clients were not properly cleaned up and lead to resource leaks when using ipc.
- Initial sync (or resync when beacon node falls out of sync) could lead to a panic.

### Security

There are no security updates in this release.

## [v2.1.0](https://github.com/prysmaticlabs/prysm/compare/v2.0.6...v2.1.0) - 2022-04-26

There are two known issues with this release:

- Erroneous warning message in validator client when bellatrix fee recipient is unset. This is a cosmetic message and
  does not affect run time behavior in Phase0/Altair.
- In Bellatrix/Kiln: Fee recipient flags may not work as expected. See for a fix and more details.

### Added

- Web3Signer support. See the [documentation](https://prysm.offchainlabs.com/docs/manage-wallet/web3signer/) for more
  details.
- Bellatrix support. See [kiln testnet instructions](https://hackmd.io/OqIoTiQvS9KOIataIFksBQ?view)
- Weak subjectivity sync / checkpoint sync. This is an experimental feature and may have unintended side effects for
  certain operators serving historical data. See
  the [documentation](https://docs.prylabs.network/docs/prysm-usage/checkpoint-sync) for more details.
- A faster build of blst for beacon chain on linux amd64. Use the environment variable `USE_PRYSM_MODERN=true` with
  prysm.sh, use the "modern" binary, or bazel build with `--define=blst_modern=true`.
- Vectorized sha256. This may have performance improvements with use of the new flag `--enable-vectorized-htr`.
- A new forkchoice structure that uses a doubly linked tree implementation. Try this feature with the
  flag `--enable-forkchoice-doubly-linked-tree`
- Fork choice proposer boost is implemented and enabled by default. See PR description for more details.

### Changed

- **Flag Default Change** The default value for `--http-web3provider` is now `localhost:8545`. Previously was empty
  string.
- Updated spectest compliance to v1.1.10.
- Updated to bazel 5.0.0
- Gossip peer scorer is now part of the `--dev` flag.

### Removed

- Removed released feature for next slot cache. `--disable-next-slot-state-cache` flag has been deprecated and removed.

### Fixed

Too many bug fixes and improvements to mention all of them. See
the [full changelist](https://github.com/prysmaticlabs/prysm/compare/v2.0.6...v2.1.0)

### Security

There are no security updates in this release.

## [v2.0.6](https://github.com/prysmaticlabs/prysm/compare/v2.0.5...v2.0.6) 2022-01-31

### Added

- Bellatrix/Merge progress
- Light client support merkle proof retrieval for beacon state finalized root and sync committees
- Web3Signer support (work in progress)
- Implement state management with native go structs (work in progress)
- Added static analysis for mutex lock management
- Add endpoint to query eth1 connections
- Batch gossipsub verification enabled
- Get block optimizations enabled
- Batch decompression for signatures
- Balance trie feature enabled

### Changed

- Use build time constants for field lengths.
- Monitoring service logging improvements / cleanup
- Renamed state v3 import alias
- Spec tests passing at tag 1.1.8
- Bazel version updated to 4.2.2
- Renamed github.com/eth2-clients -> github.com/eth-clients
- p2p reduce memory allocation in gossip digest calculation
- Allow comma separated formatting for event topics in API requests
- Update builder image from buster to bullseye
- Renaming "merge" to "bellatrix"
- Refactoring / code dedupication / general clean up
- Update libp2p
- Reduce state copy in state upgrades
- Deduplicate sync committee messages from pool before retrieval

### Removed

- tools/deployContract: removed k8s specific logic

### Fixed

- Sync committee API endpoint can now be queried for future epochs
- Initialize merkle layers and recompute dirty fields in beacon state proofs
- Fixed data race in API calls

### Security

- Clean variable filepaths in validator wallet back up commands, e2e tests, and other tooling (gosec G304)

## [v2.0.5](https://github.com/prysmaticlabs/prysm/compare/v2.0.4...v2.0.5) - 2021-12-13

### Added

- Implement import keystores standard API
- Added more fields to "Processed attestation aggregation" log
- Incremental changes to support The Merge hardfork
- Implement validator monitoring service in beacon chain node via flag `--monitor-indices`.
- Added validator log to display "aggregated since launch" every 5 epochs.
- Add HTTP client wrapper for interfacing with remote signer See
- Update web UI to version v1.0.2.

### Changed

- Refactor beacon state to allow for a single cached hasher
- Default config name to "devnet" when not provided in the config yaml.
- Alter erroneously capitalized error messages
- Bump spec tests to version v1.1.6
- Improvements to Doppelganger check
- Improvements to "grpc client connected" log.
- Update libp2p to v0.15.1
- Resolve several checks from deepsource
- Update go-ethereum to v1.10.13
- Update some flags from signed integer flags to unsigned flags.
- Filter errored keys from slashing protection history in standard API.
- Ensure slashing protection exports and key manager api work according to spec
- Improve memory performance by properly allocating slice size
- Typos fix
- Remove unused imports
- Use cashed finalized state when pruning deposits
- Significant slasher improvements
- Various code cleanups
- Standard API improvements for keymanager API
- Use safe sub64 for safer math
- Fix CORS in middleware API
- Add more fields to remote signer request object
- Refactoring to support checkpoint or genesis origin.

### Deprecated

Please be advised that Prysm's package path naming will change in the next release. If you are a downstream user of
Prysm (i.e. import prysm libraries into your project) then you may be impacted. Please see
issue https://github.com/prysmaticlabs/prysm/issues/10006.

### Fixed

- Allow API requests for next sync committee.
- Check sync status before performing a voluntary exit.
- Fixed issue where historical requests for validator balances would time out by removing the 30s timeout limitation.
- Add missing ssz spec tests

### Security

- Add justifications to gosec security finding suppression.

## [v2.0.4](https://github.com/prysmaticlabs/prysm/compare/v2.0.3...v2.0.4) - 2021-11-29

### Added

- Several changes for The Merge
- More monitoring functionality for blocks and sync committees

### Changed

- Improvements to block proposal computation when packing deposits.
- Renaming SignatureSet -> SignatureBatch

### Deprecated

### Fixed

- Revert PR [9830](https://github.com/prysmaticlabs/prysm/pull/9830) to remove performance regression. See:
  issue [9935](https://github.com/prysmaticlabs/prysm/issues/9935)

### Security

No security updates in this release.

## [v2.0.3](https://github.com/prysmaticlabs/prysm/compare/v2.0.2...v2.0.3) - 2021-11-22

This release also includes a major update to the web UI. Please review the v1 web UI
notes [here](https://github.com/prysmaticlabs/prysm-web-ui/releases/tag/v1.0.0)

### Added

- Web v1 released
- Updated Beacon API to v2.1.0
- Add validation of keystores via validator client RPC endpoint to support new web UI
- GitHub actions: errcheck and gosimple lint
- Event API support for `contribution_and_proof` and `voluntar_exit` events.
- Validator key management standard API schema and some implementation
- Add helpers for The Merge fork epoch calculation
- Add cli overrides for certain constants for The Merge
- Add beacon block and state structs for The Merge
- Validator monitoring improvements
- Cache deposits to improve deposit selection/processing
- Emit warning upon empty validator slashing protection export
- Add balance field trie cache and optimized hash trie root operations. `--enable-balance-trie-computation`

### Changed

- Updated to spectests v1.1.5
- Refactor web authentication
- Added uint64 overflow protection
- Sync committee pool returns empty slice instead of nil on cache miss
- Improved description of datadir flag
- Simplified web password requirements
- Web JWT tokens no longer expire.
- Updated keymanager protos
- Watch and update jwt secret when auth token file updated on disk.
- Update web based slashing protection export from POST to GET
- Reuse helpers to validate fully populated objects.
- Rename interop-cold-start to deterministic-genesis
- Validate password on RPC create wallet request
- Refactor for weak subjectivity sync implementation
- Update naming for Atlair previous epoch attester
- Remove duplicate MerkleizeTrieLeaves method.
- Add explicit error for validator flag checks on out of bound positions
- Simplify method to check if the beacon chain client should update the justified epoch value.
- Rename web UI performance endpoint to "summary"
- Refactor powchain service to be more functional
- Use math.MaxUint64
- Share / reused finalized state on prysm start up services
- Refactor slashing protection history code packages
- Improve RNG commentary
- Use next slot cache in more areas of the application
- Improve context aware p2p peer scoring loops
- Various code clean up
- Prevent redundant processing of blocks from pending queue
- Enable Altair tests on e2e against prior release client
- Use lazy state balance cache

### Deprecated

- Web UI login has been replaced.
- Web UI bar graph removed.

### Removed

- Prysmatic Labs' [go-ethereum fork](https://github.com/prysmaticlabs/bazel-go-ethereum) removed from build tooling.
  Upstream go-ethereum is now used with familiar go.mod tooling.
- Removed duplicate aggergation validation p2p pipelines.
- Metrics calculation removed extra condition
- Removed superfluous errors from peer scoring parameters registration

### Fixed

- Allow submitting sync committee subscriptions for next period
- Ignore validators without committee assignment when fetching attester duties
- Return "version" field for ssz blocks in beacon API
- Fixed bazel build transitions for dbg builds. Allows IDEs to hook into debugger again.
- Fixed case where GetDuties RPC endpoint might return a false positive for sync committee selection for validators that
  have no deposited yet
- Fixed validator exits in v1 method, broadcast correct object
- Fix Altair individual votes endpoint
- Validator performance calculations fixed
- Return correct response from key management api service
- Check empty genesis validators root on slashing protection data export
- Fix stategen with genesis state.
- Fixed multiple typos
- Fix genesis state registration in interop mode
- Fix network flags in slashing protection export

### Security

- Added another encryption key to security.txt.

## [v2.0.2](https://github.com/prysmaticlabs/prysm/compare/v2.0.1...v2.0.2) - 2021-10-18

### Added

- Optimizations to block proposals. Enabled with `--enable-get-block-optimizations`.
  See [issue 8943](https://github.com/prysmaticlabs/prysm/issues/8943)
  and [issue 9708](https://github.com/prysmaticlabs/prysm/issues/9708) before enabling.
- Beacon Standard API: register v1alpha2 endpoints

### Changed

- Beacon Standard API: Improved sync error messages
- Beacon Standard API: Omit validators without sync duties
- Beacon Standard API: Return errors for unknown state/block versions
- Spec alignment: Passing spec vectors at v1.1.2
- Logs: Improved "synced block.."
- Bazel: updated to v4.2.1
- E2E: more strict participation checks
- Eth1data: Reduce disk i/o saving interval

### Deprecated

- ⚠️ v2 Remote slashing protection server disabled for now ⚠️

### Fixed

- Beacon Standard API: fetch sync committee duties for current and next period's epoch
- Beacon Standard API: remove special treatment to graffiti in block results
- Beacon Standard API: fix epoch calculation in sync committee duties
- Doppelganger: Fix false positives
- UI: Validator gRPC gateway health endpoint fixed

### Security

- Spec alignment: Update Eth2FastAggregateVerify to match spec
- Helpers: enforce stronger slice index checks
- Deposit Trie: Handle impossible non-power of 2 trie leaves
- UI: Add security headers

## [v2.0.1](https://github.com/prysmaticlabs/prysm/compare/v2.0.0...v2.0.1) - 2021-10-06

### Fixed

- Updated libp2p transport library to stop metrics logging errors on windows.
- Prysm's web UI assets serve properly
- Eth2 api returns full validator balance rather than effective balance
- Slashing protection service registered properly in validator.

### Security

We've updated the Prysm base docker images to a more recent build.

## [v2.0.0](https://github.com/prysmaticlabs/prysm/compare/v1.4.4...v2.0.0)

This release is the largest release of Prysm to date. v2.0.0 includes support for the upcoming Altair hard fork on the
mainnet Ethereum Beacon Chain.
This release consists
of [380 changes](https://github.com/prysmaticlabs/prysm/compare/v1.4.4...f7845afa575963302116e673d400d2ab421252ac) to
support Altair, improve performance of phase0 beacon nodes, and various bug fixes from v1.4.4.

### Upgrading From v1

Please update your beacon node to v2.0.0 prior to updating your validator. The beacon node can serve requests to a
v1.4.4 validator, however a v2.0.0 validator will not start against a v1.4.4 beacon node. If you're operating a highly
available beacon chain service, ensure that all of your beacon nodes are updated to v2.0.0 before starting the upgrade
on your validators.

### Added

- Full Altair
  support. [Learn more about Altair.](https://github.com/ethereum/annotated-spec/blob/8473024d745a3a2b8a84535d57773a8e86b66c9a/altair/beacon-chain.md)
- Added bootnodes from the Nimbus team.
- Revamped slasher implementation. The slasher functionality is no longer a standalone binary. Slasher functionality is
  available from the beacon node with the `--slasher` flag. Note: Running the slasher has considerably increased
  resource requirements. Be sure to review the latest documentation before enabling this feature. This feature is
  experimental.
- Support for standard JSON API in the beacon node. Prysm validators continue to use Prysm's API.
- Configurable subnet peer requirements. Increased minimum desired peers per subnet from 4 to 6. This can be modified
  with `--minimum-peers-per-subnet` in the beacon node..
- Support for go build on darwin_arm64 devices (Mac M1 chips). Cross compiling for darwin_arm64 is not yet supported..
- Batch verification of pubsub objects. This should improve pubsub processing performance on multithreaded machines.
- Improved attestation pruning. This feature should improve block proposer performance and overall network attestation
  inclusion rates. Opt-out with `--disable-correctly-prune-canonical-atts` in the beacon node.
- Active balance cache to improve epoch processing. Opt-out with `--disable-active-balance-cache`
- Experimental database improvements to reduce history state entry space usage in the beaconchain.db. This functionality
  can be permanently enabled with the flag `--enable-historical-state-representation`. Enabling this feature can realize
  a 25% improvement in space utilization for the average user , while 70 -80% for power users(archival node operators).
  Note: once this feature is toggled on, it modifies the structure of the database with a migration and cannot be rolled
  back. This feature is experimental and should only be used in non-serving beacon nodes in case of database corruption
  or other critical issue.

#### New Metrics

**Beacon chain node**

| Metric                                           | Description                                                                                           | References |
| ------------------------------------------------ | ----------------------------------------------------------------------------------------------------- | ---------- |
| `p2p_message_ignored_validation_total`           | Count of messages that were ignored in validation                                                     |            |
| `beacon_current_active_validators`               | Current total active validators                                                                       |            |
| `beacon_processed_deposits_total`                | Total number of deposits processed                                                                    |            |
| `sync_head_state_miss`                           | The number of sync head state requests that are not present in the cache                              |            |
| `sync_head_state_hit`                            | The number of sync head state requests that are present in the cache                                  |            |
| `total_effective_balance_cache_miss`             | The number of get requests that are not present in the cache                                          |            |
| `total_effective_balance_cache_hit`              | The number of get requests that are present in the cache                                              |            |
| `sync_committee_index_cache_miss_total`          | The number of committee requests that aren't present in the sync committee index cache                |            |
| `sync_committee_index_cache_hit_total`           | The number of committee requests that are present in the sync committee index cache                   |            |
| `next_slot_cache_hit`                            | The number of cache hits on the next slot state cache                                                 |            |
| `next_slot_cache_miss`                           | The number of cache misses on the next slot state cache                                               |            |
| `validator_entry_cache_hit_total`                | The number of cache hits on the validator entry cache                                                 |            |
| `validator_entry_cache_miss_total`               | The number of cache misses on the validator entry cache                                               |            |
| `validator_entry_cache_delete_total`             | The number of cache deletes on the validator entry cache                                              |            |
| `saved_sync_committee_message_total`             | The number of saved sync committee message total                                                      |            |
| `saved_sync_committee_contribution_total`        | The number of saved sync committee contribution total                                                 |            |
| `libp2p_peers`                                   | Tracks the total number of libp2p peers                                                               |            |
| `p2p_status_message_missing`                     | The number of attempts the connection handler rejects a peer for a missing status message             |            |
| `p2p_sync_committee_subnet_recovered_broadcasts` | The number of sync committee messages that were attempted to be broadcast with no peers on the subnet |            |
| `p2p_sync_committee_subnet_attempted_broadcasts` | The number of sync committees that were attempted to be broadcast                                     |            |
| `p2p_subscribed_topic_peer_total`                | The number of peers subscribed to topics that a host node is also subscribed to                       |            |
| `saved_orphaned_att_total`                       | Count the number of times an orphaned attestation is saved                                            |            |

### Changed

- Much refactoring of "util" packages into more canonical packages. Please review Prysm package structure and godocs.
- Altair object keys in beacon-chain/db/kv are prefixed with "altair". BeaconBlocks and BeaconStates are the only
  objects affected by database key changes for Altair. This affects any third party tooling directly querying Prysm's
  beaconchain.db.
- Updated Teku bootnodes.
- Updated Lighthouse bootnodes.
- End to end testing now collects jaeger spans
- Improvements to experimental peer quality scoring. This feature is only enabled with `--enable-peer-scorer`.
- Validator performance logging behavior has changed in Altair. Post-Altair hardfork has the following changes:
  Inclusion distance and inclusion slots will no longer be displayed. Correctly voted target will only be true if also
  included within 32 slots. Correctly voted head will only be true if the attestation was included in the next slot.
  Correctly voted source will only be true if attestation is included within 5 slots. Inactivity score will be
  displayed.
- Increased pubsub message queue size from 256 to 600 to support larger networks and higher message volume.
- The default attestation aggregation changed to the improved optimized max cover algorithm.
- Prysm is passing spectests at v1.1.0 (latest available release).
- `--subscribe-all-subnets` will subscribe to all attestation subnets and sync subnets in post-altair hard fork.
- "eth2" is now an illegal term. If you say it or type it then something bad might happen.
- Improved cache hit ratio for validator entry cache.
- Reduced memory overhead during database migrations.
- Improvements to beacon state writes to database.

#### Changed Metrics

**Beacon chain node**
| Metric                | Old Name             | Description                                          | References |
| --------------------- | -------------------- | ---------------------------------------------------- | ---------- |
| `beacon_reorgs_total` | `beacon_reorg_total` | Count the number of times a beacon chain has a reorg |            |

### Deprecated

These flags are hidden from the help text and no longer modify the behavior of Prysm. These flags should be removed from
user runtime configuration as the flags will eventually be removed entirely and Prysm will fail to start if a deleted or
unknown flag is provided.

- `--enable-active-balance-cache`
- `--correctly-prune-canonical-atts`
- `--correctly-insert-orphaned-atts`
- `--enable-next-slot-state-cache`

### Removed

Note: Removed flags will block starting up with an error "flag provided but not defined:".
Please check that you are not using any of the removed flags in this section!

- Prysm's standalone slasher application (cmd/slasher) has been fully removed. Use the `--slasher` flag with a beacon
  chain node for full slasher functionality.
- `--disable-blst` (beacon node and validator). [blst](https://github.com/supranational/blst) is the only BLS library
  offered for Prysm.
- `--disable-sync-backtracking` and `--enable-sync-backtracking` (beacon node). This feature has been released for some
  time. See.
- `--diable-pruning-deposit-proofs` (beacon node). This feature has been released for some time. See.
- `--disable-eth1-data-majority-vote` (beacon node). This feature is no longer in use in Prysm. See,.
- `--proposer-atts-selection-using-max-cover` (beacon node). This feature has been released for some time. See.
- `--update-head-timely` (beacon node). This feature was released in v1.4.4. See.
- `--enable-optimized-balance-update` (beacon node). This feature was released in v1.4.4. See.
- Kafka support is no longer available in the beacon node. This functionality was never fully completed and did not
  fulfill many desirable use cases. This removed the flag `--kafka-url` (beacon node). See.
- Removed tools/faucet. Use the faucet
  in [prysmaticlabs/periphery](https://github.com/prysmaticlabs/periphery/tree/c2ac600882c37fc0f2a81b0508039124fb6bcf47/eth-faucet)
  if operating a testnet faucet server.
- Tooling for prior testnet contracts has been removed. Any of the old testnet contracts with `drain()` function have
  been removed as well.
- Toledo tesnet config is removed.
- Removed --eth-api-port (beacon node). All APIs interactions have been moved to --grpc-gateway-port. See.

### Fixed

- Database lock contention improved in block database operations.
- JSON API now returns an error when unknown fields are provided.
- Correctly return `epoch_transition` field in `head` JSON API events stream.
- Various fixes in standard JSON API
- Finalize deposits before initializing the beacon node. This may improve missed proposals
- JSON API returns header "Content-Length" 0 when returning an empty JSON object.
- Initial sync fixed when there is a very long period of missing blocks.
- Fixed log statement when a web3 endpoint failover occurs.
- Windows prysm.bat is fixed

### Security

- You MUST update to v2.0.0 or later release before epoch 74240 or your client will fork off from the rest of the
  network.
- Prysm's JWT library has been updated to a maintained version of the previous JWT library. JWTs are only used in the
  UI.

Please review our newly
updated [security reporting policy](https://github.com/prysmaticlabs/prysm/blob/develop/SECURITY.md).

- Fix subcommands such as validator accounts list

### Security

There are no security updates in this release.

# Older than v2.0.0

For changelog history for releases older than v2.0.0, please refer to https://github.com/prysmaticlabs/prysm/releases
