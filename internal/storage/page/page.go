package page

import (
	"encoding/binary"
	"fmt"
)

// Page Type constants
const (
	TypeSlottedData  byte = 0x01
	TypeBTreeLeaf    byte = 0x02
	TypeBTreeInternal byte = 0x03
)

// Header layout offsets
const (
	OffsetPageType           = 0
	OffsetFreeSpacePointer   = 1
	OffsetSlotCount          = 3
	OffsetLSN                = 5
	HeaderSize               = 13
	SlotSize                 = 4 // 2 bytes offset, 2 bytes length
)

type Page struct {
	ID   int32
	Data []byte
}

func NewPage(id int32, size int) *Page {
	data := make([]byte, size)
	data[OffsetPageType] = TypeSlottedData
	binary.BigEndian.PutUint16(data[OffsetFreeSpacePointer:], uint16(size))
	binary.BigEndian.PutUint16(data[OffsetSlotCount:], 0)
	binary.BigEndian.PutUint64(data[OffsetLSN:], 0)
	return &Page{
		ID:   id,
		Data: data,
	}
}

// Header Accessors
func (p *Page) GetType() byte {
	return p.Data[OffsetPageType]
}

func (p *Page) SetType(t byte) {
	p.Data[OffsetPageType] = t
}

func (p *Page) GetFreeSpacePointer() uint16 {
	return binary.BigEndian.Uint16(p.Data[OffsetFreeSpacePointer:])
}

func (p *Page) SetFreeSpacePointer(fsp uint16) {
	binary.BigEndian.PutUint16(p.Data[OffsetFreeSpacePointer:], fsp)
}

func (p *Page) GetSlotCount() uint16 {
	return binary.BigEndian.Uint16(p.Data[OffsetSlotCount:])
}

func (p *Page) SetSlotCount(count uint16) {
	binary.BigEndian.PutUint16(p.Data[OffsetSlotCount:], count)
}

func (p *Page) GetLSN() uint64 {
	return binary.BigEndian.Uint64(p.Data[OffsetLSN:])
}

func (p *Page) SetLSN(lsn uint64) {
	binary.BigEndian.PutUint64(p.Data[OffsetLSN:], lsn)
}

// Slotted Page Record Operations
func (p *Page) InsertRecord(record []byte) (int, error) {
	if p.GetType() != TypeSlottedData {
		return -1, fmt.Errorf("cannot insert record into non-slotted page type: 0x%x", p.GetType())
	}

	slotCount := p.GetSlotCount()
	fsp := p.GetFreeSpacePointer()
	needed := uint16(SlotSize + len(record))
	currentFreeStart := HeaderSize + slotCount*SlotSize

	if currentFreeStart+needed > fsp {
		// Try to compact first to see if space becomes available
		p.Compact()
		fsp = p.GetFreeSpacePointer()
		if currentFreeStart+needed > fsp {
			return -1, fmt.Errorf("out of space on page %d", p.ID)
		}
	}

	// Check for deleted/reusable slots
	slotID := -1
	for i := uint16(0); i < slotCount; i++ {
		offset, length := p.GetSlot(int(i))
		if length == 0 && offset == 0 { // reusable deleted slot
			slotID = int(i)
			break
		}
	}

	if slotID == -1 {
		slotID = int(slotCount)
		p.SetSlotCount(slotCount + 1)
	}

	newFsp := fsp - uint16(len(record))
	copy(p.Data[newFsp:fsp], record)
	p.SetFreeSpacePointer(newFsp)
	p.SetSlot(slotID, newFsp, uint16(len(record)))

	return slotID, nil
}

func (p *Page) GetRecord(slotID int) ([]byte, error) {
	slotCount := p.GetSlotCount()
	if slotID < 0 || slotID >= int(slotCount) {
		return nil, fmt.Errorf("invalid slot ID: %d (slot count: %d)", slotID, slotCount)
	}

	offset, length := p.GetSlot(slotID)
	if length == 0 {
		return nil, fmt.Errorf("record was deleted or empty at slot: %d", slotID)
	}

	record := make([]byte, length)
	copy(record, p.Data[offset:offset+length])
	return record, nil
}

