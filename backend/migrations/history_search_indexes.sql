-- Optional PostgreSQL substring search. Install pg_trgm in this database first.
-- Run after partition migration, in a maintenance window, with psql -1.
CREATE INDEX IF NOT EXISTS ageui_history_name_trgm
    ON ageui_history_job USING gin(name_search gin_trgm_ops);
CREATE INDEX IF NOT EXISTS ageui_history_id_trgm
    ON ageui_history_job USING gin((job_id::text) gin_trgm_ops);
ANALYZE ageui_history_job;
