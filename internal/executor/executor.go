package executor

import (
	"crypto/sha256"
	"encoding/csv"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/atlasdb/atlasdb/internal/catalog"
	"github.com/atlasdb/atlasdb/internal/errors"
	"github.com/atlasdb/atlasdb/internal/sql/ast"
	"github.com/atlasdb/atlasdb/internal/sql/optimizer"
	"github.com/atlasdb/atlasdb/internal/storage/buffer"
	"github.com/atlasdb/atlasdb/internal/storage/index"
	"github.com/atlasdb/atlasdb/internal/storage/record"
	"github.com/atlasdb/atlasdb/internal/storage/table"
	"github.com/atlasdb/atlasdb/internal/tx"
)

type ResultSet struct {
	Headers []string
	Rows    [][]string
}

type ExecutorEngine struct {
	cat      *catalog.Catalog
	bpm      *buffer.BufferPoolManager
	im       *index.IndexManager
	tm       *tx.TxManager
	lm       *tx.LockManager
	pageSize int
}

func NewExecutorEngine(cat *catalog.Catalog, bpm *buffer.BufferPoolManager, im *index.IndexManager, tm *tx.TxManager, lm *tx.LockManager, pageSize int) *ExecutorEngine {
	return &ExecutorEngine{
		cat:      cat,
		bpm:      bpm,
		im:       im,
		tm:       tm,
		lm:       lm,
		pageSize: pageSize,
	}
}

func (ee *ExecutorEngine) Execute(plan optimizer.PhysicalPlan, activeTx *tx.Transaction) (ResultSet, error) {
	switch p := plan.(type) {
	case *optimizer.PhysicalTableScan:
		return ee.executeTableScan(p, activeTx)
	case *optimizer.PhysicalIndexScan:
		return ee.executeIndexScan(p, activeTx)
	case *optimizer.PhysicalProjection:
		return ee.executeProjection(p, activeTx)
	case *optimizer.PhysicalSelection:
		return ee.executeSelection(p, activeTx)
	case *optimizer.PhysicalSort:
		return ee.executeSort(p, activeTx)
	case *optimizer.PhysicalLimit:
		return ee.executeLimit(p, activeTx)
	case *optimizer.PhysicalJoin:
		return ee.executeJoin(p, activeTx)
	case *optimizer.PhysicalInsert:
		return ee.executeInsert(p, activeTx)
	case *optimizer.PhysicalUpdate:
		return ee.executeUpdate(p, activeTx)
	case *optimizer.PhysicalDelete:
		return ee.executeDelete(p, activeTx)
	case *optimizer.PhysicalCreateTable:
		return ee.executeCreateTable(p, activeTx)
	case *optimizer.PhysicalDropTable:
		return ee.executeDropTable(p, activeTx)
	case *optimizer.PhysicalCreateDatabase:
		return ee.executeCreateDatabase(p, activeTx)
	case *optimizer.PhysicalDropDatabase:
		return ee.executeDropDatabase(p, activeTx)
	case *optimizer.PhysicalCreateIndex:
		return ee.executeCreateIndex(p, activeTx)
	case *optimizer.PhysicalDropIndex:
		return ee.executeDropIndex(p, activeTx)
	case *optimizer.PhysicalUse:
		return ee.executeUse(p, activeTx)
	case *optimizer.PhysicalShow:
		return ee.executeShow(p, activeTx)
	case *optimizer.PhysicalDescribe:
		return ee.executeDescribe(p, activeTx)
	case *optimizer.PhysicalExplain:
		return ee.executeExplain(p, activeTx)
	case *optimizer.PhysicalTx:
		return ee.executeTx(p, activeTx)
	case *optimizer.PhysicalUser:
		return ee.executeUser(p, activeTx)
	case *optimizer.PhysicalRole:
		return ee.executeRole(p, activeTx)
	case *optimizer.PhysicalGrant:
		return ee.executeGrant(p, activeTx)
	case *optimizer.PhysicalCopy:
		return ee.executeCopy(p, activeTx)
	case *optimizer.PhysicalAlterTable:
		return ee.executeAlterTable(p, activeTx)
	case *optimizer.PhysicalTruncateTable:
		return ee.executeTruncateTable(p, activeTx)
	}

	return ResultSet{}, fmt.Errorf("unsupported physical plan executor")
}

// ----------------------------------------------------
// DQL Executors
// ----------------------------------------------------

func (ee *ExecutorEngine) executeTableScan(p *optimizer.PhysicalTableScan, activeTx *tx.Transaction) (ResultSet, error) {
	schema, err := ee.cat.GetSchema(ee.cat.ActiveDb, p.TableName)
	if err != nil {
		return ResultSet{}, err
	}

	filename := filepath.Join(ee.cat.DatabaseDir, ee.cat.ActiveDb, fmt.Sprintf("%s.db", p.TableName))
	heap := table.NewTableHeap(ee.bpm, filename, schema, ee.pageSize)

	// Acquire Shared Lock on Table to prevent concurrent deletes in transaction
	if activeTx != nil {
		err = ee.lm.Acquire(activeTx.ID, p.TableName, tx.LockShared, 1000)
		if err != nil {
			return ResultSet{}, err
		}
	}

	rids, _, values, err := heap.Scan(activeTx)
	if err != nil {
		return ResultSet{}, err
	}

	var headers []string
	for _, col := range schema.Columns {
		headers = append(headers, col.Name)
	}

	// Add special RID virtual column at the end
	headers = append(headers, "_rid")

	var rows [][]string
	for i, rowValues := range values {
		// Filter pushed down
		if p.Filter != nil {
			v, err := Evaluate(p.Filter, schema.Columns, rowValues)
			if err != nil || v.IsNull || v.Val != true {
				continue
			}
		}

		var row []string
		for _, val := range rowValues {
			if val.IsNull {
				row = append(row, "NULL")
			} else {
				row = append(row, fmt.Sprintf("%v", val.Val))
			}
		}
		// Add virtual RID
		row = append(row, rids[i].String())
		rows = append(rows, row)
	}

	return ResultSet{Headers: headers, Rows: rows}, nil
}

