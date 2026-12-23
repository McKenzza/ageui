CREATE TABLE IF NOT EXISTS ageui_history_rollup_state (
    cluster text PRIMARY KEY, tracked bigint NOT NULL, seeded boolean NOT NULL
);
CREATE TABLE IF NOT EXISTS ageui_history_pending (
    cluster text NOT NULL, hour_start bigint NOT NULL, revision bigint NOT NULL,
    PRIMARY KEY (cluster,hour_start)
);
-- Quarter hours preserve local date boundaries, even in zones like Kathmandu.
CREATE TABLE IF NOT EXISTS ageui_history_rollup (
    cluster text NOT NULL, grain text NOT NULL, started bigint NOT NULL,
    owner_name text NOT NULL, queue_name text NOT NULL, node_name text NOT NULL,
    jobs bigint NOT NULL, failed bigint NOT NULL, executions bigint NOT NULL,
    runtime_seconds double precision, cpu_seconds double precision,
    slot_seconds double precision, wait_seconds double precision, wait_count bigint NOT NULL,
    peak_vmem double precision,
    PRIMARY KEY (cluster,grain,started,owner_name,queue_name,node_name)
);
CREATE INDEX IF NOT EXISTS ageui_history_rollup_owner
    ON ageui_history_rollup(cluster,owner_name,grain,started);

-- Published together with rollups. A retry can invalidate several months.
CREATE TABLE IF NOT EXISTS ageui_history_month_revision (
    cluster text NOT NULL, month_start bigint NOT NULL, revision bigint NOT NULL,
    PRIMARY KEY (cluster,month_start)
);
