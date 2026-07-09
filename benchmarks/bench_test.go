package benchmarks

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/atlasdb/atlasdb/internal/storage/buffer"
	"github.com/atlasdb/atlasdb/internal/storage/disk"
	"github.com/atlasdb/atlasdb/internal/storage/index"
	"github.com/atlasdb/atlasdb/internal/storage/record"
)

func BenchmarkBPlusTreeInsert(b *testing.B) {
	tmpDir, err := os.MkdirTemp("", "atlasdb_bench")
	if err != nil {
		b.Fatalf("failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tmpDir)

	dm := disk.NewDiskManager()
	defer dm.CloseAll()
	bpm := buffer.NewBufferPoolManager(dm, 1000, 4096)

	idxPath := filepath.Join(tmpDir, "bench.idx")
	tree, err := index.NewBPlusTree(bpm, idxPath)
	if err != nil {
		b.Fatalf("failed to initialize B+ Tree: %v", err)
	}

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		rid := record.RID{PageID: int32(i / 10), SlotID: int32(i % 10)}
		err := tree.Insert(int64(i), rid)
		if err != nil {
			b.Fatalf("insert failed at iteration %d: %v", i, err)
		}
	}
}

func BenchmarkBufferPoolPageFetch(b *testing.B) {
	tmpDir, err := os.MkdirTemp("", "atlasdb_bench_bpm")
	if err != nil {
		b.Fatalf("failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tmpDir)

	dm := disk.NewDiskManager()
	defer dm.CloseAll()
	bpm := buffer.NewBufferPoolManager(dm, 100, 4096)

	filename := filepath.Join(tmpDir, "bench_data.db")
	// Pre-create pages
	for i := 0; i < 50; i++ {
		p, err := bpm.NewPage(filename)
		if err != nil {
			b.Fatalf("failed to create page: %v", err)
		}
		_ = bpm.UnpinPage(filename, p.ID, true)
	}

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		pageID := int32(i % 50)
		p, err := bpm.FetchPage(filename, pageID)
		if err != nil {
			b.Fatalf("fetch page failed: %v", err)
		}
		_ = bpm.UnpinPage(filename, p.ID, false)
	}
}