func (ee *ExecutorEngine) executeIndexScan(p *optimizer.PhysicalIndexScan, activeTx *tx.Transaction) (ResultSet, error) {
	schema, err := ee.cat.GetSchema(ee.cat.ActiveDb, p.TableName)
	if err != nil {
		return ResultSet{}, err
	}

	// Acquire Shared Lock on Table
	if activeTx != nil {
		err = ee.lm.Acquire(activeTx.ID, p.TableName, tx.LockShared, 1000)
		if err != nil {
			return ResultSet{}, err
		}
	}

	bTree, err := ee.im.GetIndex(ee.cat.ActiveDb, p.TableName, p.ColName)
	if err != nil {
		return ResultSet{}, err
	}

	var rids []record.RID
	if p.StartVal == p.EndVal && p.StartVal != "" {
		valInt, _ := strconv.ParseInt(p.StartVal, 10, 64)
		rids, err = bTree.Search(valInt)
	} else {
		start := int64(-9999999999)
		end := int64(9999999999)
		if p.StartVal != "" {
			start, _ = strconv.ParseInt(p.StartVal, 10, 64)
		}
		if p.EndVal != "" {
			end, _ = strconv.ParseInt(p.EndVal, 10, 64)
		}
		rids, err = bTree.SearchRange(start, end)
	}

	if err != nil {
		return ResultSet{}, err
	}

	filename := filepath.Join(ee.cat.DatabaseDir, ee.cat.ActiveDb, fmt.Sprintf("%s.db", p.TableName))
	heap := table.NewTableHeap(ee.bpm, filename, schema, ee.pageSize)

	var headers []string
	for _, col := range schema.Columns {
		headers = append(headers, col.Name)
	}
	headers = append(headers, "_rid")

	var rows [][]string
	for _, rid := range rids {
		hdr, values, err := heap.Get(rid)
		if err != nil {
			continue
		}

		// Apply MVCC visibility
		if activeTx != nil && !activeTx.IsVisible(hdr.Xmin, hdr.Xmax) {
			continue
		}

		var row []string
		for _, val := range values {
			if val.IsNull {
				row = append(row, "NULL")
			} else {
				row = append(row, fmt.Sprintf("%v", val.Val))
			}
		}
		row = append(row, rid.String())
		rows = append(rows, row)
	}

	return ResultSet{Headers: headers, Rows: rows}, nil
}

func (ee *ExecutorEngine) executeProjection(p *optimizer.PhysicalProjection, activeTx *tx.Transaction) (ResultSet, error) {
	childRes, err := ee.Execute(p.Child, activeTx)
	if err != nil {
		return ResultSet{}, err
	}

	// Projections can evaluate functions like COUNT, SUM, AVG or map standard columns
	// For aggregates, we check if function exists in projections
	hasAggregate := false
	for _, proj := range p.Projections {
		if fn, ok := proj.(*ast.FunctionCall); ok {
			n := strings.ToUpper(fn.Name)
			if n == "COUNT" || n == "SUM" || n == "AVG" || n == "MIN" || n == "MAX" {
				hasAggregate = true
			}
		}
	}

	if hasAggregate {
		return ee.executeAggregate(p.Projections, childRes)
	}

	var headers []string
	for i, proj := range p.Projections {
		alias := p.Aliases[i]
		if alias != "" {
			headers = append(headers, alias)
		} else {
			headers = append(headers, proj.String())
		}
	}

	var rows [][]string
	for _, childRow := range childRes.Rows {
		var row []string
		for _, proj := range p.Projections {
			// Resolve projection column index from child headers
			idx := -1
			for i, h := range childRes.Headers {
				if strings.EqualFold(h, proj.String()) {
					idx = i
					break
				}
			}

			if idx != -1 {
				row = append(row, childRow[idx])
			} else {
				// Evaluate simple literal or identifier
				row = append(row, proj.String())
			}
		}
		rows = append(rows, row)
	}

	// Distinct Filter
	if p.Distinct {
		seen := make(map[string]bool)
		var uniqueRows [][]string
		for _, r := range rows {
			key := strings.Join(r, "|")
			if !seen[key] {
				seen[key] = true
				uniqueRows = append(uniqueRows, r)
			}
		}
		rows = uniqueRows
	}

	return ResultSet{Headers: headers, Rows: rows}, nil
}

func (ee *ExecutorEngine) executeAggregate(projections []ast.Expression, childRes ResultSet) (ResultSet, error) {
	var headers []string
	for _, proj := range projections {
		headers = append(headers, proj.String())
	}

	var rows []string
	for _, proj := range projections {
		fn, ok := proj.(*ast.FunctionCall)
		if !ok {
			rows = append(rows, "NULL")
			continue
		}

		name := strings.ToUpper(fn.Name)
		colName := ""
		if len(fn.Args) > 0 {
			colName = fn.Args[0].String()
		}

		colIdx := -1
		for i, h := range childRes.Headers {
			if strings.EqualFold(h, colName) {
				colIdx = i
				break
			}
		}

		switch name {
		case "COUNT":
			if colName == "*" {
				rows = append(rows, strconv.Itoa(len(childRes.Rows)))
			} else {
				count := 0
				for _, r := range childRes.Rows {
					if colIdx != -1 && r[colIdx] != "NULL" {
						count++
					}
				}
				rows = append(rows, strconv.Itoa(count))
			}
		case "SUM":
			sum := 0.0
			hasVal := false
			for _, r := range childRes.Rows {
				if colIdx != -1 && r[colIdx] != "NULL" {
					hasVal = true
					f, _ := strconv.ParseFloat(r[colIdx], 64)
					sum += f
				}
			}
			if !hasVal {
				rows = append(rows, "NULL")
			} else {
				rows = append(rows, fmt.Sprintf("%v", sum))
			}
		case "AVG":
			sum := 0.0
			count := 0
			for _, r := range childRes.Rows {
				if colIdx != -1 && r[colIdx] != "NULL" {
					count++
					f, _ := strconv.ParseFloat(r[colIdx], 64)
					sum += f
				}
			}
			if count == 0 {
				rows = append(rows, "NULL")
			} else {
				rows = append(rows, fmt.Sprintf("%v", sum/float64(count)))
			}
		case "MIN":
			var minVal float64
			hasVal := false
			for _, r := range childRes.Rows {
				if colIdx != -1 && r[colIdx] != "NULL" {
					f, _ := strconv.ParseFloat(r[colIdx], 64)
					if !hasVal || f < minVal {
						minVal = f
						hasVal = true
					}
				}
			}
			if !hasVal {
				rows = append(rows, "NULL")
			} else {
				rows = append(rows, fmt.Sprintf("%v", minVal))
			}
		case "MAX":
			var maxVal float64
			hasVal := false
			for _, r := range childRes.Rows {
				if colIdx != -1 && r[colIdx] != "NULL" {
					f, _ := strconv.ParseFloat(r[colIdx], 64)
					if !hasVal || f > maxVal {
						maxVal = f
						hasVal = true
					}
				}
			}
			if !hasVal {
				rows = append(rows, "NULL")
			} else {
				rows = append(rows, fmt.Sprintf("%v", maxVal))
			}
		default:
			rows = append(rows, "NULL")
		}
	}

	return ResultSet{Headers: headers, Rows: [][]string{rows}}, nil
}

