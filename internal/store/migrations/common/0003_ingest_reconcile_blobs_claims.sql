-- 0003_ingest_reconcile_blobs_claims.sql:
-- Content-addressed attachments, bank/fintech sources (encrypted credentials),
-- immutable raw_events, staged_transactions, deterministic categorization rules,
-- statement reconciliations, and first-class multi-currency expense claims.

CREATE TABLE IF NOT EXISTS attachments (
    id TEXT PRIMARY KEY,
    entity_id TEXT NOT NULL REFERENCES entities(id) ON DELETE RESTRICT,
    sha256 TEXT NOT NULL,
    mime_type TEXT NOT NULL,
    byte_size BIGINT NOT NULL CHECK (byte_size >= 0),
    original_filename TEXT NOT NULL,
    storage_key TEXT NOT NULL,
    extracted_text TEXT NULL,
    uploaded_by TEXT NOT NULL,
    created_at TEXT NOT NULL,
    UNIQUE (entity_id, sha256)
);

CREATE TABLE IF NOT EXISTS attachment_links (
    attachment_id TEXT NOT NULL REFERENCES attachments(id) ON DELETE CASCADE,
    entity_id TEXT NOT NULL REFERENCES entities(id) ON DELETE RESTRICT,
    target_type TEXT NOT NULL CHECK (target_type IN ('journal_entry', 'expense_claim', 'expense_claim_line', 'reconciliation', 'document', 'counterparty', 'staged_transaction')),
    target_id TEXT NOT NULL,
    created_by TEXT NOT NULL,
    created_at TEXT NOT NULL,
    PRIMARY KEY (attachment_id, target_type, target_id)
);

CREATE INDEX IF NOT EXISTS idx_attachment_links_target ON attachment_links(entity_id, target_type, target_id);

CREATE TABLE IF NOT EXISTS sources (
    id TEXT PRIMARY KEY,
    entity_id TEXT NOT NULL REFERENCES entities(id) ON DELETE RESTRICT,
    name TEXT NOT NULL,
    adapter TEXT NOT NULL CHECK (adapter IN ('mercury', 'stripe', 'plaid', 'simplefin', 'ofxcsv', 'rippling', 'gusto', 'qbo', 'brex', 'airwallex', 'manual')),
    ledger_account_id TEXT NULL REFERENCES accounts(id) ON DELETE RESTRICT,
    external_account_id TEXT NULL,
    institution_name TEXT NULL,
    account_mask TEXT NULL,
    credentials_ciphertext TEXT NULL,
    config_json TEXT NOT NULL DEFAULT '{}',
    sync_cursor TEXT NULL,
    status TEXT NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'paused', 'error')),
    last_synced_at TEXT NULL,
    created_at TEXT NOT NULL,
    UNIQUE (entity_id, name)
);

CREATE TABLE IF NOT EXISTS raw_events (
    id TEXT PRIMARY KEY,
    entity_id TEXT NOT NULL REFERENCES entities(id) ON DELETE RESTRICT,
    source_id TEXT NOT NULL REFERENCES sources(id) ON DELETE RESTRICT,
    external_id TEXT NOT NULL,
    event_type TEXT NOT NULL,
    payload_sha256 TEXT NOT NULL,
    payload_json TEXT NOT NULL,
    fetched_at TEXT NOT NULL,
    UNIQUE (entity_id, source_id, external_id, payload_sha256)
);

CREATE INDEX IF NOT EXISTS idx_raw_events_source ON raw_events(entity_id, source_id, fetched_at);

CREATE TABLE IF NOT EXISTS staged_transactions (
    id TEXT PRIMARY KEY,
    entity_id TEXT NOT NULL REFERENCES entities(id) ON DELETE RESTRICT,
    source_id TEXT NOT NULL REFERENCES sources(id) ON DELETE RESTRICT,
    raw_event_id TEXT NOT NULL REFERENCES raw_events(id) ON DELETE RESTRICT,
    external_id TEXT NOT NULL,
    pending_external_id TEXT NULL,
    status TEXT NOT NULL DEFAULT 'unmatched' CHECK (status IN ('pending', 'unmatched', 'matched', 'proposed', 'posted', 'ignored')),
    transaction_date TEXT NOT NULL,
    authorized_date TEXT NULL,
    amount_minor BIGINT NOT NULL, -- Signed: >0 inflow to account, <0 outflow from account
    currency TEXT NOT NULL,
    fee_minor BIGINT NOT NULL DEFAULT 0, -- Optional processor fee (e.g., Stripe fee)
    counterparty_name TEXT NOT NULL DEFAULT '',
    memo TEXT NOT NULL DEFAULT '',
    suggested_account_code TEXT NULL,
    suggested_rule_id TEXT NULL,
    matched_entry_id TEXT NULL REFERENCES journal_entries(id) ON DELETE RESTRICT,
    proposal_id TEXT NULL REFERENCES proposals(id) ON DELETE RESTRICT,
    fuzzy_duplicate_of TEXT NULL,
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL,
    UNIQUE (entity_id, source_id, external_id)
);

