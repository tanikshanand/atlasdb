package optimizer

import (
	"fmt"
	"strings"

	"github.com/atlasdb/atlasdb/internal/catalog"
	"github.com/atlasdb/atlasdb/internal/sql/ast"
	"github.com/atlasdb/atlasdb/internal/sql/planner"
)

type PhysicalPlan interface {
	String() string
	Explain(depth int) string
}

type Optimizer struct {
	cat      *catalog.Catalog
	activeDb string
}

func NewOptimizer(cat *catalog.Catalog, activeDb string) *Optimizer {
	return &Optimizer{
		cat:      cat,
		activeDb: activeDb,
	}
}

func (o *Optimizer) Optimize(lp planner.LogicalPlan) (PhysicalPlan, error) {
	switch l := lp.(type) {
	case *planner.LogicalTableScan:
		return &PhysicalTableScan{TableName: l.TableName}, nil
	case *planner.LogicalProjection:
		child, err := o.Optimize(l.Child)
		if err != nil {
			return nil, err
		}
		return &PhysicalProjection{Child: child, Projections: l.Projections, Aliases: l.Aliases, Distinct: l.Distinct}, nil
	case *planner.LogicalSelection:
		// Attempt predicate pushdown
		childPlan, err := o.Optimize(l.Child)
		if err != nil {
			return nil, err
		}

		// Check if child is table scan and if we can convert it to index scan
		if ts, ok := childPlan.(*PhysicalTableScan); ok {
			pushed, err := o.tryPushdown(ts.TableName, l.Filter)
			if err == nil && pushed != nil {
				return pushed, nil
			}
			ts.Filter = l.Filter
			return ts, nil
		}
		return &PhysicalSelection{Child: childPlan, Filter: l.Filter}, nil
	case *planner.LogicalSort:
		child, err := o.Optimize(l.Child)
		if err != nil {
			return nil, err
		}

		// Sort optimization: if child is IndexScan and index matches OrderBy column
		if is, ok := child.(*PhysicalIndexScan); ok && len(l.OrderBy) == 1 {
			if id, ok := l.OrderBy[0].Expr.(*ast.Identifier); ok && id.Name == is.ColName {
				is.InOrder = true
				return is, nil // Eliminate physical Sort node!
			}
		}
		return &PhysicalSort{Child: child, OrderBy: l.OrderBy}, nil
	case *planner.LogicalLimit:
		child, err := o.Optimize(l.Child)
		if err != nil {
			return nil, err
		}
		return &PhysicalLimit{Child: child, Limit: l.Limit, Offset: l.Offset}, nil
	case *planner.LogicalJoin:
		left, err := o.Optimize(l.LeftChild)
		if err != nil {
			return nil, err
		}
		right, err := o.Optimize(l.RightChild)
		if err != nil {
			return nil, err
		}
		// Pick HashJoin if there is an equality check, else NestedLoopJoin
		algo := "NESTED_LOOP"
		if bin, ok := l.OnExpr.(*ast.BinaryExpression); ok && bin.Op == "=" {
			algo = "HASH"
		}
		return &PhysicalJoin{LeftChild: left, RightChild: right, OnExpr: l.OnExpr, Algorithm: algo}, nil
	case *planner.LogicalInsert:
		return &PhysicalInsert{TableName: l.TableName, Columns: l.Columns, Values: l.Values}, nil
	case *planner.LogicalUpdate:
		return &PhysicalUpdate{TableName: l.TableName, Columns: l.Columns, Values: l.Values, Where: l.Where}, nil
	case *planner.LogicalDelete:
		return &PhysicalDelete{TableName: l.TableName, Where: l.Where}, nil
	case *planner.LogicalCreateTable:
		return &PhysicalCreateTable{TableName: l.TableName, Columns: l.Columns, IfNotExists: l.IfNotExists}, nil
	case *planner.LogicalDropTable:
		return &PhysicalDropTable{TableName: l.TableName, IfExists: l.IfExists}, nil
	case *planner.LogicalCreateDatabase:
		return &PhysicalCreateDatabase{DbName: l.DbName, IfNotExists: l.IfNotExists}, nil
	case *planner.LogicalDropDatabase:
		return &PhysicalDropDatabase{DbName: l.DbName, IfExists: l.IfExists}, nil
	case *planner.LogicalCreateIndex:
		return &PhysicalCreateIndex{IndexName: l.IndexName, TableName: l.TableName, ColName: l.ColName}, nil
	case *planner.LogicalDropIndex:
		return &PhysicalDropIndex{IndexName: l.IndexName}, nil
	case *planner.LogicalUse:
		return &PhysicalUse{DbName: l.DbName}, nil
	case *planner.LogicalShow:
		return &PhysicalShow{Target: l.Target}, nil
	case *planner.LogicalDescribe:
		return &PhysicalDescribe{TableName: l.TableName}, nil
	case *planner.LogicalExplain:
		child, err := o.Optimize(l.Child)
		if err != nil {
			return nil, err
		}
		return &PhysicalExplain{Analyze: l.Analyze, Child: child}, nil
	case *planner.LogicalTx:
		return &PhysicalTx{Type: l.Type, Name: l.Name}, nil
	case *planner.LogicalUser:
		return &PhysicalUser{Action: l.Action, Username: l.Username, Password: l.Password}, nil
	case *planner.LogicalRole:
		return &PhysicalRole{Action: l.Action, RoleName: l.RoleName}, nil
	case *planner.LogicalGrant:
		return &PhysicalGrant{Privileges: l.Privileges, TableName: l.TableName, RoleOrUser: l.RoleOrUser, IsGrant: l.IsGrant}, nil
	case *planner.LogicalPrepared:
		var qPlan PhysicalPlan
		var err error
		if l.QueryPlan != nil {
			qPlan, err = o.Optimize(l.QueryPlan)
			if err != nil {
				return nil, err
			}
		}
		return &PhysicalPrepared{Action: l.Action, Name: l.Name, QueryPlan: qPlan, Args: l.Args}, nil
	case *planner.LogicalCopy:
		return &PhysicalCopy{TableName: l.TableName, FilePath: l.FilePath, IsFrom: l.IsFrom}, nil
	case *planner.LogicalProcedure:
		return &PhysicalProcedure{Action: l.Action, Name: l.Name, Params: l.Params}, nil
	case *planner.LogicalAlterTable:
		return &PhysicalAlterTable{TableName: l.TableName, Action: l.Action, ColDef: l.ColDef, ColName: l.ColName, NewName: l.NewName}, nil
	case *planner.LogicalTruncateTable:
		return &PhysicalTruncateTable{TableName: l.TableName}, nil
	}

	return nil, fmt.Errorf("unknown logical plan type")
}