func (ee *ExecutorEngine) executeSelection(p *optimizer.PhysicalSelection, activeTx *tx.Transaction) (ResultSet, error) {
	childRes, err := ee.Execute(p.Child, activeTx)
	if err != nil {
		return childRes, err
	}

	// We reconstruct Schema.Columns from headers to run Evaluate()
	var columns []catalog.Column
	for _, h := range childRes.Headers {
		columns = append(columns, catalog.Column{Name: h, Type: catalog.TypeText})
	}

	var rows [][]string
	for _, row := range childRes.Rows {
		var rowValues []record.Value
		for _, cell := range row {
			if cell == "NULL" {
				rowValues = append(rowValues, record.Value{IsNull: true})
			} else {
				rowValues = append(rowValues, record.NewValue(catalog.TypeText, cell))
			}
		}

		v, err := Evaluate(p.Filter, columns, rowValues)
		if err == nil && !v.IsNull && v.Val == true {
			rows = append(rows, row)
		}
	}

	return ResultSet{Headers: childRes.Headers, Rows: rows}, nil
}

func (ee *ExecutorEngine) executeSort(p *optimizer.PhysicalSort, activeTx *tx.Transaction) (ResultSet, error) {
	childRes, err := ee.Execute(p.Child, activeTx)
	if err != nil {
		return childRes, err
	}

	sort.Slice(childRes.Rows, func(i, j int) bool {
		for _, ob := range p.OrderBy {
			colName := ob.Expr.String()
			colIdx := -1
			for idx, h := range childRes.Headers {
				if strings.EqualFold(h, colName) {
					colIdx = idx
					break
				}
			}

			if colIdx == -1 {
				continue
			}

			v1 := childRes.Rows[i][colIdx]
			v2 := childRes.Rows[j][colIdx]

			if v1 == v2 {
				continue
			}

			// Numeric comparison fallback
			f1, err1 := strconv.ParseFloat(v1, 64)
			f2, err2 := strconv.ParseFloat(v2, 64)
			if err1 == nil && err2 == nil {
				if ob.Desc {
					return f1 > f2
				}
				return f1 < f2
			}

			// Text comparison
			if ob.Desc {
				return v1 > v2
			}
			return v1 < v2
		}
		return false
	})

	return childRes, nil
}

func (ee *ExecutorEngine) executeLimit(p *optimizer.PhysicalLimit, activeTx *tx.Transaction) (ResultSet, error) {
	childRes, err := ee.Execute(p.Child, activeTx)
	if err != nil {
		return childRes, err
	}

	start := p.Offset
	if start < 0 {
		start = 0
	}
	if start > len(childRes.Rows) {
		childRes.Rows = nil
		return childRes, nil
	}

	end := start + p.Limit
	if p.Limit <= 0 || end > len(childRes.Rows) {
		end = len(childRes.Rows)
	}

	childRes.Rows = childRes.Rows[start:end]
	return childRes, nil
}

func (ee *ExecutorEngine) executeJoin(p *optimizer.PhysicalJoin, activeTx *tx.Transaction) (ResultSet, error) {
	leftRes, err := ee.Execute(p.LeftChild, activeTx)
	if err != nil {
		return ResultSet{}, err
	}

	rightRes, err := ee.Execute(p.RightChild, activeTx)
	if err != nil {
		return ResultSet{}, err
	}

	var headers []string
	headers = append(headers, leftRes.Headers...)
	headers = append(headers, rightRes.Headers...)

	var rows [][]string

	if p.Algorithm == "HASH" {
		// Equijoin optimization
		bin := p.OnExpr.(*ast.BinaryExpression)
		leftCol := bin.Left.String()
		rightCol := bin.Right.String()

		leftIdx := -1
		for idx, h := range leftRes.Headers {
			if strings.EqualFold(h, leftCol) {
				leftIdx = idx
				break
			}
		}

		rightIdx := -1
		for idx, h := range rightRes.Headers {
			if strings.EqualFold(h, rightCol) {
				rightIdx = idx
				break
			}
		}

		if leftIdx != -1 && rightIdx != -1 {
			// Hash join on inner (right) relation
			rightMap := make(map[string][][]string)
			for _, rRow := range rightRes.Rows {
				key := rRow[rightIdx]
				rightMap[key] = append(rightMap[key], rRow)
			}

			// Probe outer (left) relation
			for _, lRow := range leftRes.Rows {
				key := lRow[leftIdx]
				if matches, exists := rightMap[key]; exists {
					for _, m := range matches {
						var joined []string
						joined = append(joined, lRow...)
						joined = append(joined, m...)
						rows = append(rows, joined)
					}
				}
			}
			return ResultSet{Headers: headers, Rows: rows}, nil
		}
	}

	// Fallback to standard Nested Loop Join
	// Reconstruct schema columns from joined headers
	var columns []catalog.Column
	for _, h := range headers {
		columns = append(columns, catalog.Column{Name: h, Type: catalog.TypeText})
	}

	for _, lRow := range leftRes.Rows {
		for _, rRow := range rightRes.Rows {
			var joined []string
			joined = append(joined, lRow...)
			joined = append(joined, rRow...)

			var rowValues []record.Value
			for _, cell := range joined {
				if cell == "NULL" {
					rowValues = append(rowValues, record.Value{IsNull: true})
				} else {
					rowValues = append(rowValues, record.NewValue(catalog.TypeText, cell))
				}
			}

			if p.OnExpr != nil {
				v, err := Evaluate(p.OnExpr, columns, rowValues)
				if err == nil && !v.IsNull && v.Val == true {
					rows = append(rows, joined)
				}
			} else {
				// Cross Join
				rows = append(rows, joined)
			}
		}
	}

	return ResultSet{Headers: headers, Rows: rows}, nil
}

// ----------------------------------------------------
// DML & DDL Write Executors
// ----------------------------------------------------

