# pq-orbit open questions

Branch `pq-orbit`, spec `ethlabs-org/consensus-specs` `pq-fast/gloas-min-ring` at 41b45ffff. This file stays untracked. A question moves to Decided once you make the call.

**2026-12-10: you took the proposal on all 19 questions.** Each proposal below is now the decision. Questions 6 and 14 are messages for Francesco, not sent yet.

## Decided 2026-12-10 (the proposal in each item)

### Part 1: the attesting set

1. **How Prysm picks up the attesting set.**
   - Option A (recommended): at PQ, `helpers.ActiveValidatorIndices` returns the attesting set, as the spec's `get_active_validator_indices` does. A new helper returns the candidates for proposer selection. Smallest diff, committee cache works as is.
   - Option B: a new helper for the attesting set, and every consensus caller changed by hand.
   - Risk with A: Prysm callers that mean "everyone active" (validator count APIs, metrics, p2p) would quietly get 8,192.

2. **Sizes.** `CORE_SIZE` 6,144 and `ORBIT_SIZE` 2,048 are config values in the spec. Proposal: add them to the config as is. Potuz wants 4k total, not settled. A minimal Kurtosis devnet needs its own values, for example 48 and 16.

3. **Signature cap.** The ring spec says `MAX_ATTESTATION_SIGNATURES_PER_BLOCK` 1,024, two full slots. The group leans toward 512. We already have 1,024. Proposal: leave it until the spec changes.

### Part 2: core entry

4. **Port the entry budget as written, or start with plain top N.** Proposal: port `update_core` as written. It's about 60 lines and it's where missed cases would show up.

5. **Sorting cost.** The spec sorts every candidate outside the core by balance each epoch. Proposal: when the core is full, first keep only candidates with a balance above the lowest core validator, then sort. Same result, far fewer to sort.

6. **Spec question for Francesco, a large entrant blocks smaller ones.** Entrants go largest first and the loop stops at the first one the budget can't cover. A smaller entrant that would fit waits behind it. Looks intended (so a big validator gets in on time), worth confirming.

### Part 3: rewards

7. **Inactivity leak for the orbit.** Ring (41b45ffff) leaves it unscaled. An orbit validator's score only moves in the epochs it's drawn, so an offline one barely leaks. Side branch `-ring-orbit-leak` (968fe4d99, not merged) scales the score change and the penalty by pool size over orbit size. Francesco also floated dropping the orbit from FFG and not leaking it at all. Proposal: port ring as is, unscaled, and switch when the group settles it.

8. **Epoch precompute needs two totals.** Prysm's `altair` precompute uses one total, `ActiveCurrentEpoch`, for both the base reward and the reward denominator. The spec splits them: base reward from all active stake, denominator from the attesting set. Proposal: at PQ, set `IsActivePrevEpoch` and `IsActiveCurrentEpoch` from attesting set membership, keep the existing totals as attesting set totals, and add one new total of all active stake used only for the base reward.

9. **Scaling math must match exactly.** The spec does `reward * orbit_candidate_count // len(orbit)` per flag, multiply first. Same for the proposer's reward per orbit attester. Not a choice, a thing to get right.

### Part 4: fork choice

10. **Which vote rule to port.** Ring's `get_fork_choice_indices`: if the justified state is at most one epoch behind the clock, count the attesting sets of that epoch and the next (core plus two orbits). If it's further behind, count the core only. Simpler options floated in chat: core only always (Francesco), or count every orbit vote always (Potuz). Proposal: port ring as written, it's where the awkward parts are.

11. **Where it goes in Prysm.** Fork choice weighs votes with a balance per validator, built in `stategen.ActiveNonSlashedBalancesByRoot` and refreshed only when the justified checkpoint changes. Proposal: at PQ, that function zeroes everyone outside the voter set. It needs the clock's epoch, and a refresh at every epoch start, because the voter set changes with the clock even when justification doesn't move.

12. **Justified block from an earlier epoch.** Prysm reads the justified block's own state, not the checkpoint state at the epoch start. If the block is from the epoch before (empty slots at the boundary), that state doesn't hold the set of the epoch after the checkpoint. Proposal: at PQ, use the checkpoint state processed to the epoch start, as the spec does.

13. **FFG.** Ring counts the whole attesting set for justification. Side branch `-ring-core-ffg` counts the core only. Proposal: port ring. In Prysm this follows from question 8 with no extra code.

14. **Feedback for Francesco.** The voter set depends on the clock, not only on the justified checkpoint. Clients that cache fork choice balances per justified checkpoint have to rebuild them every epoch. Core only always would avoid it.

