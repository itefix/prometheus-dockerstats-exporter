// Command docker-stats-exporter exposes Docker container statistics as
// Prometheus metrics.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"sync/atomic"
	"syscall"
	"time"
)

// version is set at build time with -ldflags "-X main.version=...".
var version = "dev"

const (
	pingTimeout       = 5 * time.Second
	minCollectTimeout = 30 * time.Second
	shutdownTimeout   = 5 * time.Second
)

const testMetrics = `# HELP test_metric A test metric for server verification
# TYPE test_metric gauge
test_metric{status="ok"} 1
# HELP http_server_up HTTP server status
# TYPE http_server_up gauge
http_server_up 1
`

// metricsStore serves the most recently stored metrics.
type metricsStore struct {
	current atomic.Pointer[[]byte]
}

func (s *metricsStore) Set(b []byte) { s.current.Store(&b) }

// ServeHTTP answers every path, so any configured metrics_path works.
func (s *metricsStore) ServeHTTP(w http.ResponseWriter, _ *http.Request) {
	body := []byte("# Metrics not available yet\n")
	if b := s.current.Load(); b != nil {
		body = *b
	}
	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	w.Header().Set("Content-Length", strconv.Itoa(len(body)))
	_, _ = w.Write(body)
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	defaultFile := configFileName
	if exe, err := os.Executable(); err == nil {
		defaultFile = filepath.Join(filepath.Dir(exe), configFileName)
	}

	cfg, err := loadConfig(os.Args[1:], defaultFile, os.Stdout)
	if errors.Is(err, flag.ErrHelp) {
		return
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}

	if err := run(ctx, cfg, os.Stdout); err != nil {
		NewLogger(os.Stdout, cfg.LogLevel).Errorf("%v", err)
		os.Exit(1)
	}
}

// run serves metrics until ctx is cancelled.
func run(ctx context.Context, cfg Config, out io.Writer) error {
	log := NewLogger(out, cfg.LogLevel)
	log.Infof("Starting Prometheus Docker Stats Exporter %s", version)
	log.Infof("Configuration: Port=%d, Interval=%s, LogLevel=%s", cfg.Port, cfg.Interval, cfg.LogLevel)

	var docker *DockerClient
	if !cfg.TestServer {
		if os.Getenv("DOCKER_TLS_VERIFY") != "" {
			return errors.New("DOCKER_TLS_VERIFY is set, but TLS connections to Docker are not supported")
		}
		var err error
		if docker, err = NewDockerClient(os.Getenv("DOCKER_HOST")); err != nil {
			return err
		}
	}

	store := &metricsStore{}
	address := net.JoinHostPort(cfg.BindAddress, strconv.Itoa(cfg.Port))
	listener, err := net.Listen("tcp", address)
	if err != nil {
		return fmt.Errorf("start HTTP server: %w", err)
	}
	server := &http.Server{
		Handler:           store,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       2 * time.Minute,
	}
	serverErr := make(chan error, 1)
	go func() { serverErr <- server.Serve(listener) }()
	log.Infof("Metrics available at: http://%s/metrics", address)

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		if cfg.TestServer {
			log.Infof("Running in test mode (no Docker required)")
			store.Set([]byte(testMetrics))
			<-ctx.Done()
			return
		}
		collectLoop(ctx, cfg, docker, store, log)
	}()

	select {
	case err = <-serverErr:
		err = fmt.Errorf("HTTP server: %w", err)
	case <-ctx.Done():
		log.Infof("Shutting down exporter...")
		shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), shutdownTimeout)
		defer shutdownCancel()
		if err = server.Shutdown(shutdownCtx); err != nil {
			err = fmt.Errorf("stop HTTP server: %w", err)
		}
	}
	cancel()
	<-done
	if err == nil {
		log.Infof("Exporter stopped")
	}
	return err
}

// collectLoop refreshes the stored metrics every interval until ctx is cancelled.
func collectLoop(ctx context.Context, cfg Config, docker *DockerClient, store *metricsStore, log *Logger) {
	pingCtx, cancel := context.WithTimeout(ctx, pingTimeout)
	err := docker.Ping(pingCtx)
	cancel()
	if err != nil {
		log.Warnf("Cannot connect to Docker daemon: %v", err)
		log.Warnf("Check that Docker is running and that its socket is accessible; will serve error metrics and retry")
	} else {
		log.Infof("Docker is available")
	}

	log.Infof("Starting metrics collection loop (interval: %s)", cfg.Interval)
	timeout := max(cfg.Interval, minCollectTimeout)
	previous := map[string]previousSample{}
	for ctx.Err() == nil {
		start := time.Now()
		collectCtx, cancel := context.WithTimeout(ctx, timeout)
		snap, err := collect(collectCtx, docker, previous, cfg.IncludeStopped, log)
		cancel()
		if ctx.Err() != nil {
			return
		}
		duration := time.Since(start)

		if err != nil {
			log.Warnf("Metrics collection failed, will retry: %v", err)
			store.Set(renderFailure(cfg.InstanceName, time.Now()))
		} else {
			if len(snap.containers) == 0 {
				log.Infof("No containers found")
			}
			store.Set(renderMetrics(cfg.InstanceName, snap, time.Now(), duration))
			log.Debugf("Collected %d containers in %s", len(snap.containers), duration)
		}

		wait := cfg.Interval - duration
		if wait <= 0 {
			log.Warnf("Collection took %s, longer than interval %s", duration, cfg.Interval)
			continue
		}
		select {
		case <-ctx.Done():
		case <-time.After(wait):
		}
	}
}