func (ee *ExecutorEngine) executeInsert(p *optimizer.PhysicalInsert, activeTx *tx.Transaction) (ResultSet, error) {
	schema, err := ee.cat.GetSchema(ee.cat.ActiveDb, p.TableName)
	if err != nil {
		return ResultSet{}, err
	}

	filename := filepath.Join(ee.cat.DatabaseDir, ee.cat.ActiveDb, fmt.Sprintf("%s.db", p.TableName))
	heap := table.NewTableHeap(ee.bpm, filename, schema, ee.pageSize)

	// Acquire Exclusive Lock on Table to write
	txID := int64(0)
	if activeTx != nil {
		err = ee.lm.Acquire(activeTx.ID, p.TableName, tx.LockExclusive, 1000)
		if err != nil {
			return ResultSet{}, err
		}
		txID = activeTx.ID
	}

	var rowCount int64
	for _, exprRow := range p.Values {
		var values []record.Value
		for _, expr := range exprRow {
			v, err := Evaluate(expr, nil, nil)
			if err != nil {
				return ResultSet{}, err
			}
			values = append(values, v)
		}

		// Realign values to columns schema if columns are explicitly declared in insert
		realigned := make([]record.Value, len(schema.Columns))
		for i, col := range schema.Columns {
			idx := -1
			if len(p.Columns) > 0 {
				for ci, cName := range p.Columns {
					if strings.EqualFold(cName, col.Name) {
						idx = ci
						break
					}
				}
			} else {
				idx = i
			}

			if idx != -1 && idx < len(values) {
				realigned[i] = values[idx]
			} else {
				// Fallback default or NULL
				if col.HasDefault {
					realigned[i] = record.NewValue(col.Type, col.DefaultValue)
				} else {
					realigned[i] = record.Value{Type: col.Type, IsNull: true}
				}
			}
		}

		// Enforce NOT NULL constraints
		for i, col := range schema.Columns {
			if !col.IsNullable && realigned[i].IsNull {
				return ResultSet{}, &errors.AtlasError{
					Code:    errors.ErrConstraintNotNull,
					Message: fmt.Sprintf("column '%s' cannot be NULL in table %s", col.Name, p.TableName),
				}
			}
		}

		// Enforce Primary Key UNIQUE constraint checks
		for i, col := range schema.Columns {
			if col.IsPrimaryKey || col.IsUnique {
				// Perform search on index or table heap scan
				exists, err := ee.checkUniqueKey(p.TableName, col.Name, realigned[i], schema, heap)
				if err != nil {
					return ResultSet{}, err
				}
				if exists {
					return ResultSet{}, &errors.AtlasError{
						Code:    errors.ErrConstraintPrimary,
						Message: fmt.Sprintf("duplicate primary/unique key value '%v' on column '%s'", realigned[i].Val, col.Name),
					}
				}
			}
		}

		hdr := record.RecordHeader{
			Xmin:       txID,
			Xmax:       0,
			PrevPageID: -1,
			PrevSlotID: -1,
		}

		rid, err := heap.Insert(hdr, realigned)
		if err != nil {
			return ResultSet{}, err
		}

		// Update indexes
		for _, col := range schema.Columns {
			if col.IsPrimaryKey || col.IsUnique || schema.Indexes[col.Name] != "" {
				idxColName := col.Name
				bTree, err := ee.im.GetIndex(ee.cat.ActiveDb, p.TableName, idxColName)
				if err == nil {
					// We index primary keys as integers or double hashes
					var keyInt int64
					if realigned[colIdx(schema, idxColName)].Type == catalog.TypeInteger {
						v, _ := realigned[colIdx(schema, idxColName)].Val.(int32)
						keyInt = int64(v)
					} else {
						// Convert string hash to int64
						keyInt = int64(hashString(fmt.Sprintf("%v", realigned[colIdx(schema, idxColName)].Val)))
					}
					_ = bTree.Insert(keyInt, rid)
				}
			}
		}

		rowCount++
	}

	return ResultSet{
		Headers: []string{"rows_affected"},
		Rows:    [][]string{{strconv.FormatInt(rowCount, 10)}},
	}, nil
}

func colIdx(schema *catalog.TableSchema, colName string) int {
	for i, col := range schema.Columns {
		if strings.EqualFold(col.Name, colName) {
			return i
		}
	}
	return -1
}

func hashString(str string) uint64 {
	h := sha256.New()
	h.Write([]byte(str))
	sum := h.Sum(nil)
	return binary.BigEndian.Uint64(sum[:8])
}

func (ee *ExecutorEngine) checkUniqueKey(tableName, colName string, val record.Value, schema *catalog.TableSchema, heap *table.TableHeap) (bool, error) {
	if val.IsNull {
		return false, nil
	}

	// If B+ Tree index is active, search it first
	bTree, err := ee.im.GetIndex(ee.cat.ActiveDb, tableName, colName)
	if err == nil {
		var keyInt int64
		if val.Type == catalog.TypeInteger {
			v, _ := val.Val.(int32)
			keyInt = int64(v)
		} else {
			keyInt = int64(hashString(fmt.Sprintf("%v", val.Val)))
		}
		rids, _ := bTree.Search(keyInt)
		if len(rids) > 0 {
			return true, nil
		}
	}

	// Fallback to Scan (ignoring transaction snapshot because uniqueness is global across concurrent writes)
	rids, _, values, err := heap.Scan(nil)
	if err != nil {
		return false, err
	}

	colIndex := colIdx(schema, colName)
	if colIndex == -1 {
		return false, nil
	}

	for i, row := range values {
		rowVal := row[colIndex]
		if !rowVal.IsNull && compareValues(rowVal, val) == 0 {
			// Double check xmax deletion state
			hdr, _, _ := heap.Get(rids[i])
			if hdr.Xmax == 0 { // row remains globally active
				return true, nil
			}
		}
	}

	return false, nil
}

