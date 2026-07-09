# AtlasDB — Deep-Dive System Architecture & Component Lifecycles

This document provides a technical walkthrough of AtlasDB's internal subsystems and execution lifecycles.

---

## 1. Query Engine & Compilation

### SQL Query Pipeline
Translates incoming SQL query strings into optimized physical execution operators.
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

## 2. Transaction Engine & Concurrency Control

### Transaction Lifecycle (2PL & 2PC)
Visualizes local and distributed lock allocations and transaction commit states.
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

### MVCC Version Visibility Rules
Verifies visibility parameters of slotted page records based on read-snapshots.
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

## 3. Durability & Recovery Subsystems

### Write-Ahead Logging (WAL) Sequence
Guarantees that WAL log segments are flushed to disk before in-memory page blocks are modified.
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

### ARIES Crash Recovery Stages
Restores storage integrity and transaction safety on system restarts.
```mermaid
graph TD
    Start[System Restart] --> Analysis[1. Analysis Phase: Scan WAL forward from Checkpoint]
    Analysis -->|Identify Dirty Pages & Active Txs| Redo[2. Redo Phase: Repeat History forward from minimum recLSN]
    Redo -->|Reapply page writes| Undo[3. Undo Phase: Scan WAL backward from end]
    Undo -->|Rollback uncommitted transactions| Active[Database open for concurrent queries]
```

---

## 4. Storage Engine Internals

### Buffer Pool Frame Allocations
Maintains active page frames in memory using an LRU eviction scheduler.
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

### Slotted Page Binary Layout
Visualizes slot allocations and variable-length record regions.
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

### B+ Tree Index Structure
Maps internal search routing pages to leaf elements holding RIDs.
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

## 5. Distributed Layer & Consensus

### Distributed Query Execution
Demonstrates query scatter-gather mechanics across cluster partitions.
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

### Replication Flow (Quorum writes)
Coordinates transactional updates across participants using Two-Phase Commit.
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

### Consensus Leader Election
```mermaid
stateDiagram-v2
    Follower --> Candidate: Heartbeat timeout expires
    Candidate --> Candidate: Term increment, Vote for self
    Candidate --> Leader: Receives votes from quorum of nodes
    Candidate --> Follower: Discovers new leader / Higher term
    Leader --> Follower: Discovers higher term node
```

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

## 6. Operations & Config Flow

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

### Configuration Flow
```mermaid
graph TD
    Config[atlasdb.yaml] --> Loader[YAML Parser]
    Loader --> Validate[Validate ports, database dirs, page power-of-twos]
    Validate --> Init[Initialize Disk, BufferPool, WAL, Consensus layers]
```