### Part 5: fork upgrade and port plan

15. **Port scope.** Ring is built on Heze with a live fork: registrations in the state, merges and exits at the upgrade, deposits by XMSS key, preregistrations. Our branch is the pq-devnet-1 shape: PQ from genesis, XMSS key in the validator record, no `upgrade_to_pq`. Proposal: port only the orbit layer (attesting set, core entry, scaled rewards, fork choice voters) on our base. Skip the upgrade, merges, registrations, deposits and preregistrations.

16. **Genesis.** `attesting_sets` and `core_entry_balance` change the state's SSZ shape, and the shared genesis tool doesn't write them. Options: patch the tool, or have the node convert the tool's state at load, next to the existing `SetPQGenesisBodyRoot` fix. Not checked which is cheaper. Proposal: look at the tool first, before any other code.
    - **Checked 2026-12-10:** the tool is the ethpandaops `ethereum-genesis-generator:pq` image, pinned by digest, not ours. Going node side: decode the tool's file with today's state shape (`BeaconStatePQGenesis`, decode only), convert, fill the attesting sets at load. Same call as the genesis header fix on 2026-12-07.
    - The state still carries `aggregation_committee_window` from pq-devnet-1, unused on the fast path. Left in place so the tool's file decodes, new fields go after it.

17. **No spec vectors.** Ring's tests run on a Heze based state, so none can run against our branch. Checks are build, vet, lint and a devnet run. The port finds awkward parts, it can't prove we match the spec.

18. **Devnet balances.** With every validator at 32 ETH the core never changes and the entry budget code never runs. Proposal: give a few genesis validators bigger balances and set small sizes, for example core 48 and orbit 16.

19. **Commit order.** Proposal, one commit each: (a) config and state fields, (b) attesting set update in epoch processing plus genesis, (c) committees and proposers, (d) rewards, (e) fork choice voters, (f) gossip rule for old targets.

### Spec parts still moving (checked 2026-12-10)

- `-ring-orbit-leak`: scaled inactivity leak, see 7.
- `-ring-core-ffg` (fce7e468a): justify with the core's target votes only.
- `-ring-fixed-orbit` (161ab5022): orbit turns on a fixed schedule instead of a RANDAO draw. Would replace `compute_orbit` from part 1.
- `-ring-v2` (976e55186): the same ring design rebased onto newer gloas-min.

## Port state (2026-12-10)

All six parts are coded on `pq-orbit`, uncommitted. Both binaries build, gazelle run, vet and lint clean on the changed packages. Nothing has run on a devnet and no tests were run. The `beacon-chain/sync` test package doesn't compile, same as on `pq-fast-path`.

Where each part lives:

- Attesting set and core entry: `beacon-chain/core/pq/attesting_set.go`
- Rewards: `beacon-chain/core/altair/epoch_precompute_pq.go`, plus small PQ branches in `epoch_precompute.go` and `attestation.go`
- Fork choice voters: `stategen.VoterBalancesByRoot` and `beacon-chain/forkchoice/doubly-linked-tree/pq.go`
- Gossip rule: `beacon-chain/sync/validate_beacon_attestation.go`

## Open

20. **Fast confirmation not ported.** The spec changes `get_slot_committee`, `get_node_support_between_slots`, `compute_committee_weight_between_slots` and `get_equivocation_score` to use the voter set. `beacon-chain/confirmation` is untouched. Fine while the flag is off on the devnet.

21. **`is_head_weak` voter filter not ported.** The spec only adds equivocating weight from validators in the voter set. Prysm's reorg check doesn't add equivocating weight at all, so nothing to change unless we want to match exactly.

22. **Gossip rule is a no-op for Prysm's own safety.** Prysm reads committees from the target checkpoint state, which always holds the target epoch's set. The ignore was added only so we forward the same attestations as spec clients.

23. **Votes count from epoch 1.** Before this, Prysm's fork choice had zero balances until the first justification after genesis. The epoch start refresh now loads them at epoch 1. Matches the spec, but it's a behavior change to watch on the first devnet run.

24. **Lookups outside the three held epochs fail.** Anything that asks for active validators or committees of an epoch the state doesn't hold (old epochs over the API, for example) now returns an error at PQ.

25. **Block packing still ranks attestations with the attesting set total.** `proposer_attestations_electra.go` estimates rewards without the orbit scaling. Not consensus, only the order the proposer picks attestations in.

26. **Devnet config.** Needs `CORE_SIZE` and `ORBIT_SIZE` small enough for the validator count (question 18), and a few genesis validators with bigger balances so the entry budget code runs.
