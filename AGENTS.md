# OpenBooks (`books`) — Repository Guidelines

Headless, self-hosted, double-entry accounting engine for humans and AI agents. One static Go binary (`CGO_ENABLED=0`) serves local SQLite folders and hosted PostgreSQL servers across CLI, OpenAPI 3.1 REST, and MCP `2026-07-28`.

See `SPEC.md` for architecture, accounting invariants, and roadmap.

## Build & Test
- `make build` — build `bin/books` (`CGO_ENABLED=0`)
- `make fmt` — format with `goimports` (local prefix `github.com/voska/openbooks`) + `gofumpt`
- `make lint` — run `golangci-lint` (v2)
- `make test` — run unit + dual-DB (SQLite & PostgreSQL) conformance tests with `-race`
- `make ci` — full local gate: `fmt-check` + `lint` + `test` + `build`

## Project Layout
- `cmd/books/` — thin entrypoint wiring Kong CLI (and embedded `serve` / `mcp`)
- `internal/domain/` — single-source-of-truth Money, ISO-4217 Currency, FX, Date, Enums, ULID
- `internal/store/` — dual SQLite (`modernc.org/sqlite`) + PostgreSQL (`pgx/v5`) driver & migrations
- `internal/errfmt/` — semantic exit codes (`0..10`) and structured errors
- `internal/output/` — stdout table / `--json` / `--plain` / `--select` / `--results-only`
- `internal/cli/` — Kong command structs and introspection (`schema`, `exit-codes`, `version`)
- `tests/conformance/` — dual-engine SQLite + PostgreSQL accounting invariant tests

## Conventions
- **Stdout vs. stderr:** Parseable data to stdout only; hints, progress, and color to stderr.
- **Money safety:** Never use `float64` or SQL `REAL`. Integer minor units (`int64`) + nano-scale FX (`int64`) everywhere.
- **Exit codes:** `0=ok, 1=error, 2=usage, 3=empty, 4=auth, 5=not_found, 6=forbidden, 7=rate_limited, 8=retryable, 9=invariant_violation, 10=config`.
- **Commits:** Conventional Commits (`feat(scope): ...`, `fix(scope): ...`, `chore: ...`).
- **Security:** Never commit tokens, bank credentials, TINs, or local DB files. Encrypt bank tokens & vendor TINs at rest via field-level AES-256-GCM.
