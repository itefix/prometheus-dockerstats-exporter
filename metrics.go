package main

import (
	"bytes"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
)

var labelEscaper = strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`)

func formatPercent(v float64) string { return strconv.FormatFloat(v, 'f', 2, 64) }

func formatUint(v uint64) string { return strconv.FormatUint(v, 10) }

func formatFloat(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }

func formatInt(v int) string { return strconv.Itoa(v) }

func formatBool(v bool) string {
	if v {
		return "1"
	}
	return "0"
}

// sample is one series of a family: extra labels (already rendered, with a
// leading comma) and a value.
type sample struct{ labels, value string }

type family struct {
	name, kind, help string
	samples          func(ContainerMetrics) []sample
}

// one builds a family with a single, unlabelled series per container.
func one(name, kind, help string, value func(ContainerMetrics) string) family {
	return family{name, kind, help, func(m ContainerMetrics) []sample {
		return []sample{{"", value(m)}}
	}}
}

// oneHot builds a family with one series per possible state, 1 for the
// current one. An unexpected current state gets its own series.
func oneHot(name, help, label string, states []string, current func(ContainerMetrics) string) family {
	return family{name, "gauge", help, func(m ContainerMetrics) []sample {
		cur := current(m)
		out := make([]sample, 0, len(states)+1)
		known := false
		for _, st := range states {
			v := "0"
			if st == cur {
				v, known = "1", true
			}
			out = append(out, sample{fmt.Sprintf(`,%s="%s"`, label, st), v})
		}
		if !known && cur != "" {
			out = append(out, sample{fmt.Sprintf(`,%s="%s"`, label, labelEscaper.Replace(cur)), "1"})
		}
		return out
	}}
}

// statsFamilies are left out for containers without statistics.
var statsFamilies = []family{
	one("docker_container_cpu_usage_percent", "gauge", "CPU usage percentage of the container",
		func(m ContainerMetrics) string { return formatPercent(m.CPUPercent) }),
	one("docker_container_cpu_usage_seconds_total", "counter", "Total CPU time consumed by the container in seconds",
		func(m ContainerMetrics) string { return formatFloat(m.CPUSeconds) }),
	one("docker_container_cpu_periods_total", "counter", "Number of enforced CPU scheduler periods",
		func(m ContainerMetrics) string { return formatUint(m.CPUPeriods) }),
	one("docker_container_cpu_throttled_periods_total", "counter", "Number of CPU scheduler periods in which the container was throttled",
		func(m ContainerMetrics) string { return formatUint(m.CPUThrottledPeriods) }),
	one("docker_container_cpu_throttled_seconds_total", "counter", "Total time the container was throttled in seconds",
		func(m ContainerMetrics) string { return formatFloat(m.CPUThrottledSeconds) }),
	one("docker_container_cpu_user_seconds_total", "counter", "CPU time spent in user mode in seconds",
		func(m ContainerMetrics) string { return formatFloat(m.CPUUserSeconds) }),
	one("docker_container_cpu_system_seconds_total", "counter", "CPU time spent in kernel mode in seconds",
		func(m ContainerMetrics) string { return formatFloat(m.CPUSystemSeconds) }),
	one("docker_container_memory_usage_bytes", "gauge", "Memory usage in bytes, excluding inactive page cache (working set)",
		func(m ContainerMetrics) string { return formatUint(m.MemoryUsage) }),
	one("docker_container_memory_limit_bytes", "gauge", "Memory limit in bytes",
		func(m ContainerMetrics) string { return formatUint(m.MemoryLimit) }),
	one("docker_container_memory_usage_percent", "gauge", "Memory usage percentage",
		func(m ContainerMetrics) string { return formatPercent(m.MemoryPercent) }),
	one("docker_container_memory_cache_bytes", "gauge", "Page cache memory in bytes",
		func(m ContainerMetrics) string { return formatUint(m.MemoryCache) }),
	one("docker_container_memory_rss_bytes", "gauge", "Anonymous (RSS) memory in bytes",
		func(m ContainerMetrics) string { return formatUint(m.MemoryRSS) }),
	one("docker_container_memory_swap_bytes", "gauge", "Swap usage in bytes (0 if not reported)",
		func(m ContainerMetrics) string { return formatUint(m.MemorySwap) }),
	one("docker_container_memory_max_usage_bytes", "gauge", "Peak memory usage in bytes (cgroup v1 only, 0 on cgroup v2)",
		func(m ContainerMetrics) string { return formatUint(m.MemoryMaxUsage) }),
	one("docker_container_memory_failcnt_total", "counter", "Number of times the memory limit was hit (cgroup v1 only, 0 on cgroup v2)",
		func(m ContainerMetrics) string { return formatUint(m.MemoryFailcnt) }),
	one("docker_container_memory_shmem_bytes", "gauge", "Shared memory in bytes",
		func(m ContainerMetrics) string { return formatUint(m.MemoryShmem) }),
	one("docker_container_memory_kernel_bytes", "gauge", "Kernel stack and slab memory in bytes (cgroup v2 only, 0 on cgroup v1)",
		func(m ContainerMetrics) string { return formatUint(m.MemoryKernel) }),
	one("docker_container_memory_dirty_bytes", "gauge", "Page cache waiting to be written to disk in bytes",
		func(m ContainerMetrics) string { return formatUint(m.MemoryDirty) }),
	one("docker_container_memory_major_page_faults_total", "counter", "Page faults that had to read from disk",
		func(m ContainerMetrics) string { return formatUint(m.MemoryMajorFaults) }),
	one("docker_container_network_rx_bytes_total", "counter", "Total network bytes received",
		func(m ContainerMetrics) string { return formatUint(m.NetworkRx) }),
	one("docker_container_network_tx_bytes_total", "counter", "Total network bytes transmitted",
		func(m ContainerMetrics) string { return formatUint(m.NetworkTx) }),
	one("docker_container_network_rx_packets_total", "counter", "Total network packets received",
		func(m ContainerMetrics) string { return formatUint(m.NetworkRxPackets) }),
	one("docker_container_network_tx_packets_total", "counter", "Total network packets transmitted",
		func(m ContainerMetrics) string { return formatUint(m.NetworkTxPackets) }),
	one("docker_container_network_rx_errors_total", "counter", "Total network receive errors",
		func(m ContainerMetrics) string { return formatUint(m.NetworkRxErrors) }),
	one("docker_container_network_tx_errors_total", "counter", "Total network transmit errors",
		func(m ContainerMetrics) string { return formatUint(m.NetworkTxErrors) }),
	one("docker_container_network_rx_dropped_total", "counter", "Total received packets dropped",
		func(m ContainerMetrics) string { return formatUint(m.NetworkRxDropped) }),
	one("docker_container_network_tx_dropped_total", "counter", "Total transmitted packets dropped",
		func(m ContainerMetrics) string { return formatUint(m.NetworkTxDropped) }),
	one("docker_container_block_io_read_bytes_total", "counter", "Total block I/O bytes read",
		func(m ContainerMetrics) string { return formatUint(m.BlockRead) }),
	one("docker_container_block_io_write_bytes_total", "counter", "Total block I/O bytes written",
		func(m ContainerMetrics) string { return formatUint(m.BlockWrite) }),
	one("docker_container_pids", "gauge", "Number of PIDs in the container",
		func(m ContainerMetrics) string { return formatUint(m.PIDs) }),
	one("docker_container_pids_limit", "gauge", "PID limit of the container (0 if unlimited)",
		func(m ContainerMetrics) string { return formatUint(m.PIDsLimit) }),
}

// stateFamilies are reported for every container.
var stateFamilies = []family{
	{"docker_container_info", "gauge", "Container metadata, always 1", func(m ContainerMetrics) []sample {
		return []sample{{fmt.Sprintf(`,image="%s",image_id="%s",compose_project="%s",compose_service="%s",restart_policy="%s"`,
			labelEscaper.Replace(m.Image), labelEscaper.Replace(m.ImageID), labelEscaper.Replace(m.ComposeProject),
			labelEscaper.Replace(m.ComposeService), labelEscaper.Replace(m.RestartPolicy)), "1"}}
	}},
	oneHot("docker_container_state", "Container state, 1 for the current state", "state",
		[]string{"created", "running", "paused", "restarting", "removing", "exited", "dead"},
		func(m ContainerMetrics) string { return m.State }),
	oneHot("docker_container_health_status", "Container health, 1 for the current status (none if no healthcheck)", "status",
		[]string{"none", "starting", "healthy", "unhealthy"},
		func(m ContainerMetrics) string { return m.Health }),
	one("docker_container_health_failing_streak", "gauge", "Consecutive failed healthchecks",
		func(m ContainerMetrics) string { return formatInt(m.HealthFailing) }),
	one("docker_container_restart_count", "gauge", "Number of times the daemon restarted the container",
		func(m ContainerMetrics) string { return formatInt(m.RestartCount) }),
	one("docker_container_oom_killed", "gauge", "1 if the container was last stopped by the OOM killer",
		func(m ContainerMetrics) string { return formatBool(m.OOMKilled) }),
	one("docker_container_last_exit_code", "gauge", "Exit code of the container's last run",
		func(m ContainerMetrics) string { return formatInt(m.ExitCode) }),
	one("docker_container_started_at_timestamp_seconds", "gauge", "Unix time at which the container last started",
		func(m ContainerMetrics) string { return formatFloat(m.StartedAt) }),
	one("docker_container_finished_at_timestamp_seconds", "gauge", "Unix time at which the container last stopped (0 if never)",
		func(m ContainerMetrics) string { return formatFloat(m.FinishedAt) }),
	one("docker_container_cpu_limit_cores", "gauge", "CPU limit in CPUs (0 if unlimited)",
		func(m ContainerMetrics) string { return formatFloat(m.CPULimit) }),
	one("docker_container_memory_reservation_bytes", "gauge", "Memory reservation in bytes (0 if none)",
		func(m ContainerMetrics) string { return formatUint(m.MemoryReservation) }),
	{"docker_container_health_check_duration_seconds", "gauge", "Duration of the last healthcheck run", func(m ContainerMetrics) []sample {
		if !m.HealthChecked {
			return nil
		}
		return []sample{{"", formatFloat(m.HealthDuration)}}
	}},
}

// writeGauge writes one exporter level metric.
func writeGauge(b *bytes.Buffer, name, help, instance, value string) {
	fmt.Fprintf(b, "# HELP %s %s\n# TYPE %s gauge\n%s{instance=\"%s\"} %s\n",
		name, help, name, name, labelEscaper.Replace(instance), value)
}

func writeBuildInfo(b *bytes.Buffer, instance string) {
	fmt.Fprintf(b, "# HELP docker_stats_exporter_build_info Exporter version, always 1\n# TYPE docker_stats_exporter_build_info gauge\ndocker_stats_exporter_build_info{instance=\"%s\",version=\"%s\"} 1\n",
		labelEscaper.Replace(instance), labelEscaper.Replace(version))
}

// writeHost writes the metrics describing the daemon and its host.
func writeHost(b *bytes.Buffer, instance string, h HostInfo) {
	writeGauge(b, "docker_host_cpus", "Number of CPUs of the Docker host", instance, formatInt(h.NCPU))
	writeGauge(b, "docker_host_memory_bytes", "Total memory of the Docker host in bytes", instance, formatUint(h.MemTotal))
	writeGauge(b, "docker_host_images", "Number of images", instance, formatInt(h.Images))

	escaped := labelEscaper.Replace(instance)
	fmt.Fprintf(b, "# HELP docker_host_containers Number of containers by state, as counted by the daemon\n# TYPE docker_host_containers gauge\n")
	for _, s := range []struct {
		state string
		count int
	}{{"running", h.ContainersRunning}, {"paused", h.ContainersPaused}, {"stopped", h.ContainersStopped}} {
		fmt.Fprintf(b, "docker_host_containers{instance=\"%s\",state=\"%s\"} %d\n", escaped, s.state, s.count)
	}
	fmt.Fprintf(b, "# HELP docker_host_info Docker daemon metadata, always 1\n# TYPE docker_host_info gauge\ndocker_host_info{instance=\"%s\",version=\"%s\"} 1\n",
		escaped, labelEscaper.Replace(h.ServerVersion))
}

// renderMetrics formats a successful collection in the Prometheus text format.
func renderMetrics(instance string, snap snapshot, now time.Time, duration time.Duration) []byte {
	var b bytes.Buffer
	for i, f := range slices.Concat(statsFamilies, stateFamilies) {
		fmt.Fprintf(&b, "# HELP %s %s\n# TYPE %s %s\n", f.name, f.help, f.name, f.kind)
		for _, c := range snap.containers {
			if c.NoStats && i < len(statsFamilies) {
				continue
			}
			for _, sm := range f.samples(c) {
				fmt.Fprintf(&b, "%s{instance=\"%s\",container_id=\"%s\",container_name=\"%s\"%s} %s\n",
					f.name, labelEscaper.Replace(instance), labelEscaper.Replace(c.ID), labelEscaper.Replace(c.Name), sm.labels, sm.value)
			}
		}
	}
	writeGauge(&b, "docker_stats_exporter_up", "Exporter status (1=up, 0=down)", instance, "1")
	writeGauge(&b, "docker_stats_exporter_last_scrape_timestamp_seconds", "Last time metrics were scraped",
		instance, strconv.FormatInt(now.Unix(), 10))
	writeGauge(&b, "docker_stats_exporter_scrape_duration_seconds", "Time spent scraping metrics",
		instance, strconv.FormatFloat(duration.Seconds(), 'f', 3, 64))
	writeGauge(&b, "docker_stats_exporter_failed_containers", "Containers left out of the last scrape because of an error",
		instance, formatInt(snap.failed))
	writeGauge(&b, "docker_stats_exporter_skipped_containers", "Containers that disappeared or stopped during the last scrape",
		instance, formatInt(snap.skipped))
	writeBuildInfo(&b, instance)
	if snap.host != nil {
		writeHost(&b, instance, *snap.host)
	}
	return b.Bytes()
}

// renderFailure formats the metrics served after a failed collection.
func renderFailure(instance string, now time.Time) []byte {
	var b bytes.Buffer
	writeGauge(&b, "docker_stats_exporter_up", "Exporter status (1=up, 0=down)", instance, "0")
	writeGauge(&b, "docker_stats_exporter_last_error_timestamp_seconds", "Timestamp of last error",
		instance, strconv.FormatInt(now.Unix(), 10))
	writeBuildInfo(&b, instance)
	return b.Bytes()
}
