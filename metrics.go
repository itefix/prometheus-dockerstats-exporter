package main

import (
	"bytes"
	"fmt"
	"strconv"
	"strings"
	"time"
)

var labelEscaper = strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`)

func formatPercent(v float64) string { return strconv.FormatFloat(v, 'f', 2, 64) }

func formatUint(v uint64) string { return strconv.FormatUint(v, 10) }

var containerFamilies = []struct {
	name, kind, help string
	value            func(ContainerMetrics) string
}{
	{"docker_container_cpu_usage_percent", "gauge", "CPU usage percentage of the container",
		func(m ContainerMetrics) string { return formatPercent(m.CPUPercent) }},
	{"docker_container_memory_usage_bytes", "gauge", "Memory usage in bytes",
		func(m ContainerMetrics) string { return formatUint(m.MemoryUsage) }},
	{"docker_container_memory_limit_bytes", "gauge", "Memory limit in bytes",
		func(m ContainerMetrics) string { return formatUint(m.MemoryLimit) }},
	{"docker_container_memory_usage_percent", "gauge", "Memory usage percentage",
		func(m ContainerMetrics) string { return formatPercent(m.MemoryPercent) }},
	{"docker_container_network_rx_bytes_total", "counter", "Total network bytes received",
		func(m ContainerMetrics) string { return formatUint(m.NetworkRx) }},
	{"docker_container_network_tx_bytes_total", "counter", "Total network bytes transmitted",
		func(m ContainerMetrics) string { return formatUint(m.NetworkTx) }},
	{"docker_container_block_io_read_bytes_total", "counter", "Total block I/O bytes read",
		func(m ContainerMetrics) string { return formatUint(m.BlockRead) }},
	{"docker_container_block_io_write_bytes_total", "counter", "Total block I/O bytes written",
		func(m ContainerMetrics) string { return formatUint(m.BlockWrite) }},
	{"docker_container_pids", "gauge", "Number of PIDs in the container",
		func(m ContainerMetrics) string { return formatUint(m.PIDs) }},
}

// writeGauge writes one exporter level metric.
func writeGauge(b *bytes.Buffer, name, help, instance, value string) {
	fmt.Fprintf(b, "# HELP %s %s\n# TYPE %s gauge\n%s{instance=\"%s\"} %s\n",
		name, help, name, name, labelEscaper.Replace(instance), value)
}

// renderMetrics formats a successful collection in the Prometheus text format.
func renderMetrics(instance string, containers []ContainerMetrics, now time.Time, duration time.Duration) []byte {
	var b bytes.Buffer
	for _, f := range containerFamilies {
		fmt.Fprintf(&b, "# HELP %s %s\n# TYPE %s %s\n", f.name, f.help, f.name, f.kind)
		for _, c := range containers {
			fmt.Fprintf(&b, "%s{instance=\"%s\",container_id=\"%s\",container_name=\"%s\"} %s\n",
				f.name, labelEscaper.Replace(instance), labelEscaper.Replace(c.ID), labelEscaper.Replace(c.Name), f.value(c))
		}
	}
	writeGauge(&b, "docker_stats_exporter_up", "Exporter status (1=up, 0=down)", instance, "1")
	writeGauge(&b, "docker_stats_exporter_last_scrape_timestamp_seconds", "Last time metrics were scraped",
		instance, strconv.FormatInt(now.Unix(), 10))
	writeGauge(&b, "docker_stats_exporter_scrape_duration_seconds", "Time spent scraping metrics",
		instance, strconv.FormatFloat(duration.Seconds(), 'f', 3, 64))
	return b.Bytes()
}

// renderFailure formats the metrics served after a failed collection.
func renderFailure(instance string, now time.Time) []byte {
	var b bytes.Buffer
	writeGauge(&b, "docker_stats_exporter_up", "Exporter status (1=up, 0=down)", instance, "0")
	writeGauge(&b, "docker_stats_exporter_last_error_timestamp_seconds", "Timestamp of last error",
		instance, strconv.FormatInt(now.Unix(), 10))
	return b.Bytes()
}
