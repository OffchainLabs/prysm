### Fixed

- Validator client: keep performing the sync committee duties of exited validators after Gloas, where the split duties endpoints dropped them.
- Validator client: start, or resume after a key reload or a beacon node reconnection, when no key is active but an exited validator still holds a sync committee duty.
- Validator client: no longer send an empty attestation subnet subscription, which the beacon node rejects, when no duty has an attester assignment.
