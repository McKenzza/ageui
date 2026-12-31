package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/url"
	"os"
	"path/filepath"
	"sync/atomic"
	"time"
)

const accountingPoll = 10 * time.Second

// End is the immutable logical byte position used by archive and notification
// checkpoints. Physical restarts at zero for each distinct input file.
type journalCursor struct {
	Generation, Source, Prefix, Boundary, Path string
	Spans                                      []journalSpan
	Ready                                      bool
	End, Physical, Revision                    int64
	Tail                                       []byte
	Modified                                   time.Time
}

// A restored file can share a prefix with the preceding file. Keep a
// mapping only for the current file, coalescing ordinary appends into one span.
type journalSpan struct {
	Physical, Logical, Length int64
}

type accountingJournal struct {
	db                        *sql.DB
	path                      string
	cursor                    journalCursor // owned by the scanner
	source                    *os.File
	published                 atomic.Pointer[agentInfo]
	lag, last, end, rotations atomic.Int64
	acks                      map[string]*atomic.Int64
	stop                      context.CancelFunc
	done                      chan struct{}
}

func openAccountingJournal(dir string, a *gridAgent, limitMiB int64) (*accountingJournal, error) {
	path, err := agentStoragePath(dir, "accounting", a.cluster, a.cell, a.id)
	if err != nil {
		return nil, err
	}
	u := url.URL{Scheme: "file", Path: path, RawQuery: fmt.Sprintf("_pragma=page_size(4096)&_pragma=max_page_count(%d)&_pragma=busy_timeout(2000)", limitMiB*256)}
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	j := &accountingJournal{db: db, path: filepath.Join(a.root, a.cell, "common", "accounting"), acks: make(map[string]*atomic.Int64)}
	if err = j.init(); err != nil {
		db.Close()
		return nil, err
	}
	return j, nil
}

func (j *accountingJournal) init() error {
	_, err := j.db.Exec(`CREATE TABLE IF NOT EXISTS cursor(id INTEGER PRIMARY KEY,rev INTEGER NOT NULL,state BLOB NOT NULL);
	CREATE TABLE IF NOT EXISTS chunks(pos INTEGER PRIMARY KEY,source TEXT NOT NULL,physical INTEGER NOT NULL,data BLOB NOT NULL);
	CREATE TABLE IF NOT EXISTS fragments(source TEXT NOT NULL,physical INTEGER NOT NULL,data BLOB NOT NULL);
	CREATE TABLE IF NOT EXISTS confirmed(consumer TEXT PRIMARY KEY,pos INTEGER NOT NULL);`)
	if err != nil {
		return err
	}
	state, _ := json.Marshal(journalCursor{Generation: rand.Text(), Source: rand.Text(), Path: j.path})
	if _, err = j.db.Exec("INSERT OR IGNORE INTO cursor VALUES(1,0,?)", state); err != nil {
		return err
	}
	if err = j.db.QueryRow("SELECT state FROM cursor WHERE id=1").Scan(&state); err != nil {
		return err
	}
	if err = json.Unmarshal(state, &j.cursor); err != nil {
		return err
	}
	var size int64
	if err = j.db.QueryRow("SELECT COALESCE((SELECT pos+length(data) FROM chunks ORDER BY pos DESC LIMIT 1),0)").Scan(&size); err != nil {
		return err
	}
	var physical int64
	for _, span := range j.cursor.Spans {
		if span.Physical != physical || span.Length <= 0 || span.Logical < 0 || span.Logical > size-span.Length {
			return errors.New("invalid accounting span")
		}
		physical += span.Length
	}
	if j.cursor.Path != j.path || size != j.cursor.End || j.cursor.Generation == "" || j.cursor.Physical != physical || j.cursor.Physical > size {
		return errors.New("invalid accounting journal checkpoint")
	}
	for _, name := range []string{"archive", "inbox", "mail"} {
		var pos int64
		err = j.db.QueryRow("SELECT pos FROM confirmed WHERE consumer=?", name).Scan(&pos)
		if errors.Is(err, sql.ErrNoRows) {
			pos = -1
		} else if err != nil {
			return err
		}
		j.acks[name] = new(atomic.Int64)
		j.acks[name].Store(pos)
	}
	if j.cursor.Ready {
		j.publish()
	}
	return nil
}

