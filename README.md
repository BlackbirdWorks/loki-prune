# loki-prune

Size-based log rotator and streaming compressor for Grafana Loki.

[![CI](https://github.com/BlackbirdWorks/loki-prune/actions/workflows/ci.yml/badge.svg)](https://github.com/BlackbirdWorks/loki-prune/actions/workflows/ci.yml)
[![Release](https://github.com/BlackbirdWorks/loki-prune/actions/workflows/release.yml/badge.svg)](https://github.com/BlackbirdWorks/loki-prune/actions/workflows/release.yml)
[![Go Report Card](https://goreportcard.com/badge/github.com/blackbirdworks/loki-prune)](https://goreportcard.com/report/github.com/blackbirdworks/loki-prune)

Grafana Loki only supports time-based retention natively, which makes disk usage harder to bound on local disks, ZFS datasets, or persistent volumes (see [grafana/loki#6876](https://github.com/grafana/loki/issues/6876)). `loki-prune` watches your chunk directories, flushes Loki via `POST /flush`, rotates the oldest chunks into archives, compresses them with `zstd` or `gzip`, and prunes old rotations once a cap is reached.

## Install

### Go

```bash
go install github.com/blackbirdworks/loki-prune@latest
```

### Binary Releases

Download a prebuilt archive for Linux, macOS, or Windows (`amd64` / `arm64`) from [Releases](https://github.com/BlackbirdWorks/loki-prune/releases).

### Docker

```bash
docker pull ghcr.io/blackbirdworks/loki-prune:latest
```

Example Docker Compose service:

```yaml
services:
  loki-prune:
    image: ghcr.io/blackbirdworks/loki-prune:latest
    container_name: loki-prune
    restart: unless-stopped
    volumes:
      - ./loki-prune.yaml:/etc/loki-prune/config.yaml:ro
      - /data/loki:/data/loki
    command: ["--config", "/etc/loki-prune/config.yaml"]
```

## Usage

```bash
# Run continuously in default poll mode
loki-prune -c /etc/loki-prune/config.yaml

# Watch filesystem events in real time
loki-prune -c /etc/loki-prune/config.yaml --mode fsevent

# Run a single evaluation and exit (useful for cron)
loki-prune -c /etc/loki-prune/config.yaml --once

# Preview planned rotations without changing files
loki-prune -c /etc/loki-prune/config.yaml --dry-run

# Print version and exit
loki-prune -v
```

| Flag | Default | Description |
| --- | --- | --- |
| `-c, --config` | `loki-prune.yaml` | Path to YAML configuration file |
| `--mode` | `poll` | Daemon mode: `poll` or `fsevent` |
| `--once` | `false` | Run one evaluation and exit |
| `--dry-run` | `false` | Log planned actions without moving or deleting files |
| `-v, --version` | — | Print build version and exit |

## Configuration

See [config.example.yaml](config.example.yaml) for a full annotated example. A typical configuration looks like:

```yaml
loki:
  url: "http://127.0.0.1:3100"
  timeout: "30s"
  flush_before_rotate: true
  reload_after_rotate: true

daemon:
  mode: "poll"
  interval: "5m"
  cooldown: "5s"
  adaptive: true
  min_interval: "5s"
  log_level: "info"
  log_type: "text"

paths:
  - name: "loki-chunks"
    path: "/data/loki/chunks"
    archive_dir: "/data/loki/archive"
    disk_guard_percent: 90.0
    trigger_size: "48GB"
    target_size: "40GB"
    rotation:
      max_rotations: 10
      compress: true
      type: "zstd"
      level: 3
      delay:
        rotations: 2
        age: "24h"
```

## Operational Modes

| Mode | How it works | Best for |
| --- | --- | --- |
| `poll` (default) | Walks directories on a timer with optional adaptive backoff; uses zero `inotify` watches | Servers, NAS hosts, and large chunk directories with watch limits |
| `fsevent` | Tracks sizes in memory via recursive `fsnotify` watches and runs after a write cooldown | Workloads needing near-realtime rotation during log spikes |

## Internals

See [ARCHITECTURE.md](ARCHITECTURE.md) for the rotation lifecycle, adaptive polling details, and package layout.

## License

MIT — see [LICENSE](LICENSE).
