package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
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
		client := f.client
		if route := f.info.source; route != nil {
			if client.pool.current.Load() != route || route.blocked.Load() {
				return n, errAgentChanged
			}
			client = &route.client
		}
		data, err := client.call(f.ctx, "accounting-read", agentRequest{Generation: f.info.Generation, Offset: off, Length: size}, size)
		if err != nil {
			return n, err
		}
		if f.info.source != nil && f.client.pool.current.Load() != f.info.source {
			return n, errAgentChanged
		}
		if len(data) != size {
			return n, io.ErrUnexpectedEOF
		}
		n += copy(p[n:], data)
		off += int64(size)
	}
	return n, nil
}
