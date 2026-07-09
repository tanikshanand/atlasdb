package ast

import (
	"fmt"
	"strings"

	"github.com/atlasdb/atlasdb/internal/catalog"
)

type Node interface {
	String() string
}

type Statement interface {
	Node
	statementNode()
}

type Expression interface {
	Node
	expressionNode()
}

// ----------------------------------------------------
// Statements
// ----------------------------------------------------

type SelectStatement struct {
	Distinct    bool
	Projections []Expression
	Aliases     []string // Empty or matched to projections
	FromTable   string
	JoinType    string // "INNER", "LEFT", "RIGHT", "CROSS"
	JoinTable   string
	JoinOn      Expression
	Where       Expression
	OrderBy     []OrderByClause
	Limit       int
	Offset      int
	CTE         *CTEClause
}

func (s *SelectStatement) statementNode() {}
func (s *SelectStatement) String() string {
	return "SELECT"
}

type OrderByClause struct {
	Expr Expression
	Desc bool
}

type CTEClause struct {
	Name      string
	Recursive bool
	Query     *SelectStatement
}

type InsertStatement struct {
	TableName string
	Columns   []string
	Values    [][]Expression
}

func (s *InsertStatement) statementNode() {}
func (s *InsertStatement) String() string {
	return "INSERT"
}

type UpdateStatement struct {
	TableName string
	Columns   []string
	Values    []Expression
	Where     Expression
}

func (s *UpdateStatement) statementNode() {}
func (s *UpdateStatement) String() string {
	return "UPDATE"
}

type DeleteStatement struct {
	TableName string
	Where     Expression
}

func (s *DeleteStatement) statementNode() {}
func (s *DeleteStatement) String() string {
	return "DELETE"
}

type CreateTableStatement struct {
	TableName   string
	Columns     []catalog.Column
	IfNotExists bool
}

func (s *CreateTableStatement) statementNode() {}
func (s *CreateTableStatement) String() string {
	return "CREATE TABLE"
}

type DropTableStatement struct {
	TableName string
	IfExists  bool
}

func (s *DropTableStatement) statementNode() {}
func (s *DropTableStatement) String() string {
	return "DROP TABLE"
}

type CreateDatabaseStatement struct {
	DbName      string
	IfNotExists bool
}

func (s *CreateDatabaseStatement) statementNode() {}
func (s *CreateDatabaseStatement) String() string {
	return "CREATE DATABASE"
}

type DropDatabaseStatement struct {
	DbName   string
	IfExists bool
}

func (s *DropDatabaseStatement) statementNode() {}
func (s *DropDatabaseStatement) String() string {
	return "DROP DATABASE"
}

type CreateIndexStatement struct {
	IndexName string
	TableName string
	ColName   string
}

func (s *CreateIndexStatement) statementNode() {}
func (s *CreateIndexStatement) String() string {
	return "CREATE INDEX"
}

type DropIndexStatement struct {
	IndexName string
}

func (s *DropIndexStatement) statementNode() {}
func (s *DropIndexStatement) String() string {
	return "DROP INDEX"
}

type UseStatement struct {
	DbName string
}

func (s *UseStatement) statementNode() {}
func (s *UseStatement) String() string {
	return "USE"
}

type ShowStatement struct {
	Target string // "DATABASES", "TABLES", "INDEXES", "USERS", "ROLES", "WAL", "LOCKS"
}

func (s *ShowStatement) statementNode() {}
func (s *ShowStatement) String() string {
	return "SHOW"
}

type DescribeStatement struct {
	TableName string
}

func (s *DescribeStatement) statementNode() {}
func (s *DescribeStatement) String() string {
	return "DESCRIBE"
}

type ExplainStatement struct {
	Analyze bool
	Stmt    Statement
}

func (s *ExplainStatement) statementNode() {}
func (s *ExplainStatement) String() string {
	return "EXPLAIN"
}

type TxStatement struct {
	Type string // "BEGIN", "COMMIT", "ROLLBACK", "SAVEPOINT", "ROLLBACK_TO_SAVEPOINT", "RELEASE_SAVEPOINT"
	Name string // for savepoints
}

