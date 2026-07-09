# AtlasDB (v1.0.0-release)

AtlasDB is a single-node and distributed transactional SQL database. It includes slotted-page heap storage, B+ Tree indexing, ARIES-style write-ahead logging (WAL), multi-version concurrency control (MVCC) isolation levels, and consistent hashing shard partitioning.

---

## 1. System Architecture & Component Lifecycles

### Overall System Architecture
```mermaid
graph TD
    Client[Client Driver / SQL CLI] -->|TCP Query String| Coordinator[Distributed Query Coordinator]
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

---

### SQL Query Execution Pipeline
```mermaid
graph LR
    SQL[SQL string] --> Lexer[Lexer]
    Lexer -->|Tokens| Parser[Recursive Parser]
    Parser -->|AST| Validator[Validator]
    Validator -->|Validated AST| Planner[Logical Planner]
    Planner -->|Logical Plan| Optimizer[Optimizer]
    Optimizer -->|Covering Index / Pushdown physical plan| Executor[Executor]
    Executor -->|Tabular ResultSet| Client[Client Console]
```

---

### Transaction Lifecycle (2PL & 2PC)
```mermaid
stateDiagram-v2
    [*] --> Active: BEGIN
    Active --> Preparing: COMMIT (Local / 2PC Coordinator)
    Preparing --> Committed: Consensus Vote Success (All Nodes Prepared)
    Preparing --> Aborted: Deadlock / Conflict / Participant Vote No
    Active --> Aborted: ROLLBACK / Abort Signal
    Committed --> [*]
    Aborted --> [*]
```

---

### MVCC Version Visibility Rules
```mermaid
graph TD
    Start[Row Read Request] --> CheckXmin{xmin Committed?}
    CheckXmin -->|No| CheckSelf{xmin == CurrentTxID?}
    CheckSelf -->|Yes| CheckXmax{xmax Active or Committed?}
    CheckSelf -->|No| Invisible[Record Invisible]
    CheckXmin -->|Yes| CheckSnapshot{xmin in Active Snapshot Set?}
    CheckSnapshot -->|Yes| Invisible
    CheckSnapshot -->|No| CheckXmax
    CheckXmax -->|No/Active| Visible[Record Visible]
    CheckXmax -->|Yes/Committed| CheckDelSnapshot{xmax in Active Snapshot Set?}
    CheckDelSnapshot -->|Yes| Visible
    CheckDelSnapshot -->|No| Invisible
```

---

### Write-Ahead Logging (WAL) Sequence
```mermaid
sequenceDiagram
    participant Tx as Transaction Thread
    participant Buffer as Buffer Pool Frame
    participant WAL as WAL Append Buffer
    participant Disk as Disk Manager (SSD)

    Tx->>WAL: Append Transaction Log Record (LSN x)
    WAL->>Disk: Flush WAL buffer to disk (Sync File)
    Note over Disk: WAL LSN x persistent on disk
    Tx->>Buffer: Modify page contents in memory (Set pageLSN = x)
    Note over Buffer: Page marked as dirty
    Buffer->>Disk: Flush page block (Only allowed if diskWAL_LSN >= pageLSN)
```

---

### ARIES Crash Recovery Stages
```mermaid
graph TD
    Start[System Restart] --> Analysis[1. Analysis Phase: Scan WAL forward from Checkpoint]
    Analysis -->|Identify Dirty Pages & Active Txs| Redo[2. Redo Phase: Repeat History forward from minimum recLSN]
    Redo -->|Reapply page writes| Undo[3. Undo Phase: Scan WAL backward from end]
    Undo -->|Rollback uncommitted transactions| Active[Database open for concurrent queries]
