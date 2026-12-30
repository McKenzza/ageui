package main

import (
	"context"
	"database/sql"
	"errors"

	"github.com/lib/pq"
)

// Older PostgreSQL indexes point to gzip files. Reconstruct only missing
// records from the append-only source, without replaying the daily totals.
// Committed batches survive a restart and are skipped on the next pass.
func (a *historyArchive) backfillPostgres(ctx context.Context, file accountingHandle, cp archiveCheckpoint) error {
	var after int64 = -1
	for {
		rows, err := a.workerDB().QueryContext(ctx, `SELECT position,record_length,owner_name,job_id,submitted,ended
    FROM ageui_history_execution WHERE cluster=$1 AND position>$2 AND raw_record IS NULL
    ORDER BY position LIMIT 4096`, a.cluster, after)
		if err != nil {
			return err
		}
		var batch []archivedExecution
		var size int64
		for size < archiveBatchBytes && rows.Next() {
			var row archivedExecution
			if err = rows.Scan(&row.position, &row.length, &row.owner, &row.job.ID, &row.job.Submitted, &row.job.Ended); err != nil {
				rows.Close()
				return err
			}
			if row.length <= 0 || row.length > maxAccountingRecord || row.position >= cp.offset-row.length {
				rows.Close()
				return errors.New("invalid execution bounds in PostgreSQL history")
			}
			size += row.length + 1
			batch = append(batch, row)
		}
		if err = rows.Close(); err != nil {
			return err
		}
		if err = rows.Err(); err != nil {
			return err
		}
		if len(batch) == 0 {
			break
		}
		for i := range batch {
			row := &batch[i]
			rec := accountingRecord{offset: row.position, size: int32(row.length), key: row.job.key()}
			text, job, err := readIndexedJob(file, rec, row.owner)
			if err != nil {
				return err
			}
			if job.Ended != row.job.Ended || !validArchiveRecord([]byte(text)) {
				return errors.New("accounting differs from PostgreSQL history")
			}
			row.raw = []byte(text + "\n")
		}
		if err = a.storeBackfill(ctx, batch); err != nil {
			return err
		}
		last := batch[len(batch)-1]
		after = last.position
		a.updateStatus(archiveCheckpoint{offset: after + last.length + 1, target: max(cp.offset, cp.target)}, false)
	}
	// A conversion can take hours. Verify the source again before switching
	// the checkpoint to native storage.
	original, err := file.Stat()
	if err != nil {
		return err
	}
	current, err := a.remote.stat(ctx, file.Name())
	if err != nil {
		return err
	}
	boundary, err := archiveBoundary(file, cp.offset)
	if err != nil || !sameAccounting(original, current) || current.Size() < cp.offset || boundary != cp.boundary {
		return errors.New("accounting changed during PostgreSQL migration")
	}
	result, err := workerExec(ctx, a.workerDB(), `UPDATE ageui_history_checkpoint SET archive_id=$1
   WHERE cluster=$2 AND archive_id=$3 AND committed=$4`, postgresArchiveID, a.cluster, cp.legacyID, cp.offset)
	if err != nil {
		return err
	}
	if n, err := result.RowsAffected(); err != nil || n != 1 {
		return errors.New("history checkpoint changed during PostgreSQL migration")
	}
	return nil
}

func (a *historyArchive) storeBackfill(ctx context.Context, batch []archivedExecution) error {
	tx, err := workerTx(ctx, a.workerDB())
	if err != nil {
		return err
	}
	defer tx.Rollback()
	positions := make(pq.Int64Array, len(batch))
	data := make(pq.ByteaArray, len(batch))
	for i, row := range batch {
		positions[i], data[i] = row.position, row.raw
	}
	result, err := tx.ExecContext(ctx, `UPDATE ageui_history_execution e
	  SET raw_record=b.data,block_path='',record_offset=0
	  FROM unnest($1::bigint[], $2::bytea[]) AS b(pos,data)
	  WHERE e.cluster=$3 AND e.position=b.pos AND e.raw_record IS NULL`, positions, data, a.cluster)
	if err != nil {
		return err
	}
	if n, err := result.RowsAffected(); err != nil || n != int64(len(batch)) {
		return errors.New("history records changed during PostgreSQL migration")
	}
	return tx.Commit()
}

// COPY keeps the raw records in the checkpoint transaction without a round
// trip to PostgreSQL per execution.
func (a *historyArchive) copyExecutions(ctx context.Context, tx *sql.Tx, records []archivedExecution) error {
	if len(records) == 0 {
		return nil
	}
	stmt, err := tx.PrepareContext(ctx, pq.CopyIn("ageui_history_execution", "cluster", "position", "owner_name", "job_id", "submitted", "ended", "block_path", "record_offset", "record_length", "raw_record"))
	if err != nil {
		return err
	}
	defer stmt.Close()
	for _, row := range records {
		if _, err := stmt.ExecContext(ctx, a.cluster, row.position, row.owner, row.job.ID, row.job.Submitted, row.job.Ended, "", 0, row.length, row.raw); err != nil {
			return err
		}
	}
	_, err = stmt.ExecContext(ctx)
	return err
}
