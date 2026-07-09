package parser

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/atlasdb/atlasdb/internal/catalog"
	"github.com/atlasdb/atlasdb/internal/sql/ast"
	"github.com/atlasdb/atlasdb/internal/sql/lexer"
)

type Parser struct {
	tokens []lexer.Token
	pos    int
}

func NewParser(tokens []lexer.Token) *Parser {
	return &Parser{
		tokens: tokens,
		pos:    0,
	}
}

func (p *Parser) peek() lexer.Token {
	if p.pos >= len(p.tokens) {
		return lexer.Token{Type: lexer.TokenEOF, Value: ""}
	}
	return p.tokens[p.pos]
}

func (p *Parser) advance() lexer.Token {
	tok := p.peek()
	if tok.Type != lexer.TokenEOF {
		p.pos++
	}
	return tok
}

func (p *Parser) matchKeyword(kw string) bool {
	tok := p.peek()
	if tok.Type == lexer.TokenKeyword && strings.ToUpper(tok.Value) == kw {
		p.advance()
		return true
	}
	return false
}

func (p *Parser) matchSymbol(sym string) bool {
	tok := p.peek()
	if tok.Type == lexer.TokenSymbol && tok.Value == sym {
		p.advance()
		return true
	}
	return false
}

func (p *Parser) expectKeyword(kw string) error {
	tok := p.peek()
	if tok.Type != lexer.TokenKeyword || strings.ToUpper(tok.Value) != kw {
		return fmt.Errorf("expected keyword '%s', got '%s' at line %d, col %d", kw, tok.Value, tok.Line, tok.Column)
	}
	p.advance()
	return nil
}

func (p *Parser) expectSymbol(sym string) error {
	tok := p.peek()
	if tok.Type != lexer.TokenSymbol || tok.Value != sym {
		return fmt.Errorf("expected symbol '%s', got '%s' at line %d, col %d", sym, tok.Value, tok.Line, tok.Column)
	}
	p.advance()
	return nil
}

func (p *Parser) Parse() (ast.Statement, error) {
	tok := p.peek()
	if tok.Type == lexer.TokenEOF {
		return nil, fmt.Errorf("empty statement")
	}

	if tok.Type == lexer.TokenKeyword {
		switch strings.ToUpper(tok.Value) {
		case "SELECT":
			return p.parseSelect()
		case "INSERT":
			return p.parseInsert()
		case "UPDATE":
			return p.parseUpdate()
		case "DELETE":
			return p.parseDelete()
		case "CREATE":
			return p.parseCreate()
		case "DROP":
			return p.parseDrop()
		case "ALTER":
			return p.parseAlter()
		case "TRUNCATE":
			return p.parseTruncate()
		case "USE":
			return p.parseUse()
		case "SHOW":
			return p.parseShow()
		case "DESCRIBE":
			return p.parseDescribe()
		case "EXPLAIN":
			return p.parseExplain()
		case "BEGIN", "COMMIT", "ROLLBACK", "SAVEPOINT", "RELEASE":
			return p.parseTx()
		case "PREPARE", "EXECUTE", "DEALLOCATE":
			return p.parsePrepared()
		case "COPY":
			return p.parseCopy()
		case "CALL":
			return p.parseCall()
		case "GRANT", "REVOKE":
			return p.parseGrant()
		}
	}

	return nil, fmt.Errorf("unknown statement starting with '%s' at line %d, col %d", tok.Value, tok.Line, tok.Column)
}

// ----------------------------------------------------
// Parser Sub-Methods
// ----------------------------------------------------

func (p *Parser) parseSelect() (ast.Statement, error) {
	if err := p.expectKeyword("SELECT"); err != nil {
		return nil, err
	}

	stmt := &SelectStatementParser{p: p}
	return stmt.Parse()
}

type SelectStatementParser struct {
	p *Parser
}

