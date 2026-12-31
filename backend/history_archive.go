package main

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

const postgresArchiveID = "postgres-v1"
const archiveBatchBytes = 4 << 20

type historyArchive struct {
	remote            *agentClient
	pools             historyPools
	cache             historyCache
	needsClusterIndex bool // Only the archive worker builds the optional index.
	monitor           *backendMetrics
	db                *sql.DB
	dir, cluster      string
	postgres          bool
	months            map[int64]bool // Non-nil for partitioned PostgreSQL history.
	mu                sync.RWMutex
	status            archiveStatus
	initialImportID   string
}

type archiveStatus struct {
	State     string     `json:"state"`
	Percent   int        `json:"percent"`
	UpdatedAt *time.Time `json:"updated_at,omitempty"`
}

type archiveCheckpoint struct {
	legacyID       string
	offset, target int64
	boundary       string
	ready          bool
	updated        int64
}

func openHistoryArchive(ctx context.Context, cfg metricsConfig, directory string) (*historyArchive, error) {
	var dir, metricsPath string
	if cfg.driver != "postgres" {
		if directory == "" {
			return nil, nil
		}
		root, err := filepath.Abs(directory)
		if err != nil {
			return nil, err
		}
		dir = filepath.Join(root, hex.EncodeToString([]byte(cfg.clusterID)))
		if err := makeArchiveDir(dir); err != nil {
			return nil, err
		}
		if cfg.driver == "sqlite" {
			metricsPath = cfg.sqlitePath
		}
		cfg.driver, cfg.sqlitePath = "sqlite", filepath.Join(dir, "history.sqlite")
		file, err := os.OpenFile(cfg.sqlitePath, os.O_CREATE|os.O_RDWR, 0600)
		if err != nil {
			return nil, err
		}
		if err := file.Close(); err != nil {
			return nil, err
		}
	}
	db, err := openDatabase(cfg, true)
	if err != nil {
		return nil, err
	}
	if cfg.driver == "sqlite" {
		if _, err := db.ExecContext(ctx, "PRAGMA journal_mode=WAL"); err != nil {
			db.Close()
			return nil, err
		}
		db.SetMaxOpenConns(2)
	}
	a := &historyArchive{db: db, dir: dir, cluster: cfg.clusterID, postgres: cfg.driver == "postgres", status: archiveStatus{State: "importing"}}
	if err := a.init(ctx); err != nil {
		db.Close()
		return nil, err
	}
	if metricsPath != "" {
		if err := a.migrateSQLiteIndex(ctx, metricsPath); err != nil {
			db.Close()
			return nil, err
		}
	}
	return a, nil
}

