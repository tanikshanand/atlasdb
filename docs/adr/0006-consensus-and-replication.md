# ADR 0006: Distributed Consensus & Two-Phase Commit (2PC)

## Problem
In a multi-node cluster, we must assign shards, replicate data for high availability, and coordinate transactions across nodes without losing consistency.

## Alternatives Considered
1. **Multi-Raft Cluster**: Highly partition-tolerant, but extremely complex to design and implement.
2. **Master-Slave Replication**: Simple, but suffers from split-brain scenarios and manual leader failover.
3. **Consensus Elector with Shard Managers and 2PC Coordinators**: Combines a terminological leader consensus loop (for cluster status updates) with Two-Phase Commit (for transactional writes).

## Decision
We implemented a **Consensus Elector combined with a Shard Ring and 2PC Coordinator**. The nodes elect a leader using terminological heartbeats. Shard keys map to virtual ring positions.

## Trade-offs
- **2PC Blocking**: 2PC is a blocking protocol; if a coordinator crashes during the commit phase, participant nodes must wait until the coordinator recovers.
- **Network Overhead**: Coordinating a transaction requires multiple round-trip RPC calls.

## Future Considerations
Transition from standard 2PC to a non-blocking consensus-based multi-raft protocol for replicating individual partitions.
