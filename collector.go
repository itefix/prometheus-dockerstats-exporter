package main

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"sync"
	"time"
)

// maxParallelStats bounds the number of concurrent stats requests.
const maxParallelStats = 32

// ContainerMetrics holds the exported values of one container.
type ContainerMetrics struct {
	ID, Name      string
	NoStats       bool // not running, so only the state is known
	CPUPercent    float64
	MemoryUsage   uint64
	MemoryLimit   uint64
	MemoryPercent float64
	NetworkRx     uint64
	NetworkTx     uint64
	BlockRead     uint64
	BlockWrite    uint64
	PIDs          uint64
	PIDsLimit     uint64

	CPUSeconds          float64
	CPUPeriods          uint64
	CPUThrottledPeriods uint64
	CPUThrottledSeconds float64

	MemoryCache    uint64
	MemoryRSS      uint64
	MemorySwap     uint64
	MemoryMaxUsage uint64
	MemoryFailcnt  uint64

	NetworkRxPackets uint64
	NetworkTxPackets uint64
	NetworkRxErrors  uint64
	NetworkTxErrors  uint64
	NetworkRxDropped uint64
	NetworkTxDropped uint64

	Image, ImageID string
	State          string
	Health         string // none, starting, healthy or unhealthy
	HealthFailing  int
	RestartCount   int
	OOMKilled      bool
	ExitCode       int
	StartedAt      float64 // Unix seconds, 0 if unknown
	FinishedAt     float64 // Unix seconds, 0 if it never stopped

	CPUUserSeconds   float64
	CPUSystemSeconds float64
	CPULimit         float64 // CPUs, 0 if unlimited

	MemoryShmem       uint64
	MemoryKernel      uint64
	MemoryDirty       uint64
	MemoryMajorFaults uint64
	MemoryReservation uint64

	ComposeProject, ComposeService string
	RestartPolicy                  string
	HealthDuration                 float64 // seconds, of the last healthcheck run
	HealthChecked                  bool    // HealthDuration is known
}

// snapshot is the result of one collection.
type snapshot struct {
	containers []ContainerMetrics
	failed     int       // left out because of an error
	skipped    int       // gone or stopped during the collection
	host       *HostInfo // nil if the daemon information could not be read
}

// firstStat returns the value of the first key present in the memory stats.
func firstStat(m map[string]uint64, keys ...string) uint64 {
	for _, k := range keys {
		if v, ok := m[k]; ok {
			return v
		}
	}
	return 0
}

// unixSeconds converts a Docker timestamp, returning 0 if it is unset.
func unixSeconds(value string) float64 {
	t, err := time.Parse(time.RFC3339Nano, value)
	if err != nil || t.Unix() <= 0 {
		return 0
	}
	return float64(t.UnixNano()) / 1e9
}

// cpuLimit returns the CPU limit in CPUs, set by --cpus or by a quota.
func cpuLimit(info ContainerInfo) float64 {
	h := info.HostConfig
	if h.NanoCpus > 0 {
		return float64(h.NanoCpus) / 1e9
	}
	if h.CPUQuota <= 0 {
		return 0
	}
	period := h.CPUPeriod
	if period <= 0 {
		period = 100000 // the kernel default, in microseconds
	}
	return float64(h.CPUQuota) / float64(period)
}

// cpuPercent follows the calculation of "docker stats" on Linux: 100% equals
// one fully used CPU.
func cpuPercent(s Stats) float64 {
	cpuDelta := float64(s.CPUStats.CPUUsage.TotalUsage) - float64(s.PreCPUStats.CPUUsage.TotalUsage)
	systemDelta := float64(s.CPUStats.SystemUsage) - float64(s.PreCPUStats.SystemUsage)
	cpus := float64(s.CPUStats.OnlineCPUs)
	if cpus == 0 {
		cpus = float64(len(s.CPUStats.CPUUsage.PercpuUsage))
	}
	if cpuDelta <= 0 || systemDelta <= 0 {
		return 0
	}
	return cpuDelta / systemDelta * cpus * 100
}

// memoryUsage excludes the inactive page cache, like "docker stats". The key is
// total_inactive_file on cgroup v1 and inactive_file on cgroup v2.
func memoryUsage(s Stats) uint64 {
	usage := s.MemoryStats.Usage
	if v, ok := s.MemoryStats.Stats["total_inactive_file"]; ok && v < usage {
		return usage - v
	}
	if v := s.MemoryStats.Stats["inactive_file"]; v < usage {
		return usage - v
	}
	return usage
}

