# ADR 0001: Choice of Go as the Implementation Language

## Problem
We need an implementation language that provides a balance between raw performance, concurrency safety, ease of maintenance, and developer velocity for a production-inspired transactional SQL database.

## Alternatives Considered
1. **C++**: Offers maximum performance and manual memory control. However, memory corruption vectors, double-free risks, and slow build times reduce developer velocity and open-source contribution accessibility.
2. **Rust**: Provides excellent performance, memory safety, and precise control without garbage collection. However, the steep learning curve and compiler-enforced lifetimes slow down prototyping phases for distributed consensus algorithms.
3. **Go**: Offers rapid compilation, native concurrency primitives (channels/goroutines), built-in race detection, and a garbage collector.

## Decision
We chose **Go 1.22** due to its rich standard library (`net/rpc`, `sync`, `log/slog`), fast compile times, and robust multi-threading primitives. Go's runtime scheduler manages multiplexed I/O connections efficiently, matching architecture requirements found in systems like etcd, CockroachDB, and InfluxDB.

## Trade-offs
- **Garbage Collection (GC) Pauses**: Go's GC can introduce latency spikes (stop-the-world phases) during heavy buffer pool allocations. We mitigate this by using pre-allocated byte slices and pinned page frames in memory to reduce allocation counts.
- **No Manual Memory Freeing**: Unlike C++ or Rust, we cannot release heap blocks deterministically, relying on the GC to prune dereferenced variables.

## Future Considerations
If garbage collection pauses become a critical bottleneck in the buffer pool manager, we can transition memory frames allocation to using Go's `unsafe` package and syscalls to allocate memory outside of the Go GC heap space.
