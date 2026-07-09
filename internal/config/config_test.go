package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestConfigLoadAndValidate(t *testing.T) {
	tmpDir, err := os.MkdirTemp("", "atlasdb_config_test")
	if err != nil {
		t.Fatalf("failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tmpDir)

	yamlContent := `
server:
  port: 9000
  max_connections: 50
storage:
  database_dir: "/tmp/db"
  page_size: 4096
logging:
  level: "debug"
`
	cfgPath := filepath.Join(tmpDir, "test.yaml")
	if err := os.WriteFile(cfgPath, []byte(yamlContent), 0644); err != nil {
		t.Fatalf("failed to write test yaml: %v", err)
	}

	cfg, err := LoadConfig(cfgPath)
	if err != nil {
		t.Fatalf("failed to load config: %v", err)
	}

	if cfg.Port != 9000 {
		t.Errorf("expected port 9000, got %d", cfg.Port)
	}
	if cfg.MaxConnections != 50 {
		t.Errorf("expected max connections 50, got %d", cfg.MaxConnections)
	}
	if cfg.PageSize != 4096 {
		t.Errorf("expected page size 4096, got %d", cfg.PageSize)
	}
	if cfg.LogLevel != "DEBUG" {
		t.Errorf("expected log level DEBUG, got %s", cfg.LogLevel)
	}
}

func TestConfigInvalid(t *testing.T) {
	cfg := &Config{
		Port:     99999, // invalid port
		PageSize: 1024,
	}
	if err := cfg.Validate(); err == nil {
		t.Error("expected invalid port error, got nil")
	}

	cfg2 := &Config{
		Port:     8080,
		PageSize: 1234, // non power-of-two page size
	}
	if err := cfg2.Validate(); err == nil {
		t.Error("expected non power-of-two page size error, got nil")
	}
}
