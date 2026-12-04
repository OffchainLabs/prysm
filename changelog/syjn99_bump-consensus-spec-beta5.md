### Changed

- Bump consensus spec to v1.7.0-beta.5.
- Fast confirmation computes the committee weight precisely and counts pending parent support in the empty slot discount.
- Gloas fork onboards builders only from deposits with builder withdrawal credentials and unsets the fork slot payload availability.
- Slot component durations round to the nearest millisecond.
- Set `INCLUSION_LIST_DUE_BPS` to 7500.
