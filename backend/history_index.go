package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
)

const accountingBoundarySize = 64
const accountingTailIdle = 15 * time.Minute

type historyJobKey struct {
	id, submitted int64
}

func (job historyJob) key() historyJobKey {
	return historyJobKey{job.ID, job.Submitted}
}

type accountingRecord struct {
	owner  *string // Populated only in the merged cluster view.
	key    historyJobKey
	offset int64
	ended  int64
	size   int32 // Bounded by maxAccountingRecord.
	failed bool
}

type historyLocation struct{ queue, node string }
type ownerHistory struct {
	locations map[historyLocation]*int64
	records   []accountingRecord
	first     int
}

type accountingIndex struct {
	remote   *agentClient
	initGate sync.Once
	gate     chan struct{}
	// Metadata describes the open file as of the most recent successful update.
	info       os.FileInfo
	byteLimit  int64
	window     int64
	indexedEnd int64
	boundary   []byte
	generation string
	owners     map[string]*ownerHistory
	lastUsed   time.Time
}

// Like a mutex, but queued readers can leave when their request expires.
func (idx *accountingIndex) readGate() chan struct{} {
	idx.initGate.Do(func() { idx.gate = make(chan struct{}, 1) })
	return idx.gate
}

func (idx *accountingIndex) read(ctx context.Context, path string, limit int64, use func(io.ReaderAt) error) error {
	return idx.readSnapshot(ctx, path, limit, "", use)
}

func (idx *accountingIndex) readSnapshot(ctx context.Context, path string, limit int64, cursor string, use func(io.ReaderAt) error) error {
	gate := idx.readGate()
	select {
	case gate <- struct{}{}:
		defer func() { <-gate }()
	case <-ctx.Done():
		return ctx.Err()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if cursor != "" {
		generation, _, ok := strings.Cut(cursor, ".")
		if !ok || idx.info == nil || generation != idx.generation {
			return errHistoryCursor
		}
	}
	file, err := idx.remote.open(ctx, path)
	if err != nil {
		return err
	}
	defer file.Close()

	info, err := file.Stat()
	if err != nil {
		return err
	}
	if err := idx.update(ctx, file, info, limit); err != nil {
		return err
	}
	if err := use(file); err != nil {
		if !errors.Is(err, errHistoryCursor) && !errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded) {
			idx.info = nil
		}
		return err
	}
	idx.lastUsed = time.Now()
	return nil
}

// Keep legacy cursors usable while a client is still reading the tail.
func (idx *accountingIndex) releaseIdle(now time.Time) {
	gate := idx.readGate()
	select {
	case gate <- struct{}{}:
		defer func() { <-gate }()
	default:
		return
	}
	if now.Sub(idx.lastUsed) < accountingTailIdle {
		return
	}
	idx.info = nil
	idx.boundary = nil
	idx.owners = nil
	idx.generation = ""
}

// update reuses offsets when the active file has only grown. A new inode,
// truncation or a changed boundary requires rebuilding the bounded index.
func (idx *accountingIndex) update(ctx context.Context, file io.ReaderAt, info os.FileInfo, limit int64) error {
	if !info.Mode().IsRegular() {
		return errors.New("accounting is not a regular file")
	}
	sameFile := idx.info != nil && idx.byteLimit == limit && sameAccounting(idx.info, info)
	retained := limit
	if sameFile {
		retained = max(retained, idx.info.Size()-idx.window)
	}
	start := max(0, info.Size()-retained)
	if sameFile && info.Size() == idx.info.Size() && info.ModTime().Equal(idx.info.ModTime()) {
		return nil
	}

	owners := idx.owners
	from := start
	if sameFile && info.Size() > idx.info.Size() && info.Size()-idx.indexedEnd <= initialHistoryBytes &&
		idx.indexedEnd-int64(len(idx.boundary)) >= start {
		current, err := readAccountingBoundary(file, idx.indexedEnd, idx.window)
		if err != nil {
			return err
		}
		if bytes.Equal(current, idx.boundary) {
			from = idx.indexedEnd
		}
	}
	if from == start {
		start = max(start, info.Size()-initialHistoryBytes)
		from = start
	}
	// Collect additions separately so a canceled or failed read cannot leave
	// half an update in the shared index.
	additions, end, err := indexAccountingRange(ctx, file, from, info.Size(), info.Size())
	if err != nil {
		return err
	}
	boundary, err := readAccountingBoundary(file, end, start)
	if err != nil {
		return err
	}

	if from == start {
		var generation [16]byte
		if _, err := rand.Read(generation[:]); err != nil {
			return err
		}
		idx.generation = hex.EncodeToString(generation[:])
		owners = additions
	} else {
		for owner, added := range additions {
			if history := owners[owner]; history != nil {
				history.records = append(history.records, added.records...)
				for location, offset := range added.locations {
					history.locations[location] = offset
				}
			} else {
				owners[owner] = added
			}
		}
		for owner, history := range owners {
			for location, offset := range history.locations {
				if *offset < start {
					delete(history.locations, location)
				}
			}
			records := history.records
			history.first += sort.Search(len(records)-history.first, func(i int) bool {
				return records[history.first+i].offset >= start
			})
			switch {
			case history.first == len(records):
				delete(owners, owner)
			case history.first >= len(records)/2 && history.first > 0:
				history.records = slices.Clone(records[history.first:])
				history.first = 0
			}
		}
	}
	idx.info, idx.byteLimit, idx.window = info, limit, start
	idx.indexedEnd, idx.boundary, idx.owners = end, boundary, owners
	return nil
}

