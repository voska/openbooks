-- 0001_triggers.sql (PostgreSQL): Database-level accounting safety invariants.

CREATE OR REPLACE FUNCTION fn_je_block_direct_post() RETURNS TRIGGER AS $$
BEGIN
    IF NEW.status = 'posted' THEN
        RAISE EXCEPTION 'invariant: insert journal entry as draft, add lines, then post';
    END IF;
    RETURN NEW;
END;
$$ LANGUAGE plpgsql;

DROP TRIGGER IF EXISTS trg_je_block_direct_post ON journal_entries;
CREATE TRIGGER trg_je_block_direct_post
BEFORE INSERT ON journal_entries
FOR EACH ROW EXECUTE FUNCTION fn_je_block_direct_post();

CREATE OR REPLACE FUNCTION fn_je_enforce_post_and_immutability() RETURNS TRIGGER AS $$
DECLARE
    v_line_count BIGINT;
    v_func_debit BIGINT;
    v_func_credit BIGINT;
    v_curr_count BIGINT;
    v_nat_debit BIGINT;
    v_nat_credit BIGINT;
    v_mismatch BIGINT;
    v_locked BOOLEAN;
BEGIN
    IF OLD.status = 'posted' THEN
        RAISE EXCEPTION 'invariant: posted journal entries are immutable';
    END IF;

    IF OLD.status <> 'posted' AND NEW.status = 'posted' THEN
        SELECT COUNT(*) INTO v_line_count FROM journal_lines WHERE journal_entry_id = NEW.id;
        IF v_line_count < 2 THEN
            RAISE EXCEPTION 'invariant: posted journal entry requires at least 2 lines';
        END IF;

        SELECT COUNT(*) INTO v_mismatch FROM journal_lines
        WHERE journal_entry_id = NEW.id AND entity_id <> NEW.entity_id;
        IF v_mismatch > 0 THEN
            RAISE EXCEPTION 'invariant: journal line entity mismatch';
        END IF;

        SELECT
            COALESCE(SUM(CASE WHEN direction = 'debit' THEN functional_amount_minor ELSE 0 END), 0),
            COALESCE(SUM(CASE WHEN direction = 'credit' THEN functional_amount_minor ELSE 0 END), 0),
            COUNT(DISTINCT currency),
            COALESCE(SUM(CASE WHEN direction = 'debit' THEN amount_minor ELSE 0 END), 0),
            COALESCE(SUM(CASE WHEN direction = 'credit' THEN amount_minor ELSE 0 END), 0)
        INTO v_func_debit, v_func_credit, v_curr_count, v_nat_debit, v_nat_credit
        FROM journal_lines
        WHERE journal_entry_id = NEW.id;

        IF v_func_debit <= 0 OR v_func_debit <> v_func_credit THEN
            RAISE EXCEPTION 'invariant: unbalanced functional debits and credits';
        END IF;

        IF v_curr_count = 1 AND v_nat_debit <> v_nat_credit THEN
            RAISE EXCEPTION 'invariant: unbalanced native currency debits and credits';
        END IF;

        SELECT EXISTS (
            SELECT 1 FROM period_locks pl
            WHERE pl.entity_id = NEW.entity_id
              AND pl.reopened_at IS NULL
              AND pl.lock_through_date >= NEW.entry_date
              AND (pl.mode = 'hard_close' OR (pl.mode = 'soft_close' AND NEW.is_adjusting <> 1))
        ) INTO v_locked;

        IF v_locked THEN
            RAISE EXCEPTION 'invariant: period is locked';
        END IF;
    END IF;

    RETURN NEW;
END;
$$ LANGUAGE plpgsql;

DROP TRIGGER IF EXISTS trg_je_enforce_post_and_immutability ON journal_entries;
CREATE TRIGGER trg_je_enforce_post_and_immutability
BEFORE UPDATE ON journal_entries
FOR EACH ROW EXECUTE FUNCTION fn_je_enforce_post_and_immutability();

CREATE OR REPLACE FUNCTION fn_je_immutable_delete() RETURNS TRIGGER AS $$
BEGIN
    IF OLD.status = 'posted' THEN
        RAISE EXCEPTION 'invariant: posted journal entries cannot be deleted';
    END IF;
    RETURN OLD;
END;
$$ LANGUAGE plpgsql;

