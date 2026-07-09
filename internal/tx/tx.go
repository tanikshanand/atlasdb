package tx

import (
	"sync"
)

type TxState string

const (
	Active    TxState = "ACTIVE"
	Committed TxState = "COMMITTED"
	Aborted   TxState = "ABORTED"
)

type StateChecker interface {
	IsCommitted(txID int64) bool
}

type Transaction struct {
	ID          int64
	State       TxState
	Isolation   string                 // "Read Committed" or "Repeatable Read"
	ActiveTxSet map[int64]bool         // Snapshot of active transactions when this transaction started
	Savepoints  map[string]interface{} // Map of savepoint names to execution markers/savepoints
	checker     StateChecker
	mu          sync.RWMutex
}

func NewTransaction(id int64, isolation string, activeSet map[int64]bool, checker StateChecker) *Transaction {
	return &Transaction{
		ID:          id,
		State:       Active,
		Isolation:   isolation,
		ActiveTxSet: activeSet,
		Savepoints:  make(map[string]interface{}),
		checker:     checker,
	}
}

// IsVisible checks the visibility of a row version using standard PostgreSQL MVCC visibility rules.
func (t *Transaction) IsVisible(xmin int64, xmax int64) bool {
	t.mu.RLock()
	defer t.mu.RUnlock()

	// 1. Check xmin (creation transaction)
	if xmin == t.ID {
		// Row created by current transaction itself is always visible (unless deleted later)
		return t.checkXmax(xmax)
	}

	if t.checker == nil || !t.checker.IsCommitted(xmin) {
		// Row created by uncommitted/aborted transaction is invisible
		return false
	}

	// For Repeatable Read (Snapshot Isolation), verify if xmin committed before current tx started
	if t.Isolation == "Repeatable Read" {
		if t.ActiveTxSet[xmin] || xmin > t.ID {
			return false
		}
	}

	// 2. Check xmax (deletion transaction)
	return t.checkXmax(xmax)
}

func (t *Transaction) checkXmax(xmax int64) bool {
	if xmax == 0 {
		// Row was never deleted
		return true
	}

	if xmax == t.ID {
		// Row deleted by current transaction itself is invisible
		return false
	}

	if t.checker == nil || !t.checker.IsCommitted(xmax) {
		// Row deleted by uncommitted/aborted transaction: deletion is not visible (so row remains visible)
		return true
	}

	// For Repeatable Read, check if deletion transaction committed before current tx started
	if t.Isolation == "Repeatable Read" {
		if t.ActiveTxSet[xmax] || xmax > t.ID {
			return true // deletion occurred after snapshot start: row remains visible
		}
	}

	// Deletion committed: row is invisible
	return false
}
