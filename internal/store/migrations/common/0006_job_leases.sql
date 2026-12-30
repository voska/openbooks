-- 0006_job_leases.sql:
-- Portable DB-leased background job coordination for hosted multi-replica deployments
-- (automatic bank feed syncs, schedule runners, FX rate refreshes).

CREATE TABLE IF NOT EXISTS job_leases (
    job_name TEXT PRIMARY KEY,
    holder_id TEXT NOT NULL,
    leased_until TEXT NOT NULL,
    updated_at TEXT NOT NULL
);