```

---

### Buffer Pool Frame Allocations
```mermaid
graph TD
    Req[Fetch Page request] --> CheckMap{Page in Frame Map?}
    CheckMap -->|Yes| Pin[Increment pin_count]
    CheckMap -->|No| CheckFree{Free Frame Available?}
    CheckFree -->|Yes| Read[Load page block from disk]
    CheckFree -->|No| EvictLRU[Identify unpinned page pin_count == 0 using LRU]
    EvictLRU --> CheckDirty{Page Dirty?}
    CheckDirty -->|Yes| WriteDisk[Flush dirty page to disk]
    CheckDirty -->|No| Evict[Evict frame]
    Evict --> Read
    Read --> Pin
```

---

### Slotted Page Binary Layout
```mermaid
packet-beta
0-15: "Page LSN (8 Bytes)"
16-23: "Page Type (1 Byte)"
24-31: "Free Space Offset Pointer (2 Bytes)"
32-47: "Slot Count (2 Bytes)"
48-63: "Slot 0 Offset (2 Bytes)"
64-79: "Slot 0 Length (2 Bytes)"
80-95: "Slot 1 Offset (2 Bytes)"
96-111: "Slot 1 Length (2 Bytes)"
112-250: "Variable Record Content (Allocated from the back)"
```

---

### B+ Tree Index Structure
```mermaid
graph TD
    Root[Root Node Page] -->|Keys < 50| Child1[Internal Node Page]
    Root -->|Keys >= 50| Child2[Internal Node Page]
    Child1 -->|Keys < 20| Leaf1[Leaf Page 1: Keys + RIDs]
    Child1 -->|Keys 20-49| Leaf2[Leaf Page 2: Keys + RIDs]
    Child2 -->|Keys 50-79| Leaf3[Leaf Page 3: Keys + RIDs]
    Child2 -->|Keys >= 80| Leaf4[Leaf Page 4: Keys + RIDs]
    Leaf1 -->|Next Pointer| Leaf2
    Leaf2 -->|Next Pointer| Leaf3
    Leaf3 -->|Next Pointer| Leaf4
```

---

### Distributed Query Execution
```mermaid
graph TD
    Client[CLI] -->|Query| Node1[Node 1: Coordinator]
    Node1 -->|Check Shard Ring| Node1
    Node1 -->|RPC Execute Partition 1| Node1[Node 1: Executor]
    Node1 -->|RPC Execute Partition 2| Node2[Node 2: Executor]
    Node1 -->|RPC Execute Partition 3| Node3[Node 3: Executor]
    Node2 -->|ResultSet| Node1
    Node3 -->|ResultSet| Node1
    Node1 -->|Aggregate Results| Client
```

---

### Replication Flow (Quorum writes)
```mermaid
sequenceDiagram
    participant Coor as 2PC Coordinator
    participant N1 as Node 1 (Participant)
    participant N2 as Node 2 (Participant)
    participant N3 as Node 3 (Participant)

    Coor->>N1: Prepare Transaction (Write WAL)
    Coor->>N2: Prepare Transaction (Write WAL)
    Coor->>N3: Prepare Transaction (Write WAL)
    N1-->>Coor: Vote Yes
    N2-->>Coor: Vote Yes
    N3-->>Coor: Vote No (Timeout / Lock Conflict)
    Note over Coor: Quorum check (Needs 2/3 votes)
    Coor->>N1: Commit Transaction
    Coor->>N2: Commit Transaction
    Coor->>N3: Abort Transaction
```

---

### Consensus Leader Election
```mermaid
stateDiagram-v2
    Follower --> Candidate: Heartbeat timeout expires
    Candidate --> Candidate: Term increment, Vote for self
    Candidate --> Leader: Receives votes from quorum of nodes
    Candidate --> Follower: Discovers new leader / Higher term
    Leader --> Follower: Discovers higher term node
```

---

### Cluster Membership Ring
```mermaid
graph LR
    subgraph "Hash Ring (Virtual Nodes)"
        V1[Node 1 - Hash 0x1A2B] --> V2[Node 2 - Hash 0x5C6D]
        V2 --> V3[Node 3 - Hash 0x9E0F]
        V3 --> V1
    end
    Shard[User ID 'Bob'] -->|Hash = 0x4F12| Node2[Node 2: Assigned Owner]
