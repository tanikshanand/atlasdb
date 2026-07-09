package tx

import (
	"context"
	"fmt"
	"sync"
	"time"
)

type LockType string

const (
	LockShared    LockType = "S"
	LockExclusive LockType = "X"
)

type LockRequest struct {
	TxID     int64
	Type     LockType
	Granted  chan bool
	Aborted  chan bool
	Resource string
}

type ResourceLock struct {
	Type          LockType
	Holders       map[int64]bool
	WaitingQueue []*LockRequest
}

type LockManager struct {
	mu           sync.Mutex
	locks        map[string]*ResourceLock
	txLocks      map[int64][]string // Map of TxID -> list of resources locked by it
	deadlockTick time.Duration
}

func NewLockManager() *LockManager {
	return &LockManager{
		locks:        make(map[string]*ResourceLock),
		txLocks:      make(map[int64][]string),
		deadlockTick: 50 * time.Millisecond,
	}
}

func (lm *LockManager) Acquire(txID int64, resource string, lType LockType, timeout time.Duration) error {
	lm.mu.Lock()

	resLock, exists := lm.locks[resource]
	if !exists {
		resLock = &ResourceLock{
			Type:    lType,
			Holders: map[int64]bool{txID: true},
		}
		lm.locks[resource] = resLock
		lm.txLocks[txID] = append(lm.txLocks[txID], resource)
		lm.mu.Unlock()
		return nil
	}

	// If already holding the same lock or upgrading S to X when sole holder
	if resLock.Holders[txID] {
		if resLock.Type == lType || (lType == LockExclusive && len(resLock.Holders) == 1) {
			resLock.Type = lType
			lm.mu.Unlock()
			return nil
		}
	}

	// Check compatibility
	canGrant := false
	if len(resLock.WaitingQueue) == 0 {
		if lType == LockShared && resLock.Type == LockShared {
			canGrant = true
		}
	}

	if canGrant {
		resLock.Holders[txID] = true
		lm.txLocks[txID] = append(lm.txLocks[txID], resource)
		lm.mu.Unlock()
		return nil
	}

	// Create request
	req := &LockRequest{
		TxID:     txID,
		Type:     lType,
		Granted:  make(chan bool, 1),
		Aborted:  make(chan bool, 1),
		Resource: resource,
	}
	resLock.WaitingQueue = append(resLock.WaitingQueue, req)

	// Build waits-for graph and detect deadlock before sleeping
	if lm.hasDeadlock() {
		// Remove request from queue and abort immediately
		lm.removeRequest(resource, req)
		lm.mu.Unlock()
		return fmt.Errorf("deadlock detected: aborting transaction %d", txID)
	}

	lm.mu.Unlock()

	// Wait for grant, timeout or abort
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	select {
	case <-req.Granted:
		return nil
	case <-req.Aborted:
		return fmt.Errorf("transaction aborted due to deadlock detection")
	case <-ctx.Done():
		// Timeout
		lm.mu.Lock()
		lm.removeRequest(resource, req)
		lm.mu.Unlock()
		return fmt.Errorf("lock timeout exceeded for resource: %s", resource)
	}
}

func (lm *LockManager) Release(txID int64, resource string) {
	lm.mu.Lock()
	defer lm.mu.Unlock()

	resLock, exists := lm.locks[resource]
	if !exists {
		return
	}

	delete(resLock.Holders, txID)

	// Clean tx resource lists
	resources := lm.txLocks[txID]
	for i, r := range resources {
		if r == resource {
			lm.txLocks[txID] = append(resources[:i], resources[i+1:]...)
			break
		}
	}

	if len(resLock.Holders) == 0 {
		lm.grantNext(resource)
	}
}

func (lm *LockManager) ReleaseAll(txID int64) {
	lm.mu.Lock()
	defer lm.mu.Unlock()

	resources := lm.txLocks[txID]
	for _, res := range resources {
		if resLock, exists := lm.locks[res]; exists {
			delete(resLock.Holders, txID)
			if len(resLock.Holders) == 0 {
				lm.grantNext(res)
			}
		}
	}
	delete(lm.txLocks, txID)
}