func (p *Page) UpdateRecord(slotID int, record []byte) error {
	slotCount := p.GetSlotCount()
	if slotID < 0 || slotID >= int(slotCount) {
		return fmt.Errorf("invalid slot ID: %d", slotID)
	}

	offset, length := p.GetSlot(slotID)
	if length == 0 {
		return fmt.Errorf("record was deleted at slot: %d", slotID)
	}

	fsp := p.GetFreeSpacePointer()
	needed := int(record) - int(length)

	// If record size decreases or matches, overwrite in-place or shift
	if needed <= 0 {
		newFsp := fsp + uint16(-needed)
		// Shift records to reclaim space
		copy(p.Data[newFsp:offset+uint16(len(record))], p.Data[fsp:offset])
		copy(p.Data[offset+uint16(needed):offset+uint16(needed)+uint16(len(record))], record)
		p.SetFreeSpacePointer(newFsp)
		p.SetSlot(slotID, offset+uint16(needed), uint16(len(record)))

		// Update all slots pointing to shifted records (offsets < original offset)
		for i := 0; i < int(slotCount); i++ {
			if i == slotID {
				continue
			}
			off, lenVal := p.GetSlot(i)
			if lenVal > 0 && off < offset {
				p.SetSlot(i, off+uint16(-needed), lenVal)
			}
		}
		return nil
	}

	// If record size increases, check if there is space in page
	currentFreeStart := HeaderSize + slotCount*SlotSize
	if currentFreeStart+uint16(needed) > fsp {
		p.Compact()
		fsp = p.GetFreeSpacePointer()
		offset, length = p.GetSlot(slotID)
		if currentFreeStart+uint16(needed) > fsp {
			return fmt.Errorf("no space on page %d for update", p.ID)
		}
	}

	// Delete record and re-insert at the end
	p.DeleteRecord(slotID)
	newFsp := p.GetFreeSpacePointer() - uint16(len(record))
	copy(p.Data[newFsp:p.GetFreeSpacePointer()], record)
	p.SetFreeSpacePointer(newFsp)
	p.SetSlot(slotID, newFsp, uint16(len(record)))
	return nil
}

func (p *Page) DeleteRecord(slotID int) {
	slotCount := p.GetSlotCount()
	if slotID < 0 || slotID >= int(slotCount) {
		return
	}
	p.SetSlot(slotID, 0, 0)
}

func (p *Page) SetSlot(slotID int, offset, length uint16) {
	slotOffset := HeaderSize + slotID*SlotSize
	binary.BigEndian.PutUint16(p.Data[slotOffset:], offset)
	binary.BigEndian.PutUint16(p.Data[slotOffset+2:], length)
}

func (p *Page) GetSlot(slotID int) (uint16, uint16) {
	slotOffset := HeaderSize + slotID*SlotSize
	offset := binary.BigEndian.Uint16(p.Data[slotOffset:])
	length := binary.BigEndian.Uint16(p.Data[slotOffset+2:])
	return offset, length
}

// Compact defragments page data space by sliding all active records to the end of the page
func (p *Page) Compact() {
	if p.GetType() != TypeSlottedData {
		return
	}

	pageSize := len(p.Data)
	slotCount := p.GetSlotCount()
	tempData := make([]byte, pageSize)
	copy(tempData, p.Data[:HeaderSize+slotCount*SlotSize])

	tempFsp := uint16(pageSize)
	for i := 0; i < int(slotCount); i++ {
		offset, length := p.GetSlot(i)
		if length > 0 {
			tempFsp -= length
			copy(tempData[tempFsp:tempFsp+length], p.Data[offset:offset+length])

			// Update slot offset in temp header
			slotOffset := HeaderSize + i*SlotSize
			binary.BigEndian.PutUint16(tempData[slotOffset:], tempFsp)
			binary.BigEndian.PutUint16(tempData[slotOffset+2:], length)
		} else {
			// Maintain slot position as deleted
			slotOffset := HeaderSize + i*SlotSize
			binary.BigEndian.PutUint16(tempData[slotOffset:], 0)
			binary.BigEndian.PutUint16(tempData[slotOffset+2:], 0)
		}
	}

	binary.BigEndian.PutUint16(tempData[OffsetFreeSpacePointer:], tempFsp)
	copy(p.Data, tempData)
}
