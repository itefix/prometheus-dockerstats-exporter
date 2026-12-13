package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const defaultDockerHost = "unix:///var/run/docker.sock"

// errNotFound reports that a container no longer exists.
var errNotFound = errors.New("not found")

// DockerClient is a minimal Docker Engine API client.
type DockerClient struct {
	base string
	http *http.Client
}

// Container is an entry of the container list.
type Container struct {
	ID      string   `json:"Id"`
	Names   []string `json:"Names"`
	Image   string   `json:"Image"`
	ImageID string   `json:"ImageID"`
	State   string   `json:"State"`

	Labels map[string]string `json:"Labels"`
}

// ContainerInfo is the subset of the container inspect response used by the
// exporter.
type ContainerInfo struct {
	RestartCount int `json:"RestartCount"`
	State        struct {
		Status     string `json:"Status"`
		OOMKilled  bool   `json:"OOMKilled"`
		ExitCode   int    `json:"ExitCode"`
		StartedAt  string `json:"StartedAt"`
		FinishedAt string `json:"FinishedAt"`
		Health     *struct {
			Status        string `json:"Status"`
			FailingStreak int    `json:"FailingStreak"`
			Log           []struct {
				Start time.Time `json:"Start"`
				End   time.Time `json:"End"`
			} `json:"Log"`
		} `json:"Health"`
	} `json:"State"`
	HostConfig struct {
		NanoCpus          int64  `json:"NanoCpus"`
		CPUQuota          int64  `json:"CpuQuota"`
		CPUPeriod         int64  `json:"CpuPeriod"`
		MemoryReservation uint64 `json:"MemoryReservation"`
		RestartPolicy     struct {
			Name string `json:"Name"`
		} `json:"RestartPolicy"`
	} `json:"HostConfig"`
}

// HostInfo is the subset of the daemon information used by the exporter.
type HostInfo struct {
	ServerVersion     string `json:"ServerVersion"`
	NCPU              int    `json:"NCPU"`
	MemTotal          uint64 `json:"MemTotal"`
	Images            int    `json:"Images"`
	ContainersRunning int    `json:"ContainersRunning"`
	ContainersPaused  int    `json:"ContainersPaused"`
	ContainersStopped int    `json:"ContainersStopped"`
}

// Name returns the container name without the leading slash. Legacy links add
// further names of the form /parent/alias, which are skipped.
func (c Container) Name() string {
	for _, n := range c.Names {
		if strings.Count(n, "/") == 1 {
			return strings.TrimPrefix(n, "/")
		}
	}
	if len(c.Names) > 0 {
		return strings.TrimPrefix(c.Names[0], "/")
	}
	return ""
}

// ShortID returns the 12 character form of the ID, as shown by the docker CLI.
func (c Container) ShortID() string {
	if len(c.ID) > 12 {
		return c.ID[:12]
	}
	return c.ID
}

// CPUStats is one CPU usage sample.
type CPUStats struct {
	CPUUsage struct {
		TotalUsage        uint64   `json:"total_usage"`
		UsageInUsermode   uint64   `json:"usage_in_usermode"`
		UsageInKernelmode uint64   `json:"usage_in_kernelmode"`
		PercpuUsage       []uint64 `json:"percpu_usage"`
	} `json:"cpu_usage"`
	SystemUsage uint64 `json:"system_cpu_usage"`
	OnlineCPUs  uint32 `json:"online_cpus"`
	Throttling  struct {
		Periods          uint64 `json:"periods"`
		ThrottledPeriods uint64 `json:"throttled_periods"`
		ThrottledTime    uint64 `json:"throttled_time"` // nanoseconds
	} `json:"throttling_data"`
}

