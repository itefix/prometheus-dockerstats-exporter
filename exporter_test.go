package main

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

const sampleStats = `{
  "read": "2026-01-01T00:00:00Z",
  "cpu_stats": {"cpu_usage": {"total_usage": 300}, "system_cpu_usage": 2000, "online_cpus": 4},
  "precpu_stats": {"cpu_usage": {"total_usage": 100}, "system_cpu_usage": 1000},
  "memory_stats": {"usage": 1500, "limit": 4000, "stats": {"inactive_file": 500}},
  "networks": {"eth0": {"rx_bytes": 10, "tx_bytes": 20}, "eth1": {"rx_bytes": 1, "tx_bytes": 2}},
  "blkio_stats": {"io_service_bytes_recursive": [
    {"op": "Read", "value": 5}, {"op": "write", "value": 7}, {"op": "read", "value": 3}, {"op": "Total", "value": 99}
  ]},
  "pids_stats": {"current": 6}
}`

// fakeDocker serves canned responses by path; unknown paths return 404.
func fakeDocker(t *testing.T, responses map[string]string) *DockerClient {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, ok := responses[r.URL.Path]
		switch {
		case !ok:
			http.NotFound(w, r)
		case body == "fail":
			http.Error(w, "boom", http.StatusInternalServerError)
		default:
			_, _ = io.WriteString(w, body)
		}
	}))
	t.Cleanup(server.Close)
	client, err := NewDockerClient("tcp://" + strings.TrimPrefix(server.URL, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	return client
}

func TestCollect(t *testing.T) {
	docker := fakeDocker(t, map[string]string{
		"/containers/json": `[
			{"Id": "0123456789abcdef", "Names": ["/other/alias", "/web"]},
			{"Id": "gone", "Names": ["/gone"]},
			{"Id": "stopped", "Names": ["/stopped"]},
			{"Id": "broken", "Names": ["/broken"]}
		]`,
		"/containers/0123456789abcdef/stats": sampleStats,
		"/containers/stopped/stats":          `{"read": "0001-01-01T00:00:00Z"}`,
		"/containers/broken/stats":           "fail",
	})

	got, err := collect(context.Background(), docker, NewLogger(io.Discard, LevelError))
	if err != nil {
		t.Fatal(err)
	}
	want := ContainerMetrics{
		ID: "0123456789ab", Name: "web", CPUPercent: 80,
		MemoryUsage: 1000, MemoryLimit: 4000, MemoryPercent: 25,
		NetworkRx: 11, NetworkTx: 22, BlockRead: 8, BlockWrite: 7, PIDs: 6,
	}
	if len(got) != 1 || got[0] != want {
		t.Errorf("got %+v, want [%+v]", got, want)
	}
}

func TestCollectFailures(t *testing.T) {
	cases := map[string]map[string]string{
		"list fails": {"/containers/json": "fail"},
		"all stats fail": {
			"/containers/json":    `[{"Id": "a", "Names": ["/a"]}]`,
			"/containers/a/stats": "fail",
		},
	}
	for name, responses := range cases {
		if _, err := collect(context.Background(), fakeDocker(t, responses), NewLogger(io.Discard, LevelError)); err == nil {
			t.Errorf("%s: expected an error", name)
		}
	}
}

func TestMemoryUsageCgroupV1(t *testing.T) {
	var s Stats
	s.MemoryStats.Usage = 1000
	s.MemoryStats.Stats = map[string]uint64{"total_inactive_file": 100, "inactive_file": 900}
	if got := memoryUsage(s); got != 900 {
		t.Errorf("got %d, want 900", got)
	}
}

func TestCPUPercentWithoutDelta(t *testing.T) {
	if got := cpuPercent(Stats{}); got != 0 {
		t.Errorf("got %v, want 0", got)
	}
}

func TestRenderMetrics(t *testing.T) {
	out := string(renderMetrics(`host"1`, []ContainerMetrics{
		{ID: "aaa", Name: "one", CPUPercent: 1.234, MemoryUsage: 5000000000},
		{ID: "bbb", Name: "two"},
	}, time.Unix(1700000000, 0), 1500*time.Millisecond))

	for _, want := range []string{
		// Samples of one family must be contiguous.
		`# TYPE docker_container_cpu_usage_percent gauge
docker_container_cpu_usage_percent{instance="host\"1",container_id="aaa",container_name="one"} 1.23
docker_container_cpu_usage_percent{instance="host\"1",container_id="bbb",container_name="two"} 0.00
# HELP`,
		`docker_container_memory_usage_bytes{instance="host\"1",container_id="aaa",container_name="one"} 5000000000`,
		"# TYPE docker_container_network_rx_bytes_total counter\n",
		"# TYPE docker_container_network_tx_bytes_total counter\n",
		"# TYPE docker_container_block_io_read_bytes_total counter\n",
		"# TYPE docker_container_block_io_write_bytes_total counter\n",
		"# TYPE docker_container_pids gauge\n",
		`docker_stats_exporter_up{instance="host\"1"} 1`,
		`docker_stats_exporter_last_scrape_timestamp_seconds{instance="host\"1"} 1700000000`,
		`docker_stats_exporter_scrape_duration_seconds{instance="host\"1"} 1.500`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
}

func TestRenderFailure(t *testing.T) {
	out := string(renderFailure("h", time.Unix(1700000000, 0)))
	for _, want := range []string{
		`docker_stats_exporter_up{instance="h"} 0`,
		`docker_stats_exporter_last_error_timestamp_seconds{instance="h"} 1700000000`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
}

func TestMetricsStore(t *testing.T) {
	store := &metricsStore{}
	get := func() *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		store.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/metrics", nil))
		return w
	}
	if body := get().Body.String(); body != "# Metrics not available yet\n" {
		t.Errorf("initial body: %q", body)
	}
	store.Set([]byte("x 1\n"))
	w := get()
	if w.Body.String() != "x 1\n" || w.Header().Get("Content-Type") != "text/plain; version=0.0.4; charset=utf-8" {
		t.Errorf("got %q, %v", w.Body.String(), w.Header())
	}
}

func TestNewDockerClientRejectsUnsupportedHosts(t *testing.T) {
	for _, host := range []string{"ssh://host", "npipe:////./pipe/docker", "unix://", "/var/run/docker.sock"} {
		if _, err := NewDockerClient(host); err == nil {
			t.Errorf("%q: expected an error", host)
		}
	}
}