func (j *accountingJournal) publish() {
	c := j.cursor
	j.end.Store(c.End)
	j.published.Store(&agentInfo{Journal: true, Generation: c.Generation, Bytes: c.End, Modified: c.Modified})
}

func (j *accountingJournal) start(parent context.Context) {
	j.startWhile(parent, nil)
}

func (j *accountingJournal) startWhile(parent context.Context, active func() bool) {
	ctx, cancel := context.WithCancel(parent)
	j.stop = cancel
	j.done = make(chan struct{})
	go func() {
		defer close(j.done)
		for ctx.Err() == nil && (active == nil || active()) {
			more, err := j.scan(ctx)
			if err != nil && ctx.Err() == nil {
				slog.Warn("agent accounting scan failed", "error", err)
			}
			if more && err == nil {
				continue
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(accountingPoll):
			}
		}
	}()
}

func (j *accountingJournal) close() {
	if j.stop != nil {
		j.stop()
		<-j.done
	}
	if j.source != nil {
		j.source.Close()
	}
	j.db.Close()
}

// Keep the old descriptor until its final complete records have been read,
// including bytes appended between the previous scan and a rename.
func (j *accountingJournal) scan(ctx context.Context) (bool, error) {
	if j.source == nil {
		fi, err := os.Stat(j.path)
		if err != nil {
			return false, err
		}
		if !fi.Mode().IsRegular() {
			return false, errors.New("accounting is not a regular file")
		}
		f, err := os.Open(j.path)
		if err != nil {
			return false, err
		}
		j.source = f
	}
	info, err := j.source.Stat()
	if err != nil {
		return false, err
	}
	if !info.Mode().IsRegular() {
		j.source.Close()
		j.source = nil
		return false, errors.New("accounting is not a regular file")
	}
	more, err := j.collect(ctx, j.source, info)
	if err != nil || more {
		return more, err
	}
	current, err := os.Stat(j.path)
	if err != nil {
		return false, err
	}
	if !os.SameFile(info, current) {
		j.source.Close()
		j.source = nil
		return true, nil
	}
	j.last.Store(time.Now().Unix())
	return current.Size() > info.Size(), nil
}

func (c journalCursor) matches(f *os.File, size int64) (bool, error) {
	if size < c.Physical {
		return false, nil
	}
	prefix, err := archiveBoundary(f, min(4096, c.Physical))
	if err != nil || prefix != c.Prefix {
		return false, err
	}
	boundary, err := archiveBoundary(f, c.Physical)
	if err != nil || boundary != c.Boundary {
		return false, err
	}
	return true, nil
}

func (c journalCursor) matchesTail(f *os.File, size int64) (bool, error) {
	if size < c.Physical+int64(len(c.Tail)) {
		return false, nil
	}
	if len(c.Tail) == 0 {
		return true, nil
	}
	tail := make([]byte, len(c.Tail))
	_, err := f.ReadAt(tail, c.Physical)
	return bytes.Equal(tail, c.Tail), err
}

// On a detected rewrite compare the previous file with the replacement.
// Retain only identical complete lines at the same physical offsets. Job IDs
// and timestamps are deliberately irrelevant (arrays and reruns).
func (j *accountingJournal) sharedPrefix(ctx context.Context, f *os.File, size int64) ([]journalSpan, int64, error) {
	r := journalRange{ctx, j.db}
	var end int64
	for _, span := range j.cursor.Spans {
		for offset := int64(0); offset < span.Length && span.Physical+offset < size; {
			n := min(int64(agentChunk), span.Length-offset, size-span.Physical-offset)
			old, cur := make([]byte, n), make([]byte, n)
			if _, err := f.ReadAt(cur, span.Physical+offset); err != nil {
				return nil, 0, err
			}
			if _, err := r.ReadAt(old, span.Logical+offset); err != nil {
				return nil, 0, err
			}
			equal := 0
			for equal < len(cur) && cur[equal] == old[equal] {
				equal++
			}
			if last := bytes.LastIndexByte(cur[:equal], '\n'); last >= 0 {
				end = span.Physical + offset + int64(last) + 1
			}
			if equal < len(cur) {
				return j.prefixSpans(end), end, nil
			}
			offset += n
		}
		if span.Physical+span.Length >= size {
			break
		}
	}
	return j.prefixSpans(end), end, nil
}

