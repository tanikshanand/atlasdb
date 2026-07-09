package record

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"time"

	"github.com/atlasdb/atlasdb/internal/catalog"
)

type RID struct {
	PageID int32
	SlotID int32
}

func (r RID) String() string {
	return fmt.Sprintf("(%d,%d)", r.PageID, r.SlotID)
}

func (r RID) IsValid() bool {
	return r.PageID >= 0 && r.SlotID >= 0
}

type RecordHeader struct {
	Xmin       int64 // Creation Tx ID
	Xmax       int64 // Deletion Tx ID (0 if active)
	PrevPageID int32 // Prev version Page ID (-1 if none)
	PrevSlotID int32 // Prev version Slot ID (-1 if none)
}

type Value struct {
	Type   catalog.DataType
	IsNull bool
	Val    interface{}
}

func NewValue(t catalog.DataType, val interface{}) Value {
	if val == nil {
		return Value{Type: t, IsNull: true}
	}
	return Value{Type: t, IsNull: false, Val: val}
}

// SerializeRecord packs MVCC header and schema values into a binary byte slice.
func SerializeRecord(header RecordHeader, schema []catalog.Column, values []Value) ([]byte, error) {
	buf := new(bytes.Buffer)

	// 1. Write MVCC Header
	if err := binary.Write(buf, binary.BigEndian, header.Xmin); err != nil {
		return nil, err
	}
	if err := binary.Write(buf, binary.BigEndian, header.Xmax); err != nil {
		return nil, err
	}
	if err := binary.Write(buf, binary.BigEndian, header.PrevPageID); err != nil {
		return nil, err
	}
	if err := binary.Write(buf, binary.BigEndian, header.PrevSlotID); err != nil {
		return nil, err
	}

	// 2. Write Column values sequentially
	for i, col := range schema {
		var val Value
		if i < len(values) {
			val = values[i]
		} else {
			// fallback default or null
			val = Value{Type: col.Type, IsNull: true}
		}

		if val.IsNull {
			buf.WriteByte(1) // 1 means NULL
			continue
		}
		buf.WriteByte(0) // 0 means NOT NULL

		switch col.Type {
		case catalog.TypeInteger:
			var v int32
			switch t := val.Val.(type) {
			case int:
				v = int32(t)
			case int32:
				v = t
			case int64:
				v = int32(t)
			case float64:
				v = int32(t)
			default:
				return nil, fmt.Errorf("invalid integer type: %T", val.Val)
			}
			if err := binary.Write(buf, binary.BigEndian, v); err != nil {
				return nil, err
			}
		case catalog.TypeBigInt:
			var v int64
			switch t := val.Val.(type) {
			case int:
				v = int64(t)
			case int32:
				v = int64(t)
			case int64:
				v = t
			case float64:
				v = int64(t)
			default:
				return nil, fmt.Errorf("invalid bigint type: %T", val.Val)
			}
			if err := binary.Write(buf, binary.BigEndian, v); err != nil {
				return nil, err
			}
		case catalog.TypeFloat:
			var v float32
			switch t := val.Val.(type) {
			case float32:
				v = t
			case float64:
				v = float32(t)
			case int:
				v = float32(t)
			default:
				return nil, fmt.Errorf("invalid float type: %T", val.Val)
			}
			if err := binary.Write(buf, binary.BigEndian, v); err != nil {
				return nil, err
			}
		case catalog.TypeDouble:
			var v float64
			switch t := val.Val.(type) {
			case float64:
				v = t
			case float32:
				v = float64(t)
			case int:
				v = float64(t)
			default:
				return nil, fmt.Errorf("invalid double type: %T", val.Val)
			}
			if err := binary.Write(buf, binary.BigEndian, v); err != nil {
				return nil, err
			}
		case catalog.TypeBoolean:
			var v byte
			if b, ok := val.Val.(bool); ok && b {
				v = 1
			}
			buf.WriteByte(v)
		case catalog.TypeText, catalog.TypeVarChar:
			str, ok := val.Val.(string)
			if !ok {
				return nil, fmt.Errorf("invalid text type: %T", val.Val)
			}
			strBytes := []byte(str)
			if err := binary.Write(buf, binary.BigEndian, uint32(len(strBytes))); err != nil {
				return nil, err
			}
			buf.Write(strBytes)
		case catalog.TypeDate, catalog.TypeTimestamp:
			var v int64
			switch t := val.Val.(type) {
			case int64:
				v = t
			case time.Time:
				v = t.Unix()
			case string:
				// Try parsing common formats
				parsed, err := time.Parse("2006-01-02", t)
				if err != nil {
					parsed, err = time.Parse("2006-01-02 15:04:05", t)
				}
				if err != nil {
					return nil, fmt.Errorf("failed to parse date/timestamp: %s", t)
				}
				v = parsed.Unix()
			default:
				return nil, fmt.Errorf("invalid date/timestamp type: %T", val.Val)
			}
			if err := binary.Write(buf, binary.BigEndian, v); err != nil {
				return nil, err
			}
		}
	}

	return buf.Bytes(), nil
}

