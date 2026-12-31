package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"time"
)

const agentChunk = 1 << 20

type accountingHandle interface {
	io.ReaderAt
	io.Closer
	Name() string
	Stat() (os.FileInfo, error)
}

type agentInfo struct {
	Journal    bool `json:",omitempty"`
	Generation string
	source     *agentRoute
	Bytes      int64
	Modified   time.Time
}

func (i agentInfo) Name() string { return "accounting" }

func (i agentInfo) Size() int64 { return i.Bytes }

func (i agentInfo) IsDir() bool { return false }

func (i agentInfo) Mode() os.FileMode { return 0400 }

func (i agentInfo) ModTime() time.Time { return i.Modified }

func (i agentInfo) Sys() any { return nil }

func sameAccounting(x, y os.FileInfo) bool {
	if a, ok := x.(agentInfo); ok {
		b, ok := y.(agentInfo)
		return ok && a.source == b.source && a.Generation == b.Generation
	}
	return os.SameFile(x, y)
}

// A generation binds every range to one file, including across rotation or
// agent restart. Existing checkpoint and boundary checks still detect rewrites.
func (a *gridAgent) accounting(op string, in agentRequest) ([]byte, error) {
	f, err := os.Open(filepath.Join(a.root, a.cell, "common", "accounting"))
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errAgentDenied
	}
	a.mu.Lock()
	if a.last == nil || !os.SameFile(a.last, info) {
		a.generation = rand.Text()
		a.last = info
	}
	id := a.generation
	a.mu.Unlock()
	if op == "accounting-stat" {
		return json.Marshal(agentInfo{Generation: id, Bytes: info.Size(), Modified: info.ModTime()})
	}
	if in.Generation != id || in.Offset < 0 || in.Length <= 0 || in.Length > agentChunk || in.Offset > info.Size()-int64(in.Length) {
		return nil, errAgentDenied
	}
	buf := make([]byte, in.Length)
	_, err = f.ReadAt(buf, in.Offset)
	return buf, err
}

type agentFile struct {
	ctx    context.Context
	client *agentClient
	path   string
	info   agentInfo
}

func (c *agentClient) stat(ctx context.Context, path string) (os.FileInfo, error) {
	if c == nil {
		return os.Stat(path)
	}
	if c.pool != nil {
		route := c.pool.current.Load()
		if route == nil || route.blocked.Load() {
			return nil, errNoAgent
		}
		info, err := route.client.stat(ctx, path)
		if err != nil {
			next, fail := c.pool.selectRoute(ctx, route, true)
			if fail != nil {
				return nil, err
			}
			route = next
			info, err = route.client.stat(ctx, path)
			if err != nil {
				return nil, err
			}
		}
		pinned := info.(agentInfo)
		pinned.source = route
		return pinned, nil
	}
	var info agentInfo
	if err := c.get(ctx, "accounting-stat", &info); err != nil {
		return nil, err
	}
	if info.Generation == "" || info.Bytes < 0 {
		return nil, errors.New("invalid accounting metadata")
	}
	return info, nil
}

func (c *agentClient) open(ctx context.Context, path string) (accountingHandle, error) {
	if c == nil {
		return os.Open(path)
	}
	info, err := c.stat(ctx, path)
	if err != nil {
		return nil, err
	}
	return &agentFile{ctx, c, path, info.(agentInfo)}, nil
}

func (f *agentFile) Name() string { return f.path }

func (f *agentFile) Stat() (os.FileInfo, error) { return f.info, nil }

func (f *agentFile) Close() error { return nil }

func (f *agentFile) ReadAt(p []byte, off int64) (int, error) {
	if off < 0 {
		return 0, os.ErrInvalid
	}
	n := 0
	for n < len(p) {
		if off >= f.info.Bytes {
			return n, io.EOF
		}
		size := int(min(int64(len(p)-n), agentChunk, f.info.Bytes-off))
		data, err := f.pinnedCall(f.ctx, "accounting-read", agentRequest{Offset: off, Length: size}, size)
		if err != nil {
			return n, err
		}
		if len(data) != size {
			return n, io.ErrUnexpectedEOF
		}
		n += copy(p[n:], data)
		off += int64(size)
	}
	return n, nil
}

// An accounting request belongs to the same route as the metadata that authorized
// the range. A failover must reopen and verify the consumer's checkpoint.
func (f *agentFile) pinnedCall(ctx context.Context, op string, in agentRequest, limit int) ([]byte, error) {
	client := f.client
	route := f.info.source
	if route != nil {
		if client.pool.current.Load() != route || route.blocked.Load() {
			return nil, errAgentChanged
		}
		client = &route.client
	}
	in.Generation = f.info.Generation
	data, err := client.call(ctx, op, in, limit)
	if route != nil && (f.client.pool.current.Load() != route || route.blocked.Load()) {
		return nil, errAgentChanged
	}
	return data, err
}

func (f *agentFile) readLines(ctx context.Context, start, end int64, visit func([]byte, int64)) (int64, error) {
	for start < end {
		size := int(min(end-start, maxAccountingRecord+1))
		data, err := f.pinnedCall(ctx, "accounting-lines", agentRequest{Offset: start, Length: size}, 2*agentChunk)
		if err != nil {
			return start, err
		}
		var lines accountingLines
		if json.Unmarshal(data, &lines) != nil || lines.Offset != start || lines.Physical < 0 || lines.Physical > start || !agentIDPattern.MatchString(lines.Source) || len(lines.Data) > size {
			return start, errors.New("invalid accounting line batch")
		}
		if len(lines.Data) == 0 {
			if size == maxAccountingRecord+1 {
				// Keep the range parser's bounded discard behavior for oversized records.
				return readAccountingRecords(ctx, struct{ io.ReaderAt }{f}, start, end, visit)
			}
			return start, nil
		}
		if lines.Data[len(lines.Data)-1] != '\n' {
			return start, io.ErrUnexpectedEOF
		}
		for len(lines.Data) > 0 {
			if err := ctx.Err(); err != nil {
				return start, err
			}
			line, rest, _ := bytes.Cut(lines.Data, []byte{'\n'})
			visit(line, start)
			start += int64(len(line) + 1)
			lines.Data = rest
		}
	}
	return start, nil
}

// Confirm only durable consumer progress. A lost response is harmless because
// consumers re-open their stored offset and retry on the next poll.
func (f *agentFile) confirm(ctx context.Context, consumer string, offset int64, boundary string) {
	if f == nil || !f.info.Journal || ctx.Err() != nil {
		return
	}
	attempt, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	_, err := f.pinnedCall(attempt, "accounting-ack", agentRequest{Offset: offset, Args: []string{consumer, boundary}}, 1024)
	if err != nil && ctx.Err() == nil {
		slog.WarnContext(ctx, "accounting acknowledgement failed", "consumer", consumer)
	}
}