func (j *accountingJournal) prefixSpans(end int64) []journalSpan {
	var spans []journalSpan
	for _, span := range j.cursor.Spans {
		if span.Physical >= end {
			break
		}
		span.Length = min(span.Length, end-span.Physical)
		spans = append(spans, span)
	}
	return spans
}

func (j *accountingJournal) collect(ctx context.Context, f *os.File, info os.FileInfo) (bool, error) {
	c := j.cursor
	same, err := c.matches(f, info.Size())
	if err != nil {
		return false, err
	}
	sameTail := false
	if same {
		sameTail, err = c.matchesTail(f, info.Size())
		if err != nil {
			return false, err
		}
	}
	if !same {
		c.Source = rand.Text()
		c.Spans, c.Physical, err = j.sharedPrefix(ctx, f, info.Size())
		if err != nil {
			return false, err
		}
		c.Tail = nil
	}
	remaining := info.Size() - c.Physical
	j.lag.Store(remaining)
	if sameTail && c.Ready && remaining == int64(len(c.Tail)) {
		return false, nil
	}
	data := make([]byte, min(remaining, archiveBatchBytes))
	if _, err = f.ReadAt(data, c.Physical); err != nil {
		return false, err
	}
	n := bytes.LastIndexByte(data, '\n') + 1
	more := remaining > int64(len(data))
	if more && n == 0 {
		return false, errors.New("accounting line exceeds journal block size")
	}
	c.Tail = nil
	if !more {
		c.Tail = bytes.Clone(data[n:])
	}
	data = data[:n]
	start := c.Physical
	if n > 0 {
		c.Spans = append([]journalSpan(nil), c.Spans...)
		last := len(c.Spans) - 1
		if last >= 0 && c.Spans[last].Logical+c.Spans[last].Length == c.End {
			c.Spans[last].Length += int64(n)
		} else {
			c.Spans = append(c.Spans, journalSpan{c.Physical, c.End, int64(n)})
		}
	}
	c.Physical += int64(n)
	c.End += int64(n)
	c.Modified = info.ModTime()
	c.Ready = c.Ready || !more
	c.Revision++
	if c.Prefix, err = archiveBoundary(f, min(4096, c.Physical)); err != nil {
		return false, err
	}
	if c.Boundary, err = archiveBoundary(f, c.Physical); err != nil {
		return false, err
	}
	// A concurrent truncate/rewrite must not pair old bytes with a new cursor.
	check := make([]byte, n)
	if _, err = f.ReadAt(check, start); err != nil || !bytes.Equal(check, data) {
		return false, errors.New("accounting changed during scan")
	}
	if same {
		valid, err := j.cursor.matches(f, info.Size())
		if err != nil || !valid {
			return false, errors.New("accounting checkpoint changed during scan")
		}
	}
	state, err := json.Marshal(c)
	if err != nil {
		return false, err
	}
	tx, err := j.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	result, err := tx.ExecContext(ctx, "UPDATE cursor SET state=?,rev=? WHERE id=1 AND rev=?", state, c.Revision, j.cursor.Revision)
	if err != nil {
		return false, err
	}
	if changed, err := result.RowsAffected(); err != nil || changed != 1 {
		return false, errors.New("accounting journal already has a writer")
	}
	if !sameTail && len(j.cursor.Tail) > 0 {
		if _, err = tx.ExecContext(ctx, "INSERT INTO fragments VALUES(?,?,?)", j.cursor.Source, j.cursor.Physical, j.cursor.Tail); err != nil {
			return false, err
		}
	}
	if n > 0 {
		if _, err = tx.ExecContext(ctx, "INSERT INTO chunks VALUES(?,?,?,?)", j.cursor.End, c.Source, start, data); err != nil {
			return false, err
		}
	}
	if err = tx.Commit(); err != nil {
		return false, err
	}
	if !same {
		j.rotations.Add(1)
	}
	j.cursor = c
	j.lag.Store(remaining - int64(n))
	if c.Ready {
		j.publish()
	}
	return more, nil
}