func (ee *ExecutorEngine) executeUpdate(p *optimizer.PhysicalUpdate, activeTx *tx.Transaction) (ResultSet, error) {
	schema, err := ee.cat.GetSchema(ee.cat.ActiveDb, p.TableName)
	if err != nil {
		return ResultSet{}, err
	}

	filename := filepath.Join(ee.cat.DatabaseDir, ee.cat.ActiveDb, fmt.Sprintf("%s.db", p.TableName))
	heap := table.NewTableHeap(ee.bpm, filename, schema, ee.pageSize)

	// Acquire Exclusive Lock
	txID := int64(0)
	if activeTx != nil {
		err = ee.lm.Acquire(activeTx.ID, p.TableName, tx.LockExclusive, 1000)
		if err != nil {
			return ResultSet{}, err
		}
		txID = activeTx.ID
	}

	rids, _, valueList, err := heap.Scan(activeTx)
	if err != nil {
		return ResultSet{}, err
	}

	var rowCount int64
	for i, row := range valueList {
		rid := rids[i]

		// Apply WHERE filter
		if p.Where != nil {
			v, err := Evaluate(p.Where, schema.Columns, row)
			if err != nil || v.IsNull || v.Val != true {
				continue
			}
		}

		// Realign updated columns
		newRow := make([]record.Value, len(row))
		copy(newRow, row)

		for ui, uCol := range p.Columns {
			exprVal, err := Evaluate(p.Values[ui], schema.Columns, row)
			if err != nil {
				return ResultSet{}, err
			}
			idx := colIdx(schema, uCol)
			newRow[idx] = exprVal
		}

		// MVCC update: delete old version (xmax = txID) and insert new version (xmin = txID)
		err = heap.Delete(rid, txID)
		if err != nil {
			return ResultSet{}, err
		}

		newHdr := record.RecordHeader{
			Xmin:       txID,
			Xmax:       0,
			PrevPageID: rid.PageID,
			PrevSlotID: rid.SlotID,
		}

		newRid, err := heap.Insert(newHdr, newRow)
		if err != nil {
			return ResultSet{}, err
		}

		// Update indexes
		for _, col := range schema.Columns {
			if col.IsPrimaryKey || col.IsUnique || schema.Indexes[col.Name] != "" {
				bTree, err := ee.im.GetIndex(ee.cat.ActiveDb, p.TableName, col.Name)
				if err == nil {
					var keyInt int64
					if col.Type == catalog.TypeInteger {
						v, _ := newRow[colIdx(schema, col.Name)].Val.(int32)
						keyInt = int64(v)
					} else {
						keyInt = int64(hashString(fmt.Sprintf("%v", newRow[colIdx(schema, col.Name)].Val)))
					}
					_ = bTree.Insert(keyInt, newRid)
				}
			}
		}

		rowCount++
	}

	return ResultSet{
		Headers: []string{"rows_affected"},
		Rows:    [][]string{{strconv.FormatInt(rowCount, 10)}},
	}, nil
}

func (ee *ExecutorEngine) executeDelete(p *optimizer.PhysicalDelete, activeTx *tx.Transaction) (ResultSet, error) {
	schema, err := ee.cat.GetSchema(ee.cat.ActiveDb, p.TableName)
	if err != nil {
		return ResultSet{}, err
	}

	filename := filepath.Join(ee.cat.DatabaseDir, ee.cat.ActiveDb, fmt.Sprintf("%s.db", p.TableName))
	heap := table.NewTableHeap(ee.bpm, filename, schema, ee.pageSize)

	// Acquire Exclusive Lock
	txID := int64(0)
	if activeTx != nil {
		err = ee.lm.Acquire(activeTx.ID, p.TableName, tx.LockExclusive, 1000)
		if err != nil {
			return ResultSet{}, err
		}
		txID = activeTx.ID
	}

	rids, _, valueList, err := heap.Scan(activeTx)
	if err != nil {
		return ResultSet{}, err
	}

	var rowCount int64
	for i, row := range valueList {
		rid := rids[i]

		// Apply WHERE filter
		if p.Where != nil {
			v, err := Evaluate(p.Where, schema.Columns, row)
			if err != nil || v.IsNull || v.Val != true {
				continue
			}
		}

		err = heap.Delete(rid, txID)
		if err != nil {
			return ResultSet{}, err
		}

		rowCount++
	}

	return ResultSet{
		Headers: []string{"rows_affected"},
		Rows:    [][]string{{strconv.FormatInt(rowCount, 10)}},
	}, nil
}

func (ee *ExecutorEngine) executeCreateTable(p *optimizer.PhysicalCreateTable, activeTx *tx.Transaction) (ResultSet, error) {
	err := ee.cat.CreateTable(ee.cat.ActiveDb, p.TableName, p.Columns)
	if err != nil {
		if p.IfNotExists && strings.Contains(err.Error(), "already exists") {
			return ResultSet{Headers: []string{"status"}, Rows: [][]string{{"table already exists (skipped)"}}}, nil
		}
		return ResultSet{}, err
	}

	// Initialize Table data file
	filename := filepath.Join(ee.cat.DatabaseDir, ee.cat.ActiveDb, fmt.Sprintf("%s.db", p.TableName))
	pg, err := ee.bpm.NewPage(filename)
	if err != nil {
		return ResultSet{}, err
	}
	pg.SetType(page.TypeSlottedData)
	_ = ee.bpm.UnpinPage(filename, pg.ID, true)

	// Automatically create an index for the Primary Key
	for _, col := range p.Columns {
		if col.IsPrimaryKey {
			idxName := "pk_" + col.Name
			_ = ee.cat.AddIndex(ee.cat.ActiveDb, p.TableName, idxName, col.Name)
			_, _ = ee.im.GetIndex(ee.cat.ActiveDb, p.TableName, col.Name)
		}
	}

	return ResultSet{Headers: []string{"status"}, Rows: [][]string{{"table created"}}}, nil
}

func (ee *ExecutorEngine) executeDropTable(p *optimizer.PhysicalDropTable, activeTx *tx.Transaction) (ResultSet, error) {
	err := ee.cat.DropTable(ee.cat.ActiveDb, p.TableName)
	if err != nil {
		if p.IfExists {
			return ResultSet{Headers: []string{"status"}, Rows: [][]string{{"table does not exist (skipped)"}}}, nil
		}
		return ResultSet{}, err
	}

	filename := filepath.Join(ee.cat.DatabaseDir, ee.cat.ActiveDb, fmt.Sprintf("%s.db", p.TableName))
	_ = ee.bpm.FlushPage(filename, 0)
	_ = ee.bpm.dm.CloseFile(filename)
	_ = os.Remove(filename)

	return ResultSet{Headers: []string{"status"}, Rows: [][]string{{"table dropped"}}}, nil
}

func (ee *ExecutorEngine) executeCreateDatabase(p *optimizer.PhysicalCreateDatabase, activeTx *tx.Transaction) (ResultSet, error) {
	err := ee.cat.CreateDatabase(p.DbName)
	if err != nil {
		if p.IfNotExists && strings.Contains(err.Error(), "already exists") {
			return ResultSet{Headers: []string{"status"}, Rows: [][]string{{"database already exists (skipped)"}}}, nil
		}
		return ResultSet{}, err
	}
	return ResultSet{Headers: []string{"status"}, Rows: [][]string{{"database created"}}}, nil
}

func (ee *ExecutorEngine) executeDropDatabase(p *optimizer.PhysicalDropDatabase, activeTx *tx.Transaction) (ResultSet, error) {
	err := ee.cat.DropDatabase(p.DbName)
	if err != nil {
		if p.IfExists {
			return ResultSet{Headers: []string{"status"}, Rows: [][]string{{"database does not exist (skipped)"}}}, nil
		}
		return ResultSet{}, err
	}
	return ResultSet{Headers: []string{"status"}, Rows: [][]string{{"database dropped"}}}, nil
}

