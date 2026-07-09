package disk

import (
	"fmt"
	"os"
	"path/filepath"
	"sync"
)

type DiskManager struct {
	mu        sync.RWMutex
	openFiles map[string]*os.File
}

func NewDiskManager() *DiskManager {
	return &DiskManager{
		openFiles: make(map[string]*os.File),
	}
}

func (dm *DiskManager) getOpenFile(filename string) (*os.File, error) {
	dm.mu.Lock()
	defer dm.mu.Unlock()

	if f, ok := dm.openFiles[filename]; ok {
		return f, nil
	}

	// Ensure directory exists
	dir := filepath.Dir(filename)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return nil, err
	}

	f, err := os.OpenFile(filename, os.O_RDWR|os.O_CREATE, 0644)
	if err != nil {
		return nil, fmt.Errorf("failed to open file %s: %w", filename, err)
	}

	dm.openFiles[filename] = f
	return f, nil
}

func (dm *DiskManager) ReadPage(filename string, pageID int32, pageData []byte) error {
	f, err := dm.getOpenFile(filename)
	if err != nil {
		return err
	}

	offset := int64(pageID) * int64(len(pageData))
	n, err := f.ReadAt(pageData, offset)
	if err != nil && n < len(pageData) {
		return fmt.Errorf("failed to read page %d from %s: %w", pageID, filename, err)
	}
	return nil
}

func (dm *DiskManager) WritePage(filename string, pageID int32, pageData []byte) error {
	f, err := dm.getOpenFile(filename)
	if err != nil {
		return err
	}

	offset := int64(pageID) * int64(len(pageData))
	_, err = f.WriteAt(pageData, offset)
	if err != nil {
		return fmt.Errorf("failed to write page %d to %s: %w", pageID, filename, err)
	}
	return nil
}

func (dm *DiskManager) AllocatePage(filename string, pageSize int) (int32, error) {
	f, err := dm.getOpenFile(filename)
	if err != nil {
		return -1, err
	}

	info, err := f.Stat()
	if err != nil {
		return -1, err
	}

	size := info.Size()
	pageID := int32(size / int64(pageSize))

	// Zero-fill the new page on disk
	zeroPage := make([]byte, pageSize)
	offset := int64(pageID) * int64(pageSize)
	_, err = f.WriteAt(zeroPage, offset)
	if err != nil {
		return -1, fmt.Errorf("failed to allocate page %d: %w", pageID, err)
	}

	return pageID, nil
}

func (dm *DiskManager) GetNumPages(filename string, pageSize int) (int32, error) {
	f, err := dm.getOpenFile(filename)
	if err != nil {
		return 0, err
	}

	info, err := f.Stat()
	if err != nil {
		return 0, err
	}

	return int32(info.Size() / int64(pageSize)), nil
}

func (dm *DiskManager) CloseFile(filename string) error {
	dm.mu.Lock()
	defer dm.mu.Unlock()

	if f, ok := dm.openFiles[filename]; ok {
		delete(dm.openFiles, filename)
		return f.Close()
	}
	return nil
}

func (dm *DiskManager) CloseAll() error {
	dm.mu.Lock()
	defer dm.mu.Unlock()

	var firstErr error
	for name, f := range dm.openFiles {
		if err := f.Close(); err != nil && firstErr == nil {
			firstErr = err
		}
		delete(dm.openFiles, name)
	}
	return firstErr
}