func (s *TxStatement) statementNode() {}
func (s *TxStatement) String() string {
	return "TRANSACTION"
}

type UserStatement struct {
	Action   string // "CREATE", "ALTER", "DROP"
	Username string
	Password string
}

func (s *UserStatement) statementNode() {}
func (s *UserStatement) String() string {
	return "USER"
}

type RoleStatement struct {
	Action   string // "CREATE", "DROP"
	RoleName string
}

func (s *RoleStatement) statementNode() {}
func (s *RoleStatement) String() string {
	return "ROLE"
}

type GrantStatement struct {
	Privileges []string
	TableName  string
	RoleOrUser string
	IsGrant    bool // true for GRANT, false for REVOKE
}

func (s *GrantStatement) statementNode() {}
func (s *GrantStatement) String() string {
	return "GRANT/REVOKE"
}

type PreparedStmtStatement struct {
	Action string // "PREPARE", "EXECUTE", "DEALLOCATE"
	Name   string
	Query  Statement
	Args   []Expression
}

func (s *PreparedStmtStatement) statementNode() {}
func (s *PreparedStmtStatement) String() string {
	return "PREPARED_STMT"
}

type CopyStatement struct {
	TableName string
	FilePath  string
	IsFrom    bool // true for COPY FROM, false for COPY TO
}

func (s *CopyStatement) statementNode() {}
func (s *CopyStatement) String() string {
	return "COPY"
}

type ProcedureStatement struct {
	Action string // "CREATE", "CALL"
	Name   string
	Params []string
	Body   []Statement
}

func (s *ProcedureStatement) statementNode() {}
func (s *ProcedureStatement) String() string {
	return "PROCEDURE"
}

type AlterTableStatement struct {
	TableName string
	Action    string // "ADD_COLUMN", "DROP_COLUMN", "RENAME_COLUMN", "RENAME_TABLE"
	ColDef    *catalog.Column
	ColName   string
	NewName   string
}

func (s *AlterTableStatement) statementNode() {}
func (s *AlterTableStatement) String() string {
	return "ALTER TABLE"
}

type TruncateTableStatement struct {
	TableName string
}

func (s *TruncateTableStatement) statementNode() {}
func (s *TruncateTableStatement) String() string {
	return "TRUNCATE"
}

// ----------------------------------------------------
// Expressions
// ----------------------------------------------------

type Literal struct {
	Type  catalog.DataType
	Val   string
	IsNil bool
}

func (e *Literal) expressionNode() {}
func (e *Literal) String() string {
	if e.IsNil {
		return "NULL"
	}
	return e.Val
}

type Identifier struct {
	Name string
}

func (e *Identifier) expressionNode() {}
func (e *Identifier) String() string {
	return e.Name
}

type BinaryExpression struct {
	Left  Expression
	Op    string
	Right Expression
}

func (e *BinaryExpression) expressionNode() {}
func (e *BinaryExpression) String() string {
	return fmt.Sprintf("(%s %s %s)", e.Left.String(), e.Op, e.Right.String())
}

type FunctionCall struct {
	Name string
	Args []Expression
}

func (e *FunctionCall) expressionNode() {}
func (e *FunctionCall) String() string {
	var args []string
	for _, a := range e.Args {
		args = append(args, a.String())
	}
	return fmt.Sprintf("%s(%s)", e.Name, strings.Join(args, ", "))
}

type CaseExpression struct {
	WhenExprs []Expression
	ThenExprs []Expression
	ElseExpr  Expression
}

func (e *CaseExpression) expressionNode() {}
func (e *CaseExpression) String() string {
	return "CASE"
}

type CastExpression struct {
	Expr       Expression
	TargetType catalog.DataType
}

func (e *CastExpression) expressionNode() {}
func (e *CastExpression) String() string {
	return fmt.Sprintf("CAST(%s AS %s)", e.Expr.String(), e.TargetType)
}