func (s *SelectStatementParser) Parse() (*ast.SelectStatement, error) {
	stmt := &ast.SelectStatement{}

	if s.p.matchKeyword("DISTINCT") {
		stmt.Distinct = true
	}

	// 1. Projections
	for {
		if s.p.matchSymbol("*") {
			stmt.Projections = append(stmt.Projections, &ast.Identifier{Name: "*"})
		} else {
			expr, err := s.p.parseExpression(0)
			if err != nil {
				return nil, err
			}
			stmt.Projections = append(stmt.Projections, expr)
		}

		alias := ""
		if s.p.matchKeyword("AS") {
			tok := s.p.advance()
			if tok.Type != lexer.TokenIdentifier {
				return nil, fmt.Errorf("expected alias identifier, got '%s'", tok.Value)
			}
			alias = tok.Value
		} else if s.p.peek().Type == lexer.TokenIdentifier {
			alias = s.p.advance().Value
		}
		stmt.Aliases = append(stmt.Aliases, alias)

		if !s.p.matchSymbol(",") {
			break
		}
	}

	// 2. FROM Clause
	if s.p.matchKeyword("FROM") {
		tok := s.p.advance()
		if tok.Type != lexer.TokenIdentifier {
			return nil, fmt.Errorf("expected table identifier after FROM, got '%s'", tok.Value)
		}
		stmt.FromTable = tok.Value

		// 3. JOINs
		if s.p.matchKeyword("JOIN") || s.p.matchKeyword("LEFT") || s.p.matchKeyword("RIGHT") || s.p.matchKeyword("CROSS") || s.p.matchKeyword("INNER") {
			pType := "INNER"
			prev := s.p.tokens[s.p.pos-1].Value
			if prev == "LEFT" {
				_ = s.p.expectKeyword("JOIN")
				pType = "LEFT"
			} else if prev == "RIGHT" {
				_ = s.p.expectKeyword("JOIN")
				pType = "RIGHT"
			} else if prev == "CROSS" {
				_ = s.p.expectKeyword("JOIN")
				pType = "CROSS"
			} else if prev == "INNER" {
				_ = s.p.expectKeyword("JOIN")
			}

			tok = s.p.advance()
			if tok.Type != lexer.TokenIdentifier {
				return nil, fmt.Errorf("expected table name for join, got '%s'", tok.Value)
			}
			stmt.JoinType = pType
			stmt.JoinTable = tok.Value

			if pType != "CROSS" {
				if err := s.p.expectKeyword("ON"); err != nil {
					return nil, err
				}
				onExpr, err := s.p.parseExpression(0)
				if err != nil {
					return nil, err
				}
				stmt.JoinOn = onExpr
			}
		}
	}

	// 4. WHERE
	if s.p.matchKeyword("WHERE") {
		expr, err := s.p.parseExpression(0)
		if err != nil {
			return nil, err
		}
		stmt.Where = expr
	}

	// 5. ORDER BY
	if s.p.matchKeyword("ORDER") {
		if err := s.p.expectKeyword("BY"); err != nil {
			return nil, err
		}
		for {
			expr, err := s.p.parseExpression(0)
			if err != nil {
				return nil, err
			}
			desc := false
			if s.p.matchKeyword("DESC") {
				desc = true
			} else {
				s.p.matchKeyword("ASC")
			}
			stmt.OrderBy = append(stmt.OrderBy, ast.OrderByClause{Expr: expr, Desc: desc})
			if !s.p.matchSymbol(",") {
				break
			}
		}
	}

	// 6. LIMIT
	if s.p.matchKeyword("LIMIT") {
		tok := s.p.advance()
		if tok.Type != lexer.TokenNumber {
			return nil, fmt.Errorf("expected integer after LIMIT, got '%s'", tok.Value)
		}
		v, _ := strconv.Atoi(tok.Value)
		stmt.Limit = v
	}

	// 7. OFFSET
	if s.p.matchKeyword("OFFSET") {
		tok := s.p.advance()
		if tok.Type != lexer.TokenNumber {
			return nil, fmt.Errorf("expected integer after OFFSET, got '%s'", tok.Value)
		}
		v, _ := strconv.Atoi(tok.Value)
		stmt.Offset = v
	}

	if s.p.matchSymbol(";") {
		// optional semicolon consume
	}

	return stmt, nil
}

