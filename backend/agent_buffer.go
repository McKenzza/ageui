package main

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"
)

const (
	bufferLimit     = 1 << 30
	bufferBatchSize = 500
	bufferMaxBody   = 8 << 20
)

type bufferStatus struct {
	Bytes int64 `json:"bytes"`
	Limit int64 `json:"limit"`
	Lost  int64 `json:"lost"`
}

type metricBuffer struct {
	mu                  sync.Mutex
	db                  *sql.DB
	limit               int64
	used, lost, evicted atomic.Int64
}

type bufferedRow struct {
	Name string          `json:"name"`
	Data json.RawMessage `json:"data"`
}

type metricBatch struct {
	Token string        `json:"token"`
	Kind  string        `json:"kind"`
	At    int64         `json:"at"`
	Rows  []bufferedRow `json:"rows"`
}

func agentStoragePath(dir, kind, cluster, cell, id string) (string, error) {
	if !filepath.IsAbs(dir) {
		return "", errors.New("agent storage directory must be absolute")
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return "", err
	}
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() || info.Mode().Perm()&0077 != 0 {
		return "", errors.New("agent storage requires a private directory (0700)")
	}
	scope, _ := json.Marshal([]string{cluster, cell, id})
	path := filepath.Join(dir, fmt.Sprintf("%s-v1-%x.db", kind, sha256.Sum256(scope)))
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return "", err
	}
	f.Close()
	info, err = os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 {
		return "", errors.New("unsafe agent storage file")
	}
	return path, nil
}

func openMetricBuffer(dir, cluster, cell, id string) (*metricBuffer, error) {
	path, err := agentStoragePath(dir, "metrics", cluster, cell, id)
	if err != nil {
		return nil, err
	}
	// Apply the page cap on every connection, including after driver errors.
	u := url.URL{Scheme: "file", Path: path, RawQuery: "_pragma=page_size(4096)&_pragma=max_page_count(262144)&_pragma=busy_timeout(1000)"}
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	b := &metricBuffer{db: db, limit: bufferLimit}
	_, err = db.Exec(`CREATE TABLE IF NOT EXISTS batches (
		id INTEGER PRIMARY KEY, token TEXT UNIQUE NOT NULL, stamp INTEGER NOT NULL,
		n INTEGER NOT NULL, size INTEGER NOT NULL, payload BLOB NOT NULL);
	CREATE INDEX IF NOT EXISTS batches_stamp ON batches(stamp);
	CREATE TABLE IF NOT EXISTS totals (id INTEGER PRIMARY KEY, used INTEGER NOT NULL);
	INSERT OR IGNORE INTO totals VALUES(1,0);
	CREATE TRIGGER IF NOT EXISTS added AFTER INSERT ON batches BEGIN UPDATE totals SET used=used+NEW.size; END;
	CREATE TRIGGER IF NOT EXISTS removed AFTER DELETE ON batches BEGIN UPDATE totals SET used=used-OLD.size; END;`)
	if err == nil {
		err = b.update(context.Background(), time.Now(), 0, metricBatch{}, nil)
	}
	if err != nil {
		db.Close()
		return nil, err
	}
	return b, nil
}

func (b *metricBuffer) status() *bufferStatus {
	return &bufferStatus{Bytes: b.used.Load(), Limit: b.limit, Lost: b.lost.Load()}
}

func (b *metricBuffer) expire(ctx context.Context) {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-ticker.C:
			if err := b.update(ctx, now, 0, metricBatch{}, nil); err != nil && ctx.Err() == nil {
				slog.Warn("agent metric buffer cleanup failed", "error", err)
			}
		}
	}
}

// Acknowledgements remove only the exact committed batch. Expiry and
// capacity eviction count individual records, including across a restart.
func (b *metricBuffer) update(ctx context.Context, now time.Time, reserve int64, batch metricBatch, payload []byte) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	tx, err := b.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var used, lost, evicted int64
	if err = tx.QueryRowContext(ctx, "SELECT used FROM totals").Scan(&used); err != nil {
		return err
	}
	cutoff := now.Add(-24 * time.Hour).Unix()
	for {
		threshold := cutoff - 1
		if used+reserve > b.limit {
			threshold = 1<<63 - 1
		}
		var n, size, stamp int64
		err = tx.QueryRowContext(ctx, `DELETE FROM batches WHERE id=(SELECT id FROM batches WHERE stamp <= ? ORDER BY stamp,id LIMIT 1) RETURNING n,size,stamp`, threshold).Scan(&n, &size, &stamp)
		if errors.Is(err, sql.ErrNoRows) {
			break
		}
		if err != nil {
			return err
		}
		if stamp >= cutoff {
			evicted += n
		}
		lost += n
		used -= size
	}
	if payload != nil {
		if _, err = tx.ExecContext(ctx, "INSERT INTO batches(token,stamp,n,size,payload) VALUES(?,?,?,?,?)", batch.Token, batch.At, len(batch.Rows), reserve, payload); err != nil {
			return err
		}
		used += reserve
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	b.used.Store(used)
	b.lost.Add(lost)
	b.evicted.Add(evicted)
	return nil
}