// Extend the shared index backwards without changing existing offsets.
func (idx *accountingIndex) extend(ctx context.Context, file io.ReaderAt, start int64) error {
	if start >= idx.window {
		return nil
	}
	// Include a record whose start falls in this block and whose end
	// crosses into the newer block. Do not index newer offsets twice.
	end := min(idx.indexedEnd, idx.window+maxAccountingRecord+1)
	additions, _, err := indexAccountingRange(ctx, file, start, end, idx.window)
	if err != nil {
		return err
	}
	boundary, err := readAccountingBoundary(file, idx.indexedEnd, start)
	if err != nil {
		return err
	}
	for owner, added := range additions {
		if current := idx.owners[owner]; current != nil {
			for location, offset := range current.locations {
				added.locations[location] = offset
			}
		}
		added.records = append(added.records, idx.recordsForOwner(owner)...)
		idx.owners[owner] = added
	}
	idx.window, idx.boundary = start, boundary
	return nil
}

func indexAccountingRange(ctx context.Context, file io.ReaderAt, start, end, before int64) (map[string]*ownerHistory, int64, error) {
	owners := make(map[string]*ownerHistory)
	complete, err := readAccountingRecords(ctx, file, start, end, func(line []byte, offset int64) {
		if offset >= before {
			return
		}
		job, owner, ok := parseAccountingRecord(string(line))
		if !ok {
			return
		}
		history := owners[owner]
		if history == nil {
			history = &ownerHistory{locations: make(map[historyLocation]*int64)}
			owners[strings.Clone(owner)] = history
		}
		// Clone only new keys so repeated locations never retain accounting lines.
		last := history.locations[historyLocation{job.Queue, job.Node}]
		if last == nil {
			last = new(int64)
			history.locations[historyLocation{strings.Clone(job.Queue), strings.Clone(job.Node)}] = last
		}
		*last = offset
		history.records = append(history.records, accountingRecord{key: job.key(), offset: offset, ended: job.Ended, size: int32(len(line)), failed: job.Failed != 0 || job.ExitStatus != 0})
	})
	return owners, complete, err
}

func readAccountingBoundary(file io.ReaderAt, end, start int64) ([]byte, error) {
	boundary := make([]byte, min(end-start, accountingBoundarySize))
	if len(boundary) == 0 {
		return boundary, nil
	}
	_, err := file.ReadAt(boundary, end-int64(len(boundary)))
	return boundary, err
}

// readAccountingRecords reads only [start,end), plus the byte before start
// when needed. It returns the offset after the last complete line.
func readAccountingRecords(ctx context.Context, file io.ReaderAt, start, end int64, visit func([]byte, int64)) (int64, error) {
	discard := false
	if start > 0 {
		var previous [1]byte
		if _, err := file.ReadAt(previous[:], start-1); err != nil {
			return start, err
		}
		discard = previous[0] != '\n'
	}
	if f, ok := file.(*agentFile); ok && f.info.Journal && !discard && start < end {
		return f.readLines(ctx, start, end, visit)
	}
	reader := bufio.NewReaderSize(io.NewSectionReader(file, start, end-start), historyBlockSize)
	offset, complete := start, start
	var record []byte
	for {
		if err := ctx.Err(); err != nil {
			return complete, err
		}
		part, err := reader.ReadSlice('\n')
		switch err {
		case io.EOF:
			if offset+int64(len(part)) != end {
				return complete, io.ErrUnexpectedEOF
			}
			return complete, nil
		case nil, bufio.ErrBufferFull:
		default:
			return complete, err
		}

		offset += int64(len(part))
		if err == nil {
			part = part[:len(part)-1]
		}
		discard = discard || len(record)+len(part) > maxAccountingRecord
		if err == bufio.ErrBufferFull {
			if !discard {
				record = append(record, part...)
			}
			continue
		}
		if !discard {
			if len(record) == 0 {
				visit(part, complete)
			} else {
				visit(append(record, part...), complete)
			}
		}
		complete, record, discard = offset, record[:0], false
	}
}

func (idx *accountingIndex) recordsForOwner(owner string) []accountingRecord {
	if history := idx.owners[owner]; history != nil {
		return history.records[history.first:]
	}
	return nil
}

func readIndexedJob(file io.ReaderAt, record accountingRecord, owner string) (string, historyJob, error) {
	line := make([]byte, record.size+1)
	if _, err := file.ReadAt(line, record.offset); err != nil {
		return "", historyJob{}, err
	}
	text := string(line[:record.size])
	job, actualOwner, ok := parseAccountingRecord(text)
	if line[record.size] != '\n' || !ok || actualOwner != owner || job.key() != record.key {
		return "", historyJob{}, errors.New("accounting record changed after indexing")
	}
	return text, job, nil
}