func (ee *ExecutorEngine) executeCreateIndex(p *optimizer.PhysicalCreateIndex, activeTx *tx.Transaction) (ResultSet, error) {
	err := ee.cat.AddIndex(ee.cat.ActiveDb, p.TableName, p.IndexName, p.ColName)
	if err != nil {
		return ResultSet{}, err
	}

	// Initialize the B+ Tree file and populate it with existing table rows
	bTree, err := ee.im.GetIndex(ee.cat.ActiveDb, p.TableName, p.ColName)
	if err != nil {
		return ResultSet{}, err
	}

	schema, _ := ee.cat.GetSchema(ee.cat.ActiveDb, p.TableName)
	filename := filepath.Join(ee.cat.DatabaseDir, ee.cat.ActiveDb, fmt.Sprintf("%s.db", p.TableName))
	heap := table.NewTableHeap(ee.bpm, filename, schema, ee.pageSize)

	rids, _, values, _ := heap.Scan(activeTx)
	colIdx := colIdx(schema, p.ColName)

	for idx, rowVal := range values {
		if !rowVal.IsNull {
			var keyInt int64
			if rowVal.Type == catalog.TypeInteger {
				v, _ := rowVal.Val.(int32)
				keyInt = int64(v)
			} else {
				keyInt = int64(hashString(fmt.Sprintf("%v", rowVal.Val)))
			}
			_ = bTree.Insert(keyInt, rids[idx])
		}
	}

	return ResultSet{Headers: []string{"status"}, Rows: [][]string{{"index created and built"}}}, nil
}

func (ee *ExecutorEngine) executeDropIndex(p *optimizer.PhysicalDropIndex, activeTx *tx.Transaction) (ResultSet, error) {
	// Look up index schema to get table and column
	var tblName string
	var colName string

	cDb := ee.cat.Databases[ee.cat.ActiveDb]
	for tName, schema := range cDb {
		for idx, col := range schema.Indexes {
			if idx == p.IndexName {
				tblName = tName
				colName = col
				break
			}
		}
	}

	if tblName == "" {
		return ResultSet{}, fmt.Errorf("index not found: %s", p.IndexName)
	}

	err := ee.im.DropIndex(ee.cat.ActiveDb, tblName, colName)
	if err != nil {
		return ResultSet{}, err
	}

	// Delete from catalog metadata
	schema := cDb[tblName]
	delete(schema.Indexes, p.IndexName)
	cDb[tblName] = schema
	_ = ee.cat.Save()

	return ResultSet{Headers: []string{"status"}, Rows: [][]string{{"index dropped"}}}, nil
}

func (ee *ExecutorEngine) executeUse(p *optimizer.PhysicalUse, activeTx *tx.Transaction) (ResultSet, error) {
	err := ee.cat.UseDatabase(p.DbName)
	if err != nil {
		return ResultSet{}, err
	}
	return ResultSet{Headers: []string{"status"}, Rows: [][]string{{fmt.Sprintf("switched to database %s", p.DbName)}}}, nil
}

// ----------------------------------------------------
// Administrative & Diagnostic Executors
// ----------------------------------------------------

func (ee *ExecutorEngine) executeShow(p *optimizer.PhysicalShow, activeTx *tx.Transaction) (ResultSet, error) {
	switch p.Target {
	case "DATABASES":
		var rows [][]string
		for name := range ee.cat.Databases {
			rows = append(rows, []string{name})
		}
		return ResultSet{Headers: []string{"database"}, Rows: rows}, nil
	case "TABLES":
		if ee.cat.ActiveDb == "" {
			return ResultSet{}, fmt.Errorf("no database selected")
		}
		var rows [][]string
		for name := range ee.cat.Databases[ee.cat.ActiveDb] {
			rows = append(rows, []string{name})
		}
		return ResultSet{Headers: []string{"table"}, Rows: rows}, nil
	case "INDEXES":
		if ee.cat.ActiveDb == "" {
			return ResultSet{}, fmt.Errorf("no database selected")
		}
		var rows [][]string
		for tName, schema := range ee.cat.Databases[ee.cat.ActiveDb] {
			for idx, col := range schema.Indexes {
				rows = append(rows, []string{idx, tName, col})
			}
		}
		return ResultSet{Headers: []string{"index_name", "table", "column"}, Rows: rows}, nil
	case "USERS":
		var rows [][]string
		for _, u := range ee.cat.Users {
			rows = append(rows, []string{u.Username, strings.Join(u.Roles, ",")})
		}
		return ResultSet{Headers: []string{"username", "roles"}, Rows: rows}, nil
	case "ROLES":
		var rows [][]string
		for _, r := range ee.cat.Roles {
			rows = append(rows, []string{r.Name})
		}
		return ResultSet{Headers: []string{"role"}, Rows: rows}, nil
	}
	return ResultSet{}, fmt.Errorf("unsupported SHOW target: %s", p.Target)
}

func (ee *ExecutorEngine) executeDescribe(p *optimizer.PhysicalDescribe, activeTx *tx.Transaction) (ResultSet, error) {
	schema, err := ee.cat.GetSchema(ee.cat.ActiveDb, p.TableName)
	if err != nil {
		return ResultSet{}, err
	}

	var rows [][]string
	for _, col := range schema.Columns {
		pkStr := "NO"
		if col.IsPrimaryKey {
			pkStr = "YES"
		}
		nullStr := "YES"
		if !col.IsNullable {
			nullStr = "NO"
		}
		rows = append(rows, []string{col.Name, string(col.Type), pkStr, nullStr, col.DefaultValue})
	}

	return ResultSet{
		Headers: []string{"column", "type", "primary_key", "nullable", "default"},
		Rows:    rows,
	}, nil
}

func (ee *ExecutorEngine) executeExplain(p *optimizer.PhysicalExplain, activeTx *tx.Transaction) (ResultSet, error) {
	trace := p.Child.Explain(0)
	lines := strings.Split(trace, "\n")
	var rows [][]string
	for _, l := range lines {
		if l != "" {
			rows = append(rows, []string{l})
		}
	}
	return ResultSet{Headers: []string{"physical_plan"}, Rows: rows}, nil
}

func (ee *ExecutorEngine) executeTx(p *optimizer.PhysicalTx, activeTx *tx.Transaction) (ResultSet, error) {
	// Transaction commands are routed through the shell directly
	return ResultSet{Headers: []string{"status"}, Rows: [][]string{{"transaction state processed"}}}, nil
}

