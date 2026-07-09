package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/atlasdb/atlasdb/internal/catalog"
	"github.com/atlasdb/atlasdb/internal/cli"
	"github.com/atlasdb/atlasdb/internal/cluster"
	"github.com/atlasdb/atlasdb/internal/config"
	"github.com/atlasdb/atlasdb/internal/executor"
	"github.com/atlasdb/atlasdb/internal/logger"
	"github.com/atlasdb/atlasdb/internal/ops"
	"github.com/atlasdb/atlasdb/internal/security"
	"github.com/atlasdb/atlasdb/internal/storage/buffer"
	"github.com/atlasdb/atlasdb/internal/storage/disk"
	"github.com/atlasdb/atlasdb/internal/storage/index"
	"github.com/atlasdb/atlasdb/internal/tx"
)

const Version = "v1.0.0"

func main() {
	if len(os.Args) < 2 {
		printHelp()
		os.Exit(1)
	}

	cmd := os.Args[1]
	switch cmd {
	case "start":
		startServer(os.Args[2:])
	case "version":
		fmt.Printf("AtlasDB version %s\n", Version)
	case "sql":
		runShell(os.Args[2:])
	case "help", "--help", "-h":
		printHelp()
	default:
		fmt.Printf("Unknown command: %s\n", cmd)
		printHelp()
		os.Exit(1)
	}
}

func printHelp() {
	fmt.Println("AtlasDB CLI")
	fmt.Println("Usage:")
	fmt.Println("  atlasdb start [--config <path>]   Starts the database server and cluster node")
	fmt.Println("  atlasdb sql [--config <path>]     Opens the interactive SQL prompt")
	fmt.Println("  atlasdb version                  Prints semantic version information")
	fmt.Println("  atlasdb help                     Prints this helper instructions console")
}

