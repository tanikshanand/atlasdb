package executor

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/atlasdb/atlasdb/internal/catalog"
	"github.com/atlasdb/atlasdb/internal/sql/ast"
	"github.com/atlasdb/atlasdb/internal/storage/record"
)

// Evaluate evaluates an expression on a row tuple.
func Evaluate(expr ast.Expression, schema []catalog.Column, row []record.Value) (record.Value, error) {
	if expr == nil {
		return record.NewValue(catalog.TypeBoolean, true), nil
	}

	switch e := expr.(type) {
	case *ast.Literal:
		if e.IsNil {
			return record.Value{IsNull: true}, nil
		}
		if e.Type == catalog.TypeBoolean {
			b := (strings.ToLower(e.Val) == "true")
			return record.NewValue(catalog.TypeBoolean, b), nil
		}
		if e.Type == catalog.TypeInteger {
			v, _ := strconv.Atoi(e.Val)
			return record.NewValue(catalog.TypeInteger, int32(v)), nil
		}
		if e.Type == catalog.TypeDouble {
			v, _ := strconv.ParseFloat(e.Val, 64)
			return record.NewValue(catalog.TypeDouble, v), nil
		}
		return record.NewValue(catalog.TypeText, e.Val), nil

	case *ast.Identifier:
		// Resolve column index from schema
		for i, col := range schema {
			if strings.EqualFold(col.Name, e.Name) {
				return row[i], nil
			}
		}
		return record.Value{}, fmt.Errorf("column not found: %s", e.Name)

	case *ast.BinaryExpression:
		leftVal, err := Evaluate(e.Left, schema, row)
		if err != nil {
			return record.Value{}, err
		}
		rightVal, err := Evaluate(e.Right, schema, row)
		if err != nil {
			return record.Value{}, err
		}

		return evaluateBinary(leftVal, e.Op, rightVal)

	case *ast.CaseExpression:
		for i, when := range e.WhenExprs {
			cond, err := Evaluate(when, schema, row)
			if err != nil {
				return record.Value{}, err
			}
			if !cond.IsNull && cond.Val == true {
				return Evaluate(e.ThenExprs[i], schema, row)
			}
		}
		if e.ElseExpr != nil {
			return Evaluate(e.ElseExpr, schema, row)
		}
		return record.Value{IsNull: true}, nil

	case *ast.CastExpression:
		val, err := Evaluate(e.Expr, schema, row)
		if err != nil {
			return record.Value{}, err
		}
		return castValue(val, e.TargetType)
	}

	return record.Value{}, fmt.Errorf("unsupported expression type: %T", expr)
}

func evaluateBinary(left record.Value, op string, right record.Value) (record.Value, error) {
	// NULL propagation
	if left.IsNull || right.IsNull {
		return record.Value{IsNull: true}, nil
	}

	switch op {
	case "=":
		return record.NewValue(catalog.TypeBoolean, compareValues(left, right) == 0), nil
	case "!=", "<>":
		return record.NewValue(catalog.TypeBoolean, compareValues(left, right) != 0), nil
	case "<":
		return record.NewValue(catalog.TypeBoolean, compareValues(left, right) < 0), nil
	case "<=":
		return record.NewValue(catalog.TypeBoolean, compareValues(left, right) <= 0), nil
	case ">":
		return record.NewValue(catalog.TypeBoolean, compareValues(left, right) > 0), nil
	case ">=":
		return record.NewValue(catalog.TypeBoolean, compareValues(left, right) >= 0), nil
	case "AND":
		b1, _ := left.Val.(bool)
		b2, _ := right.Val.(bool)
		return record.NewValue(catalog.TypeBoolean, b1 && b2), nil
	case "OR":
		b1, _ := left.Val.(bool)
		b2, _ := right.Val.(bool)
		return record.NewValue(catalog.TypeBoolean, b1 || b2), nil
	case "+":
		return addValues(left, right)
	case "-":
		return subtractValues(left, right)
	}

	return record.Value{}, fmt.Errorf("unsupported binary operator: %s", op)
}

