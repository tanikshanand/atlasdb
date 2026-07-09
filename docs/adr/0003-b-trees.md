# ADR 0003: Disk-Persistent B+ Tree Indexing

## Problem
Queries with filter predicates (`WHERE age > 30`) require fast, order-preserving search lookups without loading the entire database table heap into memory.

## Alternatives Considered
1. **LSM-Trees (Log-Structured Merge-Trees)**: Great for write throughput, but read paths require searching multiple levels, leading to high read amplification.
2. **Hash Indexes**: Deliver $O(1)$ search lookups, but completely lack support for range queries (`>` or `<`), which are core SQL features.
3. **B+ Trees**: Maintain sorted keys, link leaf pages sequentially, and restrict height searches to $O(\log N)$ pages.

## Decision
We implemented a **Disk-Persistent B+ Tree** as the primary index structure. It allows range scans and sorting optimizations (bypassing sort nodes).

## Trade-offs
- **Write Amplification**: Inserting a single key can trigger cascading node splits, updating parent and grandparent pages.
- **Complexity**: Node merging and deletion restructuring logic are complex to implement correctly.

## Future Considerations
Implement lock-coupling (hand-over-hand locking) inside the B+ tree page traversals to allow concurrent reading/writing of different index levels without locking the entire tree.
