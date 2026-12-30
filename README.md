# OpenBooks (`books`)

Headless, self-hosted, double-entry accounting engine for humans and AI agents.

- **One static Go binary (`CGO_ENABLED=0`)** serving local single-file SQLite folders *or* hosted PostgreSQL + RustFS/S3 servers.
- **Three equal surfaces over one core (`internal/ledger`):** OpenAPI 3.1 REST API (`/v1`), human+agent CLI (`books`), and MCP `2026-07-28` (Streamable HTTP `/mcp` + thin `--stdio`).
- **Database-enforced accounting safety:** Integer minor units (`int64`, zero floats), nano-scale multi-currency FX (all major ISO-4217 currencies incl. 0-decimal JPY/XOF/XAF & 3-decimal dinars), immutable posted entries, `soft_close`/`hard_close` period locks, strict no-self-approval proposals, and a SHA-256 hash-chained audit trail verified identically on both SQLite and PostgreSQL.
- **Multi-entity & ASC 810 consolidations:** Native parent/subsidiary hierarchies with automatic intra-group intercompany eliminations vs. external related-party preservation.
- **Full business surface:** QBO Importer (`--from-cli` / `--dir` with penny-exact Trial Balance tie-out), Mercury, Stripe (gross/fee/net split), Plaid BYOK, SimpleFIN, Brex, Airwallex, OFX/QFX/QBO/CSV, Rippling/Gusto payroll sync, statement reconciliations (`$0.00` variance enforced), multi-currency personal reimbursements (`>=$2,500` IRS de minimis flagging), AR/AP subledgers with realized FX gain/loss, dual Cash & Accrual reports, tax-year-versioned 1099-NEC/MISC (`2025: $600` / `2026: $2,000 OBBBA §70433` + IRC §6050W card exclusion), amortization/rev-rec/depreciation schedules, auto-reversing unrealized FX revaluations, and one-command CPA Tax-Preparer ZIP export.
- **Apache-2.0 open source:** Zero paywalls, zero required cloud services.

See [SPEC.md](SPEC.md) for the complete architecture specification and [skills/books/SKILL.md](skills/books/SKILL.md) for the canonical AI agent skill.

## Quick Start

```bash
make build

# 1. Guided 1-command onboarding (creates folder, auto-provisions Keychain key,
#    activates default profile + entity, and offers QuickBooks Online import)
./bin/books setup

# Or connect to a hosted/self-hosted OpenBooks server in one command:
# ./bin/books login https://books.yourdomain.com

# 2. Preview and post a balanced multi-currency journal entry (CAD -> USD)
./bin/books entry post --dry-run --date 2026-12-03 --desc "Client dinner (CAD)" \
  --debit 6510:120.00:CAD@0.7250 --credit 2200:87.00:USD
./bin/books entry post --date 2026-12-03 --desc "Client dinner (CAD)" \
  --debit 6510:120.00:CAD@0.7250 --credit 2200:87.00:USD

# 3. Run reports, verify cryptographic audit hash chain, and export CPA ZIP packet (XLSX + PDF + CSV)
./bin/books report trial-balance --as-of 2026-12-31
./bin/books report pnl --from 2026-01-01 --to 2026-12-31 --basis cash
./bin/books verify
./bin/books export cpa-packet --year 2026 -o ./example-studio-2026-cpa.zip

# 4. Optional: back up your 1Password-ready recovery code (only needed for bank tokens & TINs)
./bin/books auth backup-key

# 5. Start the unified REST (/v1) + OpenAPI 3.1 (/v1/docs) + Streamable HTTP MCP (/mcp) server
./bin/books serve --bind 127.0.0.1:8080 --enable-scheduler
```

## Self-Hosted Docker Stack (PostgreSQL 16 + RustFS)

```bash
cp .env.example .env
# Populate POSTGRES_PASSWORD, RUSTFS_ACCESS_KEY, RUSTFS_SECRET_KEY, and BOOKS_MASTER_KEY
docker compose up -d
```

## Kubernetes & Helm Chart (Multi-Entity Deployment)

A production-hardened Helm chart lives in [charts/openbooks](charts/openbooks/) (published to `oci://ghcr.io/voska/charts/openbooks` on release tags) with support for CloudNativePG PostgreSQL, RustFS/S3 or PVC blob storage, Gateway API `HTTPRoute` (with custom annotations) or `Ingress`, `NetworkPolicy`, and `--enable-scheduler`:

```bash
helm upgrade --install openbooks ./charts/openbooks \
  -n openbooks --create-namespace \
  -f ./deploy/k8s/example.values.yaml
```

## Agent Introspection & Canonical Skill

```bash
./bin/books schema --json              # Full CLI command & flag schema
./bin/books exit-codes --json          # Fixed semantic exit codes (0..10)
./bin/books procedures show hard-rules # Embedded accounting guardrails
./bin/books auth status --json         # Active target, profile, and RBAC scope
./bin/books mcp serve --stdio          # Optional thin stdio MCP server for local desktop apps
```

Install the canonical agent skill from `skills/books/`.

## Development

```bash
make ci        # fmt-check + golangci-lint + go test -race (SQLite & PostgreSQL) + CGO_ENABLED=0 build
```

## License

Apache-2.0 — see [LICENSE](LICENSE).
