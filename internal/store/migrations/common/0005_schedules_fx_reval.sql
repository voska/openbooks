-- 0005_schedules_fx_reval.sql:
-- Deterministic amortization/rev-rec/depreciation/recurring schedules with idempotent period runs
-- and period-end auto-reversing unrealized FX revaluations.

CREATE TABLE IF NOT EXISTS schedules (
    id TEXT PRIMARY KEY,
    entity_id TEXT NOT NULL REFERENCES entities(id) ON DELETE RESTRICT,
    name TEXT NOT NULL,
    schedule_kind TEXT NOT NULL CHECK (schedule_kind IN ('prepaid', 'rev_rec', 'depreciation', 'recurring')),
    debit_account_code TEXT NOT NULL,
    credit_account_code TEXT NOT NULL,
    currency TEXT NOT NULL,
    total_amount_minor BIGINT NOT NULL CHECK (total_amount_minor > 0),
    total_periods INTEGER NOT NULL CHECK (total_periods >= 1),
    start_date TEXT NOT NULL,
    status TEXT NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'completed', 'paused')),
    memo TEXT NOT NULL DEFAULT '',
    created_by TEXT NOT NULL,
    created_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS schedule_runs (
    id TEXT PRIMARY KEY,
    entity_id TEXT NOT NULL REFERENCES entities(id) ON DELETE RESTRICT,
    schedule_id TEXT NOT NULL REFERENCES schedules(id) ON DELETE RESTRICT,
    period_index INTEGER NOT NULL CHECK (period_index >= 1),
    period_key TEXT NOT NULL,
    run_date TEXT NOT NULL,
    amount_minor BIGINT NOT NULL CHECK (amount_minor > 0),
    journal_entry_id TEXT NOT NULL REFERENCES journal_entries(id) ON DELETE RESTRICT,
    created_at TEXT NOT NULL,
    UNIQUE (schedule_id, period_key)
);

CREATE TABLE IF NOT EXISTS fx_revaluations (
    id TEXT PRIMARY KEY,
    entity_id TEXT NOT NULL REFERENCES entities(id) ON DELETE RESTRICT,
    account_code TEXT NOT NULL,
    currency TEXT NOT NULL,
    as_of_date TEXT NOT NULL,
    reversal_date TEXT NOT NULL,
    closing_fx_rate_nanos BIGINT NOT NULL CHECK (closing_fx_rate_nanos > 0),
    native_balance_minor BIGINT NOT NULL,
    carrying_functional_minor BIGINT NOT NULL,
    revalued_functional_minor BIGINT NOT NULL,
    unrealized_delta_minor BIGINT NOT NULL,
    reval_entry_id TEXT NULL REFERENCES journal_entries(id) ON DELETE RESTRICT,
    reversal_entry_id TEXT NULL REFERENCES journal_entries(id) ON DELETE RESTRICT,
    created_by TEXT NOT NULL,
    created_at TEXT NOT NULL
);
