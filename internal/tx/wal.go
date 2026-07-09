package tx

import (
	"encoding/binary"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
)

type LogRecord struct {
	LSN     uint64
	Type    string // "BEGIN", "COMMIT", "ABORT", "UPDATE", "CHECKPOINT"
	TxID    int64
	Details string
}

type WAL struct {
	mu         sync.Mutex
	file       *os.File
	nextLSN    uint64
	walPath    string
}

func NewWAL(dbDir string) (*WAL, error) {
	if err := os.MkdirAll(dbDir, 0755); err != nil {
		return nil, err
	}

	walPath := filepath.Join(dbDir, "wal.log")
	file, err := os.OpenFile(walPath, os.O_RDWR|os.O_CREATE|os.O_APPEND, 0644)
	if err != nil {
		return nil, fmt.Errorf("failed to open WAL file: %w", err)
	}

	// Determine next LSN by scanning existing records
	w := &WAL{
		file:    file,
		nextLSN: 1,
		walPath: walPath,
	}

	iter, err := w.Iterator()
	if err == nil {
		var lastLSN uint64
		for {
			rec, err := iter.Next()
			if err != nil {
				break
			}
			lastLSN = rec.LSN
		}
		w.nextLSN = lastLSN + 1
	}

	return w, nil
}

func (w *WAL) WriteLog(recordType string, txID int64, details string) (uint64, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	lsn := w.nextLSN
	w.nextLSN++

	typeBytes := []byte(recordType)
	detailBytes := []byte(details)

	// Calculate total size: lsn (8) + typeLen (4) + type (len) + txID (8) + detailLen (4) + detail (len)
	totalSize := 8 + 4 + len(typeBytes) + 8 + 4 + len(detailBytes)

	buf := make([]byte, 4+totalSize)
	binary.BigEndian.PutUint32(buf[0:], uint32(totalSize))
	binary.BigEndian.PutUint64(buf[4:], lsn)
	binary.BigEndian.PutUint32(buf[12:], uint32(len(typeBytes)))
	copy(buf[16:], typeBytes)
	offset := 16 + len(typeBytes)
	binary.BigEndian.PutUint64(buf[offset:], uint64(txID))
	binary.BigEndian.PutUint32(buf[offset+8:], uint32(len(detailBytes)))
	copy(buf[offset+12:], detailBytes)

	_, err := w.file.Write(buf)
	if err != nil {
		return 0, fmt.Errorf("failed to write WAL record: %w", err)
	}

	return lsn, nil
}

func (w *WAL) Flush() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.file.Sync()
}

func (w *WAL) Close() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.file.Close()
}

// WAL Iterator for Crash Recovery
type WALIterator struct {
	file   *os.File
	offset int64
}

func (w *WAL) Iterator() (*WALIterator, error) {
	file, err := os.Open(w.walPath)
	if err != nil {
		return nil, err
	}
	return &WALIterator{file: file, offset: 0}, nil
}

func (iter *WALIterator) Close() error {
	return iter.file.Close()
}

func (iter *WALIterator) Next() (LogRecord, error) {
	// Read total record size
	sizeBuf := make([]byte, 4)
	_, err := iter.file.ReadAt(sizeBuf, iter.offset)
	if err != nil {
		return LogRecord{}, err
	}
	totalSize := binary.BigEndian.Uint32(sizeBuf)

	recordBuf := make([]byte, totalSize)
	_, err = iter.file.ReadAt(recordBuf, iter.offset+4)
	if err != nil {
		return LogRecord{}, err
	}

	iter.offset += 4 + int64(totalSize)

	lsn := binary.BigEndian.Uint64(recordBuf[0:])
	typeLen := binary.BigEndian.Uint32(recordBuf[8:])
	recordType := string(recordBuf[12 : 12+typeLen])

	offset := 12 + typeLen
	txID := int64(binary.BigEndian.Uint64(recordBuf[offset:]))
	detailLen := binary.BigEndian.Uint32(recordBuf[offset+8:])
	details := string(recordBuf[offset+12 : offset+12+detailLen])

	return LogRecord{
		LSN:     lsn,
		Type:    recordType,
		TxID:    txID,
		Details: details,
	}, nil
}
