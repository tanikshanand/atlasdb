package validator

import (
	"fmt"
	"strings"

	"github.com/atlasdb/atlasdb/internal/catalog"
	"github.com/atlasdb/atlasdb/internal/sql/ast"
)

type Validator struct{}

func NewValidator() *Validator {
	return &Validator{}
}

func (v *Validator) Validate(stmt ast.Statement, cat *catalog.Catalog, currentDb string, username string) error {
	// 1. Enforce RBAC rules if username is provided
	if username != "" && username != "admin" {
		if err := v.checkRBAC(stmt, cat, currentDb, username); err != nil {
			return err
		}
	}

	switch s := stmt.(type) {
	case *ast.SelectStatement:
		return v.validateSelect(s, cat, currentDb)
	case *ast.InsertStatement:
		return v.validateInsert(s, cat, currentDb)
	case *ast.UpdateStatement:
		return v.validateUpdate(s, cat, currentDb)
	case *ast.DeleteStatement:
		return v.validateDelete(s, cat, currentDb)
	case *ast.CreateTableStatement:
		return v.validateCreateTable(s, cat, currentDb)
	case *ast.CreateIndexStatement:
		return v.validateCreateIndex(s, cat, currentDb)
	case *ast.AlterTableStatement:
		return v.validateAlterTable(s, cat, currentDb)
	case *ast.TruncateTableStatement:
		return v.validateTruncateTable(s, cat, currentDb)
	}

	return nil
}

func (v *Validator) validateSelect(s *ast.SelectStatement, cat *catalog.Catalog, currentDb string) error {
	if s.FromTable == "" {
		return nil // simple SELECT e.g., SELECT 1;
	}

	if currentDb == "" {
		return fmt.Errorf("no database selected; execute 'USE <database_name>;' first")
	}

	schema, err := cat.GetSchema(currentDb, s.FromTable)
	if err != nil {
		return err
	}

	// Validate projections
	for _, proj := range s.Projections {
		if id, ok := proj.(*ast.Identifier); ok {
			if id.Name != "*" && !columnExists(schema.Columns, id.Name) {
				// Check if it belongs to join table instead
				if s.JoinTable != "" {
					joinSchema, err := cat.GetSchema(currentDb, s.JoinTable)
					if err == nil && columnExists(joinSchema.Columns, id.Name) {
						continue
					}
				}
				return fmt.Errorf("column not found: %s in table %s", id.Name, s.FromTable)
			}
		}
	}

	return nil
}

func (v *Validator) validateInsert(s *ast.InsertStatement, cat *catalog.Catalog, currentDb string) error {
	if currentDb == "" {
		return fmt.Errorf("no database selected")
	}

	schema, err := cat.GetSchema(currentDb, s.TableName)
	if err != nil {
		return err
	}

	// Check columns
	targetCols := s.Columns
	if len(targetCols) == 0 {
		// Populate all columns
		for _, col := range schema.Columns {
			targetCols = append(targetCols, col.Name)
		}
	}

	for _, colName := range targetCols {
		if !columnExists(schema.Columns, colName) {
			return fmt.Errorf("column '%s' not found in table '%s'", colName, s.TableName)
		}
	}

	// Verify values count matches columns
	for idx, row := range s.Values {
		if len(row) != len(targetCols) {
			return fmt.Errorf("row %d has %d values, expected %d", idx+1, len(row), len(targetCols))
		}
	}

	return nil
}

func (v *Validator) validateUpdate(s *ast.UpdateStatement, cat *catalog.Catalog, currentDb string) error {
	if currentDb == "" {
		return fmt.Errorf("no database selected")
	}

	schema, err := cat.GetSchema(currentDb, s.TableName)
	if err != nil {
		return err
	}

	for _, colName := range s.Columns {
		if !columnExists(schema.Columns, colName) {
			return fmt.Errorf("column '%s' not found in table '%s'", colName, s.TableName)
		}
	}

	return nil
}

func (v *Validator) validateDelete(s *ast.DeleteStatement, cat *catalog.Catalog, currentDb string) error {
	if currentDb == "" {
		return fmt.Errorf("no database selected")
	}

	_, err := cat.GetSchema(currentDb, s.TableName)
	return err
}

func (v *Validator) validateCreateTable(s *ast.CreateTableStatement, cat *catalog.Catalog, currentDb string) error {
	if currentDb == "" {
		return fmt.Errorf("no database selected")
	}

	if s.TableName == "" {
		return fmt.Errorf("table name cannot be empty")
	}

	return nil
}

func (v *Validator) validateCreateIndex(s *ast.CreateIndexStatement, cat *catalog.Catalog, currentDb string) error {
	if currentDb == "" {
		return fmt.Errorf("no database selected")
	}

	schema, err := cat.GetSchema(currentDb, s.TableName)
	if err != nil {
		return err
	}

	if !columnExists(schema.Columns, s.ColName) {
		return fmt.Errorf("column '%s' not found in table '%s'", s.ColName, s.TableName)
	}

	return nil
}

func (v *Validator) validateAlterTable(s *ast.AlterTableStatement, cat *catalog.Catalog, currentDb string) error {
	if currentDb == "" {
		return fmt.Errorf("no database selected")
	}

	_, err := cat.GetSchema(currentDb, s.TableName)
	return err
}

func (v *Validator) validateTruncateTable(s *ast.TruncateTableStatement, cat *catalog.Catalog, currentDb string) error {
	if currentDb == "" {
		return fmt.Errorf("no database selected")
	}

	_, err := cat.GetSchema(currentDb, s.TableName)
	return err
}

func columnExists(columns []catalog.Column, name string) bool {
	for _, col := range columns {
		if col.Name == name {
			return true
		}
	}
	return false
}

// checkRBAC validates privileges of the user based on database or table grants
func (v *Validator) checkRBAC(stmt ast.Statement, cat *catalog.Catalog, currentDb string, username string) error {
	// Find user details
	user, exists := cat.Users[username]
	if !exists {
		return fmt.Errorf("user not found: %s", username)
	}

	// Admin role bypasses all privilege checks
	for _, r := range user.Roles {
		if r == "admin" {
			return nil
		}
	}

	// Identify required privilege
	var reqPriv string
	var tableName string

	switch stmt.(type) {
	case *ast.SelectStatement:
		reqPriv = "SELECT"
		tableName = stmt.(*ast.SelectStatement).FromTable
	case *ast.InsertStatement:
		reqPriv = "INSERT"
		tableName = stmt.(*ast.InsertStatement).TableName
	case *ast.UpdateStatement:
		reqPriv = "UPDATE"
		tableName = stmt.(*ast.UpdateStatement).TableName
	case *ast.DeleteStatement:
		reqPriv = "DELETE"
		tableName = stmt.(*ast.DeleteStatement).TableName
	default:
		// DDL commands require admin role
		return fmt.Errorf("unauthorized: administrative privileges required for user %s", username)
	}

	if tableName == "" {
		return nil // SELECT without FROM
	}

	// Match privileges from granted roles
	for _, userRole := range user.Roles {
		role, exists := cat.Roles[userRole]
		if !exists {
			continue
		}

		privs := role.Grants[tableName]
		for _, p := range privs {
			if p == reqPriv {
				return nil // Authorized!
			}
		}
	}

	return fmt.Errorf("unauthorized: user %s lacks %s privilege on table %s", username, reqPriv, tableName)
}