// DeserializeRecord unpacks MVCC header and column values from binary bytes.
func DeserializeRecord(data []byte, schema []catalog.Column) (RecordHeader, []Value, error) {
	reader := bytes.NewReader(data)
	var header RecordHeader

	// 1. Read MVCC Header
	if err := binary.Read(reader, binary.BigEndian, &header.Xmin); err != nil {
		return header, nil, err
	}
	if err := binary.Read(reader, binary.BigEndian, &header.Xmax); err != nil {
		return header, nil, err
	}
	if err := binary.Read(reader, binary.BigEndian, &header.PrevPageID); err != nil {
		return header, nil, err
	}
	if err := binary.Read(reader, binary.BigEndian, &header.PrevSlotID); err != nil {
		return header, nil, err
	}

	values := make([]Value, len(schema))

	// 2. Read values sequentially
	for i, col := range schema {
		nullByte, err := reader.ReadByte()
		if err != nil {
			return header, nil, err
		}

		if nullByte == 1 {
			values[i] = Value{Type: col.Type, IsNull: true}
			continue
		}

		val := Value{Type: col.Type, IsNull: false}

		switch col.Type {
		case catalog.TypeInteger:
			var v int32
			if err := binary.Read(reader, binary.BigEndian, &v); err != nil {
				return header, nil, err
			}
			val.Val = v
		case catalog.TypeBigInt:
			var v int64
			if err := binary.Read(reader, binary.BigEndian, &v); err != nil {
				return header, nil, err
			}
			val.Val = v
		case catalog.TypeFloat:
			var v float32
			if err := binary.Read(reader, binary.BigEndian, &v); err != nil {
				return header, nil, err
			}
			val.Val = v
		case catalog.TypeDouble:
			var v float64
			if err := binary.Read(reader, binary.BigEndian, &v); err != nil {
				return header, nil, err
			}
			val.Val = v
		case catalog.TypeBoolean:
			b, err := reader.ReadByte()
			if err != nil {
				return header, nil, err
			}
			val.Val = (b == 1)
		case catalog.TypeText, catalog.TypeVarChar:
			var length uint32
			if err := binary.Read(reader, binary.BigEndian, &length); err != nil {
				return header, nil, err
			}
			strBytes := make([]byte, length)
			if _, err := reader.Read(strBytes); err != nil {
				return header, nil, err
			}
			val.Val = string(strBytes)
		case catalog.TypeDate, catalog.TypeTimestamp:
			var v int64
			if err := binary.Read(reader, binary.BigEndian, &v); err != nil {
				return header, nil, err
			}
			val.Val = v
		}
		values[i] = val
	}

	return header, values, nil
}