CREATE INDEX IF NOT EXISTS idx_staged_txns_status ON staged_transactions(entity_id, status, transaction_date);

CREATE TABLE IF NOT EXISTS categorization_rules (
    id TEXT PRIMARY KEY,
    entity_id TEXT NOT NULL REFERENCES entities(id) ON DELETE RESTRICT,
    name TEXT NOT NULL,
    priority INTEGER NOT NULL DEFAULT 100,
    match_counterparty TEXT NOT NULL DEFAULT '',
    match_memo TEXT NOT NULL DEFAULT '',
    direction TEXT NOT NULL DEFAULT 'any' CHECK (direction IN ('any', 'inflow', 'outflow')),
    min_amount_minor BIGINT NULL,
    max_amount_minor BIGINT NULL,
    target_account_code TEXT NOT NULL,
    fee_account_code TEXT NULL,
    dimensions_json TEXT NOT NULL DEFAULT '{}',
    auto_post INTEGER NOT NULL DEFAULT 0 CHECK (auto_post IN (0, 1)),
    is_active INTEGER NOT NULL DEFAULT 1 CHECK (is_active IN (0, 1)),
    created_at TEXT NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_rules_entity_prio ON categorization_rules(entity_id, priority);

CREATE TABLE IF NOT EXISTS reconciliations (
    id TEXT PRIMARY KEY,
    entity_id TEXT NOT NULL REFERENCES entities(id) ON DELETE RESTRICT,
    account_id TEXT NOT NULL REFERENCES accounts(id) ON DELETE RESTRICT,
    statement_start_date TEXT NOT NULL,
    statement_end_date TEXT NOT NULL,
    statement_opening_minor BIGINT NOT NULL,
    statement_ending_minor BIGINT NOT NULL,
    cleared_balance_minor BIGINT NOT NULL DEFAULT 0,
    variance_minor BIGINT NOT NULL DEFAULT 0,
    status TEXT NOT NULL DEFAULT 'draft' CHECK (status IN ('draft', 'finalized')),
    statement_attachment_id TEXT NULL REFERENCES attachments(id) ON DELETE RESTRICT,
    finalized_by TEXT NULL,
    finalized_at TEXT NULL,
    created_by TEXT NOT NULL,
    created_at TEXT NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_reconciliations_acct ON reconciliations(entity_id, account_id, statement_end_date);

CREATE TABLE IF NOT EXISTS expense_claims (
    id TEXT PRIMARY KEY,
    entity_id TEXT NOT NULL REFERENCES entities(id) ON DELETE RESTRICT,
    claim_number INTEGER NOT NULL,
    claimant TEXT NOT NULL,
    title TEXT NOT NULL,
    claim_date TEXT NOT NULL,
    status TEXT NOT NULL DEFAULT 'draft' CHECK (status IN ('draft', 'submitted', 'approved', 'settled')),
    currency TEXT NOT NULL,
    total_functional_minor BIGINT NOT NULL DEFAULT 0,
    submitted_by TEXT NULL,
    submitted_at TEXT NULL,
    approved_by TEXT NULL,
    approved_at TEXT NULL,
    accrual_entry_id TEXT NULL REFERENCES journal_entries(id) ON DELETE RESTRICT,
    settlement_entry_id TEXT NULL REFERENCES journal_entries(id) ON DELETE RESTRICT,
    created_by TEXT NOT NULL,
    created_at TEXT NOT NULL,
    UNIQUE (entity_id, claim_number)
);

CREATE TABLE IF NOT EXISTS expense_claim_lines (
    id TEXT PRIMARY KEY,
    entity_id TEXT NOT NULL REFERENCES entities(id) ON DELETE RESTRICT,
    claim_id TEXT NOT NULL REFERENCES expense_claims(id) ON DELETE CASCADE,
    line_no INTEGER NOT NULL,
    expense_date TEXT NOT NULL,
    merchant TEXT NOT NULL,
    account_code TEXT NOT NULL,
    currency TEXT NOT NULL,
    amount_minor BIGINT NOT NULL CHECK (amount_minor > 0),
    fx_rate_nanos BIGINT NOT NULL CHECK (fx_rate_nanos > 0),
    fx_rate_date TEXT NOT NULL,
    fx_rate_source TEXT NOT NULL DEFAULT 'manual',
    functional_amount_minor BIGINT NOT NULL CHECK (functional_amount_minor > 0),
    business_purpose TEXT NOT NULL DEFAULT '',
    attendees_or_trip TEXT NOT NULL DEFAULT '',
    payment_method TEXT NOT NULL DEFAULT '',
    de_minimis_flag INTEGER NOT NULL DEFAULT 0 CHECK (de_minimis_flag IN (0, 1)),
    attachment_id TEXT NULL REFERENCES attachments(id) ON DELETE RESTRICT,
    UNIQUE (claim_id, line_no)
);