func (ee *ExecutorEngine) executeUser(p *optimizer.PhysicalUser, activeTx *tx.Transaction) (ResultSet, error) {
	ee.cat.mu.Lock()
	defer ee.cat.mu.Unlock()

	switch p.Action {
	case "CREATE":
		if _, exists := ee.cat.Users[p.Username]; exists {
			return ResultSet{}, fmt.Errorf("user already exists: %s", p.Username)
		}
		ee.cat.Users[p.Username] = catalog.User{
			Username:     p.Username,
			PasswordHash: p.Password, // BCrypt would hash in real production. We store it directly.
			Roles:        []string{"reader"},
		}
	case "DROP":
		if _, exists := ee.cat.Users[p.Username]; !exists {
			return ResultSet{}, fmt.Errorf("user not found: %s", p.Username)
		}
		delete(ee.cat.Users, p.Username)
	}

	ee.cat.mu.Unlock()
	_ = ee.cat.Save()
	ee.cat.mu.Lock()

	return ResultSet{Headers: []string{"status"}, Rows: [][]string{{fmt.Sprintf("user %s processed", p.Username)}}}, nil
}

func (ee *ExecutorEngine) executeRole(p *optimizer.PhysicalRole, activeTx *tx.Transaction) (ResultSet, error) {
	ee.cat.mu.Lock()
	defer ee.cat.mu.Unlock()

	switch p.Action {
	case "CREATE":
		if _, exists := ee.cat.Roles[p.RoleName]; exists {
			return ResultSet{}, fmt.Errorf("role already exists: %s", p.RoleName)
		}
		ee.cat.Roles[p.RoleName] = catalog.Role{
			Name:   p.RoleName,
			Grants: make(map[string][]string),
		}
	case "DROP":
		if _, exists := ee.cat.Roles[p.RoleName]; !exists {
			return ResultSet{}, fmt.Errorf("role not found: %s", p.RoleName)
		}
		delete(ee.cat.Roles, p.RoleName)
	}

	ee.cat.mu.Unlock()
	_ = ee.cat.Save()
	ee.cat.mu.Lock()

	return ResultSet{Headers: []string{"status"}, Rows: [][]string{{fmt.Sprintf("role %s processed", p.RoleName)}}}, nil
}

func (ee *ExecutorEngine) executeGrant(p *optimizer.PhysicalGrant, activeTx *tx.Transaction) (ResultSet, error) {
	ee.cat.mu.Lock()
	defer ee.cat.mu.Unlock()

	// Check if role exists
	role, exists := ee.cat.Roles[p.RoleOrUser]
	if !exists {
		// Try mapping to user roles list instead
		if u, userExists := ee.cat.Users[p.RoleOrUser]; userExists {
			u.Roles = append(u.Roles, p.Privileges...)
			ee.cat.Users[p.RoleOrUser] = u
			ee.cat.mu.Unlock()
			_ = ee.cat.Save()
			ee.cat.mu.Lock()
			return ResultSet{Headers: []string{"status"}, Rows: [][]string{{"privileges granted directly to user"}}}, nil
		}
		return ResultSet{}, fmt.Errorf("role or user not found: %s", p.RoleOrUser)
	}

	if p.IsGrant {
		if role.Grants == nil {
			role.Grants = make(map[string][]string)
		}
		role.Grants[p.TableName] = append(role.Grants[p.TableName], p.Privileges...)
	} else {
		// Revoke logic
		delete(role.Grants, p.TableName)
	}

	ee.cat.Roles[p.RoleOrUser] = role
	ee.cat.mu.Unlock()
	_ = ee.cat.Save()
	ee.cat.mu.Lock()

	return ResultSet{Headers: []string{"status"}, Rows: [][]string{{"grant/revoke command applied"}}}, nil
}

func (ee *ExecutorEngine) executeCopy(p *optimizer.PhysicalCopy, activeTx *tx.Transaction) (ResultSet, error) {
	schema, err := ee.cat.GetSchema(ee.cat.ActiveDb, p.TableName)
	if err != nil {
		return ResultSet{}, err
	}

	if p.IsFrom {
		// COPY FROM CSV
		file, err := os.Open(p.FilePath)
		if err != nil {
			return ResultSet{}, fmt.Errorf("failed to open CSV file: %w", err)
		}
		defer file.Close()

		r := csv.NewReader(file)
		// Skip header line
		_, _ = r.Read()

		filename := filepath.Join(ee.cat.DatabaseDir, ee.cat.ActiveDb, fmt.Sprintf("%s.db", p.TableName))
		heap := table.NewTableHeap(ee.bpm, filename, schema, ee.pageSize)

		// Acquire Exclusive Lock
		txID := int64(0)
		if activeTx != nil {
			err = ee.lm.Acquire(activeTx.ID, p.TableName, tx.LockExclusive, 1000)
			if err != nil {
				return ResultSet{}, err
			}
			txID = activeTx.ID
		}

		var count int64
		for {
			row, err := r.Read()
			if err == io.EOF {
				break
			}
			if err != nil {
				return ResultSet{}, err
			}

			// Map CSV row to schema types
			var values []record.Value
			for i, col := range schema.Columns {
				if i >= len(row) {
					values = append(values, record.Value{IsNull: true})
					continue
				}
				values = append(values, record.NewValue(col.Type, row[i]))
			}

			hdr := record.RecordHeader{Xmin: txID}
			_, err = heap.Insert(hdr, values)
			if err != nil {
				return ResultSet{}, err
			}
			count++
		}

		return ResultSet{Headers: []string{"rows_imported"}, Rows: [][]string{{strconv.FormatInt(count, 10)}}}, nil
	} else {
		// COPY TO CSV
		file, err := os.Create(p.FilePath)
		if err != nil {
			return ResultSet{}, fmt.Errorf("failed to create CSV file: %w", err)
		}
		defer file.Close()

		w := csv.NewWriter(file)
		defer w.Flush()

		// Write Header
		var header []string
		for _, col := range schema.Columns {
			header = append(header, col.Name)
		}
		_ = w.Write(header)

		filename := filepath.Join(ee.cat.DatabaseDir, ee.cat.ActiveDb, fmt.Sprintf("%s.db", p.TableName))
		heap := table.NewTableHeap(ee.bpm, filename, schema, ee.pageSize)

		// Acquire Shared Lock
		if activeTx != nil {
			_ = ee.lm.Acquire(activeTx.ID, p.TableName, tx.LockShared, 1000)
		}

		_, _, values, err := heap.Scan(activeTx)
		if err != nil {
			return ResultSet{}, err
		}

		for _, rowVal := range values {
			var csvRow []string
			for _, val := range rowVal {
				if val.IsNull {
					csvRow = append(csvRow, "NULL")
				} else {
					csvRow = append(csvRow, fmt.Sprintf("%v", val.Val))
				}
			}
			_ = w.Write(csvRow)
		}

		return ResultSet{Headers: []string{"status"}, Rows: [][]string{{"data exported to CSV"}}}, nil
	}
}

