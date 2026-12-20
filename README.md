# Prometheus Docker Stats Exporter

A lightweight Prometheus exporter for Docker container statistics, written in Go. The supported way to run the exporter is as a Docker container; it connects to the host Docker daemon through its Docker socket and exposes metrics over HTTP.

## Features

- Collects CPU, memory, network I/O, block I/O, and PID statistics from the Docker Engine API, calculated the same way as `docker stats`
- Ships as a single static binary in an otherwise empty image
- Exposes metrics in Prometheus format
- Supports configurable collection interval, port, log level, bind address, and instance name
- Includes an example Prometheus configuration and a multi-host Grafana dashboard

## Requirements

- Docker Engine on the host being monitored
- Access to the host Docker socket at `/var/run/docker.sock`

The exporter container needs access to the Docker daemon socket to collect statistics. Access to this socket is highly privileged and can grant control over the host; only run a trusted exporter image and protect access to the metrics endpoint according to your environment.

## Published image

Tagged releases are built by GitHub Actions and published to the GitHub Container Registry for `linux/amd64` and `linux/arm64`:

```bash
docker pull ghcr.io/itefix/prometheus-dockerstats-exporter:latest
```

Pushing a tag such as `1.2.3` (or `v1.2.3`) publishes `1.2.3`, `1.2`, `1` and `latest`. A weekly workflow removes untagged images older than 30 days. In the examples below, replace `prometheus-dockerstats-exporter:local` with the published image name if you do not build locally.

## Build and run

Build the image from the repository:

```bash
docker build -t prometheus-dockerstats-exporter:local .
```

Start the exporter on the Docker host:

```bash
docker run -d \
  --name docker-stats-exporter \
  --restart unless-stopped \
  -p 9417:9417 \
  -v /var/run/docker.sock:/var/run/docker.sock \
  prometheus-dockerstats-exporter:local
```

Check the exporter and metrics endpoint:

```bash
docker logs docker-stats-exporter
curl http://localhost:9417/metrics
```

The container listens on port `9417`; publish it on a different host port if needed, for example `-p 9418:9417`. To configure the listener inside the container, pass the corresponding exporter option after the image name:

```bash
docker run -d \
  --name docker-stats-exporter \
  --restart unless-stopped \
  -p 9418:9418 \
  -v /var/run/docker.sock:/var/run/docker.sock \
  prometheus-dockerstats-exporter:local \
  --port 9418 --interval 30 --log-level INFO --instance-name docker-host-1
```

Available options:

| Option | Default | Description |
|--------|---------|-------------|
| `--port PORT` | `9417` | Port to expose metrics on |
| `--interval SECONDS` | `15` | Collection interval |
| `--log-level LEVEL` | `INFO` | Log level: `DEBUG`, `INFO`, `WARN`, or `ERROR` |
| `--bind-address ADDR` | `0.0.0.0` | Address to bind the HTTP server to inside the container |
| `--instance-name NAME` | Container hostname | Instance name used in metric labels |
| `--include-stopped BOOL` | `false` | Also report stopped containers, with state metrics only |
| `--config FILE` | `/opt/docker-stats-exporter/docker-stats-exporter.conf` | Configuration file path |
| `--test-server` | — | Serve test metrics without connecting to Docker |
| `--help` | — | Show usage |

The image includes a default configuration file. It holds one `KEY=VALUE` setting per line (`PORT`, `INTERVAL`, `LOG_LEVEL`, `BIND_ADDRESS`, `INSTANCE_NAME`, `INCLUDE_STOPPED`); it is not run by a shell. Command line options override configuration files, and `INSTANCE_NAME` can also be set as an environment variable. To use a customized file, mount it into the container and pass its path with `--config`:

```bash
docker run -d \
  --name docker-stats-exporter \
  --restart unless-stopped \
  -p 9417:9417 \
  -v /var/run/docker.sock:/var/run/docker.sock \
  -v "$PWD/docker-stats-exporter.conf:/etc/docker-stats-exporter.conf:ro" \
  prometheus-dockerstats-exporter:local \
  --config /etc/docker-stats-exporter.conf
```

To reach the daemon somewhere other than `/var/run/docker.sock`, set `DOCKER_HOST` to `unix:///path/to/docker.sock` or `tcp://host:port` (for example a socket proxy). TLS connections to the daemon are not supported.

## Metrics