func (o *Optimizer) tryPushdown(tableName string, filter ast.Expression) (PhysicalPlan, error) {
	schema, err := o.cat.GetSchema(o.activeDb, tableName)
	if err != nil {
		return nil, err
	}

	// Look for binary expression comparing indexed column to literal
	bin, ok := filter.(*ast.BinaryExpression)
	if !ok {
		return nil, nil
	}

	id, ok := bin.Left.(*ast.Identifier)
	lit, ok2 := bin.Right.(*ast.Literal)
	if !ok || !ok2 {
		return nil, nil
	}

	// Check if an index exists on the column
	var idxName string
	for name, col := range schema.Indexes {
		if col == id.Name {
			idxName = name
			break
		}
	}

	// Check if this column is primary key (which also maps to an index implicitly)
	isPK := false
	for _, col := range schema.Columns {
		if col.Name == id.Name && col.IsPrimaryKey {
			isPK = true
			idxName = "pk_" + id.Name
			break
		}
	}

	if idxName == "" {
		return nil, nil // No index to push down
	}

	// Estimate selectivity and pick IndexScan over TableScan
	// Point query is extremely cheap. Range queries can walk links.
	is := &PhysicalIndexScan{
		IndexName: idxName,
		TableName: tableName,
		ColName:   id.Name,
		Op:        bin.Op,
		Value:     lit.Val,
	}

	// Convert comparison operators to scan bounds
	switch bin.Op {
	case "=":
		is.StartVal = lit.Val
		is.EndVal = lit.Val
	case ">", ">=":
		is.StartVal = lit.Val
	case "<", "<=":
		is.EndVal = lit.Val
	}

	return is, nil
}

// ----------------------------------------------------
// Physical Plan Node Types
// ----------------------------------------------------

type PhysicalTableScan struct {
	TableName string
	Filter    ast.Expression
}

func (p *PhysicalTableScan) String() string {
	if p.Filter != nil {
		return fmt.Sprintf("PhysicalTableScan(%s, Filter: %s)", p.TableName, p.Filter.String())
	}
	return fmt.Sprintf("PhysicalTableScan(%s)", p.TableName)
}
func (p *PhysicalTableScan) Explain(depth int) string {
	indent := strings.Repeat("  ", depth)
	return fmt.Sprintf("%s-> %s", indent, p.String())
}

type PhysicalIndexScan struct {
	IndexName string
	TableName string
	ColName   string
	Op        string
	Value     string
	StartVal  string
	EndVal    string
	Covering  bool
	InOrder   bool
}