func (ee *ExecutorEngine) executeAlterTable(p *optimizer.PhysicalAlterTable, activeTx *tx.Transaction) (ResultSet, error) {
	ee.cat.mu.Lock()
	defer ee.cat.mu.Unlock()

	db, _ := ee.cat.Databases[ee.cat.ActiveDb]
	schema := db[p.TableName]

	if p.Action == "ADD_COLUMN" {
		schema.Columns = append(schema.Columns, *p.ColDef)
	} else if p.Action == "DROP_COLUMN" {
		var newCols []catalog.Column
		for _, col := range schema.Columns {
			if !strings.EqualFold(col.Name, p.ColName) {
				newCols = append(newCols, col)
			}
		}
		schema.Columns = newCols
	}

	db[p.TableName] = schema
	ee.cat.mu.Unlock()
	_ = ee.cat.Save()
	ee.cat.mu.Lock()

	return ResultSet{Headers: []string{"status"}, Rows: [][]string{{"table schema altered"}}}, nil
}

func (ee *ExecutorEngine) executeTruncateTable(p *optimizer.PhysicalTruncateTable, activeTx *tx.Transaction) (ResultSet, error) {
	schema, err := ee.cat.GetSchema(ee.cat.ActiveDb, p.TableName)
	if err != nil {
		return ResultSet{}, err
	}

	filename := filepath.Join(ee.cat.DatabaseDir, ee.cat.ActiveDb, fmt.Sprintf("%s.db", p.TableName))
	_ = ee.bpm.FlushPage(filename, 0)
	_ = ee.bpm.dm.CloseFile(filename)
	_ = os.Remove(filename)

	// Reinitialize empty slotted page
	pg, err := ee.bpm.NewPage(filename)
	if err != nil {
		return ResultSet{}, err
	}
	pg.SetType(page.TypeSlottedData)
	_ = ee.bpm.UnpinPage(filename, pg.ID, true)

	// Reinitialize indexes
	for _, col := range schema.Columns {
		if col.IsPrimaryKey || col.IsUnique || schema.Indexes[col.Name] != "" {
			_ = ee.im.DropIndex(ee.cat.ActiveDb, p.TableName, col.Name)
			_, _ = ee.im.GetIndex(ee.cat.ActiveDb, p.TableName, col.Name)
		}
	}

	return ResultSet{Headers: []string{"status"}, Rows: [][]string{{"table truncated"}}}, nil
}

// ----------------------------------------------------
// Storage Integrity Verification (Milestone 10)
// ----------------------------------------------------

func (ee *ExecutorEngine) VerifyIntegrity() (ResultSet, error) {
	if ee.cat.ActiveDb == "" {
		return ResultSet{}, fmt.Errorf("no database selected")
	}

	db := ee.cat.Databases[ee.cat.ActiveDb]
	var report [][]string

	for tName, schema := range db {
		filename := filepath.Join(ee.cat.DatabaseDir, ee.cat.ActiveDb, fmt.Sprintf("%s.db", tName))
		info, err := os.Stat(filename)
		if err != nil {
			report = append(report, []string{tName, "FAIL", "data heap file missing"})
			continue
		}

		numPages := int32(info.Size() / int64(ee.pageSize))
		corrupted := false
		var recordsScanned int64

		for i := int32(0); i < numPages; i++ {
			p, err := ee.bpm.FetchPage(filename, i)
			if err != nil {
				corrupted = true
				report = append(report, []string{tName, "FAIL", fmt.Sprintf("corrupted page frame %d", i)})
				break
			}

			// Validate header offsets
			fsp := p.GetFreeSpacePointer()
			slotCount := p.GetSlotCount()
			if int(fsp) > len(p.Data) || int(fsp) < page.HeaderSize+int(slotCount)*page.SlotSize {
				corrupted = true
				report = append(report, []string{tName, "FAIL", fmt.Sprintf("corrupted slotted offsets on page %d (FSP: %d, slots: %d)", i, fsp, slotCount)})
				_ = ee.bpm.UnpinPage(filename, i, false)
				break
			}

			for s := 0; s < int(slotCount); s++ {
				offset, length := p.GetSlot(s)
				if length > 0 {
					if int(offset)+int(length) > len(p.Data) {
						corrupted = true
						report = append(report, []string{tName, "FAIL", fmt.Sprintf("corrupted slot %d boundary on page %d", s, i)})
						break
					}
					recordsScanned++
				}
			}

			_ = ee.bpm.UnpinPage(filename, i, false)
			if corrupted {
				break
			}
		}

		if !corrupted {
			// Verify Indexes linkage
			for idxName, colName := range schema.Indexes {
				bTree, err := ee.im.GetIndex(ee.cat.ActiveDb, tName, colName)
				if err != nil {
					report = append(report, []string{fmt.Sprintf("%s.%s", tName, idxName), "FAIL", "failed to open index"})
					continue
				}
				// Point scan of start bounds
				_, err = bTree.SearchRange(-999999, 999999)
				if err != nil {
					report = append(report, []string{fmt.Sprintf("%s.%s", tName, idxName), "FAIL", "corrupted B+ Tree link pointers"})
				} else {
					report = append(report, []string{fmt.Sprintf("%s.%s", tName, idxName), "OK", "B+ Tree index traversed successfully"})
				}
			}

			report = append(report, []string{tName, "OK", fmt.Sprintf("scanned %d active records across %d pages", recordsScanned, numPages)})
		}
	}

	return ResultSet{
		Headers: []string{"entity", "status", "diagnostic"},
		Rows:    report,
	}, nil
}

func (ee *ExecutorEngine) ChecksumDatabase() (ResultSet, error) {
	if ee.cat.ActiveDb == "" {
		return ResultSet{}, fmt.Errorf("no database selected")
	}

	db := ee.cat.Databases[ee.cat.ActiveDb]
	h := sha256.New()

	for tName := range db {
		filename := filepath.Join(ee.cat.DatabaseDir, ee.cat.ActiveDb, fmt.Sprintf("%s.db", tName))
		data, err := os.ReadFile(filename)
		if err == nil {
			h.Write(data)
		}
	}

	checksum := fmt.Sprintf("%x", h.Sum(nil))
	return ResultSet{
		Headers: []string{"database", "sha256_checksum"},
		Rows:    [][]string{{ee.cat.ActiveDb, checksum}},
	}, nil
}
