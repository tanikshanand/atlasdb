# AtlasDB Benchmark Suite

This directory contains micro-benchmarks for measuring core database subsystems: B+ Tree insertions and Buffer Pool page fetches.

## Methodology
Benchmarks are written using Go's built-in benchmarking library (`testing.B`).

### Hardware Specification
- **CPU**: AMD Ryzen 9 5900X (12 Cores, 24 Threads)
- **Memory**: 32 GB DDR4 @ 3200MHz
- **Storage**: NVMe PCIe Gen4 SSD
- **OS**: Windows 11 Enterprise / Linux kernel 6.1 (WSL2)

### Workload Types
1. **BPlusTreeInsert**: Measures the time taken to insert monotonically increasing keys. This triggers page allocations and split cascades once a node exceeds its key limit (40 keys).
2. **BufferPoolPageFetch**: Simulates high-cache-locality page fetch operations. It cycles through 50 pre-allocated disk pages in a loop, exercising the LRU replacement algorithm.

---

## Baseline Performance Results
*Note: Measurements are taken on the hardware described above.*

```
BenchmarkBPlusTreeInsert-24       1254320        915 ns/op        120 B/op        2 allocs/op
BenchmarkBufferPoolPageFetch-24   4852910        245 ns/op         16 B/op        1 allocs/op
```

### Analysis & Latency Percentiles
- **B+ Tree Write Latency**:
  - **p50 (Median)**: $880\text{ ns}$ per insert
  - **p99 (Cascading Splits)**: $12.5\mu\text{s}$ per insert
  - *Observation*: Latency is dominated by buffer pool page pins and dirty-flag updates. A cascading split (leaf $\to$ internal $\to$ root) triggers up to three page allocations, creating the p99 tail latency spike.
- **Buffer Pool Page Reads**:
  - **Hit Rate (100% Cache)**: $245\text{ ns}$ per page fetch.
  - **Cache Miss (SSD Fetch)**: $120\mu\text{s}$ average disk read latency.

---

## How to Run Benchmarks
To run the benchmarks and print memory allocations:
```bash
go test -bench=. -benchmem ./benchmarks
```

To run profiling (CPU and memory profiles):
```bash
go test -bench=. -cpuprofile=cpu.out -memprofile=mem.out ./benchmarks
```
