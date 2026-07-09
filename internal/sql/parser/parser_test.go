package parser

import (
	"testing"

	"github.com/atlasdb/atlasdb/internal/sql/ast"
	"github.com/atlasdb/atlasdb/internal/sql/lexer"
	"github.com/atlasdb/atlasdb/internal/sql/planner"
)

func TestLexerAndParser(t *testing.T) {
	sql := "SELECT id, name FROM users WHERE age > 21 AND role = 'admin' ORDER BY age DESC LIMIT 10;"

	lex := lexer.NewLexer(sql)
	tokens, err := lex.Tokenize()
	if err != nil {
		t.Fatalf("failed to tokenize: %v", err)
	}

	p := NewParser(tokens)
	stmt, err := p.Parse()
	if err != nil {
		t.Fatalf("failed to parse: %v", err)
	}

	selectStmt, ok := stmt.(*ast.SelectStatement)
	if !ok {
		t.Fatalf("expected SelectStatement, got %T", stmt)
	}

	if selectStmt.FromTable != "users" {
		t.Errorf("expected table 'users', got '%s'", selectStmt.FromTable)
	}

	if len(selectStmt.Projections) != 2 {
		t.Errorf("expected 2 projections, got %d", len(selectStmt.Projections))
	}

	// Verify planning
	pl := planner.NewPlanner()
	logicalPlan, err := pl.Plan(stmt)
	if err != nil {
		t.Fatalf("failed to plan: %v", err)
	}

	planStr := logicalPlan.String()
	if !stringsContains(planStr, "Projection") || !stringsContains(planStr, "Filter") || !stringsContains(planStr, "TableScan") {
		t.Errorf("logical plan missing expected nodes, got: %s", planStr)
	}
}

func stringsContains(s, sub string) bool {
	return len(s) >= len(sub) && (s == sub || stringsContains(s[1:], sub) || s[:len(sub)] == sub)
}
