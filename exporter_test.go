package main

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"
)

const sampleStats = `{
  "read": "2026-01-01T00:00:00Z",
  "cpu_stats": {"cpu_usage": {"total_usage": 300}, "system_cpu_usage": 2000, "online_cpus": 4,
    "throttling_data": {"periods": 10, "throttled_periods": 4, "throttled_time": 2500000000}},
  "precpu_stats": {"cpu_usage": {"total_usage": 100}, "system_cpu_usage": 1000},
  "memory_stats": {"usage": 1500, "limit": 4000, "stats": {"inactive_file": 500, "file": 600, "anon": 300}},
  "networks": {"eth0": {"rx_bytes": 10, "tx_bytes": 20, "rx_packets": 3, "rx_errors": 1, "tx_dropped": 2}, "eth1": {"rx_bytes": 1, "tx_bytes": 2, "rx_packets": 4}},
  "blkio_stats": {"io_service_bytes_recursive": [
    {"op": "Read", "value": 5}, {"op": "write", "value": 7}, {"op": "read", "value": 3}, {"op": "Total", "value": 99}
  ]},
  "pids_stats": {"current": 6, "limit": 100}
}`

const sampleInspect = `{
  "RestartCount": 2,
  "State": {"Status": "running", "OOMKilled": true, "ExitCode": 137, "StartedAt": "2026-01-01T00:00:10.5Z",
            "Health": {"Status": "unhealthy", "FailingStreak": 3}}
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
			{"Id": "0123456789abcdef", "Names": ["/other/alias", "/web"], "Image": "nginx:1", "ImageID": "sha256:abc"},
			{"Id": "gone", "Names": ["/gone"]},
			{"Id": "stopped", "Names": ["/stopped"]},
			{"Id": "broken", "Names": ["/broken"]}
		]`,
		"/containers/0123456789abcdef/stats": sampleStats,
		"/containers/0123456789abcdef/json":  sampleInspect,
		"/containers/stopped/stats":          `{"read": "0001-01-01T00:00:00Z"}`,
		"/containers/stopped/json":           `{"State": {"Status": "exited"}}`,
		"/containers/broken/stats":           "fail",
	})

	got, err := collect(context.Background(), docker, map[string]previousSample{}, NewLogger(io.Discard, LevelError))
	if err != nil {
		t.Fatal(err)
	}
	want := ContainerMetrics{
		ID: "0123456789ab", Name: "web", CPUPercent: 80,
		MemoryUsage: 1000, MemoryLimit: 4000, MemoryPercent: 25,
		NetworkRx: 11, NetworkTx: 22, BlockRead: 8, BlockWrite: 7, PIDs: 6, PIDsLimit: 100,
		CPUSeconds: 3e-7, CPUPeriods: 10, CPUThrottledPeriods: 4, CPUThrottledSeconds: 2.5,
		MemoryCache: 600, MemoryRSS: 300,
		NetworkRxPackets: 7, NetworkRxErrors: 1, NetworkTxDropped: 2,
		Image: "nginx:1", ImageID: "sha256:abc", State: "running", Health: "unhealthy", HealthFailing: 3,
		RestartCount: 2, OOMKilled: true, ExitCode: 137, StartedAt: 1767225610.5,
	}
	if len(got) != 1 || got[0] != want {
		t.Errorf("got %+v, want [%+v]", got, want)
	}
}

func TestCollectRestarting(t *testing.T) {
	docker := fakeDocker(t, map[string]string{
		"/containers/json":    `[{"Id": "a", "Names": ["/a"], "State": "restarting"}]`,
		"/containers/a/stats": `{"read": "0001-01-01T00:00:00Z"}`,
		"/containers/a/json":  `{"RestartCount": 236, "State": {"Status": "restarting", "ExitCode": 1}}`,
	})
	got, err := collect(context.Background(), docker, map[string]previousSample{}, NewLogger(io.Discard, LevelError))
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || !got[0].NoStats || got[0].State != "restarting" || got[0].RestartCount != 236 {
		t.Fatalf("got %+v", got)
	}
	out := string(renderMetrics("h", got, time.Unix(1700000000, 0), 0))
	if !strings.Contains(out, `docker_container_restart_count{instance="h",container_id="a",container_name="a"} 236`) {
		t.Errorf("missing restart count in:\n%s", out)
	}
	if strings.Contains(out, "docker_container_cpu_usage_percent{") {
		t.Errorf("unexpected resource metrics in:\n%s", out)
	}
}

func TestCollectUsesPreviousSample(t *testing.T) {
	var queries []string
	startedAt := "2026-01-01T00:00:00Z"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/containers/json":
			_, _ = io.WriteString(w, `[{"Id": "a", "Names": ["/a"]}]`)
		case "/containers/a/json":
			fmt.Fprintf(w, `{"State": {"Status": "running", "StartedAt": %q}}`, startedAt)
		default:
			queries = append(queries, r.URL.RawQuery)
			_, _ = io.WriteString(w, sampleStats)
		}
	}))
	t.Cleanup(server.Close)
	docker, err := NewDockerClient("tcp://" + strings.TrimPrefix(server.URL, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	previous := map[string]previousSample{}
	run := func() ContainerMetrics {
		got, err := collect(context.Background(), docker, previous, NewLogger(io.Discard, LevelError))
		if err != nil || len(got) != 1 {
			t.Fatalf("got %+v, %v", got, err)
		}
		return got[0]
	}

	run()
	prev := previous["a"]
	prev.cpu.CPUUsage.TotalUsage, prev.cpu.SystemUsage = 200, 1000
	previous["a"] = prev
	// (300-200) / (2000-1000) * 4 CPUs
	if got := run().CPUPercent; got != 40 {
		t.Errorf("got %v, want 40", got)
	}
	startedAt = "2026-01-02T00:00:00Z"
	run()

	want := []string{"stream=false", "stream=false&one-shot=true", "stream=false&one-shot=true", "stream=false"}
	if !slices.Equal(queries, want) {
		t.Errorf("got queries %v, want %v", queries, want)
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
		if _, err := collect(context.Background(), fakeDocker(t, responses), map[string]previousSample{}, NewLogger(io.Discard, LevelError)); err == nil {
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
		"# TYPE docker_container_cpu_throttled_periods_total counter\n",
		`docker_container_state{instance="host\"1",container_id="aaa",container_name="one",state="running"} 0`,
		`docker_container_health_status{instance="host\"1",container_id="aaa",container_name="one",status="none"} 0`,
		`docker_container_info{instance="host\"1",container_id="aaa",container_name="one",image="",image_id=""} 1`,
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
