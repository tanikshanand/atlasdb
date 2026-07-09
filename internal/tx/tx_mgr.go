package tx

import (
	"sync"
	"sync/atomic"
)

type LogWriter interface {
	WriteLog(recordType string, txID int64, details string) (uint64, error)
}

type TxManager struct {
	nextTxID  int64
	activeTxs map[int64]*Transaction
	commitTxs map[int64]bool
	wal       LogWriter
	mu        sync.RWMutex
}

func NewTxManager(wal LogWriter) *TxManager {
	return &TxManager{
		nextTxID:  1,
		activeTxs: make(map[int64]*Transaction),
		commitTxs: make(map[int64]bool),
		wal:       wal,
	}
}

func (tm *TxManager) Begin(isolation string) *Transaction {
	tm.mu.Lock()
	defer tm.mu.Unlock()

	id := atomic.AddInt64(&tm.nextTxID, 1) - 1

	// Capture active snapshot
	activeSnapshot := make(map[int64]bool)
	for activeID := range tm.activeTxs {
		activeSnapshot[activeID] = true
	}

	tx := NewTransaction(id, isolation, activeSnapshot, tm)
	tm.activeTxs[id] = tx

	if tm.wal != nil {
		_, _ = tm.wal.WriteLog("BEGIN", id, "")
	}

	return tx
}

func (tm *TxManager) Commit(tx *Transaction) error {
	tm.mu.Lock()
	defer tm.mu.Unlock()

	tx.mu.Lock()
	tx.State = Committed
	tx.mu.Unlock()

	delete(tm.activeTxs, tx.ID)
	tm.commitTxs[tx.ID] = true

	if tm.wal != nil {
		_, _ = tm.wal.WriteLog("COMMIT", tx.ID, "")
	}

	return nil
}

func (tm *TxManager) Abort(tx *Transaction) error {
	tm.mu.Lock()
	defer tm.mu.Unlock()

	tx.mu.Lock()
	tx.State = Aborted
	tx.mu.Unlock()

	delete(tm.activeTxs, tx.ID)

	if tm.wal != nil {
		_, _ = tm.wal.WriteLog("ABORT", tx.ID, "")
	}

	return nil
}

func (tm *TxManager) IsCommitted(txID int64) bool {
	tm.mu.RLock()
	defer tm.mu.RUnlock()
	return tm.commitTxs[txID]
}

func (tm *TxManager) AddCommittedTx(txID int64) {
	tm.mu.Lock()
	defer tm.mu.Unlock()
	tm.commitTxs[txID] = true
}

func (tm *TxManager) SetNextTxID(id int64) {
	atomic.StoreInt64(&tm.nextTxID, id)
}