func startServer(args []string) {
	fs := flag.NewFlagSet("start", flag.ExitOnError)
	configPath := fs.String("config", "./configs/atlasdb.yaml", "path to YAML configuration file")
	_ = fs.Parse(args)

	cfg, err := config.LoadConfig(*configPath)
	if err != nil {
		fmt.Printf("Failed to load configuration: %v\n", err)
		os.Exit(1)
	}

	logger.InitLogger(cfg.LogLevel, cfg.LogFormat)
	slog.Info("AtlasDB server initializing...", "version", Version)

	// 1. Storage Layers
	dm := disk.NewDiskManager()
	bpm := buffer.NewBufferPoolManager(dm, cfg.BufferPoolSize, cfg.PageSize)
	im := index.NewIndexManager(bpm, cfg.DatabaseDir)

	// 2. Metadata Catalog
	cat, err := catalog.LoadCatalog(cfg.DatabaseDir)
	if err != nil {
		slog.Error("Failed to initialize Catalog", "err", err)
		os.Exit(1)
	}

	// 3. Transactions & WAL
	wal, err := tx.NewWAL(cfg.DatabaseDir)
	if err != nil {
		slog.Error("Failed to initialize WAL log writer", "err", err)
		os.Exit(1)
	}

	tm := tx.NewTxManager(wal)
	lm := tx.NewLockManager()

	// 4. ARIES Crash Recovery
	rm := tx.NewRecoveryManager(wal, bpm, tm)
	err = rm.Recover()
	if err != nil {
		slog.Error("Recovery failure", "err", err)
		os.Exit(1)
	}

	// 5. Distributed Clustering
	mm := cluster.NewMembershipManager(cfg.NodeID, cfg.ClusterAddress)
	sm := cluster.NewShardManager()
	coor := cluster.NewCoordinator(mm, sm)
	rpcSrv := cluster.NewRPCServer(cfg.ClusterAddress)
	consensus := cluster.NewConsensusEngine(mm)

	// Register cluster endpoints
	execEngine := executor.NewExecutorEngine(cat, bpm, im, tm, lm, cfg.PageSize)

	rpcService := &cluster.RPCService{
		Quorum: func(cmd string) error { return nil },
		Exec: func(query string, txID int64) (cluster.ExecuteReply, error) {
			// Remote execution callback
			lex := lexer.NewLexer(query)
			tokens, err := lex.Tokenize()
			if err != nil {
				return cluster.ExecuteReply{}, err
			}
			p := parser.NewParser(tokens)
			stmt, err := p.Parse()
			if err != nil {
				return cluster.ExecuteReply{}, err
			}
			lp := planner.NewPlanner()
			logical, err := lp.Plan(stmt)
			if err != nil {
				return cluster.ExecuteReply{}, err
			}
			opt := optimizer.NewOptimizer(cat, cat.ActiveDb)
			phys, err := opt.Optimize(logical)
			if err != nil {
				return cluster.ExecuteReply{}, err
			}
			var activeTx *tx.Transaction
			if txID > 0 {
				activeTx = &tx.Transaction{ID: txID} // mock active transaction
			}
			res, err := execEngine.Execute(phys, activeTx)
			if err != nil {
				return cluster.ExecuteReply{}, err
			}
			return cluster.ExecuteReply{Headers: res.Headers, Rows: res.Rows}, nil
		},
		TxPrep: func(txID int64, table string, records [][]record.Value) bool {
			// Mock prepare phase vote
			return true
		},
		TxCom: func(txID int64) bool {
			tm.AddCommittedTx(txID)
			return true
		},
		TxAbr: func(txID int64) bool {
			return true
		},
	}

	err = rpcSrv.Start(rpcService)
	if err != nil {
		slog.Error("Failed to start cluster RPC listener", "err", err)
		os.Exit(1)
	}
	slog.Info("Cluster RPC server started", "address", cfg.ClusterAddress)

	// Start Consensus
	consensus.Start()

	// 6. HTTP Admin/Metrics Server
	httpSrv := server.NewServer(cfg)
	httpSrv.SetReady(true)
	go func() {
		if err := httpSrv.Start(); err != nil {
			slog.Warn("HTTP server shut down", "err", err)
		}
	}()

	// 7. Background Maintenance Workers
	mw := ops.NewMaintenanceWorker(cat, bpm, wal)
	mw.Start()

	// Handle Graceful Shutdown
	sigChan := make(chan os.Signal, 1)
	signal.Notify(sigChan, syscall.SIGINT, syscall.SIGTERM)

	sig := <-sigChan
	slog.Info("Received signal, initiating graceful shutdown...", "signal", sig)

	// Clean up resources
	mw.Stop()
	consensus.Stop()
	rpcSrv.Stop()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = httpSrv.Shutdown(ctx)

	// Flush pages and close WAL
	_ = bpm.FlushAll()
	_ = wal.Flush()
	_ = wal.Close()
	_ = dm.CloseAll()

	slog.Info("AtlasDB shutdown completed successfully.")
	_ = coor
}

func runShell(args []string) {
	fs := flag.NewFlagSet("sql", flag.ExitOnError)
	configPath := fs.String("config", "./configs/atlasdb.yaml", "path to YAML configuration file")
	_ = fs.Parse(args)

	cfg, err := config.LoadConfig(*configPath)
	if err != nil {
		fmt.Printf("Failed to load configuration: %v\n", err)
		os.Exit(1)
	}

	// In-shell storage setup for single-node direct query running
	dm := disk.NewDiskManager()
	bpm := buffer.NewBufferPoolManager(dm, cfg.BufferPoolSize, cfg.PageSize)
	im := index.NewIndexManager(bpm, cfg.DatabaseDir)
	cat, err := catalog.LoadCatalog(cfg.DatabaseDir)
	if err != nil {
		fmt.Printf("Failed to load catalog: %v\n", err)
		os.Exit(1)
	}

	wal, _ := tx.NewWAL(cfg.DatabaseDir)
	tm := tx.NewTxManager(wal)
	lm := tx.NewLockManager()
	execEngine := executor.NewExecutorEngine(cat, bpm, im, tm, lm, cfg.PageSize)
	auth := security.NewAuthManager(cat)

	shell := cli.NewSQLShell(cat, execEngine, tm, auth)
	shell.Run()
}
