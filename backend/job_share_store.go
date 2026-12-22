package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sync"
	"time"

	"ageui/internal/logging"
)

const jobShareTTL = 24 * time.Hour

type jobShareKey struct {
	owner     string
	id        int64
	submitted int64
}

type jobShareStore struct {
	monitor              *backendMetrics
	db                   *sql.DB
	cluster              string
	mu                   sync.Mutex
	ready                bool
	postgres, inboxReady bool
}

func openJobShares(cfg metricsConfig) (*jobShareStore, error) {
	db, err := openDatabase(cfg, true)
	if db == nil || err != nil {
		return nil, err
	}
	return &jobShareStore{db: db, cluster: cfg.clusterID, postgres: cfg.driver == "postgres"}, nil
}

func (s *jobShareStore) ensureSchema(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ready {
		return nil
	}
	// A replica can use an existing table with data privileges alone.
	rows, err := s.db.QueryContext(ctx, `SELECT snapshot FROM ageui_job_shares WHERE 1 = 0`)
	if err == nil {
		if err := rows.Close(); err != nil {
			return err
		}
		s.ready = true
		return nil
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS ageui_job_shares (
		cluster_id TEXT NOT NULL,
		owner TEXT NOT NULL,
		job_id BIGINT NOT NULL,
		submitted_at BIGINT NOT NULL,
		token_hash TEXT NOT NULL,
		expires_at BIGINT NOT NULL,
		snapshot TEXT NOT NULL,
		PRIMARY KEY (cluster_id, owner, job_id, submitted_at),
		UNIQUE (cluster_id, token_hash)
	)`); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `CREATE INDEX IF NOT EXISTS ageui_job_shares_expiration
		ON ageui_job_shares (cluster_id, expires_at)`); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	s.ready = true
	return nil
}

func jobShareHash(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

func (s *jobShareStore) create(ctx context.Context, job jobShareKey, snapshot *sharedJob, now time.Time) (link string, expiry int64, opErr error) {
	if s.monitor != nil {
		defer s.monitor.observeDB("share_create", time.Now(), &opErr)
	}
	if err := s.ensureSchema(ctx); err != nil {
		return "", 0, err
	}
	var random [16]byte
	if _, err := rand.Read(random[:]); err != nil {
		return "", 0, err
	}
	token := base64.RawURLEncoding.EncodeToString(random[:])
	expires := now.Add(jobShareTTL).Unix()
	data, err := json.Marshal(snapshot)
	if err != nil {
		return "", 0, err
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO ageui_job_shares
		(cluster_id, owner, job_id, submitted_at, token_hash, expires_at, snapshot)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
		ON CONFLICT (cluster_id, owner, job_id, submitted_at)
		DO UPDATE SET token_hash = excluded.token_hash, expires_at = excluded.expires_at, snapshot = excluded.snapshot`,
		s.cluster, job.owner, job.id, job.submitted, jobShareHash(token), expires, string(data))
	return token, expires, err
}

type savedJobShare struct {
	key     jobShareKey
	job     sharedJob
	expires int64
}

func (s *jobShareStore) find(ctx context.Context, hash string, now time.Time) (saved savedJobShare, opErr error) {
	if s.monitor != nil {
		defer s.monitor.observeDB("share_find", time.Now(), &opErr)
	}
	var share savedJobShare
	var snapshot string
	if err := s.ensureSchema(ctx); err != nil {
		return share, err
	}
	err := s.db.QueryRowContext(ctx, `SELECT owner, job_id, submitted_at, expires_at, snapshot FROM ageui_job_shares
		WHERE cluster_id = $1 AND token_hash = $2 AND expires_at > $3`, s.cluster, hash, now.Unix()).
		Scan(&share.key.owner, &share.key.id, &share.key.submitted, &share.expires, &snapshot)
	if err != nil {
		return share, err
	}
	return share, json.Unmarshal([]byte(snapshot), &share.job)
}

func (s *jobShareStore) valid(ctx context.Context, hash string, now time.Time) (opErr error) {
	if s.monitor != nil {
		defer s.monitor.observeDB("share_valid", time.Now(), &opErr)
	}
	var found int
	return s.db.QueryRowContext(ctx, `SELECT 1 FROM ageui_job_shares
		WHERE cluster_id = $1 AND token_hash = $2 AND expires_at > $3`, s.cluster, hash, now.Unix()).Scan(&found)
}

type jobShareStatus struct {
	Expires int64  `json:"expires_at"`
	LinkID  string `json:"link_id"`
}

func (s *jobShareStore) status(ctx context.Context, job jobShareKey, now time.Time) (state jobShareStatus, opErr error) {
	if s.monitor != nil {
		defer s.monitor.observeDB("share_status", time.Now(), &opErr)
	}
	var status jobShareStatus
	if err := s.ensureSchema(ctx); err != nil {
		return status, err
	}
	err := s.db.QueryRowContext(ctx, `SELECT expires_at, token_hash FROM ageui_job_shares
		WHERE cluster_id = $1 AND owner = $2 AND job_id = $3 AND submitted_at = $4 AND expires_at > $5`,
		s.cluster, job.owner, job.id, job.submitted, now.Unix()).Scan(&status.Expires, &status.LinkID)
	return status, err
}

func (s *jobShareStore) revoke(ctx context.Context, job jobShareKey) (removed bool, opErr error) {
	if s.monitor != nil {
		defer s.monitor.observeDB("share_revoke", time.Now(), &opErr)
	}
	if err := s.ensureSchema(ctx); err != nil {
		return false, err
	}
	result, err := s.db.ExecContext(ctx, `DELETE FROM ageui_job_shares
		WHERE cluster_id = $1 AND owner = $2 AND job_id = $3 AND submitted_at = $4`,
		s.cluster, job.owner, job.id, job.submitted)
	if err != nil {
		return false, err
	}
	count, err := result.RowsAffected()
	return count > 0, err
}

func (s *jobShareStore) expire(ctx context.Context, now time.Time) (opErr error) {
	if s.monitor != nil {
		defer s.monitor.observeDB("share_expire", time.Now(), &opErr)
	}
	if err := s.ensureSchema(ctx); err != nil {
		return err
	}
	_, err := workerExec(ctx, s.db, `DELETE FROM ageui_job_shares
		WHERE cluster_id = $1 AND expires_at <= $2`, s.cluster, now.Unix())
	return err
}

func (s *jobShareStore) maintain(ctx context.Context) {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		cleanup, cancel := context.WithTimeout(ctx, metricsTimeout)
		err := s.expire(cleanup, time.Now())
		cancel()
		if err != nil && ctx.Err() == nil {
			logJobShareFailure(ctx, "cleanup", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func logJobShareFailure(ctx context.Context, operation string, err error) {
	// Database errors can contain credentials or parameters.
	logging.RequestLogger(ctx).WarnContext(ctx, "job_share_storage_failed", "operation", operation, "error_type", fmt.Sprintf("%T", err))
}
