-- 0002_auth_dimensions.sql: Dimensions (Classes/Departments/Projects),
-- Scoped RBAC API tokens, Proposal workflow, Entity policies, and Idempotency keys.

CREATE TABLE IF NOT EXISTS dimensions (
    id TEXT PRIMARY KEY,
    entity_id TEXT NOT NULL REFERENCES entities(id) ON DELETE RESTRICT,
    slug TEXT NOT NULL,
    name TEXT NOT NULL,
    created_at TEXT NOT NULL,
    UNIQUE (entity_id, slug)
);

CREATE TABLE IF NOT EXISTS dimension_values (
    id TEXT PRIMARY KEY,
    entity_id TEXT NOT NULL REFERENCES entities(id) ON DELETE RESTRICT,
    dimension_id TEXT NOT NULL REFERENCES dimensions(id) ON DELETE RESTRICT,
    code TEXT NOT NULL,
    name TEXT NOT NULL,
    is_active INTEGER NOT NULL DEFAULT 1 CHECK (is_active IN (0, 1)),
    created_at TEXT NOT NULL,
    UNIQUE (dimension_id, code)
);

CREATE TABLE IF NOT EXISTS journal_line_dimensions (
    journal_line_id TEXT NOT NULL REFERENCES journal_lines(id) ON DELETE CASCADE,
    dimension_value_id TEXT NOT NULL REFERENCES dimension_values(id) ON DELETE RESTRICT,
    PRIMARY KEY (journal_line_id, dimension_value_id)
);

CREATE TABLE IF NOT EXISTS api_tokens (
    id TEXT PRIMARY KEY,
    label TEXT NOT NULL,
    token_prefix TEXT NOT NULL,
    token_hash TEXT NOT NULL UNIQUE,
    role TEXT NOT NULL CHECK (role IN ('owner', 'accountant', 'bookkeeper', 'agent_proposer', 'read_only')),
    pack TEXT NOT NULL DEFAULT 'all',
    entity_scope_json TEXT NOT NULL DEFAULT '[]',
    created_by TEXT NOT NULL,
    created_at TEXT NOT NULL,
    expires_at TEXT NULL,
    revoked_at TEXT NULL,
    last_used_at TEXT NULL
);

CREATE INDEX IF NOT EXISTS idx_api_tokens_hash ON api_tokens(token_hash);

CREATE TABLE IF NOT EXISTS proposals (
    id TEXT PRIMARY KEY,
    entity_id TEXT NOT NULL REFERENCES entities(id) ON DELETE RESTRICT,
    kind TEXT NOT NULL CHECK (kind IN ('journal_entry')),
    status TEXT NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'approved', 'rejected')),
    payload_json TEXT NOT NULL,
    proposer_id TEXT NOT NULL,
    proposer_role TEXT NOT NULL,
    proposed_at TEXT NOT NULL,
    reviewer_id TEXT NULL,
    reviewer_role TEXT NULL,
    review_note TEXT NULL,
    resolved_at TEXT NULL,
    posted_entry_id TEXT NULL REFERENCES journal_entries(id) ON DELETE RESTRICT
);

CREATE INDEX IF NOT EXISTS idx_proposals_entity_status ON proposals(entity_id, status);

CREATE TABLE IF NOT EXISTS entity_policies (
    entity_id TEXT PRIMARY KEY REFERENCES entities(id) ON DELETE RESTRICT,
    max_auto_post_minor BIGINT NOT NULL DEFAULT 0 CHECK (max_auto_post_minor >= 0),
    require_proposal_for_agents INTEGER NOT NULL DEFAULT 1 CHECK (require_proposal_for_agents IN (0, 1)),
    updated_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS idempotency_keys (
    entity_id TEXT NOT NULL REFERENCES entities(id) ON DELETE RESTRICT,
    idem_key TEXT NOT NULL,
    request_hash TEXT NOT NULL,
    resource_type TEXT NOT NULL,
    resource_id TEXT NOT NULL,
    created_at TEXT NOT NULL,
    PRIMARY KEY (entity_id, idem_key)
);