Metrics are grouped by category, matching the rows of the [Grafana dashboard](#grafana-dashboard). Container metrics carry `instance`, `container_id` and `container_name` labels; extra labels are listed per metric.

### Container state and health

Reported for every container, including restarting ones and, with `--include-stopped true`, stopped ones.

| Metric | Description |
|--------|-------------|
| `docker_container_info` | Always `1`; adds `image`, `image_id`, `compose_project`, `compose_service` and `restart_policy` labels |
| `docker_container_state` | `1` for the current `state` (created, running, paused, restarting, removing, exited, dead) |
| `docker_container_health_status` | `1` for the current `status` (none, starting, healthy, unhealthy) |
| `docker_container_health_failing_streak` | Consecutive failed healthchecks |
| `docker_container_health_check_duration_seconds` | Duration of the last healthcheck run (only for containers with a healthcheck) |
| `docker_container_restart_count` | Times the daemon restarted the container |
| `docker_container_oom_killed` | `1` if the container was last stopped by the OOM killer |
| `docker_container_last_exit_code` | Exit code of the container's last run |
| `docker_container_started_at_timestamp_seconds` | Unix time the container last started |
| `docker_container_finished_at_timestamp_seconds` | Unix time the container last stopped (`0` if never) |

### CPU

| Metric | Description |
|--------|-------------|
| `docker_container_cpu_usage_percent` | CPU usage percentage, averaged since the previous collection |
| `docker_container_cpu_usage_seconds_total` | Total CPU time consumed (use with `rate()`) |
| `docker_container_cpu_user_seconds_total` | CPU time in user mode |
| `docker_container_cpu_system_seconds_total` | CPU time in kernel mode |
| `docker_container_cpu_periods_total` | Enforced CPU scheduler periods |
| `docker_container_cpu_throttled_periods_total` | Periods in which the container was throttled |
| `docker_container_cpu_throttled_seconds_total` | Total time the container was throttled |
| `docker_container_cpu_limit_cores` | CPU limit in CPUs (`0` if unlimited; reported for every container) |

### Memory

| Metric | Description |
|--------|-------------|
| `docker_container_memory_usage_bytes` | Memory usage in bytes, excluding inactive page cache (working set) |
| `docker_container_memory_limit_bytes` | Memory limit in bytes |
| `docker_container_memory_usage_percent` | Memory usage percentage |
| `docker_container_memory_reservation_bytes` | Memory reservation (`0` if none; reported for every container) |
| `docker_container_memory_cache_bytes` | Page cache memory |
| `docker_container_memory_rss_bytes` | Anonymous (RSS) memory |
| `docker_container_memory_swap_bytes` | Swap usage (`0` if not reported) |
| `docker_container_memory_shmem_bytes` | Shared memory |
| `docker_container_memory_kernel_bytes` | Kernel stack and slab memory (cgroup v2 only) |
| `docker_container_memory_dirty_bytes` | Page cache waiting to be written to disk |
| `docker_container_memory_major_page_faults_total` | Page faults that had to read from disk |
| `docker_container_memory_max_usage_bytes` | Peak memory usage (cgroup v1 only) |
| `docker_container_memory_failcnt_total` | Times the memory limit was hit (cgroup v1 only) |

### Network

| Metric | Description |
|--------|-------------|
| `docker_container_network_rx_bytes_total` | Total network bytes received |
| `docker_container_network_tx_bytes_total` | Total network bytes transmitted |
| `docker_container_network_{rx,tx}_packets_total` | Network packets received/transmitted |
| `docker_container_network_{rx,tx}_errors_total` | Network errors on receive/transmit |
| `docker_container_network_{rx,tx}_dropped_total` | Network packets dropped on receive/transmit |

### Disk I/O

| Metric | Description |
|--------|-------------|
| `docker_container_block_io_read_bytes_total` | Total block I/O bytes read |
| `docker_container_block_io_write_bytes_total` | Total block I/O bytes written |

### Processes

| Metric | Description |
|--------|-------------|
| `docker_container_pids` | Number of PIDs in the container |
| `docker_container_pids_limit` | PID limit (`0` if unlimited) |

### Docker host

Labelled with `instance`. Each collection makes one `GET /info` request; if a socket proxy denies it, these metrics are left out.

| Metric | Description |
|--------|-------------|
| `docker_host_cpus` | Number of CPUs of the Docker host |
| `docker_host_memory_bytes` | Total memory of the Docker host |
| `docker_host_images` | Number of images |
| `docker_host_containers` | Containers by `state` (running, paused, stopped), as counted by the daemon |
| `docker_host_info` | Always `1`; adds the daemon `version` |

### Exporter

Labelled with `instance`.

| Metric | Description |
|--------|-------------|
| `docker_stats_exporter_up` | Exporter status (`1`=up, `0`=down) |
| `docker_stats_exporter_build_info` | Always `1`; adds the exporter `version` |
| `docker_stats_exporter_last_scrape_timestamp_seconds` | Timestamp of the latest successful scrape |
| `docker_stats_exporter_scrape_duration_seconds` | Duration of the latest successful scrape |
| `docker_stats_exporter_failed_containers` | Containers left out because of an error |
| `docker_stats_exporter_skipped_containers` | Containers that disappeared or stopped during the scrape |
| `docker_stats_exporter_last_error_timestamp_seconds` | Timestamp of the latest failure, present only while `docker_stats_exporter_up` is `0` (only `up` and `build_info` are served then) |

Each container costs a stats and a `GET /containers/{id}/json` request per collection. Restarting containers (and stopped ones with `--include-stopped true`) have no statistics, so only the state and health metrics plus the CPU limit and memory reservation are reported for them. The exporter answers on every path, so any `metrics_path` works.

## Prometheus configuration

Configure Prometheus to scrape the exporter at the host and published port:

```yaml
scrape_configs:
  - job_name: docker-stats-exporter
    static_configs:
      - targets: ["localhost:9417"]
        labels:
          instance: docker-host-1
    scrape_interval: 15s
    metrics_path: /metrics
```

For a remote host, replace `localhost` with the Docker host's reachable address. The `instance` label can distinguish exporters when monitoring multiple hosts. A complete example is available in [prometheus-config-example.yml](prometheus-config-example.yml).

## Grafana dashboard

![Grafana dashboard](docker-dashboard.png)

Import [grafana-dashboard.json](grafana-dashboard.json) into Grafana and select your Prometheus datasource. The dashboard has multi-host and container filters and collapsible rows that follow the metric categories above:

- **Overview:** container and host counts, average CPU and memory, and per-host capacity.
- **Health & Restarts:** unhealthy, OOM-killed, restarting and paused containers, restart counts, uptime, healthcheck duration and stopped containers.
- **CPU & Processes:** usage by container and Compose project, top containers, usage vs limit, user/system time, throttling, and PIDs vs limit.
- **Memory:** usage by container and Compose project, top containers, memory breakdown and major page faults.
- **Network:** RX/TX rates, errors and drops.
- **Disk I/O:** read and write rates.

## Troubleshooting

- **Exporter cannot connect to Docker:** Verify that Docker is running and that the host socket exists at `/var/run/docker.sock`. Check container logs with `docker logs docker-stats-exporter`.
- **Socket permission denied:** Ensure the container process can access the Docker socket. Socket permissions vary by host configuration.
- **No metrics at the endpoint:** Confirm the container is running, the port is published (`docker port docker-stats-exporter`), and the endpoint is reachable at `http://localhost:9417/metrics`.
- **Port conflict:** Choose an unused host port in the `-p HOST_PORT:CONTAINER_PORT` mapping. If changing the container port too, pass the same port with `--port`.

## Development

The exporter uses only the Go standard library. With Go 1.22 or later:

```bash
go test ./...
go run . --log-level DEBUG
```

Build the image locally with `docker build -t prometheus-dockerstats-exporter:local .` (this also runs the tests) and run it using the instructions above. The supported way to run the exporter is inside the image.

## Versioning and releases

The project follows [Semantic Versioning](https://semver.org/) and keeps a [CHANGELOG](CHANGELOG.md). To release:

1. Add a new `## [X.Y.Z] - YYYY-MM-DD` section to `CHANGELOG.md` describing the changes, and add its link at the bottom.
2. Commit and push to `main`.
3. Tag and push: `git tag X.Y.Z && git push origin X.Y.Z`.

The tag push triggers [build-image.yml](.github/workflows/build-image.yml). [cleanup-images.yml](.github/workflows/cleanup-images.yml) runs weekly and can be started manually with an optional dry run.

## License

This project is licensed under the BSD 2-Clause License; see [LICENSE](LICENSE).