DROP TRIGGER IF EXISTS trg_je_immutable_delete ON journal_entries;
CREATE TRIGGER trg_je_immutable_delete
BEFORE DELETE ON journal_entries
FOR EACH ROW EXECUTE FUNCTION fn_je_immutable_delete();

CREATE OR REPLACE FUNCTION fn_jl_guard() RETURNS TRIGGER AS $$
DECLARE
    v_parent_status TEXT;
BEGIN
    IF TG_OP = 'INSERT' THEN
        SELECT status INTO v_parent_status FROM journal_entries WHERE id = NEW.journal_entry_id;
        IF v_parent_status = 'posted' THEN
            RAISE EXCEPTION 'invariant: cannot add lines to a posted journal entry';
        END IF;
        RETURN NEW;
    ELSIF TG_OP = 'DELETE' THEN
        SELECT status INTO v_parent_status FROM journal_entries WHERE id = OLD.journal_entry_id;
        IF v_parent_status = 'posted' THEN
            RAISE EXCEPTION 'invariant: posted journal lines cannot be deleted';
        END IF;
        RETURN OLD;
    ELSIF TG_OP = 'UPDATE' THEN
        SELECT status INTO v_parent_status FROM journal_entries WHERE id = OLD.journal_entry_id;
        IF v_parent_status = 'posted' AND (
            OLD.id IS DISTINCT FROM NEW.id
            OR OLD.entity_id IS DISTINCT FROM NEW.entity_id
            OR OLD.journal_entry_id IS DISTINCT FROM NEW.journal_entry_id
            OR OLD.line_no IS DISTINCT FROM NEW.line_no
            OR OLD.account_id IS DISTINCT FROM NEW.account_id
            OR OLD.direction IS DISTINCT FROM NEW.direction
            OR OLD.currency IS DISTINCT FROM NEW.currency
            OR OLD.amount_minor IS DISTINCT FROM NEW.amount_minor
            OR OLD.fx_rate_nanos IS DISTINCT FROM NEW.fx_rate_nanos
            OR OLD.fx_rate_date IS DISTINCT FROM NEW.fx_rate_date
            OR OLD.fx_rate_source IS DISTINCT FROM NEW.fx_rate_source
            OR OLD.functional_amount_minor IS DISTINCT FROM NEW.functional_amount_minor
        ) THEN
            RAISE EXCEPTION 'invariant: posted journal line financial fields are immutable';
        END IF;
        RETURN NEW;
    END IF;
    RETURN NEW;
END;
$$ LANGUAGE plpgsql;

DROP TRIGGER IF EXISTS trg_jl_guard ON journal_lines;
CREATE TRIGGER trg_jl_guard
BEFORE INSERT OR UPDATE OR DELETE ON journal_lines
FOR EACH ROW EXECUTE FUNCTION fn_jl_guard();

CREATE OR REPLACE FUNCTION fn_audit_chain_insert() RETURNS TRIGGER AS $$
DECLARE
    v_next_seq BIGINT;
    v_head_hash TEXT;
BEGIN
    SELECT COALESCE(MAX(seq), 0) + 1 INTO v_next_seq FROM audit_events;
    IF NEW.seq <> v_next_seq THEN
        RAISE EXCEPTION 'invariant: audit_events seq must increment monotonically';
    END IF;

    SELECT row_hash INTO v_head_hash FROM audit_events ORDER BY seq DESC LIMIT 1;
    IF v_head_hash IS NULL THEN
        v_head_hash := '0000000000000000000000000000000000000000000000000000000000000000';
    END IF;
    IF NEW.prev_hash <> v_head_hash THEN
        RAISE EXCEPTION 'invariant: audit_events prev_hash must match chain head';
    END IF;

    RETURN NEW;
END;
$$ LANGUAGE plpgsql;

DROP TRIGGER IF EXISTS trg_audit_chain_insert ON audit_events;
CREATE TRIGGER trg_audit_chain_insert
BEFORE INSERT ON audit_events
FOR EACH ROW EXECUTE FUNCTION fn_audit_chain_insert();

CREATE OR REPLACE FUNCTION fn_audit_immutable() RETURNS TRIGGER AS $$
BEGIN
    RAISE EXCEPTION 'invariant: audit_events are append-only';
END;
$$ LANGUAGE plpgsql;

DROP TRIGGER IF EXISTS trg_audit_immutable ON audit_events;
CREATE TRIGGER trg_audit_immutable
BEFORE UPDATE OR DELETE ON audit_events
FOR EACH ROW EXECUTE FUNCTION fn_audit_immutable();
