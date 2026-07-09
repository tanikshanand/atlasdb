package table

import (
	"fmt"

	"github.com/atlasdb/atlasdb/internal/catalog"
	"github.com/atlasdb/atlasdb/internal/storage/buffer"
	"github.com/atlasdb/atlasdb/internal/storage/page"
	"github.com/atlasdb/atlasdb/internal/storage/record"
)

type TxSnapshot interface {
	IsVisible(xmin int64, xmax int64) bool
}

type TableHeap struct {
	bpm      *buffer.BufferPoolManager
	filename string
	schema   *catalog.TableSchema
	pageSize int
}

func NewTableHeap(bpm *buffer.BufferPoolManager, filename string, schema *catalog.TableSchema, pageSize int) *TableHeap {
	return &TableHeap{
		bpm:      bpm,
		filename: filename,
		schema:   schema,
		pageSize: pageSize,
	}
}

func (th *TableHeap) Insert(hdr record.RecordHeader, values []record.Value) (record.RID, error) {
	data, err := record.SerializeRecord(hdr, th.schema.Columns, values)
	if err != nil {
		return record.RID{}, err
	}

	// 1. Iterate over existing pages to find space
	numPages, err := th.bpm.FetchPage(th.filename, 0) // Fetch first page to start, or let's check size
	if err != nil && numPages == nil {
		// Create first page if file is empty
		p, err := th.bpm.NewPage(th.filename)
		if err != nil {
			return record.RID{}, err
		}
		slotID, err := p.InsertRecord(data)
		if err != nil {
			_ = th.bpm.UnpinPage(th.filename, p.ID, false)
			return record.RID{}, err
		}
		_ = th.bpm.UnpinPage(th.filename, p.ID, true)
		return record.RID{PageID: p.ID, SlotID: int32(slotID)}, nil
	}

	if numPages != nil {
		_ = th.bpm.UnpinPage(th.filename, 0, false)
	}

	// Determine total page count
	var pageCount int32
	// We can loop from page 0 upwards
	for {
		p, err := th.bpm.FetchPage(th.filename, pageCount)
		if err != nil {
			break
		}
		slotID, err := p.InsertRecord(data)
		if err == nil {
			_ = th.bpm.UnpinPage(th.filename, p.ID, true)
			return record.RID{PageID: p.ID, SlotID: int32(slotID)}, nil
		}
		_ = th.bpm.UnpinPage(th.filename, p.ID, false)
		pageCount++
	}

	// 2. Allocate new page if no space
	p, err := th.bpm.NewPage(th.filename)
	if err != nil {
		return record.RID{}, err
	}
	slotID, err := p.InsertRecord(data)
	if err != nil {
		_ = th.bpm.UnpinPage(th.filename, p.ID, false)
		return record.RID{}, err
	}
	_ = th.bpm.UnpinPage(th.filename, p.ID, true)
	return record.RID{PageID: p.ID, SlotID: int32(slotID)}, nil
}

func (th *TableHeap) Get(rid record.RID) (record.RecordHeader, []record.Value, error) {
	p, err := th.bpm.FetchPage(th.filename, rid.PageID)
	if err != nil {
		return record.RecordHeader{}, nil, err
	}
	defer th.bpm.UnpinPage(th.filename, rid.PageID, false)

	data, err := p.GetRecord(int(rid.SlotID))
	if err != nil {
		return record.RecordHeader{}, nil, err
	}

	return record.DeserializeRecord(data, th.schema.Columns)
}

func (th *TableHeap) Update(rid record.RID, updateHdr record.RecordHeader, values []record.Value) error {
	p, err := th.bpm.FetchPage(th.filename, rid.PageID)
	if err != nil {
		return err
	}
	defer th.bpm.UnpinPage(th.filename, rid.PageID, true)

	data, err := record.SerializeRecord(updateHdr, th.schema.Columns, values)
	if err != nil {
		return err
	}

	return p.UpdateRecord(int(rid.SlotID), data)
}

func (th *TableHeap) Delete(rid record.RID, txID int64) error {
	p, err := th.bpm.FetchPage(th.filename, rid.PageID)
	if err != nil {
		return err
	}
	defer th.bpm.UnpinPage(th.filename, rid.PageID, true)

	data, err := p.GetRecord(int(rid.SlotID))
	if err != nil {
		return err
	}

	hdr, values, err := record.DeserializeRecord(data, th.schema.Columns)
	if err != nil {
		return err
	}

	// Set deletion transaction ID (xmax)
	hdr.Xmax = txID
	newData, err := record.SerializeRecord(hdr, th.schema.Columns, values)
	if err != nil {
		return err
	}

	return p.UpdateRecord(int(rid.SlotID), newData)
}

// Scan reads records from the TableHeap, returning RIDs, headers, and values.
func (th *TableHeap) Scan(snapshot TxSnapshot) ([]record.RID, []record.RecordHeader, [][]record.Value, error) {
	var rids []record.RID
	var headers []record.RecordHeader
	var valueList [][]record.Value

	var pageID int32
	for {
		p, err := th.bpm.FetchPage(th.filename, pageID)
		if err != nil {
			break
		}

		slotCount := p.GetSlotCount()
		for i := 0; i < int(slotCount); i++ {
			offset, length := p.GetSlot(i)
			if length == 0 && offset == 0 {
				continue
			}

			data, err := p.GetRecord(i)
			if err != nil {
				continue
			}

			hdr, values, err := record.DeserializeRecord(data, th.schema.Columns)
			if err != nil {
				continue
			}

			// Apply MVCC visibility check if snapshot is provided
			if snapshot != nil && !snapshot.IsVisible(hdr.Xmin, hdr.Xmax) {
				continue
			}

			rid := record.RID{PageID: pageID, SlotID: int32(i)}
			rids = append(rids, rid)
			headers = append(headers, hdr)
			valueList = append(valueList, values)
		}

		_ = th.bpm.UnpinPage(th.filename, pageID, false)
		pageID++
	}

	return rids, headers, valueList, nil
}
