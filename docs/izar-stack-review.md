# Izar stack review findings

Read-only review of the 33 open Izar PRs (18222 to 18227, 18238 to 18264) at their pushed tips on 2027-01-02, against consensus-specs v1.7.5. No code was changed. This file is untracked.

Tags: `SPEC` differs from the spec, `BUG` implementation bug, `OFF` looks off, `AI` reads machine written, `POLISH` less than perfect code.
Severity: high, med, low.
Status: `confirmed` means I checked it in the code myself. `reported` means a review pass found it and I have not confirmed it yet.

## Whole stack

1. `OFF` med, confirmed. PR 18255 (`izar-gossip`) shows a merge conflict on GitHub (`CONFLICTING`, `DIRTY`), and PRs 18255 to 18264 have only the 10 Buildkite and CLA checks. The GitHub Actions jobs (Lint, Build, Gosec, unit tests, mainnet and minimal spec tests, fake crypto spec tests) never ran on those ten PRs. Locally the base tip f0630cc44f is an ancestor of the head 74efcb221b, so the conflict flag looks stale or comes from how the stack was pushed. PRs 18222 to 18254 are clean with 22 to 36 checks each.
2. `OFF` low, confirmed. PR 18257 title is still `izar bid gossip`.
3. `OFF` low, confirmed. Three branches carry more than one clean commit. `izar-operation-pools` has a merge of `izar-p2p`. `izar-bid-gossip` has a merge of `izar-payload-gossip` plus a commit named "Fix the merge of the Izar verification tests". `izar-p2p` and `izar-payload-gossip` each have a follow-up commit. Squash hides this at merge time, a reviewer reading commit by commit sees it.
4. `AI` low, confirmed. The changelog fragments use three voices. PRs 1 to 4 and 7 to 21 repeat the header ("### Added" then "Added the ..."). PRs 5, 6 and 22 to 30 use a noun phrase ("Izar gossip topics, ..."). PRs 31 to 33 use an imperative ("Decode the ...", "Build Izar blocks ...").
5. `AI` low, confirmed. Several PR bodies only restate the title: 18244, 18246, 18247, 18249, 18250.
6. `OFF` low, confirmed. Titles of 18252, 18254 and 18256 run past 85 characters.
7. `OFF` low, confirmed. The 18253 changelog says "metadata v3 without sync subnets and the GetMetaData v4 protocol" while 18259 is titled "Serve GetMetaData v4". Two PRs claim the same protocol. Which one really adds it is checked under PR 22 and PR 28 below.

## Per PR

Filled in as each review pass lands.
