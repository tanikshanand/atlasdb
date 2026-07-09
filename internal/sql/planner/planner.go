package planner

import (
	"fmt"

	"github.com/atlasdb/atlasdb/internal/catalog"
	"github.com/atlasdb/atlasdb/internal/sql/ast"
)

type LogicalPlan interface {
	String() string
}

type Planner struct{}

func NewPlanner() *Planner {
	return &Planner{}
}

func (pl *Planner) Plan(stmt ast.Statement) (LogicalPlan, error) {
	switch s := stmt.(type) {
	case *ast.SelectStatement:
		return pl.planSelect(s)
	case *ast.InsertStatement:
		return &LogicalInsert{TableName: s.TableName, Columns: s.Columns, Values: s.Values}, nil
	case *ast.UpdateStatement:
		return &LogicalUpdate{TableName: s.TableName, Columns: s.Columns, Values: s.Values, Where: s.Where}, nil
	case *ast.DeleteStatement:
		return &LogicalDelete{TableName: s.TableName, Where: s.Where}, nil
	case *ast.CreateTableStatement:
		return &LogicalCreateTable{TableName: s.TableName, Columns: s.Columns, IfNotExists: s.IfNotExists}, nil
	case *ast.DropTableStatement:
		return &LogicalDropTable{TableName: s.TableName, IfExists: s.IfExists}, nil
	case *ast.CreateDatabaseStatement:
		return &LogicalCreateDatabase{DbName: s.DbName, IfNotExists: s.IfNotExists}, nil
	case *ast.DropDatabaseStatement:
		return &LogicalDropDatabase{DbName: s.DbName, IfExists: s.IfExists}, nil
	case *ast.CreateIndexStatement:
		return &LogicalCreateIndex{IndexName: s.IndexName, TableName: s.TableName, ColName: s.ColName}, nil
	case *ast.DropIndexStatement:
		return &LogicalDropIndex{IndexName: s.IndexName}, nil
	case *ast.UseStatement:
		return &LogicalUse{DbName: s.DbName}, nil
	case *ast.ShowStatement:
		return &LogicalShow{Target: s.Target}, nil
	case *ast.DescribeStatement:
		return &LogicalDescribe{TableName: s.TableName}, nil
	case *ast.ExplainStatement:
		child, err := pl.Plan(s.Stmt)
		if err != nil {
			return nil, err
		}
		return &LogicalExplain{Analyze: s.Analyze, Child: child}, nil
	case *ast.TxStatement:
		return &LogicalTx{Type: s.Type, Name: s.Name}, nil
	case *ast.UserStatement:
		return &LogicalUser{Action: s.Action, Username: s.Username, Password: s.Password}, nil
	case *ast.RoleStatement:
		return &LogicalRole{Action: s.Action, RoleName: s.RoleName}, nil
	case *ast.GrantStatement:
		return &LogicalGrant{Privileges: s.Privileges, TableName: s.TableName, RoleOrUser: s.RoleOrUser, IsGrant: s.IsGrant}, nil
	case *ast.PreparedStmtStatement:
		var qPlan LogicalPlan
		var err error
		if s.Query != nil {
			qPlan, err = pl.Plan(s.Query)
			if err != nil {
				return nil, err
			}
		}
		return &LogicalPrepared{Action: s.Action, Name: s.Name, QueryPlan: qPlan, Args: s.Args}, nil
	case *ast.CopyStatement:
		return &LogicalCopy{TableName: s.TableName, FilePath: s.FilePath, IsFrom: s.IsFrom}, nil
	case *ast.ProcedureStatement:
		return &LogicalProcedure{Action: s.Action, Name: s.Name, Params: s.Params}, nil
	case *ast.AlterTableStatement:
		return &LogicalAlterTable{TableName: s.TableName, Action: s.Action, ColDef: s.ColDef, ColName: s.ColName, NewName: s.NewName}, nil
	case *ast.TruncateTableStatement:
		return &LogicalTruncateTable{TableName: s.TableName}, nil
	}

	return nil, fmt.Errorf("unsupported AST node type")
}