// Stats is the subset of the container stats response used by the exporter.
type Stats struct {
	Read        time.Time `json:"read"`
	CPUStats    CPUStats  `json:"cpu_stats"`
	PreCPUStats CPUStats  `json:"precpu_stats"`
	MemoryStats struct {
		Usage    uint64            `json:"usage"`
		MaxUsage uint64            `json:"max_usage"` // cgroup v1 only
		Failcnt  uint64            `json:"failcnt"`   // cgroup v1 only
		Limit    uint64            `json:"limit"`
		Stats    map[string]uint64 `json:"stats"`
	} `json:"memory_stats"`
	Networks map[string]struct {
		RxBytes   uint64 `json:"rx_bytes"`
		TxBytes   uint64 `json:"tx_bytes"`
		RxPackets uint64 `json:"rx_packets"`
		TxPackets uint64 `json:"tx_packets"`
		RxErrors  uint64 `json:"rx_errors"`
		TxErrors  uint64 `json:"tx_errors"`
		RxDropped uint64 `json:"rx_dropped"`
		TxDropped uint64 `json:"tx_dropped"`
	} `json:"networks"`
	BlkioStats struct {
		IOServiceBytes []struct {
			Op    string `json:"op"`
			Value uint64 `json:"value"`
		} `json:"io_service_bytes_recursive"`
	} `json:"blkio_stats"`
	PidsStats struct {
		Current uint64 `json:"current"`
		Limit   uint64 `json:"limit"`
	} `json:"pids_stats"`
}

// NewDockerClient creates a client for a unix:// or tcp:// daemon address. An
// empty host selects the default socket.
func NewDockerClient(host string) (*DockerClient, error) {
	if host == "" {
		host = defaultDockerHost
	}
	u, err := url.Parse(host)
	if err != nil {
		return nil, fmt.Errorf("invalid DOCKER_HOST %q: %w", host, err)
	}

	transport := &http.Transport{MaxIdleConnsPerHost: maxParallelStats}
	var base string
	switch {
	case u.Scheme == "unix" && u.Path != "":
		socket := u.Path
		transport.DialContext = func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "unix", socket)
		}
		base = "http://docker"
	case (u.Scheme == "tcp" || u.Scheme == "http") && u.Host != "":
		base = "http://" + u.Host
	default:
		return nil, fmt.Errorf("unsupported DOCKER_HOST %q: use unix:///path or tcp://host:port", host)
	}
	return &DockerClient{base: base, http: &http.Client{Transport: transport}}, nil
}

func (c *DockerClient) get(ctx context.Context, path string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.base+path, nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode == http.StatusOK {
		return resp, nil
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return nil, fmt.Errorf("GET %s: %w", path, errNotFound)
	}
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	return nil, fmt.Errorf("GET %s: %s: %s", path, resp.Status, strings.TrimSpace(string(body)))
}

func (c *DockerClient) getJSON(ctx context.Context, path string, v any) error {
	resp, err := c.get(ctx, path)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if err := json.NewDecoder(resp.Body).Decode(v); err != nil {
		return fmt.Errorf("GET %s: decode response: %w", path, err)
	}
	// Drain the body so the connection can be reused.
	_, _ = io.Copy(io.Discard, resp.Body)
	return nil
}

// Ping checks that the daemon is reachable.
func (c *DockerClient) Ping(ctx context.Context) error {
	resp, err := c.get(ctx, "/_ping")
	if err != nil {
		return err
	}
	return resp.Body.Close()
}

// Containers lists the running containers, or with all also the stopped ones.
func (c *DockerClient) Containers(ctx context.Context, all bool) ([]Container, error) {
	path := "/containers/json"
	if all {
		path += "?all=1"
	}
	var list []Container
	err := c.getJSON(ctx, path, &list)
	return list, err
}

// Info returns information about the daemon and its host.
func (c *DockerClient) Info(ctx context.Context) (HostInfo, error) {
	var info HostInfo
	err := c.getJSON(ctx, "/info", &info)
	return info, err
}

// Stats returns one statistics sample. With oneShot the daemon answers at once
// and leaves PreCPUStats empty. Otherwise it waits for two CPU readings, so
// PreCPUStats is populated and the call takes a second or more.
func (c *DockerClient) Stats(ctx context.Context, id string, oneShot bool) (Stats, error) {
	path := "/containers/" + url.PathEscape(id) + "/stats?stream=false"
	if oneShot {
		path += "&one-shot=true"
	}
	var s Stats
	err := c.getJSON(ctx, path, &s)
	return s, err
}

// Inspect returns the state of one container.
func (c *DockerClient) Inspect(ctx context.Context, id string) (ContainerInfo, error) {
	var info ContainerInfo
	err := c.getJSON(ctx, "/containers/"+url.PathEscape(id)+"/json", &info)
	return info, err
}
