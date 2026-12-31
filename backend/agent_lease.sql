CREATE TABLE IF NOT EXISTS ageui_collector_lease (
    cluster_id text NOT NULL,
    cell text NOT NULL,
    holder text NOT NULL,
    expires_at timestamptz NOT NULL,
    PRIMARY KEY (cluster_id, cell)
);