func (pl *Planner) planSelect(s *ast.SelectStatement) (LogicalPlan, error) {
	// Build leaves up to root:
	// TableScan -> Join -> Selection (WHERE) -> Sort (ORDER BY) -> Limit -> Projection
	var plan LogicalPlan

	if s.FromTable != "" {
		plan = &LogicalTableScan{TableName: s.FromTable}

		if s.JoinTable != "" {
			right := &LogicalTableScan{TableName: s.JoinTable}
			plan = &LogicalJoin{
				Type:       s.JoinType,
				LeftChild:  plan,
				RightChild: right,
				OnExpr:     s.JoinOn,
			}
		}
	}

	if s.Where != nil {
		plan = &LogicalSelection{
			Child:  plan,
			Filter: s.Where,
		}
	}

	if len(s.OrderBy) > 0 {
		plan = &LogicalSort{
			Child:   plan,
			OrderBy: s.OrderBy,
		}
	}

	if s.Limit > 0 || s.Offset > 0 {
		plan = &LogicalLimit{
			Child:  plan,
			Limit:  s.Limit,
			Offset: s.Offset,
		}
	}

	// Projection is always root for SELECT queries
	plan = &LogicalProjection{
		Child:       plan,
		Projections: s.Projections,
		Aliases:     s.Aliases,
		Distinct:    s.Distinct,
	}

	return plan, nil
}

// ----------------------------------------------------
// Logical Plan Node Types
// ----------------------------------------------------

type LogicalTableScan struct {
	TableName string
}

func (l *LogicalTableScan) String() string { return fmt.Sprintf("TableScan(%s)", l.TableName) }

type LogicalProjection struct {
	Child       LogicalPlan
	Projections []ast.Expression
	Aliases     []string
	Distinct    bool
}

func (l *LogicalProjection) String() string {
	distinctStr := ""
	if l.Distinct {
		distinctStr = "DISTINCT "
	}
	return fmt.Sprintf("Projection(%s%v, child=%s)", distinctStr, l.Projections, l.Child)
}

type LogicalSelection struct {
	Child  LogicalPlan
	Filter ast.Expression
}

func (l *LogicalSelection) String() string {
	return fmt.Sprintf("Filter(%s, child=%s)", l.Filter.String(), l.Child)
}

type LogicalSort struct {
	Child   LogicalPlan
	OrderBy []ast.OrderByClause
}

func (l *LogicalSort) String() string { return fmt.Sprintf("Sort(%v, child=%s)", l.OrderBy, l.Child) }

type LogicalLimit struct {
	Child  LogicalPlan
	Limit  int
	Offset int
}

func (l *LogicalLimit) String() string {
	return fmt.Sprintf("Limit(limit=%d, offset=%d, child=%s)", l.Limit, l.Offset, l.Child)
}

type LogicalJoin struct {
	Type       string
	LeftChild  LogicalPlan
	RightChild LogicalPlan
	OnExpr     ast.Expression
}

func (l *LogicalJoin) String() string {
	return fmt.Sprintf("Join(%s ON %s, left=%s, right=%s)", l.Type, l.OnExpr, l.LeftChild, l.RightChild)
}

type LogicalInsert struct {
	TableName string
	Columns   []string
	Values    [][]ast.Expression
}

func (l *LogicalInsert) String() string { return fmt.Sprintf("InsertInto(%s)", l.TableName) }

type LogicalUpdate struct {
	TableName string
	Columns   []string
	Values    []ast.Expression
	Where     ast.Expression
}

func (l *LogicalUpdate) String() string { return fmt.Sprintf("Update(%s)", l.TableName) }

type LogicalDelete struct {
	TableName string
	Where     ast.Expression
}