func (p *Parser) parseInsert() (ast.Statement, error) {
	if err := p.expectKeyword("INSERT"); err != nil {
		return nil, err
	}
	if err := p.expectKeyword("INTO"); err != nil {
		return nil, err
	}

	tok := p.advance()
	if tok.Type != lexer.TokenIdentifier {
		return nil, fmt.Errorf("expected table name, got '%s'", tok.Value)
	}
	tableName := tok.Value

	var columns []string
	if p.matchSymbol("(") {
		for {
			colTok := p.advance()
			if colTok.Type != lexer.TokenIdentifier {
				return nil, fmt.Errorf("expected column identifier, got '%s'", colTok.Value)
			}
			columns = append(columns, colTok.Value)
			if !p.matchSymbol(",") {
				break
			}
		}
		if err := p.expectSymbol(")"); err != nil {
			return nil, err
		}
	}

	if err := p.expectKeyword("VALUES"); err != nil {
		return nil, err
	}

	var values [][]ast.Expression
	for {
		if err := p.expectSymbol("("); err != nil {
			return nil, err
		}
		var row []ast.Expression
		for {
			expr, err := p.parseExpression(0)
			if err != nil {
				return nil, err
			}
			row = append(row, expr)
			if !p.matchSymbol(",") {
				break
			}
		}
		if err := p.expectSymbol(")"); err != nil {
			return nil, err
		}
		values = append(values, row)

		if !p.matchSymbol(",") {
			break
		}
	}

	p.matchSymbol(";")
	return &ast.InsertStatement{TableName: tableName, Columns: columns, Values: values}, nil
}

func (p *Parser) parseUpdate() (ast.Statement, error) {
	_ = p.expectKeyword("UPDATE")
	tok := p.advance()
	if tok.Type != lexer.TokenIdentifier {
		return nil, fmt.Errorf("expected table name, got '%s'", tok.Value)
	}
	tableName := tok.Value

	if err := p.expectKeyword("SET"); err != nil {
		return nil, err
	}

	var cols []string
	var vals []ast.Expression

	for {
		cTok := p.advance()
		if cTok.Type != lexer.TokenIdentifier {
			return nil, fmt.Errorf("expected column identifier, got '%s'", cTok.Value)
		}
		if err := p.expectSymbol("="); err != nil {
			return nil, err
		}
		expr, err := p.parseExpression(0)
		if err != nil {
			return nil, err
		}
		cols = append(cols, cTok.Value)
		vals = append(vals, expr)

		if !p.matchSymbol(",") {
			break
		}
	}

	var where ast.Expression
	if p.matchKeyword("WHERE") {
		var err error
		where, err = p.parseExpression(0)
		if err != nil {
			return nil, err
		}
	}

	p.matchSymbol(";")
	return &ast.UpdateStatement{TableName: tableName, Columns: cols, Values: vals, Where: where}, nil
}

func (p *Parser) parseDelete() (ast.Statement, error) {
	_ = p.expectKeyword("DELETE")
	if err := p.expectKeyword("FROM"); err != nil {
		return nil, err
	}
	tok := p.advance()
	if tok.Type != lexer.TokenIdentifier {
		return nil, fmt.Errorf("expected table name, got '%s'", tok.Value)
	}
	tableName := tok.Value

	var where ast.Expression
	if p.matchKeyword("WHERE") {
		var err error
		where, err = p.parseExpression(0)
		if err != nil {
			return nil, err
		}
	}

	p.matchSymbol(";")
	return &ast.DeleteStatement{TableName: tableName, Where: where}, nil
}

