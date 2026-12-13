# Changelog

All notable changes to this project are documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [2.2.0] - 2026-12-13

### Added

- `--include-stopped` / `INCLUDE_STOPPED` to report the state of stopped containers.
- CPU user and system time, CPU limit, memory reservation, shared, kernel and dirty memory, major page faults, finish time and healthcheck duration metrics.
- Compose project, Compose service and restart policy labels on `docker_container_info`.
- Docker host metrics, exporter version and the number of failed and skipped containers.
- Grafana dashboard panels for the new metrics.

### Changed

- Collection is much faster: after a container's first sample, its statistics are read without waiting, and CPU usage is averaged over the time since the previous collection.
- The Grafana dashboard counts and lists containers by `docker_container_info`, so restarting containers are included.

### Fixed

- Restarting containers were left out. Their state metrics (restart count, exit code and so on) are now reported.

## [2.1.0] - 2026-12-05

### Added

- CPU metrics: usage seconds counter, scheduler periods and throttling.
- Memory metrics: cache, RSS, swap, peak usage and limit hits (the last two on cgroup v1 only).
- Network packets, errors and drops, and the PID limit.
- Container state metrics from the inspect API: info (image), state, health status and failing streak, restart count, OOM-killed flag, last exit code and start time.
- Grafana dashboard panels for unhealthy, OOM-killed and restarting containers, CPU throttling, network errors and drops, uptime, restart count, memory breakdown and PID limit usage.

## [2.0.0] - 2026-11-27

### Changed

- Rewritten in Go. Statistics are read from the Docker Engine API, and the image contains only a static binary and the configuration file (no shell or Docker CLI).
- The network and block I/O `*_total` metrics are declared as counters instead of gauges.
- Byte values are exact instead of being converted from the rounded sizes printed by `docker stats`.
- The configuration file is parsed instead of sourced by a shell: only literal `KEY=VALUE` settings are accepted.
- Command line options override configuration files regardless of their order.
- Logs go to standard output only; no log, PID or metrics files are written.
- TLS connections to the Docker daemon (`DOCKER_TLS_VERIFY`) are not supported.

### Removed

- The bash script `docker-stats-exporter.sh`.

### Fixed

- `docker_stats_exporter_scrape_duration_seconds` reports the duration of the collection instead of the exporter's uptime.
- All samples of a metric are grouped under its `HELP` and `TYPE` lines.

## [1.0.0] - 2026-10-29

### Added

- GitHub Actions workflow that builds and publishes the multi-arch container image to GHCR when a version tag is pushed.
- Weekly GitHub Actions workflow that removes untagged images older than 30 days.
- Initial release: Docker container exposing CPU, memory, network I/O, block I/O and PID statistics in Prometheus format.
- Example Prometheus configuration and multi-host Grafana dashboard.

[2.2.0]: https://github.com/itefix/prometheus-dockerstats-exporter/releases/tag/2.2.0
[2.1.0]: https://github.com/itefix/prometheus-dockerstats-exporter/releases/tag/2.1.0
[2.0.0]: https://github.com/itefix/prometheus-dockerstats-exporter/releases/tag/2.0.0
[1.0.0]: https://github.com/itefix/prometheus-dockerstats-exporter/releases/tag/1.0.0
