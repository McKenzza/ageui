-- Optional PostgreSQL indexes for exact queue/node filters and ID sorting.
-- Run after partition migration, in a maintenance window, with psql -1.
CREATE INDEX IF NOT EXISTS ageui_history_queue_id
    ON ageui_history_job(cluster,queue_search,job_id DESC,submitted DESC,owner_name DESC);
CREATE INDEX IF NOT EXISTS ageui_history_node_id
    ON ageui_history_job(cluster,node_search,job_id DESC,submitted DESC,owner_name DESC);
ANALYZE ageui_history_job;