func containerMetrics(c Container, s Stats, info ContainerInfo) ContainerMetrics {
	m := ContainerMetrics{
		ID:          c.ShortID(),
		Name:        c.Name(),
		CPUPercent:  cpuPercent(s),
		MemoryUsage: memoryUsage(s),
		MemoryLimit: s.MemoryStats.Limit,
		PIDs:        s.PidsStats.Current,
		PIDsLimit:   s.PidsStats.Limit,

		CPUSeconds:          float64(s.CPUStats.CPUUsage.TotalUsage) / 1e9,
		CPUPeriods:          s.CPUStats.Throttling.Periods,
		CPUThrottledPeriods: s.CPUStats.Throttling.ThrottledPeriods,
		CPUThrottledSeconds: float64(s.CPUStats.Throttling.ThrottledTime) / 1e9,

		// cgroup v1 names first, then the cgroup v2 equivalents.
		MemoryCache:    firstStat(s.MemoryStats.Stats, "total_cache", "cache", "file"),
		MemoryRSS:      firstStat(s.MemoryStats.Stats, "total_rss", "rss", "anon"),
		MemorySwap:     firstStat(s.MemoryStats.Stats, "total_swap", "swap"),
		MemoryMaxUsage: s.MemoryStats.MaxUsage,
		MemoryFailcnt:  s.MemoryStats.Failcnt,

		Image:        c.Image,
		ImageID:      c.ImageID,
		State:        info.State.Status,
		Health:       "none",
		RestartCount: info.RestartCount,
		OOMKilled:    info.State.OOMKilled,
		ExitCode:     info.State.ExitCode,
		StartedAt:    unixSeconds(info.State.StartedAt),
		FinishedAt:   unixSeconds(info.State.FinishedAt),

		CPUUserSeconds:   float64(s.CPUStats.CPUUsage.UsageInUsermode) / 1e9,
		CPUSystemSeconds: float64(s.CPUStats.CPUUsage.UsageInKernelmode) / 1e9,
		CPULimit:         cpuLimit(info),

		MemoryShmem: firstStat(s.MemoryStats.Stats, "total_shmem", "shmem"),
		// Only cgroup v2 reports kernel memory.
		MemoryKernel:      s.MemoryStats.Stats["kernel_stack"] + s.MemoryStats.Stats["slab"],
		MemoryDirty:       firstStat(s.MemoryStats.Stats, "total_dirty", "dirty", "file_dirty"),
		MemoryMajorFaults: firstStat(s.MemoryStats.Stats, "total_pgmajfault", "pgmajfault"),
		MemoryReservation: info.HostConfig.MemoryReservation,

		ComposeProject: c.Labels["com.docker.compose.project"],
		ComposeService: c.Labels["com.docker.compose.service"],
		RestartPolicy:  info.HostConfig.RestartPolicy.Name,
	}
	if h := info.State.Health; h != nil && h.Status != "" {
		m.Health = h.Status
		m.HealthFailing = h.FailingStreak
		if n := len(h.Log); n > 0 {
			m.HealthDuration = h.Log[n-1].End.Sub(h.Log[n-1].Start).Seconds()
			m.HealthChecked = true
		}
	}
	if m.MemoryLimit > 0 {
		m.MemoryPercent = float64(m.MemoryUsage) / float64(m.MemoryLimit) * 100
	}
	for _, n := range s.Networks {
		m.NetworkRx += n.RxBytes
		m.NetworkTx += n.TxBytes
		m.NetworkRxPackets += n.RxPackets
		m.NetworkTxPackets += n.TxPackets
		m.NetworkRxErrors += n.RxErrors
		m.NetworkTxErrors += n.TxErrors
		m.NetworkRxDropped += n.RxDropped
		m.NetworkTxDropped += n.TxDropped
	}
	for _, e := range s.BlkioStats.IOServiceBytes {
		if e.Op == "" {
			continue
		}
		switch e.Op[0] {
		case 'r', 'R':
			m.BlockRead += e.Value
		case 'w', 'W':
			m.BlockWrite += e.Value
		}
	}
	return m
}

// previousSample is what the next collection needs to compute CPU usage.
type previousSample struct {
	cpu       CPUStats
	startedAt string // identifies the run the counters belong to
}

