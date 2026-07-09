package tx

import (
	"encoding/binary"
	"fmt"
	"log/slog"
	"strconv"
	"strings"

	"github.com/atlasdb/atlasdb/internal/storage/buffer"
)

type RecoveryManager struct {
	wal *WAL
	bpm *buffer.BufferPoolManager
	tm  *TxManager
}

func NewRecoveryManager(wal *WAL, bpm *buffer.BufferPoolManager, tm *TxManager) *RecoveryManager {
	return &RecoveryManager{
		wal: wal,
		bpm: bpm,
		tm:  tm,
	}
}

// Recover performs ARIES-style Analysis, Redo, and Undo phases
func (rm *RecoveryManager) Recover() error {
	slog.Info("Starting ARIES crash recovery sequence...")

	iter, err := rm.wal.Iterator()
	if err != nil {
		return fmt.Errorf("failed to open WAL log for recovery: %w", err)
	}
	defer iter.Close()

	// 1. Analysis Phase
	activeTxs := make(map[int64]bool)
	committedTxs := make(map[int64]bool)

	for {
		rec, err := iter.Next()
		if err != nil {
			break
		}

		switch rec.Type {
		case "BEGIN":
			activeTxs[rec.TxID] = true
		case "COMMIT":
			delete(activeTxs, rec.TxID)
			committedTxs[rec.TxID] = true
			rm.tm.AddCommittedTx(rec.TxID)
		case "ABORT":
			delete(activeTxs, rec.TxID)
		}
	}
	slog.Info("Recovery: Analysis phase completed", "active_transactions_to_undo", len(activeTxs), "committed_transactions", len(committedTxs))

	// 2. Redo Phase (Repeats History)
	// Reset iterator
	_ = iter.Close()
	iter, err = rm.wal.Iterator()
	if err != nil {
		return err
	}

	for {
		rec, err := iter.Next()
		if err != nil {
			break
		}

		if rec.Type == "UPDATE" {
			// Update format in WAL: "filename:pageID:offset:oldHex:newHex"
			parts := strings.Split(rec.Details, "|")
			if len(parts) != 5 {
				continue
			}

			filename := parts[0]
			pageIDVal, _ := strconv.Atoi(parts[1])
			pageID := int32(pageIDVal)
			offset, _ := strconv.Atoi(parts[2])
			newBytes := []byte(parts[4])

			// Fetch page and write new bytes (Redo)
			p, err := rm.bpm.FetchPage(filename, pageID)
			if err == nil {
				// If page LSN is less than the logged LSN, apply update
				pageLSN := binary.BigEndian.Uint64(p.Data[5:])
				if pageLSN < rec.LSN {
					copy(p.Data[offset:], newBytes)
					binary.BigEndian.PutUint64(p.Data[5:], rec.LSN) // Update page LSN
					_ = rm.bpm.UnpinPage(filename, pageID, true)
				} else {
					_ = rm.bpm.UnpinPage(filename, pageID, false)
				}
			}
		}
	}
	slog.Info("Recovery: Redo phase completed")

	// 3. Undo Phase (Roll back active uncommitted transactions)
	// Iterate WAL backward to undo changes. For simplicity we can scan and collect updates of active transactions
	_ = iter.Close()
	iter, err = rm.wal.Iterator()
	if err != nil {
		return err
	}

	var updatesToUndo []LogRecord
	for {
		rec, err := iter.Next()
		if err != nil {
			break
		}
		if rec.Type == "UPDATE" && activeTxs[rec.TxID] {
			updatesToUndo = append(updatesToUndo, rec)
		}
	}

	// Undo from end to start (reverse chronological order)
	for i := len(updatesToUndo) - 1; i >= 0; i-- {
		rec := updatesToUndo[i]
		parts := strings.Split(rec.Details, "|")
		if len(parts) != 5 {
			continue
		}

		filename := parts[0]
		pageIDVal, _ := strconv.Atoi(parts[1])
		pageID := int32(pageIDVal)
		offset, _ := strconv.Atoi(parts[2])
		oldBytes := []byte(parts[3])

		p, err := rm.bpm.FetchPage(filename, pageID)
		if err == nil {
			copy(p.Data[offset:], oldBytes)
			// Write Abort compensation record to WAL if needed
			_ = rm.bpm.UnpinPage(filename, pageID, true)
		}
	}

	slog.Info("Recovery: Undo phase completed. Cluster database consistent.")

	// Flush recovered pages to disk
	return rm.bpm.FlushAll()
}
