package cli

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/atlasdb/atlasdb/internal/catalog"
	"github.com/atlasdb/atlasdb/internal/executor"
	"github.com/atlasdb/atlasdb/internal/security"
	"github.com/atlasdb/atlasdb/internal/sql/lexer"
	"github.com/atlasdb/atlasdb/internal/sql/optimizer"
	"github.com/atlasdb/atlasdb/internal/sql/parser"
	"github.com/atlasdb/atlasdb/internal/sql/planner"
	"github.com/atlasdb/atlasdb/internal/tx"
)

type SQLShell struct {
	cat      *catalog.Catalog
	engine   *executor.ExecutorEngine
	tm       *tx.TxManager
	auth     *security.AuthManager
	activeTx *tx.Transaction
	username string
}

func NewSQLShell(cat *catalog.Catalog, engine *executor.ExecutorEngine, tm *tx.TxManager, auth *security.AuthManager) *SQLShell {
	return &SQLShell{
		cat:      cat,
		engine:   engine,
		tm:       tm,
		auth:     auth,
		username: "admin", // default
	}
}

func (sh *SQLShell) Run() {
	fmt.Println("Welcome to the AtlasDB Interactive SQL Shell.")
	fmt.Println("Type SQL statements ending with a semicolon ';'.")
	fmt.Println("Type 'exit;' or 'quit;' to quit.")
	fmt.Println()

	reader := bufio.NewReader(os.Stdin)
	var queryBuffer strings.Builder

	for {
		if sh.activeTx != nil {
			fmt.Printf("atlasdb(%s)[tx:%d]=> ", sh.cat.ActiveDb, sh.activeTx.ID)
		} else {
			fmt.Printf("atlasdb(%s)=> ", sh.cat.ActiveDb)
		}

		line, err := reader.ReadString('\n')
		if err != nil {
			if err == io.EOF {
				break
			}
			fmt.Printf("Error: %v\n", err)
			continue
		}

		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}

		queryBuffer.WriteString(line)
		queryBuffer.WriteString(" ")

		if strings.HasSuffix(trimmed, ";") {
			fullQuery := strings.TrimSpace(queryBuffer.String())
			queryBuffer.Reset()

			if strings.EqualFold(fullQuery, "exit;") || strings.EqualFold(fullQuery, "quit;") {
				break
			}

			sh.executeSQL(fullQuery)
		}
	}
}

func (sh *SQLShell) executeSQL(query string) {
	start := time.Now()

	// 1. Lexical Analysis
	lex := lexer.NewLexer(query)
	tokens, err := lex.Tokenize()
	if err != nil {
		fmt.Printf("Syntax Error: %v\n", err)
		return
	}

	// 2. Syntactic Parsing
	p := parser.NewParser(tokens)
	stmt, err := p.Parse()
	if err != nil {
		fmt.Printf("Parser Error: %v\n", err)
		return
	}

	// Handle transaction statements at the shell session level
	if txStmt, ok := stmt.(*ast.TxStatement); ok {
		sh.handleTxCommand(txStmt)
		return
	}

	// 3. Logical Planning
	lp := planner.NewPlanner()
	logicalPlan, err := lp.Plan(stmt)
	if err != nil {
		fmt.Printf("Planner Error: %v\n", err)
		return
	}

	// 4. Physical Optimization
	opt := optimizer.NewOptimizer(sh.cat, sh.cat.ActiveDb)
	physPlan, err := opt.Optimize(logicalPlan)
	if err != nil {
		fmt.Printf("Optimizer Error: %v\n", err)
		return
	}

	// 5. Execution (using Autocommit if not in explicit transaction)
	var activeTx *tx.Transaction
	var autocommit bool

	if sh.activeTx != nil {
		activeTx = sh.activeTx
	} else {
		activeTx = sh.tm.Begin("Read Committed")
		autocommit = true
	}

	// Integrity checks or physical executions
	var res executor.ResultSet

	if exp, ok := physPlan.(*optimizer.PhysicalExplain); ok {
		if exp.Analyze {
			// Explain Analyze runs execution and prints trace timings
			runStart := time.Now()
			res, err = sh.engine.Execute(exp.Child, activeTx)
			runDur := time.Since(runStart)
			if err == nil {
				fmt.Printf("EXPLAIN ANALYZE:\n")
				fmt.Printf("  Planning Time: %v\n", runStart.Sub(start))
				fmt.Printf("  Execution Time: %v\n", runDur)
				fmt.Printf("  Rows Returned: %d\n", len(res.Rows))
			}
		} else {
			res, err = sh.engine.Execute(physPlan, activeTx)
		}
	} else if strings.HasPrefix(query, "VERIFY DATABASE") || strings.HasPrefix(query, "verify database") {
		res, err = sh.engine.VerifyIntegrity()
	} else if strings.HasPrefix(query, "CHECKSUM DATABASE") || strings.HasPrefix(query, "checksum database") {
		res, err = sh.engine.ChecksumDatabase()
	} else {
		res, err = sh.engine.Execute(physPlan, activeTx)
	}

	if err != nil {
		if autocommit {
			_ = sh.tm.Abort(activeTx)
		}
		fmt.Printf("Execution Error: %v\n", err)
		return
	}

	if autocommit {
		_ = sh.tm.Commit(activeTx)
	}

	duration := time.Since(start)

	// Display results as Markdown tables
	sh.printTable(res)
	fmt.Printf("(%d rows in %v)\n\n", len(res.Rows), duration)
}

func (sh *SQLShell) handleTxCommand(t *ast.TxStatement) {
	switch t.Type {
	case "BEGIN":
		if sh.activeTx != nil {
			fmt.Println("Warning: transaction already in progress")
			return
		}
		sh.activeTx = sh.tm.Begin("Read Committed")
		fmt.Println("Transaction started.")
	case "COMMIT":
		if sh.activeTx == nil {
			fmt.Println("Error: no transaction in progress")
			return
		}
		err := sh.tm.Commit(sh.activeTx)
		if err != nil {
			fmt.Printf("Commit Error: %v\n", err)
		} else {
			fmt.Println("Transaction committed.")
		}
		sh.activeTx = nil
	case "ROLLBACK":
		if sh.activeTx == nil {
			fmt.Println("Error: no transaction in progress")
			return
		}
		err := sh.tm.Abort(sh.activeTx)
		if err != nil {
			fmt.Printf("Rollback Error: %v\n", err)
		} else {
			fmt.Println("Transaction rolled back.")
		}
		sh.activeTx = nil
	}
}

func (sh *SQLShell) printTable(res executor.ResultSet) {
	if len(res.Headers) == 0 {
		return
	}

	// Calculate column widths
	widths := make([]int, len(res.Headers))
	for i, h := range res.Headers {
		widths[i] = len(h)
	}

	for _, row := range res.Rows {
		for i, cell := range row {
			if len(cell) > widths[i] {
				widths[i] = len(cell)
			}
		}
	}

	// Print Headers
	fmt.Print("|")
	for i, h := range res.Headers {
		fmt.Printf(" %-*s |", widths[i], h)
	}
	fmt.Println()

	// Print Separator
	fmt.Print("|")
	for _, w := range widths {
		fmt.Printf("-%s-|", strings.Repeat("-", w))
	}
	fmt.Println()

	// Print Rows
	for _, row := range res.Rows {
		fmt.Print("|")
		for i, cell := range row {
			fmt.Printf(" %-*s |", widths[i], cell)
		}
		fmt.Println()
	}
}
