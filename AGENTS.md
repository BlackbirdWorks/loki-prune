# AGENTS.md

Guidelines for contributors and coding agents working in `BlackbirdWorks/loki-prune`.

## Documentation

- `README.md` is a concise user guide for human readers covering installation, CLI flags, example YAML configuration, and operational modes.
- `ARCHITECTURE.md` holds deeper technical documentation: rotation lifecycle, Loki API coordination, polling vs `fsevent` mechanics, and package layout. Put deep internals and agent/maintainer notes in `ARCHITECTURE.md` rather than expanding `README.md`.

## Conventions

- Keep the root `main.go` entry point so `go install github.com/blackbirdworks/loki-prune@latest` continues to work.
- Run `go test ./...` and keep `.golangci.yml` clean before opening a PR.
- Keep `config.example.yaml` in sync with any configuration schema changes.