```

---

### Backup & Restore flow
```mermaid
graph TD
    Backup[Backup request] --> Lock[Acquire Shared Locks on tables]
    Lock --> Archive[1. Copy catalog.json]
    Archive --> Archive2[2. Tar & Compress database files *.db to tar.gz]
    Archive2 --> Unlock[Release Shared Locks]
    
    Restore[Restore request] --> Clean[Clean Active data/ directories]
    Clean --> Extract[Extract gzipped tarball archive]
    Extract --> Verify[Run checks VERIFY DATABASE]
```

---

### Configuration Flow
```mermaid
graph TD
    Config[atlasdb.yaml] --> Loader[YAML Parser]
    Loader --> Validate[Validate ports, database dirs, page power-of-twos]
    Validate --> Init[Initialize Disk, BufferPool, WAL, Consensus layers]
```

---

## 2. Directory Structure
```
.
├── client/              # Official Go client driver
├── cmd/                 # CLI entry point launcher
├── configs/             # YAML configurations for clusters
├── docs/                # Design guides and Architecture Decision Records (ADRs)
├── examples/            # REST API client applications
├── benchmarks/          # Standard go test benchmarking
├── internal/
│   ├── catalog/         # Schema, users, and index metadata catalog
│   ├── cli/             # Interactive SQL prompt shell
│   ├── cluster/         # Consensus, sharding, and 2PC Coordinator
│   ├── config/          # Configuration schema validators
│   ├── executor/        # Query execution operators & expressions
│   ├── logger/          # Structured contextual slog logger
│   ├── ops/             # Backups, checkpointers, and maintenance
│   ├── security/        # Salted password authentication & session tokens
│   ├── storage/         # Slotted pages, buffer pool cache, disk managers, B+ Trees
│   └── tx/              # Lock manager, WAL, ARIES recovery, MVCC snapshot visibility
├── Dockerfile           # Multi-stage container compilation
├── docker-compose.yml   # Multi-node orchestration
├── Makefile             # Compile, clean, test, and run tooling
└── go.mod               # Module descriptor
```

---

## 3. Supported SQL Statements
- **DDL**: `CREATE DATABASE`, `DROP DATABASE`, `CREATE TABLE`, `DROP TABLE`, `CREATE INDEX`, `DROP INDEX`, `ALTER TABLE` (`ADD COLUMN`, `DROP COLUMN`).
- **DML**: `INSERT INTO`, `UPDATE ... SET`, `DELETE FROM`, `TRUNCATE TABLE`.
- **DQL**: `SELECT ... FROM ... JOIN ... ON ... WHERE ... ORDER BY ... LIMIT ... OFFSET`.
- **Transactions**: `BEGIN`, `COMMIT`, `ROLLBACK`.
- **DCL & Security**: `CREATE USER`, `DROP USER`, `CREATE ROLE`, `DROP ROLE`, `GRANT`, `REVOKE`.
- **Diagnostics**: `EXPLAIN`, `VERIFY DATABASE`, `CHECKSUM DATABASE`.

---

## 4. Quick Start

### 1. Build and Run Single Node on the Host
Verify you have Go 1.22+ installed:
```bash
make build
./bin/atlasdb start --config ./configs/atlasdb.yaml
```

To connect to the database locally using the interactive shell:
```bash
./bin/atlasdb sql --config ./configs/atlasdb.yaml
```

### 2. Run Replicated Cluster using Docker Compose
Start a 3-node local cluster with independent sharding networks:
```bash
make docker-up
```

Launch the SQL command prompt inside the Node 1 container:
```bash
docker compose exec -it node1 atlasdb sql
```

---

## 5. Contributing & Community Guidelines
Please consult [CONTRIBUTING.md](CONTRIBUTING.md) for coding styles, [SECURITY.md](SECURITY.md) to report vulnerabilities, and [LICENSE](LICENSE) for terms of use (MIT).
