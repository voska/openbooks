# Set up OpenBooks

You are helping a user set up OpenBooks (`books`), a self-hosted, Apache-2.0 double-entry accounting engine in a single Go binary. Aim to complete the entire setup from this runbook: inspect the environment passively, interview the user once with smart defaults, confirm one plan, install and configure OpenBooks safely, and prove it works.

All documentation links in this runbook end in `.md` — open them as-is. The full index lives at [books.cash/llms.txt](https://books.cash/llms.txt), and the OpenAPI 3.1 schema lives at [books.cash/openapi.json](https://books.cash/openapi.json). Once `books` is installed, run `books schema <command> --json` for exact live flags and `books procedures show hard-rules` for embedded accounting guardrails.

## Before you start

- **Reply first.** Your first message is the Step 1 interview. Before replying, run only passive, read-only local checks that help you recommend defaults: OS/architecture (`uname -sm`), available tools (`command -v books brew scoop docker helm go qbo`), and whether `~/.config/books/config.toml` already exists. Never read `.env` files, key files, or secrets during preflight.
- **Open docs only when a chosen branch needs them.** Do not fetch all 17 guides ahead of time.
- **Protect any existing setup first.** If `books` is already installed and `books auth status --json` shows an existing profile or ledger, do **not** run `books setup` or `books init` against it, and never overwrite an existing `books.db` or `BOOKS_MASTER_KEY`. See [If OpenBooks is already set up](#if-openbooks-is-already-set-up).
- **Know where you run:**
  - **Coding agent with a terminal** (Claude Code, Codex, Cursor, Windsurf, Gemini CLI): run every non-secret step end-to-end and verify with live command output.
  - **Chat app without a terminal** (Claude.ai, ChatGPT): skip local probes, run the interview, and provide exact copy-pasteable commands, config files, and verification checks.

## 1. Interview the user

Ask these in **one concise numbered message**. Pre-fill your recommended default for each item based on what you detected locally (for example, Homebrew + local SQLite on a macOS laptop, or QuickBooks import noted if `qbo` CLI is installed) so the user can reply "ok" or override specific items by number. Skip any question the user already answered.

1. **Where it runs:**
   - **Local SQLite folder** (default for single-machine books — zero daemon, local `books.db` + `blobs/`)
   - **Docker Compose** (self-hosted PostgreSQL 16 + RustFS S3 blob storage)
   - **Kubernetes Helm** (`oci://ghcr.io/voska/charts/openbooks`)
   - **Existing remote server** (connect this CLI with `books login`)
2. **Companies (entities):** legal name, short slug (e.g. `northwind`), legal type (`smllc`, `ccorp`, `scorp`, `partnership`, `nonprofit`, `individual`), tax form (`schedule_c`, `1120`, `1120s`, `1065`, `disregarded_sub`, `none`), default reporting basis (`cash` or `accrual`), functional currency (default `USD`), and whether there is a parent/subsidiary group for consolidation.
3. **Starting point:**
   - **Fresh starter Chart of Accounts** (default — 38 IRS-mapped accounts)
   - **Migrate from QuickBooks Online** (live via `qbo` CLI or offline JSON export folder)
4. **Bank, card & payroll feeds:** skip for now (default), or name which feeds to set up (Mercury, Stripe, Plaid, SimpleFIN, Brex, Airwallex, Gusto/Rippling payroll, or OFX/CSV statements).
5. **People & AI agents:**
   - **Just me locally** (default)
   - **Team / CPA accounts** (one-time invite links, OIDC SSO, SCIM 2.0, or trusted reverse-proxy headers)
   - **Connect an AI agent over MCP** (Streamable HTTP `/mcp` with a scoped `agent_proposer` token — ask which client: Claude Code, Codex, Cursor, or JSON config)
6. **Interface:** built-in embedded web UI as-is (default), custom brand CSS (`--ui-css`), custom static frontend (`--ui-dir`), or headless API/MCP only (`--no-ui`).

Ask brief branching follow-ups **only** for non-default choices (for example: QBO export directory or realm ID; public HTTPS URL for hosted Docker/Helm + OIDC/SCIM; target brand accent color for `--ui-css`). Do not ask hosted-server questions to a local SQLite user.

## 2. Confirm the plan

Before installing packages, creating directories, or modifying config, show a short numbered checklist summarizing:
- Install method and target directory or server URL
- Companies (slug, type, tax form, basis, currency, `--seed-chart` vs `--no-seed-chart`)
- Optional feeds, people/SSO/MCP setup, and agent skill installation
- Exact verification checks you will run at the end

Wait for explicit user approval before executing.

## 3. Execute what they chose

Open only the `.md` guides matching the approved plan. Verify live flags with `books schema <command> --json` before running unfamiliar commands.

### A. Install `books` or deploy the server

- **Local binary** — read [install.md](https://books.cash/docs/install.md):
  - macOS / Linux with Homebrew: `brew install voska/tap/books`
  - Windows with Scoop: `scoop bucket add voska https://github.com/voska/scoop-bucket && scoop install books`
  - Linux packages / prebuilt tarballs: download the latest release from GitHub Releases and verify `checksums.txt` with `shasum -a 256 --check --ignore-missing checksums.txt` before installing.
  - From source (Go 1.24+ and Node 22+ with `pnpm`): `make build-web build` (note: `make build` alone omits the embedded web UI).
  - Confirm `books version`.
- **Docker Compose (PostgreSQL 16 + RustFS)** — read [self-hosting.md](https://books.cash/docs/self-hosting.md):
  - Copy `.env.example` to `.env` with `chmod 600 .env`.
  - Generate real random secrets directly into `.env` (`POSTGRES_PASSWORD`, `RUSTFS_ACCESS_KEY`, `RUSTFS_SECRET_KEY`, and a 32-byte base64 `BOOKS_MASTER_KEY` via `openssl rand -base64 32`) without echoing their values to stdout. Never keep the all-zero placeholder `BOOKS_MASTER_KEY` from `.env.example`.
  - Set `BOOKS_PUBLIC_URL` to the external HTTPS origin behind Caddy/nginx/Traefik/Envoy.
  - Start with `docker compose up -d`. Remind the user to create the `openbooks-blobs` bucket in the RustFS console (`http://127.0.0.1:9001`) for receipt and statement uploads.
- **Kubernetes (Helm)** — read [self-hosting.md](https://books.cash/docs/self-hosting.md):
  - Supply `BOOKS_MASTER_KEY`, `BOOKS_DB`, and any OIDC/SCIM/S3 credentials via a Kubernetes Secret (`secrets.existingSecret`), never plaintext in `values.yaml`.
  - Deploy `oci://ghcr.io/voska/charts/openbooks`.
- **Connect to an existing remote server** — read [configuration.md](https://books.cash/docs/configuration.md):
  - Have the user run `books login https://books.yourdomain.com` in their own terminal (browser device flow) so no bearer token enters chat.

### B. Initialize storage and create companies

Read [companies.md](https://books.cash/docs/companies.md) and [configuration.md](https://books.cash/docs/configuration.md).

- **Local SQLite, fresh Chart of Accounts (single company):**
  ```bash
  books setup --no-input \
    --name "Example Studio, LLC" \
    --slug example \
    --type smllc \
    --basis cash \
    --currency USD \
    --dir ~/Books/example
  ```
  `books setup` creates `books.db` and `blobs/`, generates an AES-256-GCM encryption key in the OS keychain, seeds the starter chart, and activates the profile in `~/.config/books/config.toml`.
- **Local SQLite, migrating from QuickBooks Online:**
  Use `books init` + `books entity create --no-seed-chart` so QuickBooks account codes import verbatim without starter-chart collisions:
  ```bash
  books init ~/Books/example --profile-name example
  books entity create example \
    --name "Example Studio, LLC" \
    --type smllc \
    --tax-form schedule_c \
    --basis cash \
    --no-seed-chart
  ```
- **Multi-entity parent / subsidiary consolidation:**
  Create the parent entity, link subsidiaries with `--parent <parent> --ownership-bps 10000 --consolidation full`, and create an elimination book with `--kind elimination --parent <parent>`.
- **Hosted server bootstrap:**
  When a fresh hosted server boots with zero users, it prints a one-time setup code (`OBK-SETUP-...`) to its logs. Direct the user to open `https://<host>/setup` in their browser to create the owner account and first company, or guide them to run `books user create` in their own terminal so no password enters chat.

### C. QuickBooks Online migration (if chosen)

Read [quickbooks.md](https://books.cash/docs/quickbooks.md).

- `books import qbo` requires direct database access (`--db` or an active local profile); it does not run over `--server`.
- Run `books --entity <slug> import qbo --from-cli` (with optional `--realm`, `--start-date`, `--end-date`) or `books --entity <slug> import qbo --dir <path>` (ensure `trial_balance.json` is in `<path>`).
- **Never pass `--skip-tie-out` to silence a variance.** Require exit `0` and `tie_out_matched: true`. On exit `9` (`qbo_tieout_mismatch`), re-run with `--json`, inspect `tie_out_diffs`, and help fix missing export files or cutoff dates. Re-runs are idempotent.

### D. Bank, card & payroll feeds (if chosen)

Read [banking.md](https://books.cash/docs/banking.md).

- **Plaid / SimpleFIN:** have the user run `books source connect plaid ...` or `books source connect simple-fin ...` in their own terminal.
- **API-token adapters** (`mercury`, `stripe`, `brex`, `airwallex`, `rippling`): give the exact `books source add` command referencing a shell env var (for example `--credentials-json "{\"token\":\"$MERCURY_TOKEN\"}"`) for the user to execute in their own terminal — never collect tokens in chat.
- **Offline statements / payroll:** use `books import statement <file.ofx|csv> --source <name>` or `books import payroll --from-gusto-cli`.

### E. People, SSO/SCIM & AI agents (if chosen)

Read [access.md](https://books.cash/docs/access.md) and [agents.md](https://books.cash/docs/agents.md).

- **Human accounts:** invite teammates or a CPA from the web UI (**Settings -> People & access**) or with `books user invite` (one-time invite links). Configure OIDC SSO (`BOOKS_OIDC_*`), SCIM 2.0 (`BOOKS_SCIM_TOKEN`), or trusted reverse-proxy headers (`BOOKS_TRUSTED_PROXY_CIDRS`) via server environment variables.
- **AI agents over MCP:**
  - Mint a dedicated scoped token with `--role agent_proposer` (plus `--entities <slug>` and an appropriate `--pack` such as `bank-sync`, `receipt-intake`, or `reporting-only`). Never give an agent an `owner` token.
  - Have the user run `books token create` in their own terminal (or write the token straight into the client config without printing it to chat), then connect Streamable HTTP `/mcp`:
    - Claude Code: `claude mcp add --transport http openbooks http://127.0.0.1:8080/mcp --header "Authorization: Bearer $BOOKS_AGENT_TOKEN"`
    - Codex / Cursor / JSON clients: configure `"type": "http"` pointing to `/mcp` with the `Authorization: Bearer ...` header.
  - **Local-owner vs. agent boundary:** `books serve --allow-local-owner` and `books mcp serve --stdio` act as the local `owner`. Never enable `--allow-local-owner` on a network-exposed bind, and always use Streamable HTTP `/mcp` + `agent_proposer` when separation of duties and no-self-approval are required.
- **Canonical bookkeeping skill:** if the user wants ongoing bookkeeping help from coding agents, offer to install `skills/books/` from [github.com/voska/openbooks](https://github.com/voska/openbooks) into their agent's skills directory.

### F. Interface customization (if chosen)

Read [interface.md](https://books.cash/docs/interface.md).

- **Restyle:** create a CSS file overriding `@layer books-base` tokens on both `:root` and `[data-theme='dark']` and start with `books serve --ui-css ./brand.css`.
- **Replace:** `books serve --ui-dir ./dist`.
- **Headless API + MCP only:** `books serve --no-ui` (add `--cors-origin` if an external frontend calls `/v1/*`).

## 4. Non-negotiable safety and accounting rules

1. **Secrets never enter chat or transcripts.** Never ask the user to paste passwords, API tokens, bank credentials, TINs, or `BOOKS_MASTER_KEY`. If the user pastes a secret anyway, do not echo it — tell them to revoke and rotate it immediately.
2. **Never run `books auth backup-key` yourself.** It prints the user's `OBK1-...` recovery code to stdout. Instruct the user to run it in a separate terminal and store the code in their password manager.
3. **Never read or print `.env`, key files, or `books counterparty reveal-tin`.**
4. **Hard refusals are final.** Exit `6` (`forbidden`) and exit `9` (`invariant_violation`) are deliberate policy and accounting boundaries (see [errors.md](https://books.cash/docs/errors.md)). Never attempt to bypass them; stop and report the exact blocker.
5. **No self-approval.** An agent or actor cannot approve its own journal proposal; route pending proposals to a separate human reviewer.
6. **Never invent numbers or flags.** Every figure reported must come from observed command output in this session, and every unfamiliar CLI flag must be verified with `books schema <command> --json`.

## 5. Verify before finishing

Run every applicable check and show the observed output. If any check fails, stop, report the exact exit code and error, and do not claim setup is complete.

1. **Profile & key health:** `books auth status --json`
2. **Ledger integrity:** `books verify --json` — require exit `0` **and** `"healthy": true` (audit hash chain, double-entry balance, intercompany pairs).
3. **Server health (if running `books serve`):** `curl -s http://127.0.0.1:8080/healthz` returns `"status":"ok"`, and confirm `--allow-local-owner` is not used on any non-loopback bind.
4. **QuickBooks tie-out (if migrated):** confirm `tie_out_checked: true` and `tie_out_matched: true`.
5. **MCP scope (if an agent was connected):** confirm the token role is `agent_proposer` (never `owner`) and test one read-only call (such as `list_accounts` or `get_trial_balance`).

## 6. Report

Summarize concisely:
- What you installed and configured (binary version, DB path or server URL, active profile, company slugs, feeds/MCP clients, skills)
- Anything the user must run in their own terminal (such as `books auth backup-key`, bank token commands, creating the `openbooks-blobs` bucket in RustFS, or completing `/setup` in the browser)
- At most two concrete next steps that fit their setup

## If OpenBooks is already set up

Run `books auth status --json` and `books verify --json` (and `curl -s <server>/healthz` if remote, verifying CLI and server versions match). Report current health without modifying existing files or keys, then ask what the user wants to add (a new company, bank feed, QuickBooks import, SSO/invites, or MCP agent) or troubleshoot.

## Reference guides

- [Full docs index (llms.txt)](https://books.cash/llms.txt)
- [Install](https://books.cash/docs/install.md) · [Quickstart](https://books.cash/docs/quickstart.md) · [Configuration](https://books.cash/docs/configuration.md)
- [Companies and accounts](https://books.cash/docs/companies.md) · [Journal entries](https://books.cash/docs/entries.md) · [Move from QuickBooks](https://books.cash/docs/quickbooks.md)
- [Banks and reconciliation](https://books.cash/docs/banking.md) · [Invoices, bills and reimbursements](https://books.cash/docs/invoices-bills.md) · [Reports and close](https://books.cash/docs/close.md)
- [Agents and MCP](https://books.cash/docs/agents.md) · [REST API](https://books.cash/docs/rest.md) · [Interface](https://books.cash/docs/interface.md)
- [Self-hosting](https://books.cash/docs/self-hosting.md) · [Access and keys](https://books.cash/docs/access.md) · [CLI](https://books.cash/docs/cli.md) · [Exit codes and errors](https://books.cash/docs/errors.md)
- [OpenAPI 3.1 schema](https://books.cash/openapi.json)
