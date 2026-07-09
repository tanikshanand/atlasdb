# Changelog

All notable changes to this project will be documented in this file.

## [1.0.0] - 2026-07-10
### Added
- Statically linked CLI server and SQL shell `atlasdb`.
- Hand-written tokenizing lexer and Pratt precedence parsing logic.
- Slotted page record layout with in-place updates, deletes, and compactions.
- LRU-replacement BufferPoolManager.
- Disk-persistent leaf-linked B+ Tree indexes.
- MVCC Snapshot Isolation visibility engine.
- Waits-For DFS cycle deadlock resolution.
- ARIES analysis/redo/undo crash recovery system.
- Sharding ring with consistent hashing ring virtual nodes.
- Heartbeat term leader Consensus and 2PC Transaction Coordinator.
- Prometheus admin metrics `/metrics` and health endpoints.
- Static diagnostic tools `VERIFY DATABASE` and `CHECKSUM DATABASE`.
- Gzipped tarball Hot Backup and Restore engine.
- Go client library driver and REST API example.
- Docker multi-stage build configurations.