func (l *LogicalDelete) String() string { return fmt.Sprintf("DeleteFrom(%s)", l.TableName) }

type LogicalCreateTable struct {
	TableName   string
	Columns     []catalog.Column
	IfNotExists bool
}

func (l *LogicalCreateTable) String() string { return fmt.Sprintf("CreateTable(%s)", l.TableName) }

type LogicalDropTable struct {
	TableName string
	IfExists  bool
}

func (l *LogicalDropTable) String() string { return fmt.Sprintf("DropTable(%s)", l.TableName) }

type LogicalCreateDatabase struct {
	DbName      string
	IfNotExists bool
}

func (l *LogicalCreateDatabase) String() string { return fmt.Sprintf("CreateDatabase(%s)", l.DbName) }

type LogicalDropDatabase struct {
	DbName   string
	IfExists bool
}

func (l *LogicalDropDatabase) String() string { return fmt.Sprintf("DropDatabase(%s)", l.DbName) }

type LogicalCreateIndex struct {
	IndexName string
	TableName string
	ColName   string
}

func (l *LogicalCreateIndex) String() string {
	return fmt.Sprintf("CreateIndex(%s ON %s(%s))", l.IndexName, l.TableName, l.ColName)
}

type LogicalDropIndex struct {
	IndexName string
}

func (l *LogicalDropIndex) String() string { return fmt.Sprintf("DropIndex(%s)", l.IndexName) }

type LogicalUse struct {
	DbName string
}

func (l *LogicalUse) String() string { return fmt.Sprintf("UseDatabase(%s)", l.DbName) }

type LogicalShow struct {
	Target string
}

func (l *LogicalShow) String() string { return fmt.Sprintf("Show(%s)", l.Target) }

type LogicalDescribe struct {
	TableName string
}

func (l *LogicalDescribe) String() string { return fmt.Sprintf("DescribeTable(%s)", l.TableName) }

type LogicalExplain struct {
	Analyze bool
	Child   LogicalPlan
}

func (l *LogicalExplain) String() string { return fmt.Sprintf("Explain(child=%s)", l.Child) }

type LogicalTx struct {
	Type string
	Name string
}

func (l *LogicalTx) String() string { return fmt.Sprintf("Transaction(%s)", l.Type) }

type LogicalUser struct {
	Action   string
	Username string
	Password string
}

func (l *LogicalUser) String() string {
	return fmt.Sprintf("UserAction(%s %s)", l.Action, l.Username)
}

type LogicalRole struct {
	Action   string
	RoleName string
}

func (l *LogicalRole) String() string { return fmt.Sprintf("RoleAction(%s %s)", l.Action, l.RoleName) }

type LogicalGrant struct {
	Privileges []string
	TableName  string
	RoleOrUser string
	IsGrant    bool
}

func (l *LogicalGrant) String() string { return "GrantAction" }

type LogicalPrepared struct {
	Action    string
	Name      string
	QueryPlan LogicalPlan
	Args      []ast.Expression
}

func (l *LogicalPrepared) String() string { return fmt.Sprintf("PreparedStmt(%s %s)", l.Action, l.Name) }

type LogicalCopy struct {
	TableName string
	FilePath  string
	IsFrom    bool
}

func (l *LogicalCopy) String() string { return fmt.Sprintf("Copy(%s)", l.TableName) }

type LogicalProcedure struct {
	Action string
	Name   string
	Params []string
}

func (l *LogicalProcedure) String() string { return fmt.Sprintf("Procedure(%s)", l.Name) }

type LogicalAlterTable struct {
	TableName string
	Action    string
	ColDef    *catalog.Column
	ColName   string
	NewName   string
}

func (l *LogicalAlterTable) String() string { return fmt.Sprintf("AlterTable(%s)", l.TableName) }

type LogicalTruncateTable struct {
	TableName string
}

func (l *LogicalTruncateTable) String() string { return fmt.Sprintf("Truncate(%s)", l.TableName) }
