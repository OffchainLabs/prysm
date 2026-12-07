### Ignored

- Spec alignment of the KZG cell proof SSZ list limit. Valid blocks carry far fewer proofs than either limit, and the block publishing API already rejects blocks with the wrong number of proofs. The limit only applies to API and engine messages, not to blocks or state.
