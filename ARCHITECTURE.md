# Architecture

Internal design of `loki-prune`. For installation, configuration, and CLI usage, see [README.md](README.md).

## Operational Modes

### Poll Mode (`poll`, default)

Runs a periodic loop (`daemon.interval`, default `5m`) that walks each configured path using stateless unsorted `ReadDir` calls and `fstatat`-based size collection without holding `inotify` watches or open directory descriptors.

When `daemon.adaptive` is enabled, sleep intervals scale down smoothly toward `daemon.min_interval` (default `5s`) as directory usage approaches `trigger_size`.

### Filesystem Event Mode (`fsevent`)

Maintains an in-memory file inventory updated in real time via recursive `fsnotify` watches. After a burst of writes settles for `daemon.cooldown`, it triggers a quota evaluation directly without waiting for the next polling tick. `daemon.interval` still serves as a safety heartbeat.

## Rotation & Loki Coordination Lifecycle

1. Evaluate directory size against `trigger_size` (and check `disk_guard_percent` on the parent filesystem for emergency rotation).
2. When `loki.flush_before_rotate` is enabled, call `POST /flush` against `loki.url` so in-memory ingester chunks are persisted to disk first.
3. Stage the oldest chunks into a new rotation archive inside `archive_dir` until the monitored directory drops to or below `target_size`.
4. When `loki.reload_after_rotate` is enabled, notify Loki via `POST /flush` so storage state stays synchronized.
5. Apply delayed compression rules (`rotation.delay.rotations` and `rotation.delay.age`), compressing eligible archives with streaming `zstd` or `gzip`.
6. Prune the oldest archives when total count exceeds `rotation.max_rotations`.

## Packages

- `main.go` — Root CLI entry point delegating to `cli.Run`.
- `cli/` — Kong CLI parser, YAML config loader, and signal handling.
- `internal/service/` — Daemon loop, polling/event scheduler, and rotation orchestration.
- `pkg/config/` — YAML schema and duration/byte-size parsing.
- `pkg/logger/` — `log/slog` setup (`text` and `json` formats).
- `pkg/version/` — Build metadata injected via linker flags.