func (p *Parser) parseCreate() (ast.Statement, error) {
	_ = p.expectKeyword("CREATE")
	tok := p.peek()

	if tok.Type == lexer.TokenKeyword {
		switch strings.ToUpper(tok.Value) {
		case "DATABASE":
			p.advance()
			ifNotExists := p.matchKeyword("IF") && p.matchKeyword("NOT") && p.matchKeyword("EXISTS")
			nameTok := p.advance()
			p.matchSymbol(";")
			return &ast.CreateDatabaseStatement{DbName: nameTok.Value, IfNotExists: ifNotExists}, nil
		case "TABLE":
			p.advance()
			ifNotExists := p.matchKeyword("IF") && p.matchKeyword("NOT") && p.matchKeyword("EXISTS")
			nameTok := p.advance()
			if nameTok.Type != lexer.TokenIdentifier {
				return nil, fmt.Errorf("expected table name, got '%s'", nameTok.Value)
			}

			if err := p.expectSymbol("("); err != nil {
				return nil, err
			}

			var columns []catalog.Column
			for {
				colNameTok := p.advance()
				if colNameTok.Type != lexer.TokenIdentifier {
					return nil, fmt.Errorf("expected column name, got '%s'", colNameTok.Value)
				}

				typeTok := p.advance()
				cType := catalog.DataType(strings.ToUpper(typeTok.Value))

				size := 0
				if cType == catalog.TypeVarChar {
					if err := p.expectSymbol("("); err != nil {
						return nil, err
					}
					sizeTok := p.advance()
					size, _ = strconv.Atoi(sizeTok.Value)
					if err := p.expectSymbol(")"); err != nil {
						return nil, err
					}
				}

				isPK := false
				isNullable := true
				isUnique := false
				hasDefault := false
				var defVal string

				// Parse constraints
				for {
					if p.matchKeyword("PRIMARY") {
						_ = p.expectKeyword("KEY")
						isPK = true
						isNullable = false
					} else if p.matchKeyword("NOT") {
						_ = p.expectKeyword("NULL")
						isNullable = false
					} else if p.matchKeyword("NULL") {
						isNullable = true
					} else if p.matchKeyword("UNIQUE") {
						isUnique = true
					} else if p.matchKeyword("DEFAULT") {
						hasDefault = true
						defTok := p.advance()
						defVal = defTok.Value
					} else {
						break
					}
				}

				columns = append(columns, catalog.Column{
					Name:         colNameTok.Value,
					Type:         cType,
					Size:         size,
					IsPrimaryKey: isPK,
					IsNullable:   isNullable,
					IsUnique:     isUnique,
					HasDefault:   hasDefault,
					DefaultValue: defVal,
				})

				if !p.matchSymbol(",") {
					break
				}
			}

			if err := p.expectSymbol(")"); err != nil {
				return nil, err
			}
			p.matchSymbol(";")
			return &ast.CreateTableStatement{TableName: nameTok.Value, Columns: columns, IfNotExists: ifNotExists}, nil

		case "INDEX":
			p.advance()
			idxTok := p.advance()
			_ = p.expectKeyword("ON")
			tblTok := p.advance()
			_ = p.expectSymbol("(")
			colTok := p.advance()
			_ = p.expectSymbol(")")
			p.matchSymbol(";")
			return &ast.CreateIndexStatement{IndexName: idxTok.Value, TableName: tblTok.Value, ColName: colTok.Value}, nil

		case "USER":
			p.advance()
			nameTok := p.advance()
			_ = p.expectKeyword("IDENTIFIED")
			_ = p.expectKeyword("BY")
			passTok := p.advance()
			p.matchSymbol(";")
			return &ast.UserStatement{Action: "CREATE", Username: nameTok.Value, Password: passTok.Value}, nil

		case "ROLE":
			p.advance()
			nameTok := p.advance()
			p.matchSymbol(";")
			return &ast.RoleStatement{Action: "CREATE", RoleName: nameTok.Value}, nil
		}
	}
	return nil, fmt.Errorf("unknown CREATE target: '%s'", tok.Value)
}

func (p *Parser) parseDrop() (ast.Statement, error) {
	_ = p.expectKeyword("DROP")
	tok := p.peek()
	if tok.Type == lexer.TokenKeyword {
		switch strings.ToUpper(tok.Value) {
		case "DATABASE":
			p.advance()
			ifExists := p.matchKeyword("IF") && p.matchKeyword("EXISTS")
			nameTok := p.advance()
			p.matchSymbol(";")
			return &ast.DropDatabaseStatement{DbName: nameTok.Value, IfExists: ifExists}, nil
		case "TABLE":
			p.advance()
			ifExists := p.matchKeyword("IF") && p.matchKeyword("EXISTS")
			nameTok := p.advance()
			p.matchSymbol(";")
			return &ast.DropTableStatement{TableName: nameTok.Value, IfExists: ifExists}, nil
		case "INDEX":
			p.advance()
			nameTok := p.advance()
			p.matchSymbol(";")
			return &ast.DropIndexStatement{IndexName: nameTok.Value}, nil
		case "USER":
			p.advance()
			nameTok := p.advance()
			p.matchSymbol(";")
			return &ast.UserStatement{Action: "DROP", Username: nameTok.Value}, nil
		case "ROLE":
			p.advance()
			nameTok := p.advance()
			p.matchSymbol(";")
			return &ast.RoleStatement{Action: "DROP", RoleName: nameTok.Value}, nil
		}
	}
	return nil, fmt.Errorf("unknown DROP target: '%s'", tok.Value)
}