func compareValues(left, right record.Value) int {
	// Simple conversions for comparison
	switch left.Type {
	case catalog.TypeInteger, catalog.TypeBigInt:
		var v1 int64
		if left.Type == catalog.TypeInteger {
			if v, ok := left.Val.(int32); ok {
				v1 = int64(v)
			}
		} else {
			if v, ok := left.Val.(int64); ok {
				v1 = v
			}
		}
		var v2 int64
		if right.Type == catalog.TypeInteger {
			if v, ok := right.Val.(int32); ok {
				v2 = int64(v)
			}
		} else {
			if v, ok := right.Val.(int64); ok {
				v2 = v
			}
		}
		if v1 < v2 {
			return -1
		} else if v1 > v2 {
			return 1
		}
		return 0
	case catalog.TypeDouble, catalog.TypeFloat:
		var v1 float64
		if left.Type == catalog.TypeFloat {
			if v, ok := left.Val.(float32); ok {
				v1 = float64(v)
			}
		} else {
			if v, ok := left.Val.(float64); ok {
				v1 = v
			}
		}
		var v2 float64
		if right.Type == catalog.TypeFloat {
			if v, ok := right.Val.(float32); ok {
				v2 = float64(v)
			}
		} else {
			if v, ok := right.Val.(float64); ok {
				v2 = v
			}
		}
		if v1 < v2 {
			return -1
		} else if v1 > v2 {
			return 1
		}
		return 0
	case catalog.TypeText, catalog.TypeVarChar:
		s1, _ := left.Val.(string)
		s2, _ := right.Val.(string)
		return strings.Compare(s1, s2)
	case catalog.TypeBoolean:
		b1, _ := left.Val.(bool)
		b2, _ := right.Val.(bool)
		if b1 == b2 {
			return 0
		}
		if !b1 {
			return -1
		}
		return 1
	}
	return 0
}

func addValues(left, right record.Value) (record.Value, error) {
	if left.Type == catalog.TypeInteger && right.Type == catalog.TypeInteger {
		v1, _ := left.Val.(int32)
		v2, _ := right.Val.(int32)
		return record.NewValue(catalog.TypeInteger, v1+v2), nil
	}
	if left.Type == catalog.TypeDouble && right.Type == catalog.TypeDouble {
		v1, _ := left.Val.(float64)
		v2, _ := right.Val.(float64)
		return record.NewValue(catalog.TypeDouble, v1+v2), nil
	}
	return record.Value{}, fmt.Errorf("type mismatch in addition")
}

func subtractValues(left, right record.Value) (record.Value, error) {
	if left.Type == catalog.TypeInteger && right.Type == catalog.TypeInteger {
		v1, _ := left.Val.(int32)
		v2, _ := right.Val.(int32)
		return record.NewValue(catalog.TypeInteger, v1-v2), nil
	}
	return record.Value{}, fmt.Errorf("type mismatch in subtraction")
}

func castValue(val record.Value, target catalog.DataType) (record.Value, error) {
	if val.IsNull {
		return record.Value{Type: target, IsNull: true}, nil
	}

	strVal := fmt.Sprintf("%v", val.Val)
	switch target {
	case catalog.TypeInteger:
		v, err := strconv.Atoi(strVal)
		if err != nil {
			return record.Value{}, err
		}
		return record.NewValue(catalog.TypeInteger, int32(v)), nil
	case catalog.TypeBigInt:
		v, err := strconv.ParseInt(strVal, 10, 64)
		if err != nil {
			return record.Value{}, err
		}
		return record.NewValue(catalog.TypeBigInt, v), nil
	case catalog.TypeDouble:
		v, err := strconv.ParseFloat(strVal, 64)
		if err != nil {
			return record.Value{}, err
		}
		return record.NewValue(catalog.TypeDouble, v), nil
	case catalog.TypeText:
		return record.NewValue(catalog.TypeText, strVal), nil
	}
	return record.Value{}, fmt.Errorf("unsupported cast target")
}
