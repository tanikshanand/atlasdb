# ADR 0005: Write-Ahead Logging & ARIES Crash Recovery

## Problem
In-memory buffer pool page frames are volatile. If the system crashes, uncommitted changes must be rolled back, and committed changes must survive.

## Alternatives Considered
1. **Shadow Paging**: Writes updates to copy pages on disk, swapping pointers atomically. Simple recovery, but introduces poor disk locality and high write amplification.
2. **Physiological Logging (WAL)**: Append byte modifications to an append-only log file before flushing pages to disk. Recovery replays updates to restore consistency.

## Decision
We implemented a **Write-Ahead Log (WAL) with ARIES Crash Recovery**. It writes structured logs before database pages are flushed, executing Analysis, Redo, and Undo passes on restart.

## Trade-offs
- **Log Serialization Contention**: Multiple concurrent writing goroutines must append to the single WAL file sequentially, creating a bottleneck.
- **Disk Space**: The log file grows continuously, requiring background checkpointer checkpoints to truncate log files safely.

## Future Considerations
Implement group commit to batch sequential flush requests and decrease disk sync frequency.