func (p *Parser) parseAlter() (ast.Statement, error) {
	_ = p.expectKeyword("ALTER")
	_ = p.expectKeyword("TABLE")
	tblTok := p.advance()

	tok := p.peek()
	if tok.Type == lexer.TokenKeyword {
		switch strings.ToUpper(tok.Value) {
		case "ADD":
			p.advance()
			_ = p.expectKeyword("COLUMN")
			colNameTok := p.advance()
			typeTok := p.advance()
			cType := catalog.DataType(strings.ToUpper(typeTok.Value))
			p.matchSymbol(";")
			return &ast.AlterTableStatement{
				TableName: tblTok.Value,
				Action:    "ADD_COLUMN",
				ColDef: &catalog.Column{
					Name:       colNameTok.Value,
					Type:       cType,
					IsNullable: true,
				},
			}, nil
		case "DROP":
			p.advance()
			_ = p.expectKeyword("COLUMN")
			colNameTok := p.advance()
			p.matchSymbol(";")
			return &ast.AlterTableStatement{
				TableName: tblTok.Value,
				Action:    "DROP_COLUMN",
				ColName:   colNameTok.Value,
			}, nil
		}
	}
	return nil, fmt.Errorf("unsupported ALTER TABLE action: '%s'", tok.Value)
}

func (p *Parser) parseTruncate() (ast.Statement, error) {
	_ = p.expectKeyword("TRUNCATE")
	p.matchKeyword("TABLE")
	tblTok := p.advance()
	p.matchSymbol(";")
	return &ast.TruncateTableStatement{TableName: tblTok.Value}, nil
}

func (p *Parser) parseUse() (ast.Statement, error) {
	_ = p.expectKeyword("USE")
	nameTok := p.advance()
	p.matchSymbol(";")
	return &ast.UseStatement{DbName: nameTok.Value}, nil
}

func (p *Parser) parseShow() (ast.Statement, error) {
	_ = p.expectKeyword("SHOW")
	tok := p.advance()
	target := strings.ToUpper(tok.Value)
	p.matchSymbol(";")
	return &ast.ShowStatement{Target: target}, nil
}

func (p *Parser) parseDescribe() (ast.Statement, error) {
	_ = p.expectKeyword("DESCRIBE")
	tok := p.advance()
	p.matchSymbol(";")
	return &ast.DescribeStatement{TableName: tok.Value}, nil
}

func (p *Parser) parseExplain() (ast.Statement, error) {
	_ = p.expectKeyword("EXPLAIN")
	analyze := p.matchKeyword("ANALYZE")
	stmt, err := p.Parse()
	if err != nil {
		return nil, err
	}
	return &ast.ExplainStatement{Analyze: analyze, Stmt: stmt}, nil
}

func (p *Parser) parseTx() (ast.Statement, error) {
	tok := p.advance()
	kw := strings.ToUpper(tok.Value)

	switch kw {
	case "BEGIN":
		p.matchKeyword("TRANSACTION")
		p.matchSymbol(";")
		return &ast.TxStatement{Type: "BEGIN"}, nil
	case "COMMIT":
		p.matchSymbol(";")
		return &ast.TxStatement{Type: "COMMIT"}, nil
	case "ROLLBACK":
		if p.matchKeyword("TO") {
			_ = p.expectKeyword("SAVEPOINT")
			nameTok := p.advance()
			p.matchSymbol(";")
			return &ast.TxStatement{Type: "ROLLBACK_TO_SAVEPOINT", Name: nameTok.Value}, nil
		}
		p.matchSymbol(";")
		return &ast.TxStatement{Type: "ROLLBACK"}, nil
	case "SAVEPOINT":
		nameTok := p.advance()
		p.matchSymbol(";")
		return &ast.TxStatement{Type: "SAVEPOINT", Name: nameTok.Value}, nil
	case "RELEASE":
		_ = p.expectKeyword("SAVEPOINT")
		nameTok := p.advance()
		p.matchSymbol(";")
		return &ast.TxStatement{Type: "RELEASE_SAVEPOINT", Name: nameTok.Value}, nil
	}

	return nil, fmt.Errorf("unknown transaction keyword: '%s'", kw)
}

