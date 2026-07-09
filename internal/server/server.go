package server

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"sync"
	"time"

	"github.com/atlasdb/atlasdb/internal/config"
)

type Server struct {
	cfg      *config.Config
	server   *http.Server
	mu       sync.RWMutex
	ready    bool
	metrics  map[string]float64
	metMu    sync.RWMutex
}

func NewServer(cfg *config.Config) *Server {
	s := &Server{
		cfg:     cfg,
		ready:   false,
		metrics: make(map[string]float64),
	}

	// Initialize basic metrics
	s.SetMetric("atlasdb_uptime_seconds", 0)
	s.SetMetric("atlasdb_active_connections", 0)
	s.SetMetric("atlasdb_queries_total", 0)
	s.SetMetric("atlasdb_buffer_pool_hit_ratio", 1.0)
	s.SetMetric("atlasdb_wal_size_bytes", 0)

	return s
}

func (s *Server) SetReady(ready bool) {
	s.mu.Lock()
	s.ready = ready
	s.mu.Unlock()
}

func (s *Server) SetMetric(name string, val float64) {
	s.metMu.Lock()
	s.metrics[name] = val
	s.metMu.Unlock()
}

func (s *Server) IncrementMetric(name string) {
	s.metMu.Lock()
	s.metrics[name]++
	s.metMu.Unlock()
}

func (s *Server) Start() error {
	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", s.handleHealth)
	mux.HandleFunc("/readyz", s.handleReadiness)
	mux.HandleFunc("/livez", s.handleLiveness)
	mux.HandleFunc("/metrics", s.handleMetrics)

	s.server = &http.Server{
		Addr:    fmt.Sprintf(":%d", s.cfg.Port),
		Handler: mux,
	}

	slog.Info("Starting HTTP administrative server", "port", s.cfg.Port)

	// In a real production environment, TLS configuration would be loaded from YAML paths.
	// For this milestone, we set up optional TLS binding.
	// If certificate files exist in the config database directory, we load them.
	certPath := fmt.Sprintf("%s/server.crt", s.cfg.DatabaseDir)
	keyPath := fmt.Sprintf("%s/server.key", s.cfg.DatabaseDir)
	caPath := fmt.Sprintf("%s/ca.crt", s.cfg.DatabaseDir)

	if _, err := os.Stat(certPath); err == nil {
		if _, err := os.Stat(keyPath); err == nil {
			tlsConfig := &tls.Config{}
			cert, err := tls.LoadX509KeyPair(certPath, keyPath)
			if err != nil {
				return fmt.Errorf("failed to load TLS keys: %w", err)
			}
			tlsConfig.Certificates = []tls.Certificate{cert}

			// Client Certificate Authentication (mTLS)
			if _, err := os.Stat(caPath); err == nil {
				caCert, err := os.ReadFile(caPath)
				if err != nil {
					return fmt.Errorf("failed to read CA certificate: %w", err)
				}
				caCertPool := x509.NewCertPool()
				caCertPool.AppendCertsFromPEM(caCert)
				tlsConfig.ClientCAs = caCertPool
				tlsConfig.ClientAuth = tls.RequireAndVerifyClientCert
				slog.Info("mTLS enabled on administrative server")
			}

			s.server.TLSConfig = tlsConfig
			return s.server.ListenAndServeTLS("", "")
		}
	}

	return s.server.ListenAndServe()
}

func (s *Server) Shutdown(ctx context.Context) error {
	slog.Info("Shutting down administrative server gracefully...")
	if s.server != nil {
		return s.server.Shutdown(ctx)
	}
	return nil
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	s.mu.RLock()
	ready := s.ready
	s.mu.RUnlock()

	if ready {
		w.WriteHeader(http.StatusOK)
		io.WriteString(w, `{"status":"healthy"}`)
	} else {
		w.WriteHeader(http.StatusServiceUnavailable)
		io.WriteString(w, `{"status":"starting"}`)
	}
}

func (s *Server) handleReadiness(w http.ResponseWriter, r *http.Request) {
	s.mu.RLock()
	ready := s.ready
	s.mu.RUnlock()

	if ready {
		w.WriteHeader(http.StatusOK)
		io.WriteString(w, `{"status":"ready"}`)
	} else {
		w.WriteHeader(http.StatusServiceUnavailable)
		io.WriteString(w, `{"status":"not_ready"}`)
	}
}

func (s *Server) handleLiveness(w http.ResponseWriter, r *http.Request) {
	w.WriteHeader(http.StatusOK)
	io.WriteString(w, `{"status":"alive"}`)
}

func (s *Server) handleMetrics(w http.ResponseWriter, r *http.Request) {
	s.metMu.RLock()
	defer s.metMu.RUnlock()

	w.Header().Set("Content-Type", "text/plain; version=0.0.4")
	w.WriteHeader(http.StatusOK)

	// Write Prometheus metrics format
	for name, val := range s.metrics {
		fmt.Fprintf(w, "# HELP %s AtlasDB runtime metric\n", name)
		fmt.Fprintf(w, "# TYPE %s gauge\n", name)
		fmt.Fprintf(w, "%s %f\n", name, val)
	}
}

// Custom net.Listener to track connections
type ConnTracker struct {
	net.Listener
	activeConns int64
	srv         *Server
}
