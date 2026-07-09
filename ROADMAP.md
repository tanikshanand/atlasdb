# AtlasDB — Engineering Roadmap

This document outlines the short-term and long-term roadmap for the AtlasDB systems project.

## v1.1.0 — Concurrency & Vacuuming (Q3 2026)
- **Lock Manager Striping**: Partition the global `LockManager` map to allow parallel lock acquisitions.
- **MVCC Vacuum (GC)**: Add background vacuum worker to physically purge slot pointers of dead rows older than the oldest active transaction.
- **Group Commit**: Batch WAL flushes across concurrent transactions to reduce disk sync I/O.

## v1.2.0 — Query Parallelism & Joins (Q4 2026)
- **Distributed Query Parallelization**: Execute branch sub-queries in parallel threads using goroutine pools.
- **Index-Nested Loop Joins**: Optimize joins by using B+ Tree index scans on the inner relation.
- **Prepared Plan Parameterization**: Cache query execution plans for parametric input values.

## v2.0.0 — Multi-Raft Partitioning (2027)
- **Multi-Raft Groups**: Replace simple Term elections and 2PC coordination with independent Raft consensus groups per shard partition.
- **Dynamic Cluster Rebalancing**: Automatically move partition folders between nodes as cluster load imbalances are detected.