type journalRange struct {
	ctx context.Context
	db  *sql.DB
}

func (r journalRange) ReadAt(p []byte, off int64) (int, error) {
	n := 0
	for n < len(p) {
		var data []byte
		err := r.db.QueryRowContext(r.ctx, `SELECT substr(data,?-pos+1,?) FROM chunks WHERE pos<=? ORDER BY pos DESC LIMIT 1`, off, len(p)-n, off).Scan(&data)
		if err != nil {
			return n, err
		}
		if len(data) == 0 {
			return n, io.ErrUnexpectedEOF
		}
		n += copy(p[n:], data)
		off += int64(len(data))
	}
	return n, nil
}

type accountingLines struct {
	Source           string
	Physical, Offset int64
	Data             []byte
}

func (j *accountingJournal) request(ctx context.Context, op string, in agentRequest) ([]byte, error) {
	info := j.published.Load()
	if info == nil {
		return nil, errors.New("accounting journal not ready")
	}
	if op == "accounting-stat" {
		return json.Marshal(info)
	}
	if in.Generation != info.Generation || in.Offset < 0 || in.Offset > info.Bytes {
		return nil, errAgentDenied
	}
	r := journalRange{ctx, j.db}
	if op == "accounting-ack" {
		if len(in.Args) != 2 || j.acks[in.Args[0]] == nil {
			return nil, errAgentDenied
		}
		pos := j.acks[in.Args[0]]
		if in.Offset > 0 {
			var prev [1]byte
			if _, err := r.ReadAt(prev[:], in.Offset-1); err != nil || prev[0] != '\n' {
				return nil, errAgentDenied
			}
		}
		boundary, err := archiveBoundary(r, in.Offset)
		if err != nil || boundary != in.Args[1] {
			return nil, errAgentDenied
		}
		if in.Offset > pos.Load() {
			_, err = j.db.ExecContext(ctx, `INSERT INTO confirmed VALUES(?,?) ON CONFLICT(consumer) DO UPDATE SET pos=max(pos,excluded.pos)`, in.Args[0], in.Offset)
			if err != nil {
				return nil, err
			}
			for old := pos.Load(); old < in.Offset && !pos.CompareAndSwap(old, in.Offset); old = pos.Load() {
			}
		}
		return nil, nil
	}
	if in.Length <= 0 || int64(in.Length) > info.Bytes-in.Offset {
		return nil, errAgentDenied
	}
	if op == "accounting-lines" {
		if in.Length > maxAccountingRecord+1 {
			return nil, errAgentDenied
		}
		if in.Offset > 0 {
			var prev [1]byte
			if _, err := r.ReadAt(prev[:], in.Offset-1); err != nil || prev[0] != '\n' {
				return nil, errAgentDenied
			}
		}
		var lines accountingLines
		lines.Offset = in.Offset
		err := j.db.QueryRowContext(ctx, `SELECT source,physical+(?-pos),substr(data,?-pos+1,?) FROM chunks WHERE pos<=? ORDER BY pos DESC LIMIT 1`, in.Offset, in.Offset, in.Length, in.Offset).Scan(&lines.Source, &lines.Physical, &lines.Data)
		if err != nil {
			return nil, err
		}
		lines.Data = lines.Data[:bytes.LastIndexByte(lines.Data, '\n')+1]
		return json.Marshal(lines)
	}
	if op != "accounting-read" || in.Length > agentChunk {
		return nil, errAgentDenied
	}
	data := make([]byte, in.Length)
	_, err := r.ReadAt(data, in.Offset)
	return data, err
}