func (p *Parser) parsePrepared() (ast.Statement, error) {
	tok := p.advance()
	kw := strings.ToUpper(tok.Value)

	switch kw {
	case "PREPARE":
		nameTok := p.advance()
		_ = p.expectKeyword("FROM")
		stmt, err := p.Parse()
		if err != nil {
			return nil, err
		}
		return &ast.PreparedStmtStatement{Action: "PREPARE", Name: nameTok.Value, Query: stmt}, nil
	case "EXECUTE":
		nameTok := p.advance()
		var args []ast.Expression
		if p.matchKeyword("USING") {
			for {
				expr, err := p.parseExpression(0)
				if err != nil {
					return nil, err
				}
				args = append(args, expr)
				if !p.matchSymbol(",") {
					break
				}
			}
		}
		p.matchSymbol(";")
		return &ast.PreparedStmtStatement{Action: "EXECUTE", Name: nameTok.Value, Args: args}, nil
	case "DEALLOCATE":
		nameTok := p.advance()
		p.matchSymbol(";")
		return &ast.PreparedStmtStatement{Action: "DEALLOCATE", Name: nameTok.Value}, nil
	}
	return nil, fmt.Errorf("unknown prepared statement action")
}

func (p *Parser) parseCopy() (ast.Statement, error) {
	_ = p.expectKeyword("COPY")
	tblTok := p.advance()

	isFrom := false
	if p.matchKeyword("FROM") {
		isFrom = true
	} else if p.matchKeyword("TO") {
		isFrom = false
	} else {
		return nil, fmt.Errorf("expected FROM or TO in COPY statement")
	}

	pathTok := p.advance()
	p.matchKeyword("WITH")
	p.matchKeyword("CSV")
	p.matchKeyword("HEADER")
	p.matchSymbol(";")

	return &ast.CopyStatement{
		TableName: tblTok.Value,
		FilePath:  pathTok.Value,
		IsFrom:    isFrom,
	}, nil
}

func (p *Parser) parseCall() (ast.Statement, error) {
	_ = p.expectKeyword("CALL")
	nameTok := p.advance()

	var args []ast.Expression
	if p.matchSymbol("(") {
		for {
			expr, err := p.parseExpression(0)
			if err != nil {
				return nil, err
			}
			args = append(args, expr)
			if !p.matchSymbol(",") {
				break
			}
		}
		_ = p.expectSymbol(")")
	}
	p.matchSymbol(";")
	return &ast.ProcedureStatement{Action: "CALL", Name: nameTok.Value, Body: []ast.Statement{}}, nil // placeholder
}

func (p *Parser) parseGrant() (ast.Statement, error) {
	isGrant := p.peek().Value == "GRANT"
	p.advance()

	var privs []string
	for {
		tok := p.advance()
		privs = append(privs, strings.ToUpper(tok.Value))
		if !p.matchSymbol(",") {
			break
		}
	}

	_ = p.expectKeyword("ON")
	p.matchKeyword("TABLE")
	tblTok := p.advance()

	if isGrant {
		_ = p.expectKeyword("TO")
	} else {
		_ = p.expectKeyword("FROM")
	}

	roleTok := p.advance()
	p.matchSymbol(";")

	return &ast.GrantStatement{
		Privileges: privs,
		TableName:  tblTok.Value,
		RoleOrUser: roleTok.Value,
		IsGrant:    isGrant,
	}, nil
}

// ----------------------------------------------------
// Pratt Parser Expression Implementation
// ----------------------------------------------------

