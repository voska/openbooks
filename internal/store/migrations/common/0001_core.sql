-- 0001_core.sql: Portable canonical schema for SQLite and PostgreSQL.
-- All IDs are 26-char ULIDs. All money fields are exact BIGINT minor units.
-- All calendar accounting dates are ISO-8601 YYYY-MM-DD TEXT.

CREATE TABLE IF NOT EXISTS entities (
    id TEXT PRIMARY KEY,
    slug TEXT NOT NULL UNIQUE,
    legal_name TEXT NOT NULL,
    country TEXT NOT NULL DEFAULT 'US',
    entity_kind TEXT NOT NULL DEFAULT 'operating'
        CHECK (entity_kind IN ('operating', 'elimination')),
    entity_type TEXT NOT NULL DEFAULT 'smllc'
        CHECK (entity_type IN ('smllc', 'partnership', 'scorp', 'ccorp', 'nonprofit', 'individual')),
    tax_form TEXT NOT NULL DEFAULT 'schedule_c'
        CHECK (tax_form IN ('schedule_c', '1065', '1120s', '1120', 'disregarded_sub', 'none')),
    parent_entity_id TEXT NULL REFERENCES entities(id) ON DELETE RESTRICT,
    ownership_bps INTEGER NOT NULL DEFAULT 10000
        CHECK (ownership_bps >= 0 AND ownership_bps <= 10000),
    consolidation_method TEXT NOT NULL DEFAULT 'none'
        CHECK (consolidation_method IN ('full', 'equity', 'none')),
    functional_currency TEXT NOT NULL DEFAULT 'USD',
    fiscal_year_start_month INTEGER NOT NULL DEFAULT 1
        CHECK (fiscal_year_start_month >= 1 AND fiscal_year_start_month <= 12),
    default_basis TEXT NOT NULL DEFAULT 'cash'
        CHECK (default_basis IN ('cash', 'accrual')),
    timezone TEXT NOT NULL DEFAULT 'America/Chicago',
    created_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS accounts (
    id TEXT PRIMARY KEY,
    entity_id TEXT NOT NULL REFERENCES entities(id) ON DELETE RESTRICT,
    code TEXT NOT NULL,
    name TEXT NOT NULL,
    account_type TEXT NOT NULL
        CHECK (account_type IN ('asset', 'liability', 'equity', 'revenue', 'expense')),
    sub_type TEXT NOT NULL DEFAULT 'other',
    parent_id TEXT NULL REFERENCES accounts(id) ON DELETE RESTRICT,
    currency TEXT NOT NULL DEFAULT 'USD',
    is_control_account INTEGER NOT NULL DEFAULT 0 CHECK (is_control_account IN (0, 1)),
    is_system INTEGER NOT NULL DEFAULT 0 CHECK (is_system IN (0, 1)),
    is_active INTEGER NOT NULL DEFAULT 1 CHECK (is_active IN (0, 1)),
    tax_line_code TEXT NULL,
    created_at TEXT NOT NULL,
    UNIQUE (entity_id, code)
);

CREATE INDEX IF NOT EXISTS idx_accounts_entity ON accounts(entity_id);

CREATE TABLE IF NOT EXISTS period_locks (
    id TEXT PRIMARY KEY,
    entity_id TEXT NOT NULL REFERENCES entities(id) ON DELETE RESTRICT,
    lock_through_date TEXT NOT NULL,
    mode TEXT NOT NULL CHECK (mode IN ('soft_close', 'hard_close')),
    locked_by TEXT NOT NULL,
    locked_at TEXT NOT NULL,
    reason TEXT NOT NULL DEFAULT '',
    reopened_by TEXT NULL,
    reopened_at TEXT NULL,
    reopen_reason TEXT NULL
);

CREATE INDEX IF NOT EXISTS idx_period_locks_entity_active
    ON period_locks(entity_id, lock_through_date);

CREATE TABLE IF NOT EXISTS journal_entries (
    id TEXT PRIMARY KEY,
    entity_id TEXT NOT NULL REFERENCES entities(id) ON DELETE RESTRICT,
    entry_number BIGINT NOT NULL,
    entry_date TEXT NOT NULL,
    status TEXT NOT NULL DEFAULT 'draft'
        CHECK (status IN ('draft', 'proposed', 'posted')),
    entry_kind TEXT NOT NULL DEFAULT 'standard',
    is_adjusting INTEGER NOT NULL DEFAULT 0 CHECK (is_adjusting IN (0, 1)),
    description TEXT NOT NULL,
    reference TEXT NULL,
    memo TEXT NULL,
    source_document_type TEXT NULL,
    source_document_id TEXT NULL,
    reverses_entry_id TEXT NULL REFERENCES journal_entries(id) ON DELETE RESTRICT,
    intercompany_pair_id TEXT NULL,
    idempotency_key TEXT NULL,
    posted_by TEXT NULL,
    approved_by TEXT NULL,
    posted_at TEXT NULL,
    created_at TEXT NOT NULL,
    UNIQUE (entity_id, entry_number),
    UNIQUE (entity_id, idempotency_key)
);

CREATE INDEX IF NOT EXISTS idx_journal_entries_entity_date
    ON journal_entries(entity_id, entry_date);
CREATE INDEX IF NOT EXISTS idx_journal_entries_ic_pair
    ON journal_entries(intercompany_pair_id);

CREATE TABLE IF NOT EXISTS journal_lines (
    id TEXT PRIMARY KEY,
    entity_id TEXT NOT NULL REFERENCES entities(id) ON DELETE RESTRICT,
    journal_entry_id TEXT NOT NULL REFERENCES journal_entries(id) ON DELETE RESTRICT,
    line_no INTEGER NOT NULL CHECK (line_no >= 1),
    account_id TEXT NOT NULL REFERENCES accounts(id) ON DELETE RESTRICT,
    direction TEXT NOT NULL CHECK (direction IN ('debit', 'credit')),
    currency TEXT NOT NULL,
    amount_minor BIGINT NOT NULL CHECK (amount_minor > 0),
    fx_rate_nanos BIGINT NOT NULL CHECK (fx_rate_nanos > 0),
    fx_rate_date TEXT NOT NULL,
    fx_rate_source TEXT NOT NULL DEFAULT 'identity',
    functional_amount_minor BIGINT NOT NULL CHECK (functional_amount_minor > 0),
    memo TEXT NULL,
    reconciliation_id TEXT NULL,
    cleared_at TEXT NULL,
    UNIQUE (journal_entry_id, line_no)
);

CREATE INDEX IF NOT EXISTS idx_journal_lines_entity_account
    ON journal_lines(entity_id, account_id);
CREATE INDEX IF NOT EXISTS idx_journal_lines_entry
    ON journal_lines(journal_entry_id);

CREATE TABLE IF NOT EXISTS audit_events (
    seq BIGINT PRIMARY KEY CHECK (seq >= 1),
    id TEXT NOT NULL UNIQUE,
    entity_id TEXT NULL REFERENCES entities(id) ON DELETE RESTRICT,
    actor_id TEXT NOT NULL,
    actor_role TEXT NOT NULL,
    action TEXT NOT NULL,
    resource_type TEXT NOT NULL,
    resource_id TEXT NOT NULL,
    before_json TEXT NULL,
    after_json TEXT NULL,
    prev_hash TEXT NOT NULL,
    row_hash TEXT NOT NULL,
    created_at TEXT NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_audit_events_entity_seq
    ON audit_events(entity_id, seq);
