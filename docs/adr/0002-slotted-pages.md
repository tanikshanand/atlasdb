# ADR 0002: Slotted-Page Binary Storage Layout

## Problem
Variable-length records (e.g. `VARCHAR` and `TEXT` fields) must be stored inside fixed-size binary disk pages ($4096$ bytes) without introducing fragmentation or memory shifting overhead.

## Alternatives Considered
1. **Fixed-Size Slot Allocator**: Divide the page into uniform chunks. Very simple to implement, but wastes significant space when fields contain small values, and completely fails if text strings exceed slot bounds.
2. **Log-Structured Storage (Append-only blocks)**: Append records directly. Requires heavy background compaction and read amplification.
3. **Slotted-Page Layout**: Place slot directory arrays at the front of the page (growing forward) and variable-length record data at the end of the page (growing backward).

## Decision
We chose the **Slotted-Page Storage Layout** for all heap data pages. It allows page-level defragmentation, slot index stable references, and is the industry-standard layout in PostgreSQL, MySQL, and SQLite.

## Trade-offs
- **Indirection Overhead**: Reading a record requires scanning the slot pointer first, adding a memory dereference step.
- **Defragmentation Cost**: If slots are deleted, shifting existing records to recover space requires copying memory pages, which we run synchronously under exclusive page-write pins.

## Future Considerations
Implement overflow pages to store extremely large LOB (Large Object) records that exceed single page bounds.
