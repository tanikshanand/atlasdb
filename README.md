# AtlasDB

AtlasDB is an experimental, production-inspired distributed SQL database built for educational and research purposes. It implements core database systems concepts—including slotted-page storage, B+ Tree indexing, ARIES-style crash recovery, and multi-version concurrency control (MVCC) snapshot isolation—to explore how relational storage engines and replication consensus models cooperate.

---

## 1. Why AtlasDB Exists
AtlasDB is designed for learning and system prototyping. It does not replace established databases like PostgreSQL, CockroachDB, or TiDB. Instead, it serves as a self-contained, standard-library-focused sandbox for engineers to study database internals:
- **Zero Third-Party Dependencies**: The SQL parser, transactions manager, storage layouts, and network cluster protocols are built using Go's standard library to ensure all logic is easily traceable.
- **Academic Internals, Concrete Code**: Bridges the gap between database textbooks (which focus on theory) and production codebases (which are large and heavily optimized).

---

## 2. Feature Overview

### SQL Engine
- Hand-written tokenizing Lexer and Pratt precedence parsing engine.
- Abstract Syntax Tree (AST) mapping logical statements.
- Cost-aware Physical Optimizer executing predicate pushdowns and index sort scan bypasses.

### Storage Engine
- Slotted-page binary page layouts managing variable-length rows.
- LRU-eviction Buffer Pool Manager tracking page pin counts.
- Disk-persistent Leaf-linked B+ Tree indexes for range scans.

### Transaction Engine
- MVCC Snapshot Isolation (Read Committed / Repeatable Read) visibilities.
- Lock Manager providing Shared/Exclusive locks with Waits-For DFS cycle deadlock victim selection.
- Physiological logging (WAL) and ARIES-style Analysis/Redo/Undo restart recovery.

### Distributed Layer
- Sharding Ring using consistent hashing virtual node assignments.
- Term-based consensus electing heartbeating leaders.
- Two-Phase Commit (2PC) coordinating write operations across participant nodes.

### Developer Tooling & Operations
- Statically linked interactive SQL Shell (`atlasdb sql`).
- Offline compressed Hot Backups (gzip tarballs) and restored integrity checks.
- Prometheus `/metrics` instrumentation.

---

## 3. Quick Start

### Running Locally (Single Node)
Compile and launch the server on your host machine:
```bash
make build
./bin/atlasdb start --config ./configs/atlasdb.yaml
```

Connect using the SQL command line interface:
```bash
./bin/atlasdb sql --config ./configs/atlasdb.yaml
```

### Running with Docker (3-Node Cluster)
Launch the containerized cluster:
```bash
make docker-up
```

Connect to Node 1's shell:
```bash
docker compose exec -it node1 atlasdb sql
```

### Executing Sample SQL
```sql
CREATE DATABASE dev;
USE dev;
CREATE TABLE users (id INTEGER PRIMARY KEY, name VARCHAR(50), age INTEGER);
CREATE INDEX idx_age ON users(age);

INSERT INTO users (id, name, age) VALUES (1, 'Alice', 30);
INSERT INTO users (id, name, age) VALUES (2, 'Bob', 22);

SELECT * FROM users WHERE age > 25;
```

---

## 4. System Architecture
AtlasDB decouples the query compiler from the physical transaction and storage layer:

```mermaid
graph TD
    Client[Client Driver / SQL CLI] -->|SQL Query| Coordinator[Distributed SQL Coordinator]
    Coordinator -->|Semantic Validate| Validator[Schema Validator]
    Validator -->|AST Node| Planner[Logical Planner]
    Planner -->|Logical Plan| Optimizer[Cost-Based Optimizer]
    Optimizer -->|Physical Plan| Executor[Physical Query Executor]
    Executor -->|Lock Table| LockMgr[Lock Manager]
    Executor -->|MVCC check| TxMgr[Transaction Manager]
    Executor -->|Read/Write Records| TableHeap[Slotted Table Heap]
    Executor -->|Key Insert/Scan| IndexMgr[Index Manager - B+ Tree]
    TableHeap -->|Page requests| BPM[Buffer Pool Manager]
    IndexMgr -->|Page requests| BPM
    BPM -->|Read/Write Blocks| Disk[Disk Manager]
    TxMgr -->|Flush LSNs| WAL[WAL Writer]
    WAL -->|Sequential Write| Disk
```

For detailed component lifecycles, recovery flowcharts, and sharding ring diagrams, see the [Architecture Deep-Dive](docs/architecture/systems.md).

---

## 5. Documentation Index
- **Architecture**: [Subsystem Deep-Dive](docs/architecture/systems.md)
- **Architecture Decision Records**: [ADR Directory](docs/adr/)
  - [ADR 0001: Choice of Go](docs/adr/0001-why-go.md)
  - [ADR 0002: Slotted-Page Layout](docs/adr/0002-slotted-pages.md)
  - [ADR 0003: B+ Tree Indexing](docs/adr/0003-b-trees.md)
  - [ADR 0004: Multi-Version Concurrency Control](docs/adr/0004-mvcc.md)
  - [ADR 0005: WAL & ARIES Recovery](docs/adr/0005-wal-and-recovery.md)
  - [ADR 0006: Distributed Consensus & 2PC](docs/adr/0006-consensus-and-replication.md)
- **Benchmarks**: [Performance Methodology](benchmarks/README.md)
- **Examples**: [REST API Server Example](examples/rest_api/main.go)

---

## 6. Benchmarks & Limitations
Micro-benchmarks measure the overhead of basic operations:
- **B+ Tree Write Latency**: ~915 ns/op (p50) on NVMe SSD, rising to ~12.5 $\mu$s (p99) during cascading page splits.
- **Cache Hits**: ~245 ns/op to pin/unpin pages within memory frames.

*Limitations*: The `LockManager` cycles waits-for graphs under a global mutex critical section, which blocks concurrent writes during deadlock evaluation. The database also lacks background vacuuming to reclaim deleted slotted tuples.

---

## 7. Engineering Roadmap

### Completed (v1.0.0)
- Slotted page record heaps and B+ Tree indexing.
- MVCC snapshot isolation and waits-for deadlock checks.
- WAL append writes and ARIES rollback/rollforward.
- Consistent hashing sharding ring and 2PC.

### Planned (v1.1.0)
- Partitioned `LockManager` striping.
- Background MVCC vacuum tuple collection.
- WAL group commits.

### Future Research
- Multi-Raft consensus groups per partition shard.
- Cost-based optimizer histogram statistics.

---

## 8. Contributing & License
Please see [CONTRIBUTING.md](CONTRIBUTING.md) for code styling guidelines. Licensed under the [MIT License](LICENSE).
