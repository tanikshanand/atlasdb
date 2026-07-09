package index

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/atlasdb/atlasdb/internal/storage/buffer"
	"github.com/atlasdb/atlasdb/internal/storage/disk"
	"github.com/atlasdb/atlasdb/internal/storage/record"
)

func TestBPlusTreeInsertAndRange(t *testing.T) {
	tmpDir, err := os.MkdirTemp("", "atlasdb_btree_test")
	if err != nil {
		t.Fatalf("failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tmpDir)

	dm := disk.NewDiskManager()
	defer dm.CloseAll()
	bpm := buffer.NewBufferPoolManager(dm, 10, 4096)

	idxPath := filepath.Join(tmpDir, "test.idx")
	tree, err := NewBPlusTree(bpm, idxPath)
	if err != nil {
		t.Fatalf("failed to create B+ Tree: %v", err)
	}

	// Insert elements to trigger splits (MaxKeys is 40)
	for i := int64(1); i <= 100; i++ {
		rid := record.RID{PageID: int32(i), SlotID: int32(i * 2)}
		err := tree.Insert(i, rid)
		if err != nil {
			t.Fatalf("failed to insert key %d: %v", i, err)
		}
	}

	// Flush dirty pages to disk
	_ = bpm.FlushAll()

	// Verify point search
	rids, err := tree.Search(50)
	if err != nil {
		t.Fatalf("failed search key 50: %v", err)
	}
	if len(rids) != 1 || rids[0].PageID != 50 || rids[0].SlotID != 100 {
		t.Errorf("incorrect point search result: %v", rids)
	}

	// Verify range search
	rangeRIDs, err := tree.SearchRange(20, 30)
	if err != nil {
		t.Fatalf("failed range search: %v", err)
	}
	if len(rangeRIDs) != 11 {
		t.Errorf("expected 11 elements in range [20, 30], got %d", len(rangeRIDs))
	}
}
