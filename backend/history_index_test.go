package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type accountingReadCounter struct {
	*os.File
	bytes int
}

func (file *accountingReadCounter) ReadAt(buf []byte, offset int64) (int, error) {
	n, err := file.File.ReadAt(buf, offset)
	file.bytes += n
	return n, err
}

func accountingFixtureRecord(owner string, id int) string {
	return fmt.Sprintf("queue:node:group:%s:job-%d:%d:acct:0:1:2:3:0:0:1\n", owner, id, id)
}

func TestAccountingIndexReadsOnlyAppendedData(t *testing.T) {
	path := filepath.Join(t.TempDir(), "accounting")
	const owner = "alice"
	newRecord := accountingFixtureRecord(owner, 2)
	original := strings.Repeat("# accounting filler\n", 1<<16) + accountingFixtureRecord(owner, 1)
	if err := os.WriteFile(path, []byte(original+newRecord[:12]), 0600); err != nil {
		t.Fatal(err)
	}
	file, err := os.OpenFile(path, os.O_APPEND|os.O_RDWR, 0600)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	counted := &accountingReadCounter{File: file}
	var index accountingIndex
	update := func() int {
		t.Helper()
		info, err := file.Stat()
		if err != nil {
			t.Fatal(err)
		}
		counted.bytes = 0
		if err := index.update(context.Background(), counted, info, minHistoryBytes); err != nil {
			t.Fatal(err)
		}
		return counted.bytes
	}
	if got := update(); got < len(original) {
		t.Fatalf("first update read %d bytes, want the initial window", got)
	}
	if records := index.recordsForOwner(owner); len(records) != 1 || records[0].key.id != 1 {
		t.Fatalf("incomplete record was indexed: %+v", records)
	}
	if got := update(); got != 0 {
		t.Fatalf("unchanged file reread %d bytes", got)
	}

	if _, err := file.WriteString(newRecord[12:] + accountingFixtureRecord("bob", 3)); err != nil {
		t.Fatal(err)
	}
	if got, maxRead := update(), len(newRecord)+len(accountingFixtureRecord("bob", 3))+2*accountingBoundarySize+1; got > maxRead {
		t.Fatalf("append reread %d bytes, want at most %d", got, maxRead)
	}
	alice, bob := index.recordsForOwner(owner), index.recordsForOwner("bob")
	if len(alice) != 2 || alice[1].key.id != 2 || len(bob) != 1 || bob[0].key.id != 3 {
		t.Fatalf("unexpected owner index after append: alice=%+v bob=%+v", alice, bob)
	}
	counted.bytes = 0
	_, job, err := readIndexedJob(counted, alice[1], owner)
	if err != nil || job.ID != 2 || counted.bytes != len(newRecord) {
		t.Fatalf("reading one job: %+v, read %d bytes, error %v", job, counted.bytes, err)
	}
}

func TestAccountingIndexDropsOldOffsetsOnSlideAndRotation(t *testing.T) {
	path := filepath.Join(t.TempDir(), "accounting")
	const owner = "alice"
	record := func(id int) string { return accountingFixtureRecord(owner, id) }
	write := func(content string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	var index accountingIndex
	limit := int64(len(record(1))*4 + accountingBoundarySize)
	check := func(want ...int64) {
		t.Helper()
		page, err := index.page(context.Background(), path, owner, "", 10, limit, historyFilters{}, false, 0, 0)
		if err != nil || len(page.Jobs) != len(want) {
			t.Fatalf("page %+v, want IDs %v (%v)", page, want, err)
		}
		for i, job := range page.Jobs {
			if job.ID != want[i] {
				t.Fatalf("job %d = %d, want %d", i, job.ID, want[i])
			}
		}
	}
	write(record(1) + strings.Repeat("# filler\n", 16) + record(2) + record(3))
	check(3, 2)
	file, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal(err)
	}
	_, err = file.WriteString(strings.Repeat("# filler\n", 7) + record(4) + record(5))
	closeErr := file.Close()
	if err != nil || closeErr != nil {
		t.Fatalf("appending fixture: %v, %v", err, closeErr)
	}
	check(5, 4, 3, 2)

	// A copy-truncated file may have grown beyond the previous size before the next request.
	write(strings.Repeat("# replacement\n", 40) + record(6))
	check(6)
	if err := os.Rename(path, path+".1"); err != nil {
		t.Fatal(err)
	}
	write(record(7))
	check(7)
}

func TestReleaseIdleAccountingTail(t *testing.T) {
	path := filepath.Join(t.TempDir(), "accounting")
	data := []byte(accountingFixtureRecord("alice", 9))
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	var idx accountingIndex
	read := func(cursor string) (historyPage, error) {
		return idx.page(ctx, path, "alice", cursor, 20, defaultHistoryBytes, historyFilters{}, false, 0, 0)
	}
	page, err := read("")
	if err != nil {
		t.Fatal(err)
	}
	idx.releaseIdle(idx.lastUsed.Add(accountingTailIdle - time.Second))
	if _, err := read(page.SnapshotCursor); err != nil {
		t.Fatalf("recent cursor did not survive cleanup: %v", err)
	}
	expiredAt := idx.lastUsed.Add(accountingTailIdle)
	idx.readGate() <- struct{}{}
	idx.releaseIdle(expiredAt)
	if idx.owners == nil {
		t.Fatal("cleanup discarded an in-use index")
	}
	<-idx.readGate()
	idx.releaseIdle(expiredAt)
	if idx.info != nil || idx.owners != nil || idx.boundary != nil {
		t.Fatal("idle tail retained its cached records")
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if _, err := read(page.SnapshotCursor); !errors.Is(err, errHistoryCursor) {
		t.Fatalf("expired cursor opened the accounting file: %v", err)
	}
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	fresh, err := read("")
	if err != nil || len(fresh.Jobs) != 1 || fresh.SnapshotCursor == page.SnapshotCursor {
		t.Fatalf("fresh tail request could not rebuild the expired index: %+v, %v", fresh, err)
	}
}
