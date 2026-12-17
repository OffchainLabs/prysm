### Fixed

- Fix `--enable-discovery-reboot`: reuse the local node and its DB across listener reboots, refuse a reboot after the listener is closed, and release the UDP port and node DB when creating the discovery listener fails.