func (lm *LockManager) grantNext(resource string) {
	resLock := lm.locks[resource]
	if len(resLock.WaitingQueue) == 0 {
		delete(lm.locks, resource)
		return
	}

	// Check if we can grant the next set of requests
	first := resLock.WaitingQueue[0]
	if first.Type == LockExclusive {
		resLock.Type = LockExclusive
		resLock.Holders[first.TxID] = true
		lm.txLocks[first.TxID] = append(lm.txLocks[first.TxID], resource)
		resLock.WaitingQueue = resLock.WaitingQueue[1:]
		first.Granted <- true
	} else {
		// Grant all contiguous shared requests
		resLock.Type = LockShared
		var grantedReqs []*LockRequest
		var remainingQueue []*LockRequest

		for _, req := range resLock.WaitingQueue {
			if req.Type == LockShared {
				resLock.Holders[req.TxID] = true
				lm.txLocks[req.TxID] = append(lm.txLocks[req.TxID], resource)
				grantedReqs = append(grantedReqs, req)
			} else {
				remainingQueue = append(remainingQueue, req)
			}
		}

		resLock.WaitingQueue = remainingQueue
		for _, req := range grantedReqs {
			req.Granted <- true
		}
	}
}

func (lm *LockManager) removeRequest(resource string, req *LockRequest) {
	if resLock, exists := lm.locks[resource]; exists {
		for i, r := range resLock.WaitingQueue {
			if r == req {
				resLock.WaitingQueue = append(resLock.WaitingQueue[:i], resLock.WaitingQueue[i+1:]...)
				break
			}
		}
	}
}

// Deadlock Detection Waits-For graph cycle analyzer
func (lm *LockManager) hasDeadlock() bool {
	// Build adjacency list: TxID -> set of TxIDs it is waiting for
	adj := make(map[int64]map[int64]bool)

	for resName, resLock := range lm.locks {
		if len(resLock.WaitingQueue) == 0 {
			continue
		}

		// Active holders
		holders := resLock.Holders

		// For each waiting request, it is waiting on all current holders
		for _, req := range resLock.WaitingQueue {
			if _, exists := adj[req.TxID]; !exists {
				adj[req.TxID] = make(map[int64]bool)
			}
			for holder := range holders {
				if holder != req.TxID {
					adj[req.TxID][holder] = true
				}
			}

			// In addition, if this is an Exclusive lock request, it also waits on previous Shared requests in the queue
			// To keep waits-for graphs simple, we map dependencies to holders only
		}
	}

	// Detect cycles using DFS
	visited := make(map[int64]int) // 0: unvisited, 1: visiting, 2: fully visited
	var hasCycle bool
	var path []int64

	var dfs func(node int64)
	dfs = func(node int64) {
		visited[node] = 1
		path = append(path, node)

		for neighbor := range adj[node] {
			if visited[neighbor] == 1 {
				hasCycle = true
				// We abort the youngest transaction (highest TxID) in the cycle path
				lm.abortVictim(path, neighbor)
				return
			} else if visited[neighbor] == 0 {
				dfs(neighbor)
				if hasCycle {
					return
				}
			}
		}

		path = path[:len(path)-1]
		visited[node] = 2
	}

	for txID := range adj {
		if visited[txID] == 0 {
			dfs(txID)
			if hasCycle {
				return true
			}
		}
	}

	return false
}

func (lm *LockManager) abortVictim(path []int64, cycleStart int64) {
	// Find index of cycleStart in path
	startIdx := -1
	for i, val := range path {
		if val == cycleStart {
			startIdx = i
			break
		}
	}

	if startIdx == -1 {
		return
	}

	cycle := path[startIdx:]

	// Find the youngest transaction (max TxID) in the cycle
	var victim int64 = -1
	for _, txID := range cycle {
		if txID > victim {
			victim = txID
		}
	}

	// Abort the victim request
	for _, resLock := range lm.locks {
		for _, req := range resLock.WaitingQueue {
			if req.TxID == victim {
				req.Aborted <- true
				return
			}
		}
	}
}
