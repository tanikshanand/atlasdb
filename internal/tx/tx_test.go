package tx

import (
	"testing"
	"time"
)

type MockStateChecker struct {
	committed map[int64]bool
}

func (m *MockStateChecker) IsCommitted(txID int64) bool {
	return m.committed[txID]
}

func TestMVCCVisibility(t *testing.T) {
	checker := &MockStateChecker{
		committed: map[int64]bool{
			10: true,  // Committed before
			20: false, // Active / Uncommitted
		},
	}

	// Transaction 30 starting with snapshot active transaction set containing {20}
	activeSet := map[int64]bool{20: true}
	tx30 := NewTransaction(30, "Repeatable Read", activeSet, checker)

	// Case 1: Row created by committed transaction 10
	if !tx30.IsVisible(10, 0) {
		t.Error("expected row created by committed transaction 10 to be visible")
	}

	// Case 2: Row created by active transaction 20
	if tx30.IsVisible(20, 0) {
		t.Error("expected row created by active transaction 20 to be invisible")
	}

	// Case 3: Row created by 10 and deleted by active 20
	if !tx30.IsVisible(10, 20) {
		t.Error("expected row deleted by active transaction 20 to remain visible")
	}

	// Case 4: Row created by 30 (self)
	if !tx30.IsVisible(30, 0) {
		t.Error("expected row created by self to be visible")
	}
}

func TestLockManagerDeadlock(t *testing.T) {
	lm := NewLockManager()

	// Simulate lock acquisitions
	// Tx 1 holds lock on A, wants B
	// Tx 2 holds lock on B, wants A
	err := lm.Acquire(1, "A", LockExclusive, 100*time.Millisecond)
	if err != nil {
		t.Fatalf("failed lock acquisition: %v", err)
	}

	err = lm.Acquire(2, "B", LockExclusive, 100*time.Millisecond)
	if err != nil {
		t.Fatalf("failed lock acquisition: %v", err)
	}

	// Let Tx 1 ask for B in background
	go func() {
		_ = lm.Acquire(1, "B", LockExclusive, 500*time.Millisecond)
	}()

	// Sleep briefly to ensure Tx 1 request registers in queue
	time.Sleep(20 * time.Millisecond)

	// Now Tx 2 asks for A, creating a cycle Tx1 -> Tx2 -> Tx1.
	// Youngest (Tx 2) should be picked as victim and immediately aborted.
	err = lm.Acquire(2, "A", LockExclusive, 500*time.Millisecond)
	if err == nil {
		t.Error("expected deadlock error, got nil")
	}
}