func (p *PhysicalIndexScan) String() string {
	opts := ""
	if p.Covering {
		opts += ", COVERING"
	}
	if p.InOrder {
		opts += ", IN-ORDER"
	}
	return fmt.Sprintf("PhysicalIndexScan(%s ON %s(%s %s %s)%s)", p.IndexName, p.TableName, p.ColName, p.Op, p.Value, opts)
}
func (p *PhysicalIndexScan) Explain(depth int) string {
	indent := strings.Repeat("  ", depth)
	return fmt.Sprintf("%s-> %s", indent, p.String())
}

type PhysicalProjection struct {
	Child       PhysicalPlan
	Projections []ast.Expression
	Aliases     []string
	Distinct    bool
}

func (p *PhysicalProjection) String() string {
	d := ""
	if p.Distinct {
		d = "DISTINCT "
	}
	return fmt.Sprintf("PhysicalProjection(%s%v)", d, p.Projections)
}
func (p *PhysicalProjection) Explain(depth int) string {
	indent := strings.Repeat("  ", depth)
	return fmt.Sprintf("%s-> %s\n%s", indent, p.String(), p.Child.Explain(depth+1))
}

type PhysicalSelection struct {
	Child  PhysicalPlan
	Filter ast.Expression
}

func (p *PhysicalSelection) String() string {
	return fmt.Sprintf("PhysicalSelection(Filter: %s)", p.Filter.String())
}
func (p *PhysicalSelection) Explain(depth int) string {
	indent := strings.Repeat("  ", depth)
	return fmt.Sprintf("%s-> %s\n%s", indent, p.String(), p.Child.Explain(depth+1))
}

type PhysicalSort struct {
	Child   PhysicalPlan
	OrderBy []ast.OrderByClause
}

func (p *PhysicalSort) String() string {
	return "PhysicalSort"
}
func (p *PhysicalSort) Explain(depth int) string {
	indent := strings.Repeat("  ", depth)
	return fmt.Sprintf("%s-> %s\n%s", indent, p.String(), p.Child.Explain(depth+1))
}

type PhysicalLimit struct {
	Child  PhysicalPlan
	Limit  int
	Offset int
}

func (p *PhysicalLimit) String() string {
	return fmt.Sprintf("PhysicalLimit(Limit: %d, Offset: %d)", p.Limit, p.Offset)
}
func (p *PhysicalLimit) Explain(depth int) string {
	indent := strings.Repeat("  ", depth)
	return fmt.Sprintf("%s-> %s\n%s", indent, p.String(), p.Child.Explain(depth+1))
}

type PhysicalJoin struct {
	LeftChild  PhysicalPlan
	RightChild PhysicalPlan
	OnExpr     ast.Expression
	Algorithm  string
}

func (p *PhysicalJoin) String() string {
	return fmt.Sprintf("PhysicalJoin(%s ON %s)", p.Algorithm, p.OnExpr.String())
}
func (p *PhysicalJoin) Explain(depth int) string {
	indent := strings.Repeat("  ", depth)
	return fmt.Sprintf("%s-> %s\n%s\n%s", indent, p.String(), p.LeftChild.Explain(depth+1), p.RightChild.Explain(depth+1))
}

type PhysicalInsert struct {
	TableName string
	Columns   []string
	Values    [][]ast.Expression
}

func (p *PhysicalInsert) String() string                  { return fmt.Sprintf("PhysicalInsert(%s)", p.TableName) }
func (p *PhysicalInsert) Explain(depth int) string        { return p.String() }

type PhysicalUpdate struct {
	TableName string
	Columns   []string
	Values    []ast.Expression
	Where     ast.Expression
}

func (p *PhysicalUpdate) String() string                  { return fmt.Sprintf("PhysicalUpdate(%s)", p.TableName) }
func (p *PhysicalUpdate) Explain(depth int) string        { return p.String() }

type PhysicalDelete struct {
	TableName string
	Where     ast.Expression
}

func (p *PhysicalDelete) String() string                  { return fmt.Sprintf("PhysicalDelete(%s)", p.TableName) }
func (p *PhysicalDelete) Explain(depth int) string        { return p.String() }

type PhysicalCreateTable struct {
	TableName   string
	Columns     []catalog.Column
	IfNotExists bool
}

func (p *PhysicalCreateTable) String() string           { return fmt.Sprintf("PhysicalCreateTable(%s)", p.TableName) }
func (p *PhysicalCreateTable) Explain(depth int) string { return p.String() }

type PhysicalDropTable struct {
	TableName string
	IfExists  bool
}

func (p *PhysicalDropTable) String() string           { return fmt.Sprintf("PhysicalDropTable(%s)", p.TableName) }
func (p *PhysicalDropTable) Explain(depth int) string { return p.String() }

type PhysicalCreateDatabase struct {
	DbName      string
	IfNotExists bool
}

func (p *PhysicalCreateDatabase) String() string           { return fmt.Sprintf("PhysicalCreateDatabase(%s)", p.DbName) }
func (p *PhysicalCreateDatabase) Explain(depth int) string { return p.String() }

