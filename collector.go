package main

import (
	"context"
	"errors"
	"fmt"
	"sync"
)

// maxParallelStats bounds the number of concurrent stats requests.
const maxParallelStats = 32

// ContainerMetrics holds the exported values of one container.
type ContainerMetrics struct {
	ID, Name      string
	CPUPercent    float64
	MemoryUsage   uint64
	MemoryLimit   uint64
	MemoryPercent float64
	NetworkRx     uint64
	NetworkTx     uint64
	BlockRead     uint64
	BlockWrite    uint64
	PIDs          uint64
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

func containerMetrics(c Container, s Stats) ContainerMetrics {
	m := ContainerMetrics{
		ID:          c.ShortID(),
		Name:        c.Name(),
		CPUPercent:  cpuPercent(s),
		MemoryUsage: memoryUsage(s),
		MemoryLimit: s.MemoryStats.Limit,
		PIDs:        s.PidsStats.Current,
	}
	if m.MemoryLimit > 0 {
		m.MemoryPercent = float64(m.MemoryUsage) / float64(m.MemoryLimit) * 100
	}
	for _, n := range s.Networks {
		m.NetworkRx += n.RxBytes
		m.NetworkTx += n.TxBytes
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

// collect gathers the metrics of all running containers, in list order.
// Containers that stop during the collection are left out. Other per container
// failures are logged and skipped; an error is returned if the list cannot be
// read or if no stats request succeeds because of such failures.
func collect(ctx context.Context, docker *DockerClient, log *Logger) ([]ContainerMetrics, error) {
	containers, err := docker.Containers(ctx)
	if err != nil {
		return nil, fmt.Errorf("list containers: %w", err)
	}

	stats := make([]Stats, len(containers))
	errs := make([]error, len(containers))
	slots := make(chan struct{}, maxParallelStats)
	var wg sync.WaitGroup
	for i, c := range containers {
		wg.Add(1)
		slots <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-slots }()
			stats[i], errs[i] = docker.Stats(ctx, c.ID)
		}()
	}
	wg.Wait()

	// A cancelled or timed out collection would be incomplete.
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("collect stats: %w", err)
	}

	result := make([]ContainerMetrics, 0, len(containers))
	var failure error
	for i, c := range containers {
		switch {
		case errors.Is(errs[i], errNotFound):
			log.Debugf("Container %s (%s) is gone, skipping", c.Name(), c.ShortID())
		case errs[i] != nil:
			log.Warnf("Failed to get stats for container %s (%s): %v", c.Name(), c.ShortID(), errs[i])
			failure = errs[i]
		case stats[i].Read.IsZero():
			// The daemon returns an empty sample for stopped containers.
			log.Debugf("Container %s (%s) is not running, skipping", c.Name(), c.ShortID())
		default:
			m := containerMetrics(c, stats[i])
			log.Debugf("Processed container: %+v", m)
			result = append(result, m)
		}
	}
	if len(result) == 0 && failure != nil {
		return nil, fmt.Errorf("get container stats: %w", failure)
	}
	return result, nil
}
