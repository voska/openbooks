-- 0001_triggers.sql (SQLite): Database-level accounting safety invariants.

-- 1. Block direct insertion of a posted entry (entries must be staged as draft,
--    populated with >=2 balanced lines, then transitioned to posted in one tx).
CREATE TRIGGER IF NOT EXISTS trg_je_block_direct_post
BEFORE INSERT ON journal_entries
WHEN NEW.status = 'posted'
BEGIN
    SELECT RAISE(ABORT, 'invariant: insert journal entry as draft, add lines, then post');
END;

-- 2. Enforce double-entry balance and period locks when posting a journal entry.
CREATE TRIGGER IF NOT EXISTS trg_je_enforce_post_invariants
BEFORE UPDATE ON journal_entries
WHEN OLD.status != 'posted' AND NEW.status = 'posted'
BEGIN
    -- Must have at least 2 lines.
    SELECT RAISE(ABORT, 'invariant: posted journal entry requires at least 2 lines')
    WHERE (SELECT COUNT(*) FROM journal_lines WHERE journal_entry_id = NEW.id) < 2;

    -- All lines must belong to the same entity as the parent entry.
    SELECT RAISE(ABORT, 'invariant: journal line entity mismatch')
    WHERE EXISTS (
        SELECT 1 FROM journal_lines
        WHERE journal_entry_id = NEW.id AND entity_id != NEW.entity_id
    );

    -- Functional-currency debits must strictly equal functional-currency credits (> 0).
    SELECT RAISE(ABORT, 'invariant: unbalanced functional debits and credits')
    WHERE COALESCE((SELECT SUM(functional_amount_minor) FROM journal_lines WHERE journal_entry_id = NEW.id AND direction = 'debit'), 0) <= 0
       OR COALESCE((SELECT SUM(functional_amount_minor) FROM journal_lines WHERE journal_entry_id = NEW.id AND direction = 'debit'), 0)
          != COALESCE((SELECT SUM(functional_amount_minor) FROM journal_lines WHERE journal_entry_id = NEW.id AND direction = 'credit'), 0);

    -- Single-currency entries must also balance in native currency minor units.
    SELECT RAISE(ABORT, 'invariant: unbalanced native currency debits and credits')
    WHERE (SELECT COUNT(DISTINCT currency) FROM journal_lines WHERE journal_entry_id = NEW.id) = 1
      AND COALESCE((SELECT SUM(amount_minor) FROM journal_lines WHERE journal_entry_id = NEW.id AND direction = 'debit'), 0)
          != COALESCE((SELECT SUM(amount_minor) FROM journal_lines WHERE journal_entry_id = NEW.id AND direction = 'credit'), 0);

    -- Period lock guard: hard_close blocks all postings; soft_close allows only is_adjusting=1.
    SELECT RAISE(ABORT, 'invariant: period is locked')
    WHERE EXISTS (
        SELECT 1 FROM period_locks pl
        WHERE pl.entity_id = NEW.entity_id
          AND pl.reopened_at IS NULL
          AND pl.lock_through_date >= NEW.entry_date
          AND (pl.mode = 'hard_close' OR (pl.mode = 'soft_close' AND NEW.is_adjusting != 1))
    );
END;

-- 3. Posted journal entries are strictly immutable (append-only; correct via reversal).
CREATE TRIGGER IF NOT EXISTS trg_je_immutable_update
BEFORE UPDATE ON journal_entries
WHEN OLD.status = 'posted'
BEGIN
    SELECT RAISE(ABORT, 'invariant: posted journal entries are immutable');
END;

CREATE TRIGGER IF NOT EXISTS trg_je_immutable_delete
BEFORE DELETE ON journal_entries
WHEN OLD.status = 'posted'
BEGIN
    SELECT RAISE(ABORT, 'invariant: posted journal entries cannot be deleted');
END;

-- 4. Journal lines of posted entries cannot be added, deleted, or mutated in financial fields.
CREATE TRIGGER IF NOT EXISTS trg_jl_no_insert_posted
BEFORE INSERT ON journal_lines
WHEN EXISTS (SELECT 1 FROM journal_entries WHERE id = NEW.journal_entry_id AND status = 'posted')
BEGIN
    SELECT RAISE(ABORT, 'invariant: cannot add lines to a posted journal entry');
END;

CREATE TRIGGER IF NOT EXISTS trg_jl_immutable_update
BEFORE UPDATE ON journal_lines
WHEN EXISTS (SELECT 1 FROM journal_entries WHERE id = OLD.journal_entry_id AND status = 'posted')
 AND (
    OLD.id IS NOT NEW.id
    OR OLD.entity_id IS NOT NEW.entity_id
    OR OLD.journal_entry_id IS NOT NEW.journal_entry_id
    OR OLD.line_no IS NOT NEW.line_no
    OR OLD.account_id IS NOT NEW.account_id
    OR OLD.direction IS NOT NEW.direction
    OR OLD.currency IS NOT NEW.currency
    OR OLD.amount_minor IS NOT NEW.amount_minor
    OR OLD.fx_rate_nanos IS NOT NEW.fx_rate_nanos
    OR OLD.fx_rate_date IS NOT NEW.fx_rate_date
    OR OLD.fx_rate_source IS NOT NEW.fx_rate_source
    OR OLD.functional_amount_minor IS NOT NEW.functional_amount_minor
 )
BEGIN
    SELECT RAISE(ABORT, 'invariant: posted journal line financial fields are immutable');
END;

CREATE TRIGGER IF NOT EXISTS trg_jl_immutable_delete
BEFORE DELETE ON journal_lines
WHEN EXISTS (SELECT 1 FROM journal_entries WHERE id = OLD.journal_entry_id AND status = 'posted')
BEGIN
    SELECT RAISE(ABORT, 'invariant: posted journal lines cannot be deleted');
END;

-- 5. Tamper-evident hash-chained audit_events (append-only, monotonic seq, linked head hash).
CREATE TRIGGER IF NOT EXISTS trg_audit_chain_insert
BEFORE INSERT ON audit_events
BEGIN
    SELECT RAISE(ABORT, 'invariant: audit_events seq must increment monotonically')
    WHERE NEW.seq != COALESCE((SELECT MAX(seq) FROM audit_events), 0) + 1;

    SELECT RAISE(ABORT, 'invariant: audit_events prev_hash must match chain head')
    WHERE NEW.prev_hash != COALESCE(
        (SELECT row_hash FROM audit_events ORDER BY seq DESC LIMIT 1),
        '0000000000000000000000000000000000000000000000000000000000000000'
    );
END;

CREATE TRIGGER IF NOT EXISTS trg_audit_immutable_update
BEFORE UPDATE ON audit_events
BEGIN
    SELECT RAISE(ABORT, 'invariant: audit_events are append-only');
END;

CREATE TRIGGER IF NOT EXISTS trg_audit_immutable_delete
BEFORE DELETE ON audit_events
BEGIN
    SELECT RAISE(ABORT, 'invariant: audit_events cannot be deleted');
END;