type PhysicalDropDatabase struct {
	DbName   string
	IfExists bool
}

func (p *PhysicalDropDatabase) String() string           { return fmt.Sprintf("PhysicalDropDatabase(%s)", p.DbName) }
func (p *PhysicalDropDatabase) Explain(depth int) string { return p.String() }

type PhysicalCreateIndex struct {
	IndexName string
	TableName string
	ColName   string
}

func (p *PhysicalCreateIndex) String() string {
	return fmt.Sprintf("PhysicalCreateIndex(%s)", p.IndexName)
}
func (p *PhysicalCreateIndex) Explain(depth int) string { return p.String() }

type PhysicalDropIndex struct {
	IndexName string
}

func (p *PhysicalDropIndex) String() string           { return fmt.Sprintf("PhysicalDropIndex(%s)", p.IndexName) }
func (p *PhysicalDropIndex) Explain(depth int) string { return p.String() }

type PhysicalUse struct {
	DbName string
}

func (p *PhysicalUse) String() string           { return fmt.Sprintf("PhysicalUseDatabase(%s)", p.DbName) }
func (p *PhysicalUse) Explain(depth int) string { return p.String() }

type PhysicalShow struct {
	Target string
}

func (p *PhysicalShow) String() string           { return fmt.Sprintf("PhysicalShow(%s)", p.Target) }
func (p *PhysicalShow) Explain(depth int) string { return p.String() }

type PhysicalDescribe struct {
	TableName string
}

func (p *PhysicalDescribe) String() string           { return fmt.Sprintf("PhysicalDescribeTable(%s)", p.TableName) }
func (p *PhysicalDescribe) Explain(depth int) string { return p.String() }

type PhysicalExplain struct {
	Analyze bool
	Child   PhysicalPlan
}

func (p *PhysicalExplain) String() string           { return fmt.Sprintf("PhysicalExplain(Analyze=%t)", p.Analyze) }
func (p *PhysicalExplain) Explain(depth int) string { return p.Child.Explain(depth) }

type PhysicalTx struct {
	Type string
	Name string
}

func (p *PhysicalTx) String() string           { return fmt.Sprintf("PhysicalTransaction(%s)", p.Type) }
func (p *PhysicalTx) Explain(depth int) string { return p.String() }

type PhysicalUser struct {
	Action   string
	Username string
	Password string
}

func (p *PhysicalUser) String() string           { return fmt.Sprintf("PhysicalUserAction(%s)", p.Action) }
func (p *PhysicalUser) Explain(depth int) string { return p.String() }

type PhysicalRole struct {
	Action   string
	RoleName string
}

func (p *PhysicalRole) String() string           { return fmt.Sprintf("PhysicalRoleAction(%s)", p.Action) }
func (p *PhysicalRole) Explain(depth int) string { return p.String() }

type PhysicalGrant struct {
	Privileges []string
	TableName  string
	RoleOrUser string
	IsGrant    bool
}

func (p *PhysicalGrant) String() string           { return "PhysicalGrantAction" }
func (p *PhysicalGrant) Explain(depth int) string { return p.String() }

type PhysicalPrepared struct {
	Action    string
	Name      string
	QueryPlan PhysicalPlan
	Args      []ast.Expression
}

func (p *PhysicalPrepared) String() string           { return fmt.Sprintf("PhysicalPrepared(%s)", p.Name) }
func (p *PhysicalPrepared) Explain(depth int) string { return p.String() }

type PhysicalCopy struct {
	TableName string
	FilePath  string
	IsFrom    bool
}

func (p *PhysicalCopy) String() string           { return fmt.Sprintf("PhysicalCopy(%s)", p.TableName) }
func (p *PhysicalCopy) Explain(depth int) string { return p.String() }

type PhysicalProcedure struct {
	Action string
	Name   string
	Params []string
}

func (p *PhysicalProcedure) String() string           { return fmt.Sprintf("PhysicalProcedure(%s)", p.Name) }
func (p *PhysicalProcedure) Explain(depth int) string { return p.String() }

type PhysicalAlterTable struct {
	TableName string
	Action    string
	ColDef    *catalog.Column
	ColName   string
	NewName   string
}

func (p *PhysicalAlterTable) String() string           { return fmt.Sprintf("PhysicalAlterTable(%s)", p.TableName) }
func (p *PhysicalAlterTable) Explain(depth int) string { return p.String() }

type PhysicalTruncateTable struct {
	TableName string
}

func (p *PhysicalTruncateTable) String() string           { return fmt.Sprintf("PhysicalTruncate(%s)", p.TableName) }
func (p *PhysicalTruncateTable) Explain(depth int) string { return p.String() }
