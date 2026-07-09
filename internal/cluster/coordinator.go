package cluster

import (
	"fmt"
	"log/slog"
	"sync"

	"github.com/atlasdb/atlasdb/internal/storage/record"
)

type Coordinator struct {
	mm *MembershipManager
	sm *ShardManager
}

func NewCoordinator(mm *MembershipManager, sm *ShardManager) *Coordinator {
	return &Coordinator{
		mm: mm,
		sm: sm,
	}
}

// Coordinate2PC coordinates a Two-Phase Commit transaction across participant nodes
func (c *Coordinator) Coordinate2PC(txID int64, tableName string, writeMap map[string][][]record.Value) error {
	slog.Info("Starting 2PC Phase 1 (Prepare)", "tx_id", txID, "participants_count", len(writeMap))

	// Phase 1: Prepare
	var wg sync.WaitGroup
	voteChan := make(chan bool, len(writeMap))
	nodeList := c.mm.GetNodes()

	for nodeID, records := range writeMap {
		var addr string
		for _, n := range nodeList {
			if n.ID == nodeID {
				addr = n.Address
				break
			}
		}

		if addr == "" {
			return fmt.Errorf("participant node %s address not found", nodeID)
		}

		wg.Add(1)
		go func(node string, destAddr string, recs [][]record.Value) {
			defer wg.Done()
			var reply PrecommitReply
			err := SendRPC(destAddr, "Precommit", PrecommitArgs{
				TxID:      txID,
				TableName: tableName,
				Records:   recs,
			}, &reply)

			if err != nil || !reply.VoteCommit {
				slog.Warn("2PC: Node voted ABORT", "node", node, "tx_id", txID, "err", err, "reason", reply.Reason)
				voteChan <- false
			} else {
				voteChan <- true
			}
		}(nodeID, addr, records)
	}

	wg.Wait()
	close(voteChan)

	// Assess votes
	allCommit := true
	for vote := range voteChan {
		if !vote {
			allCommit = false
		}
	}

	// Phase 2: Commit or Abort
	if allCommit {
		slog.Info("2PC: All nodes voted COMMIT, broadcasting commits", "tx_id", txID)
		c.broadcast2PC("Commit", txID, writeMap)
		return nil
	} else {
		slog.Warn("2PC: Vote failed, broadcasting aborts", "tx_id", txID)
		c.broadcast2PC("Abort", txID, writeMap)
		return fmt.Errorf("transaction 2PC prepare failed, rolled back")
	}
}

func (c *Coordinator) broadcast2PC(method string, txID int64, writeMap map[string][][]record.Value) {
	var wg sync.WaitGroup
	nodeList := c.mm.GetNodes()

	for nodeID := range writeMap {
		var addr string
		for _, n := range nodeList {
			if n.ID == nodeID {
				addr = n.Address
				break
			}
		}

		if addr == "" {
			continue
		}

		wg.Add(1)
		go func(destAddr string) {
			defer wg.Done()
			if method == "Commit" {
				var reply CommitReply
				_ = SendRPC(destAddr, "Commit", CommitArgs{TxID: txID}, &reply)
			} else {
				var reply AbortReply
				_ = SendRPC(destAddr, "Abort", AbortArgs{TxID: txID}, &reply)
			}
		}(addr)
	}
	wg.Wait()
}
