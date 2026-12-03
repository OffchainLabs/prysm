# Post-quantum keys

This package loads the post-quantum keys of the leanXMSS validators of a
validator client: their XMSS keys, which sign, and their VRF trees, which give
their RANDAO reveals and selection proofs.

## Where the keys come from

Each validator has an ERC-8519 keystore, which holds its 32-byte account seed,
encrypted with a password. The validator client reads the keystores of
`--xmss-keys-dir` and their passwords in `--xmss-secrets-dir` when it starts.
See [KEYSTORES.md](KEYSTORES.md) for the layout of these directories.

The validator client needs no Prysm wallet and no BLS key for these validators.
Only a PQ fork at genesis is supported: a validator client never holds BLS and
XMSS keys at the same time.

## Derivation

ERC-8517 derives the account seed from the BIP-39 seed of a mnemonic, and
expands it into the seed of each key:

```text
                    BIP-39 seed of the mnemonic (empty passphrase)
                                      │
            hardened HMAC-SHA512, master key domain "Ethereum PQ seed",
                    path m/5326/3600/<chain_id>/<role>/<account>
                                      │
                  account seed (32 bytes, in the ERC-8519 keystore)
                 ┌────────────────────┴────────────────────┐
  HKDF-Expand(seed, "leanXMSS key", 32)        HKDF-Expand(seed, "VRF key", 32)
                 │                                         │
           leanXMSS seed                                VRF seed
                 │                                         │
  leanpq.XmssSecretKeyFromSeed(seed)            VRF tree (package vrftree)
                 │                                         │
          XMSS public key                               VRF root
```

- `chain_id` is the `DEPOSIT_CHAIN_ID` of the network, `role` is 0 for a
  validator, and `account` is the ERC-2334 index of the validator.
- The keystore gives the account seed, the XMSS public key (`pubkey`) and the
  path. The validator client refuses a keystore whose path is not the path of a
  validator on its network.
- Package `crypto/pqseed` implements ERC-8517, and package `crypto/pqkeystore`
  ERC-8519. The XMSS key comes from the leanVM Go binding `leanvm.org/go`.

Nothing on chain links a validator to its seeds. The state stores the XMSS
public key and the VRF root only. The validator client builds the XMSS key of
each keystore, checks that it has the public key of the keystore, and finds its
validators in the state by this public key.

## What the spec says

The PQ spec says that the XMSS private key is "a 32-byte seed from which its
leanXMSS key is derived", and that "the VRF seed is independent of the
validator's XMSS private key". It does not say where the seeds come from.

- ERC-8517 derives both seeds from a mnemonic, under a path of their own: they
  cannot be computed from a BLS key.
- ERC-8519 defines the keystore of the account seed: an ERC-2335 keystore of
  version 5, with the scheme `leanxmss`, a 64-byte derived key, and AES-256-CTR.

pq-devnet-2 uses both. Earlier devnets derived the seeds from the BLS secret key
`sk`, as `sha256("leanxmss-seed" || sk)` and `sha256("vrf-seed" || sk)`. The
validator client no longer does.

## Validator public keys

The validator client identifies its validators by 48-byte public keys
everywhere. An XMSS public key is 32 bytes. The validator client pads it to 48
bytes, as the validator registry stores it: 16 zero bytes, then the XMSS public
key. The PQ beacon API identifies the validators by their 32-byte XMSS public
key: the providers of `validator/client/beacon-api` translate between the two.

## XMSS tree caches

Building an XMSS key from its seed builds its top tree: about 0.6 s on all CPUs,
10 minutes for 1,000 keys. Signing in a new bottom tree builds it, at the same
cost. The validator client avoids both with tree caches.

At start, it gets the trees of each key from the first of these steps that
works, in this order:

1. **On disk.** It first tries the trees of the key in
   `<datadir>/xmss-cache`. If the file is missing or invalid, it goes to step 2.
2. **Published, with `--xmss-cache-url`.** It then tries the published tree
   cache. If the flag is not set, the beacon node cannot list the validators,
   the key has no record, or the record is unreadable or invalid, it goes to
   step 3.
3. **From the seed.** It builds the trees itself, which takes the CPU time
   above.

After step 2 or 3, it writes the trees to `<datadir>/xmss-cache`. The next
start then stops at step 1.

### On disk

It keeps the trees of each key in
`<datadir>/xmss-cache/0x<XMSS public key>.cache`: a magic, the XMSS public key,
the trees in the leanXMSS tree cache format, and an HMAC-SHA256 tag keyed by a
key derived from the XMSS seed. The tag makes the stored public key
trustworthy: a file it did not write cannot pass. It writes the file after
preparing the bottom trees of the current duties, when they changed.

### Published

It reads the record of the key in the published tree cache, the `.xmss` file of
`eth2-val-tools pq-keys`, with an HTTP range request or a file seek: 14,696
bytes, the top tree and bottom trees 0 and 24,576. The records follow the
validator indices of the genesis, and hold no public key. The cache may hold up
to 2^20 records.

The first time a key is not on disk, it lists the XMSS public keys of the
validator registry from the beacon node, once. The key of the validator at
index `i` is the public key the record `i` is checked against. It finds the
record of a key by the public parameter of its seed, which costs two hashes,
and the last 16 bytes of each public key of the registry. If the beacon node
cannot list the validators, it builds the keys, and lists them again at the
next load.

### Checks

leanVM checks the trees against the public key: a cache that loads gives
valid signatures, and a corrupt or foreign one falls back to the next step. The
trees hold no secret. Loading a key from a tree cache takes well under a
millisecond.

## Tests

- The account of the ERC-8517 and ERC-8519 test vector builds the XMSS public
  key `0x9023…5b04`.
- Accounts 0 to 2 of the default ethereum-package mnemonic on chain 3151908
  build the VRF trees of the VRF roots of the pq-devnet-2 check values, with
  their records in the VRF state of the Kurtosis keys
  (`testdata/kurtosis_vrf_0-2.bin`).
- The tree cache tests use the record of key 0 of devnet-0 in its published
  tree cache (`testdata/devnet0_index0.xmss`), with the XMSS seed devnet-0
  derived from the BLS secret key.
- The keystore tests load a keystore of the test vector, and check each
  refusal: a wrong name, a missing password file, a wrong password, another
  network, a builder path, and a keystore that is not post-quantum.
