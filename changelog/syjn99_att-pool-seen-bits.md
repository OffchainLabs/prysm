### Changed

- Insert seen bits once per aggregate when the attestation pool aggregates unaggregated attestations. Before, the cost of this step grew with the square of the committee size.
