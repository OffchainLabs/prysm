### Changed

- Update consensus spec tests and spec references to v1.7.5.
- From the Heze fork, a pending deposit with BLS (`0x00`) withdrawal credentials still creates a validator when it was processed before the fork, so the result does not depend on when the deposit is applied. Heze is not yet scheduled on any network.
- Ignore Gloas data column sidecars on gossip that are not newer than the finalized slot.

### Fixed

- Reject gossip attestations whose data index is out of range also when the attested block is unknown.