// isStopped reports whether a listed container has no processes.
func isStopped(state string) bool {
	switch state {
	case "created", "exited", "dead", "removing":
		return true
	}
	return false
}

// sampleContainer reads the statistics and state of one container. With a
// sample from the previous collection, CPU usage is measured from that sample
// on, which avoids waiting for the daemon to take two readings. A container
// seen for the first time, or restarted since, needs the slow call.
func sampleContainer(ctx context.Context, docker *DockerClient, id string, prev previousSample, known bool) (Stats, ContainerInfo, error) {
	var info ContainerInfo
	s, err := docker.Stats(ctx, id, known)
	if err != nil {
		return s, info, err
	}
	if info, err = docker.Inspect(ctx, id); err != nil || s.Read.IsZero() || !known {
		return s, info, err
	}
	if info.State.StartedAt == prev.startedAt {
		s.PreCPUStats = prev.cpu
		return s, info, nil
	}
	s, err = docker.Stats(ctx, id, false)
	return s, info, err
}

// collect gathers the metrics of all running containers, in list order, and
// updates previous for the next collection. Restarting containers, and stopped
// ones if includeStopped is set, have no statistics and are reported with their
// state only. Containers that stop during the collection are left out. Other per container
// failures are logged and skipped; an error is returned if the list cannot be
// read or if no stats request succeeds because of such failures.
func collect(ctx context.Context, docker *DockerClient, previous map[string]previousSample, includeStopped bool, log *Logger) (snapshot, error) {
	var snap snapshot
	containers, err := docker.Containers(ctx, includeStopped)
	if err != nil {
		return snap, fmt.Errorf("list containers: %w", err)
	}

	stats := make([]Stats, len(containers))
	infos := make([]ContainerInfo, len(containers))
	errs := make([]error, len(containers))
	slots := make(chan struct{}, maxParallelStats)
	var wg sync.WaitGroup
	for i, c := range containers {
		wg.Add(1)
		slots <- struct{}{}
		// The map is only read while the goroutines run.
		prev, known := previous[c.ID]
		go func() {
			defer wg.Done()
			defer func() { <-slots }()
			if isStopped(c.State) {
				infos[i], errs[i] = docker.Inspect(ctx, c.ID)
				return
			}
			stats[i], infos[i], errs[i] = sampleContainer(ctx, docker, c.ID, prev, known)
		}()
	}
	wg.Wait()

	// A cancelled or timed out collection would be incomplete.
	if err := ctx.Err(); err != nil {
		return snap, fmt.Errorf("collect stats: %w", err)
	}

	snap.containers = make([]ContainerMetrics, 0, len(containers))
	var failure error
	// A failed container keeps its sample; those no longer listed are dropped.
	next := make(map[string]previousSample, len(containers))
	for i, c := range containers {
		switch {
		case errors.Is(errs[i], errNotFound):
			log.Debugf("Container %s (%s) is gone, skipping", c.Name(), c.ShortID())
			snap.skipped++
		case errs[i] != nil:
			log.Warnf("Failed to get stats for container %s (%s): %v", c.Name(), c.ShortID(), errs[i])
			failure = errs[i]
			snap.failed++
			if prev, ok := previous[c.ID]; ok {
				next[c.ID] = prev
			}
		case stats[i].Read.IsZero() && (isStopped(c.State) || c.State == "restarting" || infos[i].State.Status == "restarting"):
			m := containerMetrics(c, Stats{}, infos[i])
			m.NoStats = true
			log.Debugf("Processed container without stats: %+v", m)
			snap.containers = append(snap.containers, m)
		case stats[i].Read.IsZero():
			// The daemon returns an empty sample for stopped containers.
			log.Debugf("Container %s (%s) is not running, skipping", c.Name(), c.ShortID())
			snap.skipped++
		default:
			m := containerMetrics(c, stats[i], infos[i])
			log.Debugf("Processed container: %+v", m)
			snap.containers = append(snap.containers, m)
			next[c.ID] = previousSample{stats[i].CPUStats, infos[i].State.StartedAt}
		}
	}
	clear(previous)
	maps.Copy(previous, next)
	if len(snap.containers) == 0 && failure != nil {
		return snap, fmt.Errorf("get container stats: %w", failure)
	}
	if host, err := docker.Info(ctx); err != nil {
		log.Warnf("Failed to get daemon information: %v", err)
	} else {
		snap.host = &host
	}
	return snap, nil
}
