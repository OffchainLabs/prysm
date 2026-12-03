# XMSS keystores

In the PQ fork, the validator client loads its validators from their ERC-8519
keystores, with two flags:

```
prysm validator \
  --xmss-keys-dir=/data/xmss-keys \
  --xmss-secrets-dir=/data/xmss-secrets \
  --vrf-state-url=...
```

## Layout

```
$ tree /data/xmss-keys /data/xmss-secrets
/data/xmss-keys
├── 0x4b1c07ae5d2f9a3e8c61b0f47d2e95a3c8b17f60e4d29a5b3c7e18f0d6a24b9c.json
└── 0x9023e9124c4c6a0af5f47af8c4d042dcb93c2341654d727c3d8ec48199d05b04.json
/data/xmss-secrets
├── 0x4b1c07ae5d2f9a3e8c61b0f47d2e95a3c8b17f60e4d29a5b3c7e18f0d6a24b9c.txt
└── 0x9023e9124c4c6a0af5f47af8c4d042dcb93c2341654d727c3d8ec48199d05b04.txt

0 directories, 4 files
```

| Flag                 | Value       | Files inside                                                |
| -------------------- | ----------- | ----------------------------------------------------------- |
| `--xmss-keys-dir`    | a directory | one ERC-8519 keystore per validator: `0x<xmss_pubkey>.json` |
| `--xmss-secrets-dir` | a directory | its password, in plain text: `0x<xmss_pubkey>.txt`          |

`<xmss_pubkey>` is the leanXMSS public key of the validator, the `pubkey` field
of its keystore: 64 lowercase hexadecimal characters.

## Rules

- Only the top level of `--xmss-keys-dir` is read. Subdirectories, hidden files
  and files not ending in `.json` are ignored.
- Every `.json` file must be a PQ keystore (`version: 5`) named after its
  `pubkey`.
- Every keystore must have its password file in `--xmss-secrets-dir`. A final
  newline in the password is ignored.
- The `path` of a keystore, if it has one, must be
  `m/5326/3600/<DEPOSIT_CHAIN_ID>/0/<account>`: a validator of this network.
- The leanXMSS key generated from the decrypted seed must have the keystore's
  `pubkey`.

Any error stops the validator client, naming the file. Prysm never writes to
these directories.

## Files written by the validator client

```
$ tree /data/prysm
/data/prysm                                                                      # --datadir
├── xmss-cache
│   ├── 0x4b1c07ae5d2f9a3e8c61b0f47d2e95a3c8b17f60e4d29a5b3c7e18f0d6a24b9c.cache
│   └── 0x9023e9124c4c6a0af5f47af8c4d042dcb93c2341654d727c3d8ec48199d05b04.cache
└── validator-client-data
    └── signing-protection
        ├── 0x4b1c07ae5d2f9a3e8c61b0f47d2e95a3c8b17f60e4d29a5b3c7e18f0d6a24b9c.yaml
        └── 0x9023e9124c4c6a0af5f47af8c4d042dcb93c2341654d727c3d8ec48199d05b04.yaml
```

- `xmss-cache/0x<xmss_pubkey>.cache`: the XMSS trees built so far, authenticated
  with a key derived from the XMSS seed. No secret. If lost, the trees are built
  again at the next start.
- `signing-protection/0x<xmss_pubkey>.yaml`: the last XMSS leaves signed. Keep it
  with the keys: losing it allows a leaf to be signed twice.
