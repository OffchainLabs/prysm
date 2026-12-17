# Signing protection

This package is the signing protection database of the leanXMSS validator client.
It replaces the EIP-3076 slashing protection database after the PQ fork.

It does two things:

- **It hands out each leaf once.** leanXMSS is stateful: signing two different
  messages at the same leaf exposes the leaf and lets anyone forge signatures
  at it. Every signature takes the next unused leaf of its key, recorded here
  before the signature exists.
- **It refuses slashable messages.** A second block for a slot, a second
  attestation for a target epoch, and a surround vote would each be signed at
  a new leaf, so the leaf counter alone does not prevent them.

## Leaves

The PQ specification lets the validator client pick the leaf of each message
(`get_next_xmss_leaf_index`). This database keeps one counter per key. Leaf 0
is never handed out: it signs the proof of possession of the key's
registration. A key pruned to the leaves `first:last` starts at `first`, or at
1 if `first` is 0, and refuses to sign once `last` is used.

The counter must move with the key. A key imported without its signing
protection file starts again at its first leaf and reuses leaves.

## File format

Each XMSS public key has its own YAML file:

```text
<datadir>/signing-protection/0x<xmss pubkey>.yaml
```

The directory is not in `<datadir>/validator-client-data`, the minimal EIP-3076
database: a validator client of a version without the PQ fork would see that
directory next to a `validator.db` and refuse to start, and its `--clear-db`
would remove the leaf counters.

```yaml
genesisValidatorsRoot: 0x4b363db94e286120d76eb905340fdd4e54bfe9f06bf33ff6cf5ad27f511bfe95 # chain of the file
lastSignedLeaf: 5120 # last leaf handed out
lastSignedAttestationSourceEpoch: 1200 # surround protection
lastSignedAttestationTargetEpoch: 1201 # surround protection, double votes
lastSignedBlockSlot: 38450
lastSignedAggregateAndProofSlot: 38449
lastSignedPayloadAttestationSlot: 38449
lastSignedProposerPreferencesSlot: 38470
lastSignedExecutionPayloadEnvelopeSlot: 38450
```

`genesisValidatorsRoot` is required. The store is created for one chain, and
refuses to read or write a file of another chain. Any other missing field means
nothing was signed in that class yet. A key without a file has signed nothing,
except at leaf 0.

## Rules

| Function                  | Refuses when                                                         | Records        |
| ------------------------- | -------------------------------------------------------------------- | -------------- |
| `CheckAndSaveAttestation` | source > target, source < recorded source, target <= recorded target | source, target |
| `CheckAndSaveSlotMessage` | slot <= recorded slot of the same message type                       | slot           |
| `NextLeaf`                | every leaf of the key is used                                        | allocated leaf |

All refusals wrap `ErrSigningRefused` and leave the file unchanged.

The attestation rule is the EIP-3076 minimal rule. The strictly increasing
target epoch prevents double votes, the non-decreasing source epoch prevents
surround votes.

Each slot-based message type has its own watermark. A shared one would not
work: proposer preferences are signed ahead of time for a slot of the next
epoch, and would then block the blocks and aggregates of the current epoch.

## Usage

The caller must check and record **before** signing, and must not sign if the
check fails:

```go
if err := store.CheckAndSaveSlotMessage(pubkey, signingprotection.Block, slot); err != nil {
	return err // Do not sign.
}
leafIndex, err := store.NextLeaf(pubkey, firstLeaf, lastLeaf)
if err != nil {
	return err // Do not sign.
}
signature := key.Sign(signingRoot, leafIndex)
```

Recording before signing means a crash between the two loses a duty, but never
reuses a leaf. It also avoids spending a signature (about 70 ms) on a message
that would be refused.

## Safety properties

- **Atomic check and record.** Each public key has a mutex held across the
  read, the check and the write, so two concurrent calls for the same key
  cannot both succeed or get the same leaf.
- **Durable writes.** A file is written to a temporary file, synced, renamed
  over the previous one, and its directory is synced. A crash leaves either the
  previous or the new content, never a partial one.
- **Fail closed.** An empty, unparsable file, a file with unknown fields, or a
  file without the genesis validators root of the store is an error, never an
  empty history. Signing is refused until it is fixed.
- **Only stricter.** `Merge` raises each watermark to the highest of the two
  values and never lowers one.

## Fork transition

Before the PQ fork, a validator signs with BLS and is protected by the EIP-3076
database, complete (`validator.db`) or minimal (`validator-client-data`). Its
XMSS file is created when its keys are loaded: nothing was signed with XMSS
yet, but at leaf 0. After the fork, a key without a file makes the validator
client refuse to start, unless `--init-signing-protection` is set.

The EIP-3076 history is not converted into the XMSS files: slashing evidence
cannot cross the fork, and nothing is signed with BLS after it.

Once the fork is active, the validator client starts with only YAML files in
`<datadir>`:

```text
<datadir>
├── configuration.yaml  # genesis validators root, graffiti and proposer settings
└── signing-protection
    └── 0x<xmss pubkey>.yaml
```

At its first start after the fork, it moves the configuration of the EIP-3076
database into `configuration.yaml`, and renames that database with the
`.pre-pq` suffix (`validator.db.pre-pq` or `validator-client-data.pre-pq`).
Its BLS slashing protection is left there, not converted. A validator client
running when the fork happens keeps its EIP-3076 database until it restarts,
and uses it only for the configuration.
