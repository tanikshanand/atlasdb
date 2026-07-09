package config

import (
	"bufio"
	"fmt"
	"os"
	"strconv"
	"strings"
)

type Config struct {
	Port                int
	MaxConnections      int
	QueryTimeoutMs      int
	DatabaseDir         string
	PageSize            int
	BufferPoolSize      int
	LogLevel            string
	LogFormat           string
	ClusterEnabled      bool
	NodeID              string
	ClusterAddress      string
	BootstrapNodes      []string
	ReplicationFactor   int
	HeartbeatIntervalMs int
}

// LoadConfig reads the YAML configuration file and parses it without external dependencies.
func LoadConfig(path string) (*Config, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()

	// Default configurations
	cfg := &Config{
		Port:                8080,
		MaxConnections:      100,
		QueryTimeoutMs:      5000,
		DatabaseDir:         "./data",
		PageSize:            4096,
		BufferPoolSize:      64,
		LogLevel:            "INFO",
		LogFormat:           "text",
		ClusterEnabled:      false,
		NodeID:              "node-1",
		ClusterAddress:      "localhost:9091",
		BootstrapNodes:      []string{"localhost:9091"},
		ReplicationFactor:   3,
		HeartbeatIntervalMs: 1000,
	}

	scanner := bufio.NewScanner(file)
	var currentSection string

	for scanner.Scan() {
		line := scanner.Text()
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}

		// Detect section headers
		if strings.HasSuffix(trimmed, ":") && !strings.Contains(trimmed, " ") {
			currentSection = strings.TrimSuffix(trimmed, ":")
			continue
		}

		// Parse key: value
		parts := strings.SplitN(trimmed, ":", 2)
		if len(parts) != 2 {
			continue
		}

		key := strings.TrimSpace(parts[0])
		val := strings.TrimSpace(parts[1])

		// Strip inline comments if any
		if idx := strings.Index(val, "#"); idx != -1 {
			val = strings.TrimSpace(val[:idx])
		}

		// Strip quotes
		val = strings.Trim(val, `"'`)

		switch currentSection {
		case "server":
			switch key {
			case "port":
				if v, err := strconv.Atoi(val); err == nil {
					cfg.Port = v
				}
			case "max_connections":
				if v, err := strconv.Atoi(val); err == nil {
					cfg.MaxConnections = v
				}
			case "query_timeout_ms":
				if v, err := strconv.Atoi(val); err == nil {
					cfg.QueryTimeoutMs = v
				}
			}
		case "storage":
			switch key {
			case "database_dir":
				cfg.DatabaseDir = val
			case "page_size":
				if v, err := strconv.Atoi(val); err == nil {
					cfg.PageSize = v
				}
			case "buffer_pool_size":
				if v, err := strconv.Atoi(val); err == nil {
					cfg.BufferPoolSize = v
				}
			}
		case "logging":
			switch key {
			case "level":
				cfg.LogLevel = strings.ToUpper(val)
			case "format":
				cfg.LogFormat = val
			}
		case "cluster":
			switch key {
			case "enabled":
				cfg.ClusterEnabled = (val == "true")
			case "node_id":
				cfg.NodeID = val
			case "address":
				cfg.ClusterAddress = val
			case "bootstrap_nodes":
				nodes := strings.Split(val, ",")
				cfg.BootstrapNodes = nil
				for _, n := range nodes {
					if t := strings.TrimSpace(n); t != "" {
						cfg.BootstrapNodes = append(cfg.BootstrapNodes, t)
					}
				}
			case "replication_factor":
				if v, err := strconv.Atoi(val); err == nil {
					cfg.ReplicationFactor = v
				}
			case "heartbeat_interval_ms":
				if v, err := strconv.Atoi(val); err == nil {
					cfg.HeartbeatIntervalMs = v
				}
			}
		}
	}

	if err := scanner.Err(); err != nil {
		return nil, err
	}

	if err := cfg.Validate(); err != nil {
		return nil, err
	}

	return cfg, nil
}

func (c *Config) Validate() error {
	if c.Port <= 0 || c.Port > 65535 {
		return fmt.Errorf("invalid server port: %d", c.Port)
	}
	if c.PageSize <= 512 || c.PageSize > 65536 || (c.PageSize&(c.PageSize-1)) != 0 {
		return fmt.Errorf("page size must be a power of two between 1024 and 65536, got %d", c.PageSize)
	}
	if c.DatabaseDir == "" {
		return fmt.Errorf("database_dir cannot be empty")
	}
	return nil
}