func (a *historyArchive) init(ctx context.Context) error {
	tx, err := workerTx(ctx, a.db)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if a.postgres {
		if err := a.initPartitions(ctx, tx); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, historyRollupSQL); err != nil {
			return err
		}
	}
	statements := []string{
		`CREATE TABLE IF NOT EXISTS ageui_history_checkpoint (
		   cluster TEXT PRIMARY KEY, source_path TEXT NOT NULL, archive_id TEXT NOT NULL, committed BIGINT NOT NULL,
		   target BIGINT NOT NULL, boundary TEXT NOT NULL, ready BOOLEAN NOT NULL, updated BIGINT NOT NULL)`,
		`CREATE TABLE IF NOT EXISTS ageui_history_daily (
		   cluster TEXT NOT NULL, owner_name TEXT NOT NULL, day_start BIGINT NOT NULL, queue_name TEXT NOT NULL,
		   executions BIGINT NOT NULL, runtime_seconds DOUBLE PRECISION, cpu_seconds DOUBLE PRECISION,
		   PRIMARY KEY(cluster,owner_name,day_start,queue_name))`,
		`CREATE TABLE IF NOT EXISTS ageui_history_active (
		   cluster TEXT NOT NULL, owner_name TEXT NOT NULL, payload TEXT NOT NULL, observed BIGINT NOT NULL,
		   PRIMARY KEY(cluster,owner_name))`,
	}
	if a.months == nil {
		statements = append(statements,
			`CREATE TABLE IF NOT EXISTS ageui_history_execution (
		   cluster TEXT NOT NULL, position BIGINT NOT NULL, owner_name TEXT NOT NULL, job_id BIGINT NOT NULL,
		   submitted BIGINT NOT NULL, ended BIGINT NOT NULL, block_path TEXT NOT NULL, record_offset BIGINT NOT NULL, record_length BIGINT NOT NULL,
		   PRIMARY KEY (cluster,position))`,
			`CREATE INDEX IF NOT EXISTS ageui_history_execution_job
		   ON ageui_history_execution(cluster,owner_name,job_id,submitted,ended DESC,position DESC)`,
			`CREATE TABLE IF NOT EXISTS ageui_history_job (
		   cluster TEXT NOT NULL, owner_name TEXT NOT NULL, job_id BIGINT NOT NULL, submitted BIGINT NOT NULL,
		   ended BIGINT NOT NULL, version_at BIGINT NOT NULL, valid_until BIGINT, name_search TEXT NOT NULL,
		   queue_search TEXT NOT NULL, node_search TEXT NOT NULL, failed BOOLEAN NOT NULL, payload TEXT NOT NULL,
		   PRIMARY KEY(cluster,owner_name,job_id,submitted,version_at))`,
			`CREATE UNIQUE INDEX IF NOT EXISTS ageui_history_job_current
		   ON ageui_history_job(cluster,owner_name,job_id,submitted) WHERE valid_until IS NULL`,
			`CREATE INDEX IF NOT EXISTS ageui_history_job_page
		   ON ageui_history_job(cluster,owner_name,ended DESC,job_id DESC,submitted DESC)`,
		)
	}
	for _, statement := range statements {
		if _, err := tx.ExecContext(ctx, statement); err != nil {
			return err
		}
	}
	if a.postgres && a.months == nil {
		if _, err := tx.ExecContext(ctx, `ALTER TABLE ageui_history_execution ADD COLUMN IF NOT EXISTS raw_record BYTEA`); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func makeArchiveDir(dir string) error {
	if err := os.Mkdir(dir, 0700); err == nil {
		return syncArchiveDir(filepath.Dir(dir))
	} else if errors.Is(err, os.ErrExist) {
		info, err := os.Stat(dir)
		if err != nil {
			return err
		}
		if !info.IsDir() {
			return errors.New("history archive path is not a directory")
		}
		return nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := makeArchiveDir(filepath.Dir(dir)); err != nil {
		return err
	}
	return makeArchiveDir(dir)
}

func syncArchiveDir(dir string) error {
	file, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer file.Close()
	return file.Sync()
}

func (a *historyArchive) archiveID() (string, error) {
	if a.postgres {
		return postgresArchiveID, nil
	}
	path := filepath.Join(a.dir, ".archive-id")
	data, err := os.ReadFile(path)
	if err == nil {
		id, err := hex.DecodeString(string(data))
		if err != nil || len(id) != 16 {
			return "", errors.New("invalid history archive identifier")
		}
		return string(data), nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		return "", err
	}
	tmp, err := os.CreateTemp(a.dir, ".archive-id-")
	if err != nil {
		return "", err
	}
	defer os.Remove(tmp.Name())
	_, writeErr := io.WriteString(tmp, hex.EncodeToString(id[:]))
	if err := errors.Join(writeErr, tmp.Sync(), tmp.Close()); err != nil {
		return "", err
	}
	if err := os.Link(tmp.Name(), path); err != nil && !errors.Is(err, os.ErrExist) {
		return "", err
	}
	if err := syncArchiveDir(a.dir); err != nil {
		return "", err
	}
	return a.archiveID()
}

func (a *historyArchive) loadCheckpoint(ctx context.Context, source, id string) (archiveCheckpoint, error) {
	var cp archiveCheckpoint
	var recordedPath, recordedID string
	err := a.workerDB().QueryRowContext(ctx, `SELECT source_path,archive_id,committed,target,boundary,ready,updated
	  FROM ageui_history_checkpoint WHERE cluster=$1`, a.cluster).
		Scan(&recordedPath, &recordedID, &cp.offset, &cp.target, &cp.boundary, &cp.ready, &cp.updated)
	if err == nil && a.postgres && recordedPath == source && id == postgresArchiveID {
		if old, decodeErr := hex.DecodeString(recordedID); decodeErr == nil && len(old) == 16 {
			cp.legacyID = recordedID
			return cp, nil
		}
	}
	if err == nil && (source != recordedPath || id != recordedID) {
		return cp, errors.New("accounting path or archive directory differs from the stored checkpoint")
	}
	return cp, err
}

func (a *historyArchive) initCheckpoint(ctx context.Context, source, id string, size int64) (archiveCheckpoint, error) {
	_, err := workerExec(ctx, a.workerDB(), `INSERT INTO ageui_history_checkpoint
	  (cluster,source_path,archive_id,committed,target,boundary,ready,updated)
	  VALUES ($1,$2,$3,0,$4,'',FALSE,0) ON CONFLICT(cluster) DO NOTHING`, a.cluster, source, id, size)
	if err != nil {
		return archiveCheckpoint{}, err
	}
	return a.loadCheckpoint(ctx, source, id)
}

func archiveBoundary(file io.ReaderAt, end int64) (string, error) {
	if end == 0 {
		return "", nil
	}
	data := make([]byte, min(end, 4096))
	if _, err := file.ReadAt(data, end-int64(len(data))); err != nil {
		return "", err
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:]), nil
}

type archivedExecution struct {
	raw                      []byte
	position, offset, length int64
	owner, block             string
	job                      historyJob
	cpu                      *float64
}

func (a *historyArchive) writeBlock(month string, data []byte) (string, error) {
	dir := filepath.Join(a.dir, month)
	if err := makeArchiveDir(dir); err != nil {
		return "", err
	}
	file, err := os.CreateTemp(dir, ".block-")
	if err != nil {
		return "", err
	}
	defer os.Remove(file.Name())
	gz := gzip.NewWriter(file)
	_, writeErr := gz.Write(data)
	if err := errors.Join(writeErr, gz.Close(), file.Sync(), file.Close()); err != nil {
		return "", err
	}
	name := strings.TrimPrefix(filepath.Base(file.Name()), ".") + ".gz"
	if err := os.Link(file.Name(), filepath.Join(dir, name)); err != nil {
		return "", err
	}
	if err := syncArchiveDir(dir); err != nil {
		return "", err
	}
	return filepath.Join(month, name), nil
}

func validArchiveRecord(line []byte) bool {
	if bytes.IndexByte(line, 0) >= 0 {
		return false
	}
	if utf8.Valid(line) {
		return true
	}
	// Grid Engine escapes literal colons as 0xff in the category (column 40)
	// and later metadata. Keep the original bytes for field splitting and
	// decoding in extendedAccountingValue. Indexed fields must stay UTF-8.
	first := bytes.IndexByte(line, 0xff)
	if first < 0 || bytes.Count(line[:first], []byte(":")) < 39 {
		return false
	}
	for {
		part, rest, more := bytes.Cut(line, []byte{0xff})
		if !utf8.Valid(part) {
			return false
		}
		if !more {
			return true
		}
		line = rest
	}
}

func accountingCPU(columns []string) *float64 {
	var cpu *float64
	if len(columns) > 36 {
		value, err := strconv.ParseFloat(strings.TrimSpace(columns[36]), 64)
		if err == nil && value >= 0 && !math.IsInf(value, 0) {
			cpu = &value
		}
	}
	return cpu
}

func (a *historyArchive) readBatch(ctx context.Context, file io.ReaderAt, cp archiveCheckpoint, size int64) (int64, []archivedExecution, error) {
	end := min(cp.offset+archiveBatchBytes, size)
	// Give a record crossing the batch boundary room to finish.
	if end < size {
		end = min(end+maxAccountingRecord+1, size)
	}
	type monthBlock struct {
		data    bytes.Buffer
		indices []int
	}
	months := make(map[string]*monthBlock)
	// Reserve for typical accounting lines without growing the batch for small appends.
	records := make([]archivedExecution, 0, (end-cp.offset)/512)
	next, err := readAccountingRecords(ctx, file, cp.offset, end, func(line []byte, position int64) {
		if !validArchiveRecord(line) {
			if a.monitor != nil {
				a.monitor.archive.skipped.Inc()
			}
			return
		}
		text := string(line)
		// Header, task, runtime and CPU all fit in the first 37 columns.
		var fields [37]string
		columns := fields[:0]
		for field := range strings.SplitSeq(text, ":") {
			columns = append(columns, field)
			if len(columns) == len(fields) {
				break
			}
		}
		job, owner, ok := parseAccountingFields(columns)
		if !ok {
			if a.monitor != nil {
				if trimmed := bytes.TrimSpace(line); len(trimmed) > 0 && trimmed[0] != '#' {
					a.monitor.archive.skipped.Inc()
				}
			}
			return
		}
		job.TaskNumber = accountingTask(columns)
		job.RuntimeSeconds = accountingRuntime(columns, job)
		cpu := accountingCPU(columns)
		if a.postgres {
			// The accounting reader reuses its buffer. Keep the original bytes,
			// including Grid Engine's 0xff escapes and the record delimiter.
			raw := make([]byte, len(line)+1)
			copy(raw, line)
			raw[len(line)] = '\n'
			records = append(records, archivedExecution{position: position, length: int64(len(line)), owner: owner, job: job, cpu: cpu, raw: raw})
			return
		}
		month := time.Unix(job.Ended, 0).UTC().Format("2006-01")
		block := months[month]
		if block == nil {
			block = &monthBlock{}
			months[month] = block
		}
		block.indices = append(block.indices, len(records))
		records = append(records, archivedExecution{position: position, offset: int64(block.data.Len()),
			length: int64(len(line)), owner: owner, job: job, cpu: cpu})
		block.data.Write(line)
		block.data.WriteByte('\n')
	})
	if err != nil {
		return 0, nil, err
	}
	if next == cp.offset && end < size {
		return 0, nil, errors.New("accounting record exceeds the archive batch limit")
	}
	for month, block := range months {
		path, err := a.writeBlock(month, block.data.Bytes())
		if err != nil {
			return 0, nil, err
		}
		for _, index := range block.indices {
			records[index].block = path
		}
	}
	return next, records, nil
}

type archiveJobKey struct {
	owner string
	historyJobKey
}
type archiveDailyKey struct {
	owner, queue string
	day          int64
}
type archiveDailyTotal struct {
	count        int64
	runtime, cpu *float64
}
type archiveJobSpan struct {
	latest     *historyJob
	firstEnded int64
}

const dailyUpsert = ` ON CONFLICT(cluster,owner_name,day_start,queue_name) DO UPDATE SET
	  executions=ageui_history_daily.executions+excluded.executions,
	  runtime_seconds=CASE WHEN ageui_history_daily.runtime_seconds IS NULL AND excluded.runtime_seconds IS NULL THEN NULL
	    ELSE COALESCE(ageui_history_daily.runtime_seconds,0)+COALESCE(excluded.runtime_seconds,0) END,
	  cpu_seconds=CASE WHEN ageui_history_daily.cpu_seconds IS NULL AND excluded.cpu_seconds IS NULL THEN NULL
	    ELSE COALESCE(ageui_history_daily.cpu_seconds,0)+COALESCE(excluded.cpu_seconds,0) END`

func (a *historyArchive) saveBatch(ctx context.Context, cp archiveCheckpoint, next int64, boundary string, ready bool, records []archivedExecution) (opErr error) {
	if a.monitor != nil {
		defer a.monitor.observeDB("history_batch", time.Now(), &opErr)
	}
	if a.months != nil {
		// Partitioned primary keys include ended. Enforce global position uniqueness
		// across months by checking the source interval before advancing the checkpoint.
		prior := cp.offset - 1
		for _, row := range records {
			if row.position <= prior || row.position >= next {
				return errors.New("execution outside accounting batch")
			}
			prior = row.position
		}
		if err := a.ensureMonths(ctx, records); err != nil {
			return err
		}
	}
	tx, err := workerTx(ctx, a.workerDB())
	if err != nil {
		return err
	}
	defer tx.Rollback()
	result, err := tx.ExecContext(ctx, `UPDATE ageui_history_checkpoint SET committed=$1,boundary=$2,ready=$3,updated=$4
	  WHERE cluster=$5 AND committed=$6 AND ready=$7`, next, boundary, ready, time.Now().Unix(), a.cluster, cp.offset, cp.ready)
	if err != nil {
		return err
	}
	if changed, err := result.RowsAffected(); err != nil || changed != 1 {
		return errors.New("accounting checkpoint changed during import")
	}
	jobs := make(map[archiveJobKey]archiveJobSpan, len(records))
	days := make(map[archiveDailyKey]archiveDailyTotal)
	sum := func(dst, value *float64) *float64 {
		if value == nil {
			return dst
		}
		if dst == nil {
			return value
		}
		total := *dst + *value
		return &total
	}
	if a.postgres {
		if err := a.copyExecutions(ctx, tx, records); err != nil {
			return err
		}
	} else {
		execution, err := tx.PrepareContext(ctx, `INSERT INTO ageui_history_execution
		  (cluster,position,owner_name,job_id,submitted,ended,block_path,record_offset,record_length)
		  VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9)`)
		if err != nil {
			return err
		}
		defer execution.Close()
		for _, row := range records {
			job := row.job
			if _, err := execution.ExecContext(ctx, a.cluster, row.position, row.owner, job.ID, job.Submitted, job.Ended, row.block, row.offset, row.length); err != nil {
				return err
			}
		}
	}
	for i := range records {
		row := &records[i]
		job := &row.job
		key := archiveJobKey{row.owner, job.key()}
		span, ok := jobs[key]
		if !ok || job.Ended >= span.latest.Ended {
			span.latest = job
		}
		if !ok || job.Ended < span.firstEnded {
			span.firstEnded = job.Ended
		}
		jobs[key] = span
		dk := archiveDailyKey{row.owner, job.Queue, job.Ended - job.Ended%86400}
		daily := days[dk]
		daily.count++
		daily.runtime, daily.cpu = sum(daily.runtime, job.RuntimeSeconds), sum(daily.cpu, row.cpu)
		days[dk] = daily
	}
	if a.postgres {
		if err := a.writePostgresSummaries(ctx, tx, next, jobs, days); err != nil {
			return err
		}
		if err := a.trackRollups(ctx, tx, cp.offset, next, records); err != nil {
			return err
		}
		return tx.Commit()
	}
	expireSQL := `UPDATE ageui_history_job SET valid_until=$1
	  WHERE cluster=$2 AND owner_name=$3 AND job_id=$4 AND submitted=$5 AND valid_until IS NULL AND ended<=$6`
	insertSQL := `INSERT INTO ageui_history_job
	  (cluster,owner_name,job_id,submitted,ended,version_at,name_search,queue_search,node_search,failed,payload)
	  VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)
	  ON CONFLICT(cluster,owner_name,job_id,submitted) WHERE valid_until IS NULL DO NOTHING`
	expire, err := tx.PrepareContext(ctx, expireSQL)
	if err != nil {
		return err
	}
	defer expire.Close()
	insert, err := tx.PrepareContext(ctx, insertSQL)
	if err != nil {
		return err
	}
	defer insert.Close()
	for key, span := range jobs {
		job := span.latest
		if _, err := expire.ExecContext(ctx, next, a.cluster, key.owner, job.ID, job.Submitted, job.Ended); err != nil {
			return err
		}
		payload, err := json.Marshal(job)
		if err != nil {
			return err
		}
		args := []any{a.cluster, key.owner, job.ID, job.Submitted, job.Ended, next,
			strings.ToLower(job.Name), strings.ToLower(job.Queue), strings.ToLower(job.Node),
			job.Failed != 0 || job.ExitStatus != 0, string(payload)}
		if _, err := insert.ExecContext(ctx, args...); err != nil {
			return err
		}
	}
	daily, err := tx.PrepareContext(ctx, `INSERT INTO ageui_history_daily
	  (cluster,owner_name,day_start,queue_name,executions,runtime_seconds,cpu_seconds)
	  VALUES ($1,$2,$3,$4,$5,$6,$7)`+dailyUpsert)
	if err != nil {
		return err
	}
	defer daily.Close()
	for key, value := range days {
		if _, err := daily.ExecContext(ctx, a.cluster, key.owner, key.day, key.queue, value.count, value.runtime, value.cpu); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (a *historyArchive) importAccounting(ctx context.Context, source string) (result error) {
	if a.monitor != nil {
		start := time.Now()
		defer func() {
			a.monitor.archive.duration.Observe(time.Since(start).Seconds())
			if result != nil && !errors.Is(result, context.Canceled) {
				a.monitor.archive.errors.Inc()
			}
		}()
	}
	// Existing archives can be large. Keep index creation off the startup path.
	if a.needsClusterIndex {
		if _, err := a.workerDB().ExecContext(ctx, `CREATE INDEX IF NOT EXISTS ageui_history_cluster_ended
          ON ageui_history_job(cluster,ended DESC,job_id DESC,submitted DESC,owner_name DESC)`); err != nil {
			return err
		}
		if _, err := a.workerDB().ExecContext(ctx, `CREATE INDEX IF NOT EXISTS ageui_history_cluster_id
          ON ageui_history_job(cluster,job_id DESC,submitted DESC,owner_name DESC)`); err != nil {
			return err
		}
		if a.postgres {
			if _, err := a.workerDB().ExecContext(ctx, `CREATE INDEX IF NOT EXISTS ageui_history_cluster_failed_id
          ON ageui_history_job(cluster,job_id DESC,submitted DESC,owner_name DESC) WHERE failed`); err != nil {
				return err
			}
		}
		a.needsClusterIndex = false
	}
	id, err := a.archiveID()
	if err != nil {
		return err
	}
	cp, err := a.loadCheckpoint(ctx, source, id)
	missingCheckpoint := errors.Is(err, sql.ErrNoRows)
	if err != nil && !missingCheckpoint {
		return err
	}
	if !missingCheckpoint && cp.legacyID == "" {
		a.updateStatus(cp, false)
	}
	file, err := a.remote.open(ctx, source)
	if err != nil {
		return err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return errors.New("accounting is not a regular file")
	}
	if missingCheckpoint {
		cp, err = a.initCheckpoint(ctx, source, id, info.Size())
		if err != nil {
			return err
		}
	}
	if a.monitor != nil {
		a.monitor.archive.checkpoint(info.Size(), cp.offset)
	}
	if !cp.ready {
		a.mu.Lock()
		a.initialImportID = id
		a.mu.Unlock()
	}
	if !cp.ready && info.Size() < cp.target {
		return errors.New("accounting shrank before the initial history import completed")
	}
	boundary, err := archiveBoundary(file, cp.offset)
	if err != nil || boundary != cp.boundary || info.Size() < cp.offset {
		return errors.New("accounting was truncated or rewritten at the history checkpoint")
	}
	remote, _ := file.(*agentFile)
	if cp.legacyID != "" {
		if err := a.backfillPostgres(ctx, file, cp); err != nil {
			return err
		}
	}
	for {
		a.updateStatus(cp, false)
		next, rows, err := a.readBatch(ctx, file, cp, info.Size())
		if err != nil {
			return err
		}
		ready := cp.ready || next >= cp.target || (info.Size() >= cp.target && next == cp.offset)
		if next == cp.offset && ready == cp.ready {
			remote.confirm(ctx, "archive", cp.offset, cp.boundary)
			return nil
		}
		boundary, err := archiveBoundary(file, next)
		if err != nil {
			return err
		}
		current, err := a.remote.stat(ctx, source)
		if err != nil {
			return err
		}
		if !sameAccounting(info, current) || current.Size() < info.Size() {
			return errors.New("accounting changed while importing a batch")
		}
		previous, err := archiveBoundary(file, cp.offset)
		if err != nil || previous != cp.boundary {
			return errors.New("accounting was rewritten while importing a batch")
		}
		if err := a.saveBatch(ctx, cp, next, boundary, ready, rows); err != nil {
			return err
		}
		if a.monitor != nil {
			a.monitor.archive.records.Add(float64(len(rows)))
			a.monitor.archive.checkpoint(current.Size(), next)
		}
		cp.offset, cp.boundary, cp.ready, cp.updated = next, boundary, ready, time.Now().Unix()
		if next < info.Size() {
			remote.confirm(ctx, "archive", next, boundary)
		}
	}
}

func (a *historyArchive) updateStatus(cp archiveCheckpoint, failed bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if failed {
		a.status.State = "error"
		return
	}
	a.status = archiveStatus{State: "importing"}
	if cp.ready {
		a.status.State, a.status.Percent = "ready", 100
	} else if cp.target > 0 {
		a.status.Percent = min(99, int(float64(cp.offset)/float64(cp.target)*100))
	}
	if cp.updated > 0 {
		t := time.Unix(cp.updated, 0).UTC()
		a.status.UpdatedAt = &t
	}
}

func (a *historyArchive) currentStatus() *archiveStatus {
	if a == nil {
		return nil
	}
	a.mu.RLock()
	defer a.mu.RUnlock()
	result := a.status
	return &result
}

func (a *historyArchive) maintain(ctx context.Context, source string, tail *accountingIndex, events *eventFeed) {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		err := a.importAccounting(ctx, source)
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			a.updateStatus(archiveCheckpoint{}, true)
			slog.WarnContext(ctx, "history_archive_import_failed", "error", err)
		}
		events.observe(ctx, time.Now(), "accounting", nil, err)
		if a.useIndex("") {
			tail.releaseIdle(time.Now())
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
