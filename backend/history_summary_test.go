package main

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"
)

func TestHistorySummarySharing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var c historyCache
		ctx, cancel := context.WithCancel(t.Context())
		release := make(chan struct{})
		calls := 0
		load := func(work context.Context) (historySummary, error) {
			calls++
			select {
			case <-work.Done():
				return historySummary{}, work.Err()
			case <-release:
				return historySummary{Total: 42}, nil
			}
		}
		first := make(chan error, 1)
		go func() {
			_, err := cachedHistory(ctx, &c, cacheKey("summary", "snapshot"), time.Minute, load)
			first <- err
		}()
		synctest.Wait()
		second := make(chan historySummary, 1)
		go func() {
			s, _ := cachedHistory(t.Context(), &c, cacheKey("summary", "snapshot"), time.Minute, load)
			second <- s
		}()
		synctest.Wait()
		cancel()
		if !errors.Is(<-first, context.Canceled) {
			t.Fatal("cancelled request returned success")
		}
		close(release)
		if s := <-second; s.Total != 42 {
			t.Fatalf("shared request cancelled: %+v", s)
		}
		s, err := cachedHistory(t.Context(), &c, cacheKey("summary", "snapshot"), time.Minute, load)
		if err != nil || s.Total != 42 || calls != 1 {
			t.Fatalf("cache miss: %+v %v calls=%d", s, err, calls)
		}
		time.Sleep(time.Minute + time.Second)
		_, _ = cachedHistory(t.Context(), &c, cacheKey("summary", "snapshot"), time.Minute, load)
		if calls != 2 {
			t.Fatal("expired summary reused")
		}
	})
}

func TestHistorySummaryAbandoned(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var c historyCache
		ctx, cancel := context.WithCancel(t.Context())
		stopped := make(chan struct{})
		go func() {
			_, _ = cachedHistory(ctx, &c, cacheKey("summary", "key"), time.Minute, func(work context.Context) (historySummary, error) {
				<-work.Done()
				close(stopped)
				return historySummary{}, work.Err()
			})
		}()
		synctest.Wait()
		cancel()
		<-stopped
		synctest.Wait()
		if len(c.entries) != 0 {
			t.Fatal("abandoned result cached")
		}
	})
}
