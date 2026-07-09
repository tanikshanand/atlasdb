package buffer

import (
	"fmt"
	"sync"
	"time"

	"github.com/atlasdb/atlasdb/internal/storage/disk"
	"github.com/atlasdb/atlasdb/internal/storage/page"
)

type Frame struct {
	Page     *page.Page
	Filename string
	PinCount int
	IsDirty  bool
	LastUsed time.Time
}

type BufferPoolManager struct {
	dm        *disk.DiskManager
	pageSize  int
	frames    []*Frame
	pageTable map[string]int // key: "filename:pageID", val: frameIndex
	mu        sync.Mutex
}

func NewBufferPoolManager(dm *disk.DiskManager, poolSize, pageSize int) *BufferPoolManager {
	bpm := &BufferPoolManager{
		dm:        dm,
		pageSize:  pageSize,
		frames:    make([]*Frame, poolSize),
		pageTable: make(map[string]int),
	}
	for i := range bpm.frames {
		bpm.frames[i] = &Frame{}
	}
	return bpm
}

func (bpm *BufferPoolManager) makeKey(filename string, pageID int32) string {
	return fmt.Sprintf("%s:%d", filename, pageID)
}

func (bpm *BufferPoolManager) FetchPage(filename string, pageID int32) (*page.Page, error) {
	bpm.mu.Lock()
	defer bpm.mu.Unlock()

	key := bpm.makeKey(filename, pageID)
	if idx, ok := bpm.pageTable[key]; ok {
		frame := bpm.frames[idx]
		frame.PinCount++
		frame.LastUsed = time.Now()
		return frame.Page, nil
	}

	// Find victim frame
	victimIdx, err := bpm.findVictim()
	if err != nil {
		return nil, err
	}

	victim := bpm.frames[victimIdx]

	// If victim has page, evict it
	if victim.Page != nil {
		if victim.IsDirty {
			err := bpm.dm.WritePage(victim.Filename, victim.Page.ID, victim.Page.Data)
			if err != nil {
				return nil, fmt.Errorf("failed to write dirty page during eviction: %w", err)
			}
		}
		delete(bpm.pageTable, bpm.makeKey(victim.Filename, victim.Page.ID))
	}

	// Load new page
	newPage := page.NewPage(pageID, bpm.pageSize)
	err = bpm.dm.ReadPage(filename, pageID, newPage.Data)
	if err != nil {
		return nil, err
	}

	victim.Page = newPage
	victim.Filename = filename
	victim.PinCount = 1
	victim.IsDirty = false
	victim.LastUsed = time.Now()

	bpm.pageTable[key] = victimIdx
	return newPage, nil
}

func (bpm *BufferPoolManager) UnpinPage(filename string, pageID int32, isDirty bool) error {
	bpm.mu.Lock()
	defer bpm.mu.Unlock()

	key := bpm.makeKey(filename, pageID)
	idx, ok := bpm.pageTable[key]
	if !ok {
		return fmt.Errorf("page not in buffer pool: %d", pageID)
	}

	frame := bpm.frames[idx]
	if frame.PinCount <= 0 {
		return fmt.Errorf("page %d pin count already 0", pageID)
	}

	frame.PinCount--
	if isDirty {
		frame.IsDirty = true
	}
	return nil
}

func (bpm *BufferPoolManager) NewPage(filename string) (*page.Page, error) {
	bpm.mu.Lock()
	defer bpm.mu.Unlock()

	pageID, err := bpm.dm.AllocatePage(filename, bpm.pageSize)
	if err != nil {
		return nil, err
	}

	// Find victim frame
	victimIdx, err := bpm.findVictim()
	if err != nil {
		return nil, err
	}

	victim := bpm.frames[victimIdx]

	// Evict existing page if any
	if victim.Page != nil {
		if victim.IsDirty {
			err := bpm.dm.WritePage(victim.Filename, victim.Page.ID, victim.Page.Data)
			if err != nil {
				return nil, fmt.Errorf("failed to flush evicted page: %w", err)
			}
		}
		delete(bpm.pageTable, bpm.makeKey(victim.Filename, victim.Page.ID))
	}

	newPage := page.NewPage(pageID, bpm.pageSize)
	victim.Page = newPage
	victim.Filename = filename
	victim.PinCount = 1
	victim.IsDirty = true // newly created page is immediately dirty
	victim.LastUsed = time.Now()

	bpm.pageTable[bpm.makeKey(filename, pageID)] = victimIdx
	return newPage, nil
}

func (bpm *BufferPoolManager) FlushPage(filename string, pageID int32) error {
	bpm.mu.Lock()
	defer bpm.mu.Unlock()

	key := bpm.makeKey(filename, pageID)
	if idx, ok := bpm.pageTable[key]; ok {
		frame := bpm.frames[idx]
		if frame.IsDirty {
			err := bpm.dm.WritePage(filename, pageID, frame.Page.Data)
			if err != nil {
				return err
			}
			frame.IsDirty = false
		}
	}
	return nil
}

func (bpm *BufferPoolManager) FlushAll() error {
	bpm.mu.Lock()
	defer bpm.mu.Unlock()

	for _, frame := range bpm.frames {
		if frame.Page != nil && frame.IsDirty {
			err := bpm.dm.WritePage(frame.Filename, frame.Page.ID, frame.Page.Data)
			if err != nil {
				return err
			}
			frame.IsDirty = false
		}
	}
	return nil
}

func (bpm *BufferPoolManager) findVictim() (int, error) {
	// 1. Scan for empty frames first
	for i, f := range bpm.frames {
		if f.Page == nil {
			return i, nil
		}
	}

	// 2. LRU Scan among unpinned pages
	victimIdx := -1
	var oldest time.Time

	for i, f := range bpm.frames {
		if f.PinCount == 0 {
			if victimIdx == -1 || f.LastUsed.Before(oldest) {
				victimIdx = i
				oldest = f.LastUsed
			}
		}
	}

	if victimIdx == -1 {
		return -1, fmt.Errorf("buffer pool is fully pinned, no frames can be evicted")
	}

	return victimIdx, nil
}
