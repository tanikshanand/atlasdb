package executor

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/atlasdb/atlasdb/internal/catalog"
	"github.com/atlasdb/atlasdb/internal/ops"
	"github.com/atlasdb/atlasdb/internal/storage/buffer"
	"github.com/atlasdb/atlasdb/internal/storage/disk"
	"github.com/atlasdb/atlasdb/internal/storage/index"
	"github.com/atlasdb/atlasdb/internal/tx"
)

func TestExecutorIntegration(t *testing.T) {
	tmpDir, err := os.MkdirTemp("", "atlasdb_integration_test")
	if err != nil {
		t.Fatalf("failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tmpDir)

	// 1. Initialize DB Subsystems
	dm := disk.NewDiskManager()
	defer dm.CloseAll()

	bpm := buffer.NewBufferPoolManager(dm, 32, 4096)
	im := index.NewIndexManager(bpm, tmpDir)

	cat, err := catalog.LoadCatalog(tmpDir)
	if err != nil {
		t.Fatalf("failed to load catalog: %v", err)
	}

	wal, _ := tx.NewWAL(tmpDir)
	defer wal.Close()

	tm := tx.NewTxManager(wal)
	lm := tx.NewLockManager()

	engine := NewExecutorEngine(cat, bpm, im, tm, lm, 4096)

	// 2. Create Database & Use it
	_ = cat.CreateDatabase("testdb")
	_ = cat.UseDatabase("testdb")

	// 3. Create Table
	cols := []catalog.Column{
		{Name: "id", Type: catalog.TypeInteger, IsPrimaryKey: true, IsNullable: false},
		{Name: "name", Type: catalog.TypeText, IsNullable: false},
		{Name: "age", Type: catalog.TypeInteger, IsNullable: true},
	}
	err = cat.CreateTable("testdb", "users", cols)
	if err != nil {
		t.Fatalf("failed to create table schema: %v", err)
	}

	filename := filepath.Join(tmpDir, "testdb", "users.db")
	p, err := bpm.NewPage(filename)
	if err != nil {
		t.Fatalf("failed to initialize table page file: %v", err)
	}
	_ = bpm.UnpinPage(filename, p.ID, true)

	// Create PK index metadata and index structures
	_ = cat.AddIndex("testdb", "users", "pk_id", "id")

	// 4. Test CRUD executions
	tx1 := tm.Begin("Read Committed")

	// Insert row
	insertPlan := &PhysicalInsert{
		TableName: "users",
		Columns:   []string{"id", "name", "age"},
		Values: [][]ast.Expression{
			{
				&ast.Literal{Type: catalog.TypeInteger, Val: "1"},
				&ast.Literal{Type: catalog.TypeText, Val: "Alice"},
				&ast.Literal{Type: catalog.TypeInteger, Val: "30"},
			},
		},
	}

	res, err := engine.Execute(insertPlan, tx1)
	if err != nil {
		t.Fatalf("insert failed: %v", err)
	}
	if len(res.Rows) != 1 || res.Rows[0][0] != "1" {
		t.Errorf("expected 1 row affected, got %v", res.Rows)
	}

	// Verify duplicate primary key constraint fails
	_, err = engine.Execute(insertPlan, tx1)
	if err == nil {
		t.Error("expected duplicate primary key constraint error, got nil")
	}

	// Verify NOT NULL constraint fails
	nullInsertPlan := &PhysicalInsert{
		TableName: "users",
		Columns:   []string{"id", "name"},
		Values: [][]ast.Expression{
			{
				&ast.Literal{Type: catalog.TypeInteger, Val: "2"},
				&ast.Literal{IsNil: true}, // name is NOT NULL
			},
		},
	}
	_, err = engine.Execute(nullInsertPlan, tx1)
	if err == nil {
		t.Error("expected NOT NULL constraint failure, got nil")
	}

	_ = tm.Commit(tx1)

	// Flush dirty pages to verify integrity on disk
	_ = bpm.FlushAll()

	// 5. Test Hot Backup and Restore
	backupManager := ops.NewBackupManager(tmpDir)
	backupPath := filepath.Join(tmpDir, "backup.tar.gz")

	err = backupManager.CreateBackup(backupPath)
	if err != nil {
		t.Fatalf("backup failed: %v", err)
	}

	// Truncate table data to verify empty state
	truncatePlan := &PhysicalTruncateTable{TableName: "users"}
	_, err = engine.Execute(truncatePlan, nil)
	if err != nil {
		t.Fatalf("truncate failed: %v", err)
	}

	// Verify empty database scan
	scanPlan := &PhysicalTableScan{TableName: "users"}
	res, _ = engine.Execute(scanPlan, nil)
	if len(res.Rows) != 0 {
		t.Errorf("expected 0 rows after truncate, got %d", len(res.Rows))
	}

	// Close all files before restore
	_ = dm.CloseAll()

	// Restore from backup
	err = backupManager.RestoreBackup(backupPath)
	if err != nil {
		t.Fatalf("restore failed: %v", err)
	}

	// Re-load catalog after restore
	cat2, err := catalog.LoadCatalog(tmpDir)
	if err != nil {
		t.Fatalf("failed to reload catalog: %v", err)
	}
	_ = cat2.UseDatabase("testdb")

	// Verify restored data is visible
	engine2 := NewExecutorEngine(cat2, bpm, im, tm, lm, 4096)
	res, err = engine2.Execute(scanPlan, nil)
	if err != nil {
		t.Fatalf("table scan failed after restore: %v", err)
	}
	if len(res.Rows) != 1 || res.Rows[0][1] != "Alice" {
		t.Errorf("restored records data mismatch: %v", res.Rows)
	}

	// 6. Verify storage integrity checks
	verifyRes, err := engine2.VerifyIntegrity()
	if err != nil {
		t.Fatalf("integrity verification failed: %v", err)
	}
	if len(verifyRes.Rows) == 0 || verifyRes.Rows[0][1] != "OK" {
		t.Errorf("expected integrity status OK, got %v", verifyRes.Rows)
	}
}
