CREATE UNIQUE INDEX idx_journal_entries_reverses_entry_id
    ON journal_entries(reverses_entry_id)
    WHERE reverses_entry_id IS NOT NULL;
