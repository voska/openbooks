-- 0004_subledger_tax_rules.sql:
-- Unified counterparties (encrypted TIN), commercial documents (estimates, invoices,
-- bills, credit notes, vendor credits), payments + allocations with realized FX gain/loss,
-- and tax-year-versioned statutory thresholds (e.g., 2025 $600 vs 2026 $2,000 1099-NEC).

CREATE TABLE IF NOT EXISTS counterparties (
    id TEXT PRIMARY KEY,
    entity_id TEXT NOT NULL REFERENCES entities(id) ON DELETE RESTRICT,
    code TEXT NOT NULL,
    name TEXT NOT NULL,
    email TEXT NOT NULL DEFAULT '',
    is_customer INTEGER NOT NULL DEFAULT 0 CHECK (is_customer IN (0, 1)),
    is_vendor INTEGER NOT NULL DEFAULT 0 CHECK (is_vendor IN (0, 1)),
    is_owner INTEGER NOT NULL DEFAULT 0 CHECK (is_owner IN (0, 1)),
    is_employee INTEGER NOT NULL DEFAULT 0 CHECK (is_employee IN (0, 1)),
    default_currency TEXT NOT NULL DEFAULT 'USD',
    payment_terms_days INTEGER NOT NULL DEFAULT 30 CHECK (payment_terms_days >= 0),
    is_1099_eligible INTEGER NOT NULL DEFAULT 0 CHECK (is_1099_eligible IN (0, 1)),
    tax_classification TEXT NOT NULL DEFAULT 'other',
    w9_status TEXT NOT NULL DEFAULT 'missing' CHECK (w9_status IN ('missing', 'requested', 'received', 'exempt')),
    encrypted_tin_blob TEXT NULL,
    is_active INTEGER NOT NULL DEFAULT 1 CHECK (is_active IN (0, 1)),
    created_at TEXT NOT NULL,
    UNIQUE (entity_id, code)
);

CREATE TABLE IF NOT EXISTS documents (
    id TEXT PRIMARY KEY,
    entity_id TEXT NOT NULL REFERENCES entities(id) ON DELETE RESTRICT,
    doc_type TEXT NOT NULL CHECK (doc_type IN ('estimate', 'invoice', 'credit_note', 'bill', 'vendor_credit')),
    doc_number TEXT NOT NULL,
    counterparty_id TEXT NOT NULL REFERENCES counterparties(id) ON DELETE RESTRICT,
    status TEXT NOT NULL DEFAULT 'draft' CHECK (status IN ('draft', 'issued', 'partial', 'paid', 'void')),
    issue_date TEXT NOT NULL,
    due_date TEXT NOT NULL,
    currency TEXT NOT NULL,
    fx_rate_nanos BIGINT NOT NULL DEFAULT 1000000000 CHECK (fx_rate_nanos > 0),
    fx_rate_date TEXT NOT NULL,
    subtotal_minor BIGINT NOT NULL DEFAULT 0,
    tax_minor BIGINT NOT NULL DEFAULT 0,
    total_minor BIGINT NOT NULL DEFAULT 0 CHECK (total_minor >= 0),
    functional_total_minor BIGINT NOT NULL DEFAULT 0 CHECK (functional_total_minor >= 0),
    memo TEXT NOT NULL DEFAULT '',
    posted_entry_id TEXT NULL REFERENCES journal_entries(id) ON DELETE RESTRICT,
    void_entry_id TEXT NULL REFERENCES journal_entries(id) ON DELETE RESTRICT,
    created_by TEXT NOT NULL,
    created_at TEXT NOT NULL,
    UNIQUE (entity_id, doc_type, doc_number)
);

CREATE INDEX IF NOT EXISTS idx_documents_entity_type_status ON documents(entity_id, doc_type, status);

CREATE TABLE IF NOT EXISTS document_lines (
    id TEXT PRIMARY KEY,
    document_id TEXT NOT NULL REFERENCES documents(id) ON DELETE CASCADE,
    line_no INTEGER NOT NULL,
    account_code TEXT NOT NULL,
    description TEXT NOT NULL,
    quantity_millis BIGINT NOT NULL DEFAULT 1000 CHECK (quantity_millis > 0),
    unit_price_minor BIGINT NOT NULL CHECK (unit_price_minor >= 0),
    amount_minor BIGINT NOT NULL CHECK (amount_minor > 0),
    functional_amount_minor BIGINT NOT NULL CHECK (functional_amount_minor > 0),
    tax_minor BIGINT NOT NULL DEFAULT 0 CHECK (tax_minor >= 0),
    UNIQUE (document_id, line_no)
);

