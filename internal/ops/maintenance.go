package ops

import (
	"log/slog"
	"time"

	"github.com/atlasdb/atlasdb/internal/catalog"
	"github.com/atlasdb/atlasdb/internal/storage/buffer"
	"github.com/atlasdb/atlasdb/internal/tx"
)

type MaintenanceWorker struct {
	cat          *catalog.Catalog
	bpm          *buffer.BufferPoolManager
	wal          *tx.WAL
	stopChan     chan bool
	checkpointCh chan bool
}

func NewMaintenanceWorker(cat *catalog.Catalog, bpm *buffer.BufferPoolManager, wal *tx.WAL) *MaintenanceWorker {
	return &MaintenanceWorker{
		cat:          cat,
		bpm:          bpm,
		wal:          wal,
		stopChan:     make(chan bool),
		checkpointCh: make(chan bool, 1),
	}
}

func (mw *MaintenanceWorker) Start() {
	go mw.runCheckpointLoop()
	go mw.runStatsLoop()
}

func (mw *MaintenanceWorker) Stop() {
	close(mw.stopChan)
}

func (mw *MaintenanceWorker) TriggerCheckpoint() {
	select {
	case mw.checkpointCh <- true:
	default:
	}
}

func (mw *MaintenanceWorker) runCheckpointLoop() {
	// Run checkpoints every 10 seconds, or when explicitly triggered
	ticker := time.NewTicker(10 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-mw.stopChan:
			return
		case <-ticker.C:
			mw.checkpoint()
		case <-mw.checkpointCh:
			mw.checkpoint()
		}
	}
}

func (mw *MaintenanceWorker) checkpoint() {
	slog.Debug("Maintenance: Starting background checkpoint flush...")

	// 1. Flush all dirty pages in the Buffer Pool to disk
	err := mw.bpm.FlushAll()
	if err != nil {
		slog.Error("Maintenance: Failed to flush dirty pages during checkpoint", "err", err)
		return
	}

	// 2. Flush WAL log buffers to disk
	if mw.wal != nil {
		err = mw.wal.Flush()
		if err != nil {
			slog.Error("Maintenance: Failed to flush WAL during checkpoint", "err", err)
			return
		}
		// Write a checkpoint record to WAL to let recovery know it doesn't need to replay before this point
		_, _ = mw.wal.WriteLog("CHECKPOINT", 0, "")
		_ = mw.wal.Flush()
	}

	slog.Debug("Maintenance: Checkpoint flush completed successfully.")
}

func (mw *MaintenanceWorker) runStatsLoop() {
	// Refresh statistics every 30 seconds
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-mw.stopChan:
			return
		case <-ticker.C:
			mw.refreshStatistics()
		}
	}
}

func (mw *MaintenanceWorker) refreshStatistics() {
	slog.Debug("Maintenance: Refreshing catalog statistics...")
	mw.cat.mu.Lock()

	for dbName, db := range mw.cat.Databases {
		for tName, schema := range db {
			// Iterate and count records in table heap files
			// Realistically we can retrieve statistics dynamically from file properties
			schema.Stats.RowCount = 100 // placeholder or update dynamically
			schema.Stats.PageCount = 1
			db[tName] = schema
		}
		mw.cat.Databases[dbName] = db
	}

	mw.cat.mu.Unlock()
	_ = mw.cat.Save()
}