func (b *metricBuffer) put(ctx context.Context, batch metricBatch) error {
	batch.Token = rand.Text()
	raw, err := json.Marshal(batch)
	if err != nil {
		return err
	}
	if len(raw) > bufferMaxBody {
		return errors.New("metric batch too large")
	}
	var buf bytes.Buffer
	z, _ := gzip.NewWriterLevel(&buf, gzip.BestSpeed)
	if _, err = z.Write(raw); err != nil {
		return err
	}
	if err = z.Close(); err != nil {
		return err
	}
	// Budget whole pages, including space for the row and secondary indexes.
	size := int64((buf.Len()+4095)/4096+1) * 4096
	if size > b.limit {
		return errors.New("metric buffer too small")
	}
	return b.update(ctx, time.Now(), size, batch, buf.Bytes())
}

func bufferRows[T any](c *agentCollector, kind string, at time.Time, rows []metricRow[T]) {
	b := c.agent.buffer
	ctx, cancel := context.WithTimeout(c.ctx, metricsTimeout)
	defer cancel()
	for len(rows) > 0 {
		n := min(len(rows), bufferBatchSize)
		batch := metricBatch{At: at.Unix(), Kind: kind}
		for _, r := range rows[:n] {
			data, err := json.Marshal(r.data)
			if err != nil {
				b.lost.Add(1)
				continue
			}
			batch.Rows = append(batch.Rows, bufferedRow{r.name, data})
		}
		if len(batch.Rows) > 0 {
			if err := b.put(ctx, batch); err != nil {
				b.lost.Add(int64(len(rows) - n + len(batch.Rows)))
				c.agent.recordFailure("metrics")
				return
			}
		}
		rows = rows[n:]
	}
}

func (c *agentCollector) bufferMetrics(value any, at time.Time) {
	switch data := value.(type) {
	case collectedNodes:
		bufferRows(c, nodeMetricKind, at, nodeRows(data.Nodes))
	case collectedUsage:
		var jobs struct {
			Queues map[string]queueJobStats `json:"queues"`
		}
		var nodes collectedNodes
		if s := c.sources["jobs"].read(at); !s.Stale {
			_ = json.Unmarshal(s.Data, &jobs)
		}
		if s := c.sources["nodes"].read(at); !s.Stale {
			_ = json.Unmarshal(s.Data, &nodes)
		}
		resources, total := summarizeQueueResources(nodes.Nodes)
		bufferRows(c, queueMetricKind, at, queueRows(data.Queues, jobs.Queues, resources, total))
	}
}

func validBatchToken(token string) bool {
	return len(token) >= 26 && agentIDPattern.MatchString(token)
}

func (a *gridAgent) serveBuffer(w http.ResponseWriter, r *http.Request, op string, args []string) {
	b := a.buffer
	if b == nil {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	ctx := r.Context()
	if op == "metrics-ack" {
		if len(args) != 1 || !validBatchToken(args[0]) {
			w.WriteHeader(400)
			return
		}
		b.mu.Lock()
		defer b.mu.Unlock()
		var size int64
		err := b.db.QueryRowContext(ctx, "DELETE FROM batches WHERE token=? RETURNING size", args[0]).Scan(&size)
		if err == nil {
			b.used.Add(-size)
		} else if !errors.Is(err, sql.ErrNoRows) {
			w.WriteHeader(503)
		}
		return
	}
	if len(args) != 0 {
		w.WriteHeader(400)
		return
	}
	var payload []byte
	err := b.db.QueryRowContext(ctx, "SELECT payload FROM batches WHERE stamp>=? ORDER BY stamp,id LIMIT 1", time.Now().Add(-24*time.Hour).Unix()).Scan(&payload)
	w.Header().Set("Content-Type", "application/json")
	if errors.Is(err, sql.ErrNoRows) {
		io.WriteString(w, "{}")
		return
	}
	if err != nil {
		w.WriteHeader(503)
		return
	}
	z, err := gzip.NewReader(bytes.NewReader(payload))
	if err != nil {
		w.WriteHeader(500)
		return
	}
	defer z.Close()
	raw, err := io.ReadAll(io.LimitReader(z, bufferMaxBody+1))
	if err != nil || len(raw) > bufferMaxBody {
		w.WriteHeader(500)
		return
	}
	w.Write(raw)
}