CREATE TABLE IF NOT EXISTS payments (
    id TEXT PRIMARY KEY,
    entity_id TEXT NOT NULL REFERENCES entities(id) ON DELETE RESTRICT,
    direction TEXT NOT NULL CHECK (direction IN ('inflow', 'outflow')),
    counterparty_id TEXT NOT NULL REFERENCES counterparties(id) ON DELETE RESTRICT,
    bank_account_code TEXT NOT NULL,
    payment_date TEXT NOT NULL,
    payment_method TEXT NOT NULL CHECK (payment_method IN ('ach', 'wire', 'check', 'card', 'stripe', 'paypal', 'airwallex', 'cash')),
    currency TEXT NOT NULL,
    amount_minor BIGINT NOT NULL CHECK (amount_minor > 0),
    fx_rate_nanos BIGINT NOT NULL DEFAULT 1000000000 CHECK (fx_rate_nanos > 0),
    functional_amount_minor BIGINT NOT NULL CHECK (functional_amount_minor > 0),
    reference TEXT NOT NULL DEFAULT '',
    memo TEXT NOT NULL DEFAULT '',
    journal_entry_id TEXT NOT NULL REFERENCES journal_entries(id) ON DELETE RESTRICT,
    created_by TEXT NOT NULL,
    created_at TEXT NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_payments_entity_date ON payments(entity_id, payment_date);

CREATE TABLE IF NOT EXISTS allocations (
    id TEXT PRIMARY KEY,
    entity_id TEXT NOT NULL REFERENCES entities(id) ON DELETE RESTRICT,
    payment_id TEXT NULL REFERENCES payments(id) ON DELETE RESTRICT,
    credit_document_id TEXT NULL REFERENCES documents(id) ON DELETE RESTRICT,
    document_id TEXT NOT NULL REFERENCES documents(id) ON DELETE RESTRICT,
    allocation_date TEXT NOT NULL,
    allocated_native_minor BIGINT NOT NULL CHECK (allocated_native_minor > 0),
    allocated_functional_minor BIGINT NOT NULL CHECK (allocated_functional_minor > 0),
    realized_fx_gain_loss_minor BIGINT NOT NULL DEFAULT 0,
    created_at TEXT NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_allocations_doc ON allocations(document_id, allocation_date);
CREATE INDEX IF NOT EXISTS idx_allocations_entity_date ON allocations(entity_id, allocation_date);

CREATE TABLE IF NOT EXISTS tax_rules (
    tax_year INTEGER NOT NULL,
    rule_key TEXT NOT NULL,
    value_minor BIGINT NOT NULL,
    citation TEXT NOT NULL,
    PRIMARY KEY (tax_year, rule_key)
);

-- Seed statutory US IRS thresholds (idempotent across SQLite and PostgreSQL).
INSERT INTO tax_rules (tax_year, rule_key, value_minor, citation)
SELECT 2025, '1099_nec_threshold', 60000, 'IRC §6041A (2025 $600 threshold)'
WHERE NOT EXISTS (SELECT 1 FROM tax_rules WHERE tax_year = 2025 AND rule_key = '1099_nec_threshold');

INSERT INTO tax_rules (tax_year, rule_key, value_minor, citation)
SELECT 2025, '1099_misc_threshold', 60000, 'IRC §6041 (2025 $600 threshold)'
WHERE NOT EXISTS (SELECT 1 FROM tax_rules WHERE tax_year = 2025 AND rule_key = '1099_misc_threshold');

INSERT INTO tax_rules (tax_year, rule_key, value_minor, citation)
SELECT 2026, '1099_nec_threshold', 200000, 'OBBBA §70433 (2026 $2,000 threshold)'
WHERE NOT EXISTS (SELECT 1 FROM tax_rules WHERE tax_year = 2026 AND rule_key = '1099_nec_threshold');

INSERT INTO tax_rules (tax_year, rule_key, value_minor, citation)
SELECT 2026, '1099_misc_threshold', 200000, 'OBBBA §70433 (2026 $2,000 threshold)'
WHERE NOT EXISTS (SELECT 1 FROM tax_rules WHERE tax_year = 2026 AND rule_key = '1099_misc_threshold');

INSERT INTO tax_rules (tax_year, rule_key, value_minor, citation)
SELECT 2026, '1099_royalties_threshold', 1000, 'IRC §6050N ($10 royalties threshold)'
WHERE NOT EXISTS (SELECT 1 FROM tax_rules WHERE tax_year = 2026 AND rule_key = '1099_royalties_threshold');

INSERT INTO tax_rules (tax_year, rule_key, value_minor, citation)
SELECT 2026, 'de_minimis_safe_harbor', 250000, 'Treas. Reg. §1.263(a)-1(f) ($2,500 safe harbor)'
WHERE NOT EXISTS (SELECT 1 FROM tax_rules WHERE tax_year = 2026 AND rule_key = 'de_minimis_safe_harbor');