func (p *Parser) parseExpression(precedence int) (ast.Expression, error) {
	left, err := p.parsePrimary()
	if err != nil {
		return nil, err
	}

	for {
		opTok := p.peek()
		if opTok.Type != lexer.TokenSymbol && opTok.Type != lexer.TokenKeyword {
			break
		}

		opPrecedence := getPrecedence(opTok.Value)
		if opPrecedence <= precedence {
			break
		}

		p.advance()
		right, err := p.parseExpression(opPrecedence)
		if err != nil {
			return nil, err
		}

		left = &ast.BinaryExpression{
			Left:  left,
			Op:    strings.ToUpper(opTok.Value),
			Right: right,
		}
	}

	return left, nil
}

func (p *Parser) parsePrimary() (ast.Expression, error) {
	tok := p.advance()

	switch tok.Type {
	case lexer.TokenNumber:
		t := catalog.TypeInteger
		if strings.Contains(tok.Value, ".") {
			t = catalog.TypeDouble
		}
		return &ast.Literal{Type: t, Val: tok.Value}, nil
	case lexer.TokenString:
		return &ast.Literal{Type: catalog.TypeText, Val: tok.Value}, nil
	case lexer.TokenKeyword:
		kw := strings.ToUpper(tok.Value)
		if kw == "NULL" {
			return &ast.Literal{IsNil: true}, nil
		}
		if kw == "TRUE" || kw == "FALSE" {
			return &ast.Literal{Type: catalog.TypeBoolean, Val: strings.ToLower(kw)}, nil
		}
		// CASE expressions, COALESCE, NULLIF, CAST
		if kw == "CASE" {
			var whens []ast.Expression
			var thens []ast.Expression
			for p.matchKeyword("WHEN") {
				cond, _ := p.parseExpression(0)
				_ = p.expectKeyword("THEN")
				res, _ := p.parseExpression(0)
				whens = append(whens, cond)
				thens = append(thens, res)
			}
			var elseExpr ast.Expression
			if p.matchKeyword("ELSE") {
				elseExpr, _ = p.parseExpression(0)
			}
			_ = p.expectKeyword("END")
			return &ast.CaseExpression{WhenExprs: whens, ThenExprs: thens, ElseExpr: elseExpr}, nil
		}
		if kw == "COALESCE" {
			_ = p.expectSymbol("(")
			var args []ast.Expression
			for {
				arg, _ := p.parseExpression(0)
				args = append(args, arg)
				if !p.matchSymbol(",") {
					break
				}
			}
			_ = p.expectSymbol(")")
			return &ast.FunctionCall{Name: "COALESCE", Args: args}, nil
		}
	case lexer.TokenIdentifier:
		// Check for Function Call: id ( args )
		if p.matchSymbol("(") {
			var args []ast.Expression
			if !p.matchSymbol(")") {
				for {
					if p.matchSymbol("*") {
						args = append(args, &ast.Identifier{Name: "*"})
					} else {
						arg, err := p.parseExpression(0)
						if err != nil {
							return nil, err
						}
						args = append(args, arg)
					}
					if !p.matchSymbol(",") {
						break
					}
				}
				if err := p.expectSymbol(")"); err != nil {
					return nil, err
				}
			}
			return &ast.FunctionCall{Name: strings.ToUpper(tok.Value), Args: args}, nil
		}
		return &ast.Identifier{Name: tok.Value}, nil
	case lexer.TokenSymbol:
		if tok.Value == "(" {
			expr, err := p.parseExpression(0)
			if err != nil {
				return nil, err
			}
			if err := p.expectSymbol(")"); err != nil {
				return nil, err
			}
			return expr, nil
		}
	}

	return nil, fmt.Errorf("unexpected token '%s' at line %d, col %d", tok.Value, tok.Line, tok.Column)
}

func getPrecedence(op string) int {
	switch strings.ToUpper(op) {
	case "OR":
		return 1
	case "AND":
		return 2
	case "=", "!=", "<", "<=", ">", ">=", "<>":
		return 3
	case "+", "-":
		return 4
	case "*", "/", "%":
		return 5
	default:
		return 0
	}
}
