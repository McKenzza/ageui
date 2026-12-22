-- Stop all writers first. Run with psql -v ON_ERROR_STOP=1 -1 -f ...
-- This block is also used to bootstrap an empty database.
DO $migration$
DECLARE
    migrate boolean;
    month_start timestamp;
    first_second bigint;
    next_second bigint;
    parent_name text;
BEGIN
    PERFORM pg_advisory_xact_lock(1741926042, 1);
    IF EXISTS (SELECT FROM pg_partitioned_table WHERE partrelid = to_regclass('ageui_history_job')) THEN
        RETURN;
    END IF;
    migrate := to_regclass('ageui_history_job') IS NOT NULL;
    IF migrate THEN
        LOCK TABLE ageui_history_job, ageui_history_execution IN ACCESS EXCLUSIVE MODE;
        ALTER TABLE ageui_history_execution ADD COLUMN IF NOT EXISTS raw_record bytea;
        ALTER TABLE ageui_history_execution RENAME TO ageui_history_execution_legacy;
        ALTER TABLE ageui_history_job RENAME TO ageui_history_job_legacy;
        -- Free the names used by optional cluster-wide indexes.
        ALTER INDEX IF EXISTS ageui_history_cluster_ended RENAME TO ageui_history_cluster_ended_legacy;
        ALTER INDEX IF EXISTS ageui_history_cluster_id RENAME TO ageui_history_cluster_id_legacy;
        ALTER INDEX IF EXISTS ageui_history_cluster_failed_id RENAME TO ageui_history_cluster_failed_id_legacy;
    END IF;

    CREATE TABLE ageui_history_execution (
        cluster text NOT NULL, position bigint NOT NULL, owner_name text NOT NULL,
        job_id bigint NOT NULL, submitted bigint NOT NULL, ended bigint NOT NULL,
        block_path text NOT NULL, record_offset bigint NOT NULL, record_length bigint NOT NULL,
        raw_record bytea, PRIMARY KEY (cluster,position,ended)
    ) PARTITION BY RANGE (ended);
    CREATE INDEX ageui_history_execution_lookup
        ON ageui_history_execution(cluster,owner_name,job_id,submitted,ended DESC,position DESC);

    CREATE TABLE ageui_history_job (
        cluster text NOT NULL, owner_name text NOT NULL, job_id bigint NOT NULL,
        submitted bigint NOT NULL, ended bigint NOT NULL, version_at bigint NOT NULL,
        valid_until bigint, name_search text NOT NULL, queue_search text NOT NULL,
        node_search text NOT NULL, failed boolean NOT NULL, payload text NOT NULL,
        PRIMARY KEY (cluster,owner_name,job_id,submitted,version_at,ended)
    ) PARTITION BY RANGE (ended);
    CREATE INDEX ageui_history_job_month_page
        ON ageui_history_job(cluster,owner_name,ended DESC,job_id DESC,submitted DESC);
    CREATE UNIQUE INDEX ageui_history_job_month_current
        ON ageui_history_job(cluster,owner_name,job_id,submitted,ended) WHERE valid_until IS NULL;

    -- The latest completion can move between months on a retry.
    CREATE TABLE ageui_history_job_head (
        cluster text NOT NULL, owner_name text NOT NULL, job_id bigint NOT NULL,
        submitted bigint NOT NULL, ended bigint NOT NULL, first_ended bigint NOT NULL,
        PRIMARY KEY (cluster,owner_name,job_id,submitted)
    );
    IF NOT migrate THEN
        RETURN;
    END IF;

    FOR month_start IN
        SELECT DISTINCT date_trunc('month', to_timestamp(ended) AT TIME ZONE 'UTC')
        FROM ageui_history_execution_legacy
        UNION
        SELECT DISTINCT date_trunc('month', to_timestamp(ended) AT TIME ZONE 'UTC')
        FROM ageui_history_job_legacy
    LOOP
        first_second := extract(epoch FROM month_start);
        next_second := extract(epoch FROM month_start + interval '1 month');
        FOREACH parent_name IN ARRAY ARRAY['ageui_history_execution','ageui_history_job'] LOOP
            EXECUTE format('CREATE TABLE %I PARTITION OF %I FOR VALUES FROM (%s) TO (%s)',
                parent_name || '_' || to_char(month_start,'YYYY_MM'),parent_name,first_second,next_second);
        END LOOP;
    END LOOP;

    INSERT INTO ageui_history_execution
        SELECT cluster,position,owner_name,job_id,submitted,ended,block_path,record_offset,record_length,raw_record
        FROM ageui_history_execution_legacy;
    INSERT INTO ageui_history_job
        SELECT cluster,owner_name,job_id,submitted,ended,version_at,valid_until,name_search,queue_search,node_search,failed,payload
        FROM ageui_history_job_legacy;
    INSERT INTO ageui_history_job_head
        SELECT cluster,owner_name,job_id,submitted,max(ended),min(ended)
        FROM ageui_history_execution_legacy GROUP BY cluster,owner_name,job_id,submitted;
    IF EXISTS (
        SELECT FROM (SELECT * FROM ageui_history_job_legacy WHERE valid_until IS NULL) j
        FULL JOIN ageui_history_job_head h USING (cluster,owner_name,job_id,submitted)
        WHERE j.ended IS DISTINCT FROM h.ended
    ) THEN
        RAISE EXCEPTION 'History job and execution indexes disagree';
    END IF;
    ANALYZE ageui_history_execution;
    ANALYZE ageui_history_job;
    ANALYZE ageui_history_job_head;
END
$migration$;
