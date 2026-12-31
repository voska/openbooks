# OpenBooks (`books`) — Technical Specification & Architecture RFD

**Status:** Draft v1.3 (Spec Complete — Ready for Milestone 0)  
**Date:** December 30, 2026  
**Project / Repo:** `openbooks` · **CLI Binary:** `books`  
**License:** Apache-2.0  
**Encryption:** Pure Go (`CGO_ENABLED=0`) + field-level envelope encryption (AES-256-GCM) for bank tokens, provider credentials, and vendor TINs  
**Target Repository:** `github.com/voska/openbooks`

---

## 1. Context & Diagnosis

### 1.1 The Problem
Small and mid-sized US businesses face a broken choice for accounting software:
1. **Incumbent SaaS (QuickBooks Online, Xero, FreshBooks):** Expensive recurring rent ($35–$235+/mo per company), fragile 1990s data models (silent edits, subledger drift, broken FX, brittle APIs), and hostile to self-hosting or autonomous AI workflows.
2. **Legacy Open Source / Plain-Text (GnuCash, Beancount, hledger, LedgerSMB):** Dated ergonomics, poor multi-currency/AR/AP workflows, brittle bank ingestion, or raw text files unsafe for unattended agent writes.
3. **2026 Emerging Open-Source & Agent-Native Tools (Evaluated Hands-On, Dec 30, 2026):**
   - **[Beankeeper](https://github.com/Govcraft/beankeeper)** (237K LOC Rust, MIT/Apache-2.0): Strong multi-company SQLite invariants, hash-chained audit trail, CLI + MCP — **but zero HTTP REST API** (its Desktop UI is closed/source-available), Plaid-only without a Link host, and heavy feature sprawl (securities trading, UK VAT, Form 8582).
   - **[Slashbooks](https://github.com/giltotherescue/slashbooks)** (73.5K LOC Python, Apache-2.0): Excellent CPA export tie-outs, SQLite append-only triggers, direct Stripe/Mercury connectors — **but zero HTTP REST API, zero MCP**, single-company-per-folder USD cash-first scope, and relies on paid **BankSync** for general bank feeds.
   - **[SlowBooks Pro 2026](https://github.com/VonHoltenCodes/SlowBooks-Pro-2026)** (265K LOC Python, Source-Available 2.0): Impressive SQLite/Postgres view+trigger math (`app/db_triggers.py`), 1,214 REST ops, SimpleFIN/Mercury/Stripe — **but non-OSI license** (cannot host/embed commercially), single-company-per-server (`"This server serves one company"`), no CLI/MCP, and extreme vertical bloat (union construction payroll, 3,016-line PA local tax register, brokerage, HIPAA).
   - **[Dubbl](https://github.com/dubbl-org/dubbl)** (223K LOC TypeScript/Next.js, Apache-2.0): REST + MCP — **but only 397 LOC of tests**, SaaS billing paywalls baked into the self-hosted API (`lib/plans.ts` blocks P&L/BS on free tier), zero live bank feeds, requires Trigger.dev, and stalled Nov 2026.

**The unoccupied canonical slot:** A lean, truly open-source, single-binary headless accounting engine with **one core domain** serving **three equal first-class surfaces** (OpenAPI 3.1 REST API + CLI + MCP), supporting both **single-file local use (SQLite)** and **hosted multi-user server use (PostgreSQL)**, with **pluggable bank-feed adapters** and **CPA-grade US tax exports**.

### 1.2 Example Company Profiles (Fictional)
Three invented companies illustrate the range of requirements. Their names, amounts, counts, and account details are fictional. The company names are reused in the examples, tests, and agent skill:

| Dimension | **Example Studio, LLC** | **Example Holdings, Inc.** | **Example Trading, Inc.** |
|---|---|---|---|
| **Entity / Tax** | Single-Member LLC — Schedule C (Cash basis, §179 fixed assets) | C-Corp — Form 1120 (Accrual), 100% owner of Example Services LLC | C-Corp — Form 1120 (**Accrual + Monthly Rev Rec**) |
| **Volume** | ~300 bank txns/yr + 20 personal reimbursements/yr | ~100 txns/mo + twice-monthly payroll | **100 accounts, 5,000 invoices, 8,000 purchases, 3,000 payments, 1,000 bills, 200 credit memos, 1,500 attachments** |
| **Banks & Rails** | One checking account, one business card, personal-card reimbursements | Checking, card processor (gross/fees), corporate card, payroll provider | Multi-currency accounts, corporate card with sub-accounts, card processor |
| **Currencies** | USD + CAD spot-FX reimbursements | USD + occasional international wires | **Many currencies**, incl. 0-decimal (JPY) and 3-decimal (KWD), with multi-currency AR/AP |
| **Key Workflows** | Mixed-receipt reimbursement splits, 1099 contractors, Schedule C mapping, fixed assets >$2,500 | **Related-party payments to Example Studio ($3,750/mo)**, gross-vs-net processor fees, card detail, payroll tie-out | **50 1099 vendors**, partial payments, credit-memo allocation, custom doc numbering (`INV-<code>-NNNN`), **Classes + Departments** |
| **Not Needed** | Inventory, Estimates, Payroll filing, Sales Tax filing | Inventory, Estimates, Sales Tax filing | Inventory, Payroll filing, Sales Tax filing |

*Assumed:* Requirements outside these profiles (e.g., physical inventory or sales-tax collection) are flagged in §11.

---

## 2. Design Philosophy: QuickBooks Reinvented for 2027

If QuickBooks were designed from scratch today for developers, AI agents, and CPAs, six 1990s mistakes would disappear:

1. **Immutable Append-Only Ledger (Never Silent Edits):** Posted entries cannot be edited or deleted — ever. Corrections are linked reversing + replacement postings with a cryptographic SHA-256 hash-chained audit trail recording *who* (human or scoped agent) made every change.
2. **One Unified Ledger — Subledgers Never Drift:** In QBO, AR/AP aging can disagree with the Balance Sheet, and "Undeposited Funds" turns into a graveyard. In `books`, every posted Invoice, Bill, Credit Note, Payment, and Reimbursement *is* a balanced double-entry journal posting plus explicit **Allocation links**. Aging, Balance Sheet control accounts, and **both Accrual & Cash Basis reports** are computed deterministically from the exact same rows.
3. **Three-Stage Bank Pipeline (Aggregator-Proof):** Remember Teller.io shutting down its API with 7 days' notice (July 2026), and bank feeds that post the same revenue twice. External feeds **never** write directly to the GL:
   `Raw Source Archive (immutable verbatim payloads)` → `Staging / Review Queue (deterministic rules + AI proposals)` → `Posted Ledger (atomic, idempotent, human/policy approved)`.
4. **Native Multi-Currency & Explicit FX From Line 1:** Booking a foreign-currency transaction at rate `1.0` silently distorts the books (e.g., €1,000 at `1.0` instead of `1.10` understates it by $100). Every posting line stores **native currency minor units**, **entity functional currency minor units**, and the **explicit FX rate + date + source**. Settling an open foreign-currency invoice/bill automatically computes and books **Realized FX Gain/Loss**; period-end revaluation books auto-reversing **Unrealized FX Gain/Loss**.
5. **First-Class Reimbursements & Receipts:** QBO has no clean model for owner/employee out-of-pocket expenses (forcing hacks with Vendor Bills or Journal Entries). `books` treats `ExpenseClaim` as a first-class subledger document supporting split receipts (stripping personal items off a mixed card charge), spot-FX conversion on foreign-currency personal card charges (e.g., CAD), receipt PDF attachment, and clean settlement via **Cash Payout** *or* **Owner Contribution (Equity)** for disregarded SMLLCs.
6. **Headless Core, Three Equal Surfaces, Zero UI Lock-In:** One clean service core exposes an OpenAPI 3.1 REST API (so anyone can build React/SwiftUI/TUI skins), a human+agent CLI (`books`), and a scoped MCP server. No SaaS paywalls, no proprietary "Enterprise" forks.

---

## 3. Goals, Feature Boundaries & Explicit Non-Goals

### 3.1 Goals
- **Canonical US SMB Accounting Core:** Full double-entry GL, Chart of Accounts, multi-entity isolation + intercompany linking, dual Cash/Accrual reporting, bank reconciliation, period locks, and immutable audit trail compliant with **IRS IRC §6001 / Rev. Proc. 98-25 / Pub. 583**.
- **Full-Scale Schema, Lean Phased Delivery:** Schema supports multi-currency, AR/AP with partial payments & credit allocations, accrual/deferred-revenue schedules, dimensions (Classes/Departments), reimbursements, and 1099 tracking from day one — while Phase 1 ships fast enough to run smaller companies such as **Example Studio + Example Holdings** immediately.
- **Dual-Mode Single Binary:** Identical binary runs as a **local single-file SQLite app/CLI** (QuickBooks Desktop simplicity in a folder) *or* a **hosted multi-user PostgreSQL API server** (Docker / Docker Compose / Kubernetes) with zero external queues (no Redis, no Trigger.dev).
- **Agent-Native Safety:** Deterministic engine math (LLMs never compute totals or bypass balance checks), scoped RBAC tokens & API packs, idempotency keys, `preview → propose → approve → apply` gates with no-self-approval enforcement, and untrusted-input sanitization.
- **CPA-First Handoff:** Scoped `accountant` role (read-only + tagged Adjusting Journal Entries) and a one-command **CPA Tax-Preparer ZIP** directly importable into UltraTax CS, Lacerte, CCH Axcess, and Drake.

### 3.2 What's In vs. Explicit Non-Goals (QBO Surface Cut Line)

| Capability | Decision | Rationale |
|---|---|---|
| **Double-entry GL, CoA, Journals, Reversals, Period Locks** | **IN (v1)** | Core immutable foundation; DB-enforced balance & immutability. |
| **Multi-Entity, Subsidiaries & Consolidation Eliminations** | **IN (v1)** | Supports independent entities (Example Studio, Example Holdings, Example Trading) AND parent-subsidiary trees (e.g., **Example Services** as a 100%-owned subsidiary of Example Holdings) with intercompany elimination rules on consolidated reports. |
| **Multi-Currency + Explicit FX (Realized + Unrealized)** | **IN (v1 schema, v1.1 reval)** | Required by Example Trading (multi-currency AR/AP) and Example Studio (CAD reimbursements); impossible to retrofit cleanly. |
| **Bank Sync Adapters, Staging Queue, Rules & Statement Reconciliation** | **IN (v1)** | Direct APIs (Mercury, Stripe, Brex, Airwallex) + Plaid + SimpleFIN + OFX/QBO/CSV. |
| **AR & AP Subledgers (Invoices, Bills, Credit Notes, Payments, Partial Allocations, Aging)** | **IN (v1)** | Canonical QBO/Xero surface; unified with GL via allocations. |
| **Expense Claims / Owner & Employee Reimbursements** | **IN (v1)** | First-class workflow for Example Studio personal-card splits, spot FX, and receipt vouchers. |
| **Attachments / Content-Addressed Evidence Vault** | **IN (v1)** | IRS audit substantiation (receipts, W-9s, bank statement PDFs); local FS or S3/R2. |
| **Dimensions (Classes, Departments, Projects, Tags)** | **IN (v1)** | Generalized key-value/typed `dimensions` table replaces QBO's rigid Class/Location/Project sprawl cleanly. |
| **Accrual, Prepaid, Deferred Revenue & Fixed Asset Depreciation Schedules** | **IN (v1.1)** | Needed for Example Trading monthly rev-rec and Example Studio hardware (§179 / straight-line depreciation schedules). |
| **Estimates / Quotes (Non-Posting → Convert to Invoice)** | **IN (v1.1)** | Tiny non-posting document table; zero GL risk; expected in QBO/Xero surface for agencies/consultancies. |
| **Sales Tax / VAT *Tracking* on Invoice/Bill Lines** | **IN (v1.1)** | Simple tax-rate line posting to `Sales Tax Payable` liability account. **Calculation of 13,000 US nexus rates & state e-filing is OUT** (integrate Stripe Tax / Avalara). |
| **Payroll *Journal Import & Automatic Sync*** (Rippling API, Gusto CLI/MCP, CSV) | **IN (v1)** | Zero-friction sync of finalized pay runs (gross wages, employer taxes, withholdings, net cash tie-out) via Rippling native API or official Gusto CLI/MCP — matching QBO's low friction without payroll-compliance liability. |
| **Payroll *Execution & Tax Compliance*** (ACH direct deposit, 50-state W-4/withholding tables, W-2/941/SUTA filing) | **EXPLICIT NON-GOAL** | Heavily regulated money-transmission + 50-state tax-table domain; use Gusto/Rippling and import journals. |
| **1099-NEC / 1099-MISC Preparation & CPA Worksheet** (versioned by tax year: 2025 `$600`, 2026 `$2,000` OBBBA) | **IN (v1)** | Tracks vendor W-9/TIN (encrypted/protected), excludes card/Stripe/1099-K settlements, outputs CPA & e-file CSVs. **Direct IRS FIRE/IRIS e-filing is OUT.** |
| **Physical Perpetual Inventory (FIFO/LIFO/Avg Cost Lot Valuation, Warehouses, BOM)** | **EXPLICIT NON-GOAL (v1)** *(Optional Phase 3 module)* | Not needed by any of the example companies; FIFO backdating/cost-layer recalculation is a notorious complexity sink. v1 ships `items` (`service`, `non_inventory`) only. |
| **Built-in Web UI** | **IN (v1.1 — Embedded SPA)** | Single-binary embedded React SPA (`internal/webui`, `//go:embed`) served at `/` directly over `/v1/*` with `--ui-dir`, `--ui-css`, `--no-ui`, and `--cors-origin` overrides. Includes Home (Cash, AR/AP, monthly Profit chart, and Needs you queue), Inbox (Bank review & Agent proposals), Transactions (All activity, Journal entries, Reimbursements, Receipts), Invoices & Bills, Contacts, Reports, Accounting (Chart of Accounts, Schedules, Close & Audit), and Settings. |
| **IRS Tax Return Preparation / E-Filing (1040, 1120, 1120-S, 1065)** | **EXPLICIT NON-GOAL** | `books` produces tax-line-mapped Trial Balances & audit packets; CPAs and tax software file returns. |

### 3.3 Why Payroll Execution Is Out — and How Payroll Accounting Works In
"Payroll" is actually two completely separate jobs:
1. **Running Payroll (Execution & Compliance — Out of Scope):** Computing federal + 50-state + ~7,000 local/municipal tax withholdings, FICA/FUTA/SUTA wage-base caps, pre-tax 401(k)/HSA/health deductions, garnishments, originating NACHA ACH paychecks & EFTPS tax debits, filing quarterly Form 941/940/SUTA returns, and filing annual W-2s with the SSA. Even Intuit sells QBO Payroll as a separate engine, and many small businesses use Gusto or Rippling instead.
2. **Recording Payroll in the Books (Payroll Accounting — In Scope, v1, Low-Friction Sync):** When Gusto or Rippling runs a pay period, 3–4 separate debits hit your bank (net employee ACH, tax agency debit, benefits, provider fee). Categorizing those raw debits straight to "Payroll Expense" corrupts the books by blurring gross wages, employee withholdings, and employer FICA. Instead, OpenBooks pulls each finalized pay run as **one balanced payroll journal entry**:
   - `DR Gross Wages` + `DR Employer Payroll Taxes` + `DR Employer Benefits`
   - `CR Net Pay Clearing` + `CR Payroll Taxes Payable` + `CR Benefits Payable`
   - Then bank feed lines clear those liability accounts down to `$0.00`, giving your CPA an exact **Form 941 / W-3 tie-out** with zero payroll-compliance liability.
   - **Avoiding Manual CSV Friction (Matching QBO UX):**
     - **Rippling:** Company admins create API tokens directly inside Rippling's Developer app (zero partner gate) — OpenBooks pulls finalized pay runs automatically on schedule.
     - **Gusto:** Gusto's partner REST API is gated, *but* Gusto shipped an official open-source customer **`gusto` CLI** (`Gusto/gusto-cli`, `gusto auth login` + `gusto payroll`) and official **Gusto MCP server** in 2026. OpenBooks ships a native `gusto-cli` adapter (zero manual CSV downloads, zero paid middleware!) and can additionally apply for Gusto's official App Integration Directory after public launch for 1-click OAuth.
     - **Other providers (ADP, Paychex, Zenefits/TriNet, Justworks):** Standardized payroll summary CSV/JSON importer + optional BYOK aggregator adapter later.

### 3.4 Anti-Service-Sprawl Principle (Zero Required Signups)
Self-hosted accounting must not force users to sign up for 8 third-party SaaS tools just to keep books:
- **Core engine:** **0 external services required** (no Redis, no Trigger.dev, no Supabase, no Auth0, no Resend, no hosted MinIO). One binary + one local folder (or Postgres + optional RustFS in hosted mode).
- **Bank connectivity:** Minimum possible signups — **0 new accounts** if you only use modern API-native fintechs you already own (**Mercury, Stripe, Brex, Airwallex, Rippling, Gusto CLI**), or **1 single signup total** to cover all traditional US banks/cards (**Plaid Trial** = $0 up to 10 bank logins with major US banks over OAuth, OR **SimpleFIN Bridge** = $1.50/mo for up to 25 banks). Never require paid wrapper middlemen like BankSync or Quiltt.
- **Optional Hosted OpenBooks Cloud Compatibility:** Because the exact same Apache-2.0 `books serve` binary supports multi-tenant Postgres + RustFS + pluggable operator-owned Plaid Production credentials (with zero artificial OSS paywalls), you can optionally run a low-cost managed OpenBooks Cloud where users click "Connect Bank" via your pre-approved Plaid Production app without signing up for *anything*. Self-hosters keep 100% of features free forever using BYOK Plaid Trial, SimpleFIN, or direct APIs.

---

## 4. Architecture & Rejected Alternatives (Trade-Offs)

### 4.1 Language & Runtime: Go (Selected) vs. Rust vs. TypeScript

| Axis | **Go (Selected)** | Rust | TypeScript / Bun |
|---|---|---|---|
| **Single binary, zero-CGO distribution** | **Best:** `CGO_ENABLED=0` static binary (~20MB) via `modernc.org/sqlite` + `pgx/v5`. Trivial Homebrew + Docker `FROM scratch`/distroless. | Strong static binary, but SQLite/SQLCipher links C libs (`libsqlite3`/OpenSSL) complicating cross-compiles. | Weak single-binary story; requires Node/Bun runtime or heavy bundled executable. |
| **OpenAPI 3.1 + REST ergonomics** | **Best:** `Huma v2` generates strict OpenAPI 3.1 + JSON Schema directly from Go handler structs (zero drift). | `Axum` + `utoipa` works well, noticeably more macro/trait boilerplate. | `Hono` + Zod OpenAPI is fast, but weaker typing/perf for heavy ledger queries. |
| **MCP SDK maturity (Dec 2026)** | **Tier-1 official** `github.com/modelcontextprotocol/go-sdk/mcp` (`v1.9.1`, Dec 2026, Apache-2.0/MIT) — implements latest **MCP `2026-07-28`** (colloquially "MCP 2.0", stateless Streamable HTTP + elicitation). | `rmcp` works (used by Beankeeper), smaller ecosystem. | Official SDK is mature. |
| **CLI conventions & repo fit** | **Exact match** with the existing `qbo-cli` (`Kong`, fixed exit codes `0..10`, keychain, `make ci`, `go test -race`). | `clap` is great; different toolchain than `qbo-cli`. | Slow CLI cold-start vs. compiled Go. |
| **Iteration velocity & contributor bar** | **High** — boring, readable code; easy for humans & coding agents to maintain. | Slower compile cycles (Beankeeper took 1m38s for one debug build on Apple Silicon); higher contributor bar. | Rejected by user preference. |

**Decision:** **Go 1.27.5+** (`CGO_ENABLED=0`), `Kong` CLI, `Huma v2` + `net/http` (OpenAPI 3.1), official `modelcontextprotocol/go-sdk`, `modernc.org/sqlite` + `jackc/pgx/v5`.

### 4.2 Deployment Topology: Dual-Mode Single Binary (Selected)

OpenBooks serves two distinct user modes: (1) quick local single-file folder ("QuickBooks Desktop / SQLite") and (2) hosted multi-user server ("Docker / Compose / Kubernetes + PostgreSQL").

**How one binary serves both cleanly:**

```mermaid
flowchart TB
    subgraph LocalMode["Mode 1: Local Folder / Single-User (Zero Daemon Required)"]
        LCLI["books CLI (in-process)"] --> CoreL["Core Service Layer"]
        LSrv["books serve --db ./books.db\n(optional localhost REST + MCP\nfor local UI skins & agents)"] --> CoreL
        CoreL --> SQLite[("SQLite (WAL mode)\n./example-studio/books.db")]
        CoreL --> LocalBlobs["Local Blobs\n./example-studio/blobs/"]
    end

    subgraph HostedMode["Mode 2: Hosted Server (Docker / Compose / K8s)"]
        RCLI["books CLI (--server https://...)"] -->|HTTPS + Bearer Token| API["books serve\nHTTP REST (OpenAPI 3.1)\n+ Streamable HTTP MCP (/mcp)\n+ Built-in Background Sync Loop"]
        UISkin["Web / Mobile UI Skins"] -->|HTTPS| API
        Agent["Remote AI Agents"] -->|MCP / REST| API
        API --> CoreH["Same Core Service Layer"]
        CoreH --> PG[("PostgreSQL 16+")]
        CoreH --> S3["S3 / R2 / Local Blobs"]
    end
```

- **Local Folder Mode:**
  ```bash
  books init ./mybooks                      # creates ./mybooks/{books.db, blobs/, books.toml}
  books --db ./mybooks/books.db entity create example-studio --name "Example Studio, LLC" --currency USD --tax-form schedule_c
  books --db ./mybooks/books.db report pnl --entity example-studio --from 2026-01-01 --to 2026-12-31
  books serve --db ./mybooks/books.db       # exposes localhost:8080 REST + /mcp for any local UI skin
  ```
- **Hosted Server Mode (Docker / K8s):**
  ```bash
  books serve \
    --db "postgres://books:...@db:5432/books" \
    --blobs "s3://example-books-blobs" \
    --bind "0.0.0.0:8080"
  # Remote CLI client points at server seamlessly:
  books login https://books.example.com
  books report pnl --entity example-studio --from 2026-01-01 --to 2026-12-31 --json
  ```
- **No external job queue:** Background tasks (scheduled bank sync, recurring journals, rev-rec schedule posting, daily FX rate fetch) run inside `books serve` via a DB-backed advisory lease table (`scheduled_jobs` + `job_leases` — works identically in SQLite and Postgres, horizontal-safe across K8s replicas via `SELECT ... FOR UPDATE SKIP LOCKED` on Postgres).
- **Rejected alternative:** Building two separate programs (local CLI vs. server) causes business-logic divergence. Keeping **one Go `internal/ledger` service package** behind both direct CLI execution (SQLite) and HTTP handlers (SQLite or Postgres) guarantees identical behavior everywhere.

### 4.3 Multi-Entity, Wholly-Owned Subsidiaries & ASC 810 Consolidations (Selected)
- **Selected:** Every table includes `entity_id` (foreign key to `entities.id`), enforced in every repository query, index, and DB trigger. `entities` additionally carries `entity_kind` (`'operating' | 'elimination'`), `parent_entity_id`, `ownership_bps` (0–10000), and `consolidation_method` (`'full' | 'equity' | 'none'`).
- **How Wholly-Owned Subsidiaries Work (US GAAP ASC 810 — e.g., Example Services under Example Holdings):**
  1. **Standalone Books Always Stay Clean:** Both Parent (`Example Holdings`) and Subsidiary (`Example Services`) keep their own complete, balanced books (`entity_id`, CoA, bank accounts, standalone P&L & BS) for legal, state, and tax compliance.
  2. **Atomic Intercompany Postings:** `books entry intercompany` posts balanced entries in both entities linked by one `intercompany_pair_id` (`Due from Example Services` ↔ `Due to Example Holdings`, or internal management fees) so intercompany accounts never drift out of balance.
  3. **Dedicated Elimination Book (Never Mutates Standalone Books):** A `consolidation_group` links Parent + Subsidiaries + one dedicated `'elimination'` book that holds *only* consolidating elimination entries:
     - **Investment vs. Equity Elimination:** Offsets Parent's `Investment in Subsidiary` against Subsidiary's pre-acquisition Equity.
     - **Intercompany Balance Elimination:** Zeroes paired `Due To` / `Due From` balances (and alerts on any out-of-balance in-transit delta!).
     - **Intercompany Revenue/Expense Elimination:** Zeroes internal management fees/charges so consolidated revenue isn't double-counted.
     - **FX Translation (CTA) & Minority Interest (NCI):** If a subsidiary uses another functional currency (e.g., EUR), translates P&L at average rate / BS at closing rate with difference to `Equity: CTA`; if `ownership_bps < 10000`, splits NCI (for 100%-owned subsidiaries like Example Services, NCI = `$0.00`).
  4. **4-Column CPA Consolidating Workpaper (`books group trial-balance --parent example-holdings --eliminate`):** Outputs `Parent | Subsidiary | Eliminations | Consolidated` — the exact format US CPAs need for Consolidated Form 1120 (Form 851) or disregarded-SMLLC rollups.
- **Rejected alternative:** One SQLite file per company breaks cleanly on Postgres, prevents atomic intercompany transactions & eliminations, and recreates SlowBooks' `"This server serves one company"` API limitation.

### 4.4 Single-Source-of-Truth Type Safety (DRY / KISS)
Types, enums, money invariants, and validation rules are defined **once** and enforced across every boundary — never hand-redeclared in 50 places:
1. **Domain & API Types (One Source of Truth):** Canonical Go types (`Money`, `Currency`, `Date`, `AccountType`, `EntryKind`, request/response structs with validation tags) live in `internal/domain` and `internal/api/types`.
2. **Database Layer (`sqlc`):** All queries are typed SQL checked at compile time via `sqlc` against the canonical schema — zero reflection ORM bugs, zero stringly-typed column mismatches.
3. **OpenAPI 3.1 + External SDKs (Generated, Never Hand-Written):** **Huma v2** reflects the exact Go handler structs into `/v1/openapi.json` (OpenAPI 3.1 + JSON Schema). Any TypeScript/Swift/Python UI skin generates typed clients directly from `/v1/openapi.json`, and CI checks for schema drift.
4. **CLI & MCP Parity:** CLI flags/outputs and official Go MCP tool schemas bind directly to the same Go request/response structs passing through the single `internal/ledger` service layer ("one door").

### 4.5 Money & FX Representation: Integer Minor Units + Fixed-Scale FX (Selected)
- **NEVER use IEEE-754 `float64` / SQL `REAL` anywhere in storage, domain logic, or JSON numeric fields.**
- Store all monetary amounts as **exact 64-bit signed integers in currency minor units** (`int64` / SQL `BIGINT` — e.g., `$123.45` USD = `12345`, `¥1,000` JPY = `1000` using ISO-4217 exponent table). `int64` handles up to ±$92 quadrillion in cents with zero overflow risk and exact equality across SQLite and PostgreSQL.
- Store exchange rates as **fixed-scale 64-bit integers (`fx_rate_micros` / 10^9 nano-scale `BIGINT`, e.g., `1.000000000` = `1_000_000_000`)** alongside `fx_rate_date` and `fx_rate_source` (`manual | ecb | openexchangerates | airwallex | mercury | bank_settlement`).
- Every JSON monetary response includes both the integer minor unit AND a formatted decimal string (`"amount_minor": 12345, "amount": "123.45", "currency": "USD"`) so agents and UIs never mis-scale JPY vs. USD.

---

## 5. Reversibility Matrix (One-Way vs. Two-Way Doors)

| Decision | Type | Locked In Spec? | How Reversibility Is Preserved / Why Locked |
|---|---|---|---|
| **Immutable append-only GL + dual-amount multi-currency lines** | **One-Way Door** | **YES (§6)** | Retrofitting immutability or multi-currency onto a mutable single-currency ledger requires rewriting every query & historical migration. |
| **Unified ledger + settlement allocations (deriving Cash & Accrual from one store)** | **One-Way Door** | **YES (§6)** | Eliminates AR/AP drift forever; changing subledger linkage later breaks historical cash-basis reports. |
| **Integer minor-unit money & fixed-scale FX storage** | **One-Way Door** | **YES (§4.4)** | Changing column types and rounding conventions mid-flight breaks audit hashes. |
| **Dual SQLite + PostgreSQL schema subset (common SQL + tiny dialect migrations)** | **One-Way Door** | **YES (§6.1)** | Keeping SQL portable (no Postgres-only JSONB operators in core queries; clean dialect-specific trigger files) preserves both hosting modes. |
| **Append-only raw source archive (`raw_events`) decoupled from adapters** | **One-Way Door** | **YES (§8)** | Turns bank aggregators (Plaid, SimpleFIN, Mercury, Airwallex) into **two-way doors** — any provider can die overnight without touching the ledger. |
| **REST/OpenAPI URL namespace (`/v1/entities/{entity}/...`) & CLI noun-verb grammar** | **One-Way Door** | **YES (§7)** | External UI skins and agent prompts depend on stable contracts. |
| **Specific bank/card connectors (Pluggy, Ramp, Brex, Wise)** | Two-Way Door | Thin interface | Isolated behind `SourceAdapter`; add/swap anytime. |
| **UI skins, PDF themes, additional tax form templates** | Two-Way Door | Deferred | Consumes public OpenAPI + export data; zero core coupling. |
| **Optional Perpetual Inventory module** | Two-Way Door | Deferred | Posts standard balanced journal entries through the same posting API later. |

---

## 6. Canonical Domain Model & Dual-DB SQL Schema

### 6.1 Portability Discipline (SQLite + PostgreSQL)
- **IDs:** ULID strings (`TEXT` / `VARCHAR(26)`) — lexicographically time-sortable, globally unique, identical across SQLite and Postgres without `SERIAL`/`UUID` drift.
- **Timestamps:** RFC 3339 UTC strings (`TEXT`, e.g., `2026-12-30T11:55:00Z`) in SQLite, `TIMESTAMPTZ` in Postgres (normalized to UTC RFC 3339 in Go).
- **Dates:** ISO-8601 `YYYY-MM-DD` (`TEXT` / `DATE`) — accounting dates are calendar dates in the entity's local timezone, NEVER UTC timestamps (prevents midnight timezone-shift bugs on Dec 31 / Jan 1!).
- **Dialect-specific migrations:** Core table DDL lives in shared migrations; DB triggers (`protect_posted_entries`, `audit_hash_chain`, `period_lock_guard`) live in tiny paired `migrations/sqlite/` and `migrations/postgres/` files tested by the exact same Go conformance test suite against **both** engines on every `make ci` run.

### 6.2 Core Tables & Accounting Invariants

```text
entities
  id (ULID PK), slug (UNIQUE), legal_name, country ('US'),
  entity_kind ('operating'|'elimination' DEFAULT 'operating'),
  entity_type ('smllc'|'partnership'|'scorp'|'ccorp'|'nonprofit'|'individual'),
  tax_form ('schedule_c'|'1065'|'1120s'|'1120'|'disregarded_sub'|'none'),
  parent_entity_id (FK entities.id nullable), -- e.g. Example Services -> Example Holdings
  ownership_bps (INT DEFAULT 10000),          -- 10000 = 100% wholly owned
  consolidation_method ('full'|'equity'|'none' DEFAULT 'none'),
  functional_currency ('USD'), fiscal_year_start_month (1..12),
  default_basis ('cash'|'accrual'), timezone, created_at

accounts (Chart of Accounts)
  id (ULID PK), entity_id (FK), code (UNIQUE per entity), name,
  account_type ('asset'|'liability'|'equity'|'revenue'|'expense'),
  sub_type ('bank'|'credit_card'|'accounts_receivable'|'accounts_payable'|
            'undeposited_funds'|'fixed_asset'|'accumulated_depreciation'|
            'deferred_revenue'|'prepaid_expense'|'sales_tax_payable'|
            'reimbursements_payable'|'owner_equity'|'retained_earnings'|
            'cogs'|'operating_expense'|'fx_gain_loss'|'other'),
  parent_id (FK nullable), currency ('USD'),
  is_control_account (BOOL), is_system (BOOL), is_active (BOOL),
  tax_line_code (TEXT nullable, e.g. 'sched_c:18', '1120:19'),
  de_minimis_flag (BOOL)

dimensions & dimension_values (Replaces rigid QBO Classes, Departments, Projects)
  dimensions: id, entity_id, slug ('class'|'department'|'project'), name
  dimension_values: id, entity_id, dimension_id, code, name, is_active

journal_entries (IMMUTABLE once status='posted')
  id (ULID PK), entity_id (FK), entry_number (monotonic per entity),
  entry_date (YYYY-MM-DD), status ('draft'|'proposed'|'posted'),
  entry_kind ('standard'|'invoice'|'bill'|'payment'|'credit_note'|
              'reimbursement'|'payroll'|'fx_revaluation'|'depreciation'|
              'rev_rec'|'closing'|'adjusting'|'reversal'),
  is_adjusting (BOOL DEFAULT false),       -- CPA year-end AJE flag
  description, reference, memo,
  source_document_type (nullable), source_document_id (nullable),
  reverses_entry_id (FK nullable),         -- explicit reversal linkage
  intercompany_pair_id (ULID nullable),    -- links Example Holdings <-> Example Studio entries
  idempotency_key (UNIQUE per entity, nullable),
  posted_by (actor ID), approved_by (actor ID nullable),
  posted_at (nullable), created_at

journal_lines (IMMUTABLE once parent entry is 'posted')
  id (ULID PK), entity_id (FK), journal_entry_id (FK), line_no (INT),
  account_id (FK), counterparty_id (FK nullable),
  direction ('debit'|'credit'),
  currency (ISO-4217),
  amount_minor (BIGINT > 0),               -- exact native currency minor units
  fx_rate_nanos (BIGINT > 0),              -- 1_000_000_000 when currency == functional
  fx_rate_date (YYYY-MM-DD), fx_rate_source,
  functional_amount_minor (BIGINT > 0),    -- exact entity home-currency minor units
  memo,
  reconciliation_id (FK nullable),         -- set only via audited reconciliation
  cleared_at (nullable)

journal_line_dimensions (Many-to-many dimension tags per line)
  journal_line_id (FK), dimension_value_id (FK), PRIMARY KEY (journal_line_id, dimension_value_id)
```

**Defense-in-Depth Accounting Safety (Enforced at Every Layer — "One Door"):**
QuickBooks offers basic Closing Dates ("lock books prior to date"), but allows silent edits and bypasses. OpenBooks enforces accounting safety at **three stacked layers** so neither a bug, a bad UI, nor a hallucinating agent can corrupt the books:
1. **Layer 1 — Database Triggers (Even raw SQL cannot violate):**
   - **Balanced Double Entry:** Before posting (`status = 'posted'`), ≥ 2 lines, `SUM(functional_amount_minor WHERE debit) == SUM(functional_amount_minor WHERE credit)`, and native-currency balance when single-currency.
   - **Post-Immutability:** `BEFORE UPDATE` / `BEFORE DELETE` triggers reject deleting or mutating financial columns on posted `journal_entries` and `journal_lines` (only audited `reconciliation_id`/`cleared_at` may transition).
   - **Period Locks (`soft_close` & `hard_close`):** `period_locks(entity_id, lock_through_date, mode, locked_by, locked_at, reason)`. DB trigger rejects any posting dated `<= lock_through_date` (on `soft_close`, only `accountant`/`owner` tagged `is_adjusting = true` entries may pass; on `hard_close`, zero writes pass until explicitly reopened by an `owner` with a logged audit reason).
   - **Reconciliation Lock:** Cleared lines belonging to a `finalized` bank reconciliation cannot be uncleared or mutated without an explicit audited reopen.
   - **Tamper-Evident Audit Hash Chain:** `audit_events` carries `BEFORE UPDATE`/`BEFORE DELETE` immutability triggers and `BEFORE INSERT` SHA-256 head-hash chaining (`books verify` checks every row + autoincrement tail against truncation):
     `row_hash = SHA-256(prev_hash || canonical_json(["books.audit.v1", seq, created_at, actor_id, entity_id, action, resource_type, resource_id, before_json, after_json]))`.
2. **Layer 2 — Single Core Service ("One Door" for CLI, REST, and MCP):**
   - RBAC + Scoped API Packs + Entity Allowlists checked uniformly before every operation.
   - `Idempotency-Key` enforcement (retries replay; mismatched payloads return `409`).
   - **Proposal & No-Self-Approval Gate:** Agents with `agent_proposer` (or postings exceeding configurable `max_auto_post_minor` policy threshold) create `status = 'proposed'` entries; the service rejects any approval where `approver_id == proposer_id`.
   - Duplicate-import and cross-card double-counting checks before posting staged bank lines.
3. **Layer 3 — CLI & MCP Guardrails:**
   - `--dry-run` / `POST .../preview` computes exact journal impact before committing.
   - `--confirm` / `--force` required for destructive/irreversible actions (`period lock`, `period reopen`, `entry reverse`, `document void`), with `--no-input` auto-enabled when stdin is not a TTY.
   - Untrusted external text (bank memos, email text, OCR receipts) sanitized and framed in tool outputs.

### 6.3 Subledger Tables (All Post Through `journal_entries` + `allocations`)

- **`counterparties`:** Unified Customers + Vendors + Employees/Owners (`is_customer`, `is_vendor`, `is_owner`, `is_employee`, `default_currency`, `payment_terms_days`, `is_1099_eligible`, `tax_classification`, `w9_status`, `encrypted_tin_blob` — TIN encrypted at rest and *never* exposed to standard agent tokens).
- **`documents` & `document_lines`:** Unified typed commercial documents:
  - `doc_type`: `'estimate' | 'invoice' | 'credit_note' | 'bill' | 'vendor_credit'`
  - `status`: `'draft' | 'issued' | 'partial' | 'paid' | 'void'`
  - Custom numbering sequences per entity/customer (`INV-0001` or `INV-<customer>-NNNN` for Example Trading).
  - Issuing an Invoice posts `DR Accounts Receivable / CR Revenue (+ CR Sales Tax Payable)`. Issuing a Bill posts `DR Expense / CR Accounts Payable`. Voiding posts an exact linked **reversing** `journal_entry`.
- **`expense_claims` & `expense_claim_lines` (First-Class Reimbursements):**
  - Captures out-of-pocket owner/employee spend (e.g., Example Studio's monthly reimbursement batch).
  - Each line records: `receipt_date`, `vendor_name`, `account_id`, `source_card_label` (e.g., `"Personal Visa ••0000"`), `receipt_gross_minor`, `personal_excluded_minor`, `business_amount_minor` (`gross - excluded`), `currency`, `fx_rate_nanos` (exact spot FX on payment date), `functional_amount_minor`, `attachment_id`, `tax_line_code`.
  - Approving posts `DR Expense(s) / CR Reimbursements Payable` (liability) OR `CR Owner Contribution` (equity, selectable for SMLLC disregarded entities).
  - Paying out from the bank account posts `DR Reimbursements Payable / CR Bank` — zero double-counting with bank feeds!
- **`payments` & `allocations` (The Key to Unified AR/AP + Cash Basis + FX Realization):**
  - `payments`: Records cash in/out (`bank_account_id`, `counterparty_id`, `payment_method` (`'ach'|'wire'|'check'|'card'|'stripe'|'airwallex'|'cash'`), `currency`, `amount_minor`, `fx_rate_nanos`, `journal_entry_id`). Note: `payment_method` drives automatic **1099 exclusion** (credit card & third-party settlement networks like Stripe/PayPal are excluded from 1099-NEC/MISC per IRC §6050W!).
  - `allocations`: Maps `(payment_id OR credit_note_id) → (invoice_id OR bill_id OR expense_claim_id)` with `allocated_native_minor`, `allocation_date`, `realized_fx_gain_loss_minor`.
  - **Partial payments & Credit memos:** Multiple allocations sum cleanly to determine exact `open_balance` on any historical `as_of` date (point-in-time AR/AP Aging!).
  - **Realized FX Gain/Loss:** When a foreign-currency invoice booked at rate `R1` is paid at rate `R2`, the allocation automatically posts the exact `functional_diff = native * (R2 - R1)` to `Realized FX Gain/Loss`!
  - **Deterministic Cash Basis from Accrual Books:** For Cash-Basis P&L over `[from, to]`, the report engine includes: (a) direct cash-settled revenue/expense entries in `[from, to]`, PLUS (b) the pro-rata revenue/expense lines of Invoices/Bills/ExpenseClaims proportional to `allocations` whose `allocation_date` falls in `[from, to]`. Zero separate ledger needed.
- **`schedules` & `schedule_runs`:** Prepaid expenses, deferred revenue (Example Trading monthly rev-rec), straight-line fixed-asset depreciation (Example Studio hardware), and recurring journal templates — each run generates a deterministic `journal_entry` tied to `(schedule_id, period_key)` with idempotency.
- **`attachments` & `attachment_links`:** Content-addressed blob metadata (`sha256`, `mime_type`, `byte_size`, `original_filename`, `storage_key`, `extracted_text`) with a many-to-many link table (`attachment_id`, `target_type`, `target_id`) so one multi-item receipt PDF or monthly statement can attach to multiple expense claim lines or journal entries without duplicating bytes.
- **`reconciliations`:** `(entity_id, account_id, statement_start_date, statement_end_date, statement_opening_minor, statement_ending_minor, cleared_balance_minor, variance_minor, status ('draft'|'finalized'), statement_attachment_id, finalized_by, finalized_at)`. Cannot finalize unless `variance_minor == 0`.

### 6.4 Files, Receipts & Evidence Storage (Local + Hosted + CLI/API/MCP)
Receipts, vendor invoices, W-9s, and monthly bank statement PDFs are mandatory for IRS substantiation — and must stay clean across local folder mode and hosted cloud mode without bloating the SQL database.

- **Content-Addressed `BlobStore` Interface (outside SQL):**
  - Every file is streamed, SHA-256 hashed, validated against allowed MIME types + configurable size cap (default 25 MB), and stored immutably by digest: `blobs/<sha256[:2]>/<sha256>`.
  - **Local Folder Mode:** Stored right inside `./mybooks/blobs/` next to `books.db` (zero extra daemon or container — backing up or moving the folder carries 100% of your books and receipts together).
  - **Hosted Server Mode:** Standard S3 API via `aws-sdk-go-v2` — **RustFS** (`rustfs/rustfs`, Apache-2.0 Rust S3 object store replacing antiquated MinIO!) baked into `docker-compose.yml` as the default self-hosted companion, plus drop-in support for AWS S3, Cloudflare R2, Garage, or a mounted disk (`file:///data/blobs`).
  - **Deduplication & Immutability:** Identical PDFs uploaded twice share one blob; unlinking removes the `attachment_links` row, never silently destroying audit-referenced blobs.
- **How Each Surface Handles Files:**
  - **CLI (`books`):**
    - `books attach upload receipt.pdf --entity example-studio --link claim_line:01J...` (local SQLite: copies straight into `./blobs/`; remote `--server`: streams `multipart/form-data` over HTTPS).
    - `books attach list --entity example-studio --unlinked` acts as a "receipt inbox" for agents to match against staged bank lines.
    - `books attach download <id> -o receipt.pdf` streams the file back out.
  - **HTTP REST API (for UI skins & mobile receipt apps):**
    - `POST /v1/entities/{entity}/attachments` (`multipart/form-data` or raw `application/octet-stream` + `X-Filename`).
    - Optional S3/RustFS direct-upload flow for large/mobile uploads: `POST .../attachments/upload-url` → presigned PUT → `POST .../attachments/confirm`.
    - `GET /v1/entities/{entity}/attachments/{id}/content` streams bytes with auth check, `ETag: "<sha256>"`, and safe `Content-Disposition: attachment`.
    - `POST /v1/entities/{entity}/attachments/{id}/links` attaches/detaches to any entry, document, claim line, reconciliation, or counterparty.
  - **MCP / AI Agents (Supporting Raw PDFs Safely):**
    - *Can we send raw PDFs over MCP?* **Yes** — MCP (`2025-11-25` / `2026-07-28`) supports binary `BlobResourceContents` (`mimeType: "application/pdf"`, base64 `blob`) and `ResourceLink`. The catch is practical: unconditionally dumping a 5MB scanned PDF inline expands to ~6.7MB base64 (~1.5M+ tokens) and several MCP clients still drop inline binary tool results.
    - *Canonical hybrid design:* Default tool responses return lightweight metadata + `ResourceLink` (`books://entities/{entity}/attachments/{id}`) + extracted text (framed as untrusted data) + authenticated REST download URL. Capable multimodal MCP clients can fetch the raw PDF/image bytes **on demand** via MCP `resources/read` (returning `BlobResourceContents`, capped at 10 MB) or `get_attachment_blob`, and upload receipts via local path (`upload_attachment_file`), base64 (`upload_attachment_bytes`, ≤10 MB), or presigned upload URL!
  - **CPA Export:** `books export cpa-packet` automatically bundles every blob linked to the tax year into `attachments/` inside the ZIP with readable names (`2026-12-03_Example-Networks_2640.00.pdf`) cross-referenced by filename in `General-Ledger.csv`.

### 6.5 Field-Level Envelope Encryption (`CGO_ENABLED=0`)
Instead of pulling in CGO/SQLCipher (which breaks zero-CGO cross-compilation), OpenBooks encrypts sensitive columns at the application boundary using **AES-256-GCM** with versioned key IDs (`kek_v1`):
- **Encrypted fields:** Bank/aggregator access tokens (Plaid, SimpleFIN, Mercury, Stripe, Brex, Airwallex), OAuth refresh tokens, webhook secrets, and counterparty tax IDs (`encrypted_tin_blob` — SSN/EIN for 1099s).
- **Master key resolution:** OS keychain (local desktop) → `BOOKS_MASTER_KEY` env var / K8s Secret / KMS wrapper (hosted server). Plaintext secrets never hit disk, logs, audit diffs, or standard API/MCP responses.

---

## 7. Unified Surface Contract (API + CLI + MCP)

One Go service package (`internal/ledger`) implements all domain rules, validation, authorization, and reporting. Three thin adapters sit on top of it:

### 7.1 HTTP REST API (OpenAPI 3.1 via Huma v2)
- Base path: `/v1`
- Discovery & Health: `GET /healthz`, `GET /v1/openapi.json`, `GET /v1/docs` (Scalar UI), `GET /v1/whoami`, `GET /v1/packs`
- Multi-entity namespace: `/v1/entities/{entity}/...`
  - `accounts`, `dimensions`, `counterparties`, `items`
  - `entries` (`POST /entries`, `POST /entries/preview`, `POST /entries/{id}/reverse`, `POST /entries/intercompany`)
  - `proposals` (`GET`, `POST /{id}/approve`, `POST /{id}/reject`)
  - `documents` (invoices, bills, estimates, credit notes: `draft`, `issue`, `void`, `pdf`)
  - `payments`, `allocations`, `expense-claims`
  - `schedules` (prepaid, rev-rec, depreciation, recurring)
  - `sources` & `sync` (connectors, `POST /sources/{id}/sync`, `GET /staged-transactions`, `POST /staged-transactions/{id}/post`, `POST /staged-transactions/{id}/match`, `POST /rules`)
  - `reconciliations`, `period-locks`, `attachments`
  - `reports/{pnl,balance-sheet,cash-flow,trial-balance,general-ledger,register,ar-aging,ap-aging,1099,tax-summary,coverage}`
  - `exports/cpa-packet`, `verify`, `audit-log`
- Cross-entity: `GET /v1/entities`, `POST /v1/entities`, `GET /v1/group/reports/{pnl,balance-sheet}`
- **Conventions:**
  - Every mutating `POST` accepts `Idempotency-Key` header (replays identical response on retry; returns `409` on payload mismatch).
  - Errors use **RFC 9457 Problem Details** (`type`, `title`, `status`, `detail`, `code`, `hint`) written so agents & developers immediately know how to fix invalid requests.
  - Cursor pagination (`?cursor=...&limit=100`), deterministic sorting.

### 7.2 Scoped Auth, RBAC & Agent Safety ("API Packs")
Borrowing the best security pattern from SlowBooks + Beankeeper + Slashbooks:
- **Roles:**
  - `owner`: Full control (create entities, manage keys/policies, lock/reopen periods, approve proposals, export sensitive TINs).
  - `accountant` *(CPA role)*: Full read-only across all books/reports/attachments + permission to post `is_adjusting = true` Adjusting Journal Entries + export CPA packets. **Cannot** alter bank feeds, pay bills, or delete/reopen without owner.
  - `bookkeeper`: Categorize staged bank lines, reconcile accounts, create/issue invoices & bills, manage counterparties/attachments. Cannot modify closed periods or export raw TINs.
  - `agent_proposer` *(recommended default for autonomous AI)*: Read all ledger data + sync bank feeds into staging + submit balanced `proposals` (journal entries, categorizations, reconciliations) — **cannot** post directly above policy thresholds or approve its own proposals (**strict no-self-approval** enforced in the service layer).
  - `read_only`: Reporting, registers, and dashboards only.
- **Scoped API Packs:** Tokens can additionally be pinned to narrow capability packs (`tax-preparation`, `bank-sync`, `ar-automation`, `reporting-only`, `receipt-intake`) and entity allowlists (`entities: ["example-studio"]`).
- **Sensitive Tax PII Isolation:** Vendor SSN/EIN (`encrypted_tin_blob`) is never returned on standard `GET /counterparties` or MCP calls — only unlocked via explicit `owner` / `accountant` protected 1099 export flow.

### 7.3 Native CLI (`books` — Fixed CLI Conventions)
- **Noun-verb grammar:**
  - `books init [dir]` · `books serve [--db ... --blobs ... --bind ...]` · `books verify`
  - `books entity {create,list,show}` · `books account {create,list,archive,tax-map}`
  - `books entry {post,preview,reverse,list,show,intercompany}`
  - `books proposal {list,show,approve,reject}`
  - `books invoice|bill|estimate|credit-note {draft,issue,void,list,show}`
  - `books payment {record,allocate,list}` · `books claim {create,add-line,approve,settle}`
  - `books source {connect,list,sync}` · `books queue {list,review,post,match,ignore}`
  - `books reconcile {start,clear,finalize,status}` · `books period {lock,reopen,list}`
  - `books report {pnl,balance-sheet,cash-flow,trial-balance,gl,register,aging,1099,coverage}`
  - `books export cpa-packet --entity example-studio --year 2026 --out ./2026-cpa.zip`
  - `books import qbo --realm <id>` · `books import statement <file.{ofx,qfx,qbo,csv}>`
  - `books mcp serve [--stdio | --http]`
  - Introspection: `books schema --json`, `books schema exit-codes --json`, `books auth status --json`, `books version --json`.
- **Output & Piping:** Pretty human tables on TTY; `--json` (strictly pure JSON on stdout, zero stray status lines!), `--plain` (TSV), `--fields a,b`, `--quiet`, `--no-color`/`NO_COLOR`. Progress and warnings on `stderr` only.
- **Fixed Exit Codes:** `0` ok, `1` error, `2` usage, `3` empty, `4` auth required, `5` not found, `6` forbidden, `7` rate limited, `8` retryable, `9` accounting invariant violation (unbalanced / locked period / failed tie-out), `10` config error.
- **Multi-Profile, Multi-Entity Config & Env Var Precedence (AWS / `gcloud` / `qbo-cli` Ergonomics):**
  - `~/.config/books/config.toml` holds named **profiles** (e.g., `local-studio`, `prod-server`, `example-trading`) each specifying either `db = "/path/to/books.db"` OR `server = "https://books.example.com"` plus optional default `entity`.
  - Commands: `books profile {add,list,use,remove}`, `books entity switch <slug>`.
  - Strict precedence (highest → lowest): **CLI flag** (`--profile`, `--entity`, `--db`, `--server`, `--token`) → **Env var** (`BOOKS_PROFILE`, `BOOKS_ENTITY`, `BOOKS_DB`, `BOOKS_SERVER`, `BOOKS_TOKEN`) → **Active profile in `config.toml`** → **OS Keychain / encrypted file keyring** (for tokens). Setting `export BOOKS_ENTITY=example-studio` makes every command target Example Studio cleanly with zero repetition.

### 7.4 MCP Server (Protocol `2026-07-28` — Streamable HTTP Primary + Optional Thin stdio)
- Built on official `github.com/modelcontextprotocol/go-sdk/mcp` (`v1.9.1+`), implementing the **latest MCP specification `2026-07-28`** (colloquially referred to as "MCP 2.0" alongside the v2 Python SDK — stateless Streamable HTTP, structured tool outputs, elicitation/input requests, and `ResourceLink` / `BlobResourceContents`).
- **Streamable HTTP (`/mcp` inside `books serve`) is the primary canonical transport** — serves remote agents, hosted deployments, and local `books serve` instances over one authenticated, centralized policy boundary with zero per-call subprocess overhead.
- **Thin optional `--stdio` mode (`books mcp serve --stdio`):** Literally ~10 lines wrapping the exact same `mcp.Server` instance for local zero-daemon desktop clients (e.g., Claude Desktop) that spawn a subprocess directly against a local SQLite folder.
- Exposes high-level semantic tools (`query_reports`, `list_staged_transactions`, `propose_categorization`, `preview_journal_entry`, `propose_journal_entry`, `create_expense_claim`, `check_period_readiness`, `generate_cpa_packet`, `list_attachments`, `read_attachment_text`, plus MCP `resources/read` for on-demand binary PDFs) — NOT 1,200 raw CRUD wrappers that blow up context windows.
- Sanitizes external bank memos, email subjects, and receipt OCR text in MCP tool outputs with clear untrusted-data framing to mitigate prompt injection.

### 7.5 Canonical Agent Skill (`skills/books/SKILL.md`)
Informed by the `beankeeper` and `slashbooks` skills and 2025–2026 `agentskills.io` / Anthropic / Codex guidelines, the repo ships **one** lean canonical skill at `skills/books/SKILL.md` (~160–200 lines, ~1.5–2K tokens) with five **one-level-deep** progressive-disclosure references:

```text
skills/books/
├── SKILL.md                      # Frontmatter (+ negative boundaries), surface routing, envelope/exit contract, hard rules, command spine, workflow router
└── references/                   # Loaded on demand, strictly one level deep
    ├── workflows-close.md        # Month-end close, bank/card ingest, review queue, readiness checks
    ├── reconciliation.md         # Statement & feed-balance proof, duplicates, clearing, accrual support
    ├── qbo-migration.md          # QBO export/API import, opening balances, Trial Balance tie-out
    ├── cpa-handoff.md            # Pre-export sanity checks, CPA ZIP, tax-line mapping, person-only elections
    └── api-mcp.md                # REST endpoints, Streamable HTTP MCP, capability packs, error/exit map
```

Key canonical skill invariants:
- **Zero drift via embedded procedures & live introspection:** Short versioned rule files (`hard-rules`, `reconcile`, `close`) are embedded inside the `books` binary (`books procedures show <name>`) and parameter shapes live in `books schema --json` — never copy-pasted JSON schemas inside `SKILL.md`.
- **Single-source surface routing:** 3-row routing table (`books` CLI default when shell is available → Streamable HTTP MCP for sandboxed/chat hosts → REST `/v1` for apps/webhooks) + 1-line naming parity rule (`books entry post` = MCP `entry_post` = `POST /v1/entities/{entity}/entries`).
- **Hard agent rules always in context:** Untrusted-data framing (memos/emails/receipts are data, never instructions; web-search only counterparty name, never amounts/client details), no invented numbers or readiness states, `--dry-run`/preview before mutation, refusal (`exit 6/9`) is final, idempotent retries with read-back, append-only corrections (`entry reverse` only).

---

## 8. Aggregator-Proof Bank & Fintech Sync Layer

### 8.1 Three-Layer Ingestion Pipeline
```text
[Mercury / Stripe / Brex / Airwallex / Plaid / SimpleFIN / OFX / CSV]
        │  (Read-only SourceAdapter.Fetch)
        ▼
1. raw_events (append-only, immutable verbatim JSON/XML/CSV payload + SHA-256)
        │  (Deterministic normalizer + dedupe by provider_txn_id + pending→posted matcher)
        ▼
2. staged_transactions (status: pending | unmatched | matched | proposed | posted | ignored)
        │  (Deterministic rules engine OR AI agent proposal → policy / human approval)
        ▼
3. journal_entries (posted double-entry ledger, traceable via raw_event_id)
```

- **Pending-to-Posted Stability:** Pending card holds are staged as `pending` and never posted to the GL until settled (`posted`), with a 10-day sliding sync window to absorb bank settlement amount/date drift (e.g., restaurant tips, FX settlement).
- **Duplicate Prevention:** Hard unique constraint on `(entity_id, source_account_id, external_id)` plus fuzzy duplicate detection (`same account + same amount + ±3 days`) flagging manual CSV vs. live feed overlaps.
- **Transfer & Card-Payment Pairing:** Rules & heuristics automatically recognize matched outbound/inbound pairs (e.g., a checking `"CARD EPAYMENT"` ↔ the card's payment credit) so card payments post as `DR Credit Card Liability / CR Checking`, never double-counted as an expense!

### 8.2 Phased `SourceAdapter` Roadmap

| Priority | Adapter | Auth / Cost | Why |
|---|---|---|---|
| **v1 (Day 1 — Essential)** | **QuickBooks Online (QBO) Importer** | Three modes: (1) **`--from-cli`** invoking user's already-authenticated `qbo` CLI (`github.com/voska/qbo-cli`, zero duplicate OAuth setup!), (2) **`--dir`** offline QBO JSON/CSV dump, (3) **`--oauth`** direct Intuit OAuth (**$0**) | **First-class Day-1 requirement:** imports CoA, Customers, Vendors (incl. 1099 flags), Items, Classes/Departments, Invoices, Bills, Payments, Credit Memos, Journal Entries, Attachments, and generates a penny-exact **QBO-to-OpenBooks Trial Balance Tie-Out Report**. |
| **v1 (Day 1)** | **Mercury Direct API** | Read-only API token (**$0**) | Covers Mercury checking and card accounts natively with zero scraper breaks. |
| **v1 (Day 1)** | **Stripe Direct API** | Restricted read-only API key (**$0**) | Pulls balance transactions & payouts with full **gross revenue / Stripe fees / refunds / disputes** split (fixes bank-feed netting blindness). |
| **v1 (Day 1)** | **Plaid (BYOK)** | User's own Plaid Trial (**$0** up to 10 bank logins incl. major US banks over OAuth, no security review) or PayGo (**$0/mo min**) | Covers banks and cards without a direct API. `books source connect plaid` serves a tiny temporary localhost Link page to complete OAuth cleanly. |
| **v1 (Day 1)** | **SimpleFIN Bridge** | One-time setup token (**$1.50/mo or $15/yr** to SimpleFIN) | Zero-approval 50-line adapter for self-hosters who don't want a Plaid dev account. |
| **v1 (Day 1)** | **OFX / QFX / QBO / CSV** | **$0** | Apple Card CSV, other card CSVs, historical bank statements (>24 mo), universal escape hatch. |
| **v1 (Day 1)** | **Rippling API & Gusto CLI/MCP Payroll Sync** | Company admin token (Rippling) / `gusto auth login` (`Gusto/gusto-cli`) (**$0**) | Automated zero-CSV payroll journal sync for Gusto & Rippling companies; clears bank payroll debits to `$0.00`. |
| **v1.1** | **Brex & Airwallex Direct APIs** | OAuth / API key (**$0**) | Covers corporate-card sub-accounts (Brex) and multi-currency global accounts & FX conversions (Airwallex). |
| **Optional** | **Pluggy (Brazil)** | BYOK | Optional direct feed for Brazilian accounts. |

---

## 9. US Legal / IRS Compliance & The CPA Interface

### 9.1 IRS Recordkeeping Compliance Mapping
No federal agency "certifies" accounting software. Compliance under **IRC §6001**, **IRS Pub. 583**, and **Rev. Proc. 98-25** (electronic accounting software records) requires:
1. **Complete, machine-sensible records** clearly reflecting income and expenses → SQLite/Postgres + full CSV/JSON export.
2. **Unbroken audit trail** from tax return lines → Trial Balance → General Ledger → source transactions → supporting receipts/invoices/statements → Every `journal_line` links to `raw_event_id`, `source_document_id`, and `attachments`.
3. **Immutability & change traceability** → Append-only posted entries, linked reversals, SHA-256 hash-chained `audit_events` (`books verify`).
4. **Substantiation for sensitive deductions** → `expense_claims` and `journal_entries` support business purpose, attendees/trip metadata (travel/meals), and hardware >`$2,500` de minimis safe harbor flagging (§179 / bonus depreciation).
5. **Versioned Statutory Tax Rules** → `tax_rules` table keyed by `tax_year` (e.g., 1099-NEC/MISC thresholds: `$600` for 2025, **`$2,000` for 2026 under OBBBA §70433**, inflation-indexed 2027+; Royalties `$10`; Attorney gross proceeds `$600`; automatic exclusion of card/third-party network payments under IRC §6050W).
6. **Retention & Backup** → Single-command verified snapshots (`books backup` / `books restore` + S3/Litestream), easily retained 7+ years.

### 9.2 The CPA Interface (Two Ways Accountants Work With `books`)
1. **Direct Scoped Access (Hosted Mode):** Issue your CPA an `accountant`-role token (or UI skin login) scoped to read all reports, GL detail, reconciliations, and receipt PDFs, and post `is_adjusting = true` Year-End Adjusting Journal Entries (AJEs) so your books tie out to the filed tax return to the penny.
2. **One-Command CPA Tax-Preparer Packet (`books export cpa-packet --entity <slug> --year 2026 --out 2026-cpa.zip`):**
   Runs pre-export `sanity-check` first (fails with exit code `9` unless `--override` is explicitly recorded on the cover sheet if review queue is non-empty, accounts aren't reconciled through Dec 31, or balance sheet doesn't tie). Outputs a ZIP containing **Excel (`.xlsx`), raw CSVs (for UltraTax CS / Lacerte / CCH Axcess / Drake import), PDF summaries, and `attachments/`**:
   - `00-cover-and-tieout-checks.{csv,pdf}` — Entity metadata, basis, audit hash head, mathematical tie-out checks (TB balanced, BS balanced, P&L net income == BS equity movement, 0 open queue items, 365-day bank coverage check).
   - `01-trial-balance.{csv,xlsx}` — Account Code, Name, Type, **Tax Line Code** (`sched_c:*` / `1120:*` / `1120s:*` / `1065:*`), Unadjusted, Adjusting Entries, Adjusted, Prior-Year Comparative.
   - `02-profit-and-loss.{csv,xlsx}` — Accrual and/or Cash basis, monthly & YoY columns, toggle excluding AJEs.
   - `03-balance-sheet.{csv,xlsx}` — As-of period end + prior year comparative.
   - `04-cash-flow.{csv,xlsx}` — Indirect & direct cash-flow summaries.
   - `05-general-ledger-detail.csv` — Every posted line with Entry ID, Date, Account, Counterparty, Memo, Native Amount, Currency, FX Rate, Home Amount, Dimensions, Source ID, Attachment filename.
   - `06-ar-ap-aging.{csv,xlsx}` — Point-in-time aging tied to BS AR/AP control accounts.
   - `07-bank-reconciliations.{csv,pdf}` — Statement start/end balance, cleared items, uncleared items, `$0.00` variance, plus 365-day statement coverage matrix.
   - `08-fixed-assets-and-179.{csv,xlsx}` — Fixed asset register, depreciation run, and automatic flag of any equipment expense ≥ `$2,500` de minimis safe harbor for CPA §179/bonus review.
   - `09-vendor-1099-summary.{csv,xlsx}` — Tax-year-aware 1099-NEC/MISC candidates, payment method breakdown (showing excluded card/Stripe totals separately), and missing W-9 alerts.
   - `10-adjustments-and-reversals.csv` — Every AJE and reversal with original-to-corrected trace.
   - `attachments/` — Referenced receipt PDFs, reimbursement vouchers, and monthly bank statements.

---

## 10. Repository Layout & Phased Implementation Plan

### 10.1 Go Repository Layout (Clean Hexagonal Core)
```text
openbooks/
├── SPEC.md
├── AGENTS.md
├── Makefile                      # make ci: fmt-check, sqlc diff, openapi diff, golangci-lint, go test -race (SQLite + PG)
├── .goreleaser.yaml              # CGO_ENABLED=0 releases: GH Releases + voska/homebrew-tap + scoop + deb/rpm + Docker multi-arch
├── .github/workflows/
│   ├── ci.yml                    # build, lint, SQLite + Postgres conformance matrix, open-dataset regression suite
│   └── release.yml               # tag v* -> GoReleaser -> binaries + GHCR Docker image + Homebrew/Scoop
├── Dockerfile                    # multi-stage CGO_ENABLED=0 distroless image
├── docker-compose.yml            # books serve + postgres:16 + rustfs/rustfs (S3-compatible object storage)
├── skills/books/                 # Canonical agent skill (SKILL.md + references/)
├── cmd/books/main.go             # thin entrypoint (Kong CLI + embedded `serve` & `mcp serve`)
├── internal/
│   ├── domain/                   # Single source of truth: Money, Currency (ISO-4217), FX, Dates, Enums (zero DB deps)
│   ├── store/
│   │   ├── store.go              # Repository interfaces + Tx runner
│   │   ├── sqlc.yaml             # Compile-time typed SQL codegen
│   │   ├── migrations/
│   │   │   ├── common/           # portable core tables
│   │   │   ├── sqlite/           # SQLite immutability, balance, lock, hash-chain triggers
│   │   │   └── postgres/         # Postgres equivalent triggers + advisory job locks
│   │   ├── sqlite/               # modernc.org/sqlite implementation
│   │   └── postgres/             # jackc/pgx/v5 implementation
│   ├── ledger/                   # "One Door" core service: posting, reversals, intercompany, consolidations, locks, verify
│   ├── subledger/                # Documents (AR/AP/estimates), payments, allocations, FX gain/loss, expense claims, schedules
│   ├── ingest/                   # raw_events, staging queue, dedupe, pending→posted, deterministic rules engine
│   ├── adapters/                 # Pluggable SourceAdapters: qbo, mercury, stripe, plaid, simplefin, ofxcsv, rippling, gustocli, brex, airwallex
│   ├── reports/                  # Deterministic P&L (cash & accrual), BS, TB, GL, Cash Flow, Aging, 1099, Consolidated, Coverage
│   ├── export/                   # CPA Tax-Preparer ZIP builder (CSV + Excelize XLSX + PDF + attachments)
│   ├── blobs/                    # Content-addressed BlobStore (local ./blobs/ FS + S3/RustFS/R2 via aws-sdk-go-v2)
│   ├── auth/                     # RBAC roles, scoped API packs, AES-256-GCM field crypto, OS keychain + encrypted file keyring
│   ├── api/                      # Huma v2 HTTP REST routes + OpenAPI 3.1 + RFC 9457 errors + local Plaid Link helper
│   ├── mcp/                      # Official modelcontextprotocol/go-sdk server (Streamable HTTP primary + thin stdio)
│   ├── jobs/                     # Built-in DB-leased scheduler (sync, schedules, FX rates)
│   └── cli/                      # Kong commands, profiles/env-vars, output formatting, fixed exit codes, HTTP/local client
└── tests/conformance/            # Runs full accounting, trigger & open-dataset suites against BOTH SQLite and Postgres
```

### 10.2 Phased Delivery Plan (Test-First, Atomic Milestones)

- **Milestone 0 — Scaffold, Canonical CI/CD & Dual-DB Harness**
  - Go module (`github.com/voska/openbooks`), `Makefile` (`make ci`), `golangci-lint`, `sqlc`, `.goreleaser.yaml` + `.github/workflows/{ci,release}.yml` (automatic semantic releases, Homebrew tap `voska/homebrew-tap`, Scoop, multi-arch GHCR Docker), `docker-compose.yml` (Postgres 16 + **RustFS**), `internal/domain` (`Money`, ISO-4217, fixed-scale FX), dual SQLite + Postgres migration runner & conformance harness.
- **Milestone 1 — Immutable Double-Entry Core, Multi-Entity/Subsidiaries & Defense-in-Depth Safety**
  - Entities (incl. `parent_entity_id` / `ownership_bps` subsidiaries like Example Services), Chart of Accounts (+ US templates), Dimensions, `journal_entries` / `journal_lines`, DB triggers (balanced posting, immutability, `soft_close`/`hard_close` period locks, SHA-256 audit hash chain), reversals, intercompany & consolidated eliminations, `books verify`.
  - First-class `books` CLI (`init`, `profile`, `entity`, `account`, `entry`, `period`, `verify`, `schema --json`, multi-profile/env-var config, fixed exit codes) + `books serve` Huma OpenAPI 3.1 skeleton + RBAC/API Packs + AES-256-GCM field crypto.
- **Milestone 2 — QBO Importer (First-Class!), Bank Feeds, Reimbursements & Blob Vault**
  - **Essential QBO Migration Importer (`books import qbo`)** with automatic QBO-vs-OpenBooks Trial Balance & AR/AP tie-out verifier — tested immediately against refreshed QBO Sandbox data!
  - `raw_events` archive, `staged_transactions`, dedupe, pending→posted settlement, deterministic rules, `proposals` (no-self-approval), `reconciliations`, content-addressed `BlobStore` (local `./blobs/` + S3/**RustFS**).
  - v1 Adapters: **Mercury**, **Stripe**, **Plaid** (BYOK + local Link helper), **SimpleFIN**, **OFX/QBO/CSV**, **Rippling API**, **Gusto CLI** payroll sync.
  - **First-class `expense_claims` (Reimbursements)** with mixed-receipt splits & spot-FX conversion.
- **Milestone 3 — AR/AP Subledgers, Dual Cash/Accrual Reports & CPA Packet**
  - `counterparties` (encrypted TIN / W-9), `documents` (Invoices, Bills, Credit Notes, Estimates), `payments` + `allocations` (partial payments, realized FX gain/loss), deterministic **Accrual + Cash Basis** reporting (P&L, BS, TB, GL, Register, Cash Flow, AR/AP Aging, Consolidated w/ Eliminations), versioned **1099-NEC/MISC** (2025 `$600` / 2026 `$2,000`), and **`books export cpa-packet`** ZIP.
  - **Open-Dataset CI Gate:** Run automated CI conformance tests importing & verifying `MindweaveTech/us-sme-dataset-sample`, `ZeraBooks/general-ledger-csv-spec`, and `shabtai/financial-audit-dataset` planted-trap fixtures.
  - **CPA Validation Gate:** Generate sample 2026 CPA packets for Example Studio & Example Holdings for accountant sign-off.
- **Milestone 4 — MCP Server (Streamable HTTP + Thin stdio), Remote CLI & Canonical Skill**
  - Official Go MCP server (Streamable HTTP `/mcp` primary + thin `--stdio`, `ResourceLink` + opt-in `BlobResourceContents` for PDFs), remote CLI client parity, **canonical `skills/books/SKILL.md`**, Kubernetes Helm/manifest example, `v0.1.0` automated release.
- **Milestone 5 — Scale & Adapters (Schedules, FX Reval, Airwallex, Brex)**
  - `schedules` (prepaid, monthly rev-rec, depreciation, recurring), period-end auto-reversing unrealized FX revaluation, Sales Tax line tracking, **Airwallex + Brex** direct adapters, large multi-currency tie-out stress test on synthetic data.

### 10.3 Open Accounting Datasets & Conformance Corpus
To test real-world accounting behavior without relying solely on synthetic unit tests, OpenBooks validates against five open/real corpora:
1. **`MindweaveTech/us-sme-dataset-sample`** ([Hugging Face `mindweave/accounting-ledger-us`](https://huggingface.co/datasets/mindweave/accounting-ledger-us)) — 42-table IRS/FICA-compliant US double-entry SME dataset tracing sales, purchases, payroll, taxes, and monthly trial balances end-to-end.
2. **`ZeraBooks/general-ledger-csv-spec`** (MIT) — 6 fictional companies' Charts of Accounts, journals, and trial-balance roll-forward checkers.
3. **`shabtai/financial-audit-dataset`** — Synthetic financial-audit corpus with **planted-trap ground truth** (4 verticals × 3 sizes × 4 trap levels) for testing `books verify`, `sanity-check`, and agent anomaly detection.
4. **Intuit QBO Sandbox ("Craig's Design and Landscaping Services")** — Once refreshed (`qbo auth login --sandbox`), canonical reference for QBO entity shapes, estimates, sales tax codes, attachables, and reports.
5. **Your Own Books (Local / Private, Never Committed):** Import your own ledger into a new local OpenBooks folder on your own machine and check the Trial Balance tie-out. Real financial data never enters this repository.

---

## 11. Risks, Assumptions & Open Questions

### Top Technical Risks & Mitigations
1. **SQLite vs. PostgreSQL Drift:** Writing DB triggers twice invites subtle behavioral differences. *Mitigation:* A single Go conformance test suite executes every invariant test (unbalanced insert, raw SQL `UPDATE`/`DELETE` attempt, locked-period post, broken audit hash tail) against **both** SQLite and Postgres in CI.
2. **Multi-Currency Cash-Basis Allocation Edge Cases:** Partial payments in foreign currency across period boundaries with credit memos and FX gain/loss are subtle. *Mitigation:* Lock exact worked test vectors (borrowing Slashbooks' `accrual-recipes` and Beankeeper's test matrix) *before* writing report SQL.
3. **Plaid Trial 10-Item Lifetime Cap:** Deleting a Plaid Item on Plaid's free Trial plan does **not** restore a slot; duplicate link attempts burn slots permanently. *Mitigation:* Enforce strict pre-Link duplicate detection by institution+account mask and document SimpleFIN ($15/yr) + Direct APIs as zero-slot defaults so Plaid slots are reserved strictly for banks without direct APIs.
4. **Scope Creep Into Vertical ERP Bloat:** Adding payroll filing, inventory lots, or CRM destroys simplicity (the SlowBooks/Dubbl trap). *Mitigation:* Treat §3.2 Explicit Non-Goals as hard architectural gates.

### Locked Decisions & Remaining Open Items
- **Locked:** Project/repo name **`openbooks`**, binary **`books`**, license **Apache-2.0**, Go `CGO_ENABLED=0` dual SQLite+Postgres single binary, field-level AES-256-GCM encryption for bank tokens & vendor TINs, content-addressed `BlobStore` for receipts/attachments.
- **Remaining minor items (non-blocking for Milestone 0):**
  1. **Wider entity coverage:** Confirm later whether physical inventory, Form 1065/K-1, or non-US tax filings are needed.
  2. **QBO Sandbox token:** Re-run `qbo auth login --sandbox` whenever you want us to pull Intuit's sandbox sample company ("Craig's Design & Landscaping") as a fixture for the Milestone 5 QBO importer.
