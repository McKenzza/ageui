package main

import (
	"context"
	"sync"
	"time"
)

const defaultSessionTTL = 24 * time.Hour

type session struct {
	binding   oidcBinding
	username  string
	expiresAt time.Time
}

type sessionStore struct {
	entries sync.Map
}

func (s *sessionStore) start(token, username string, expiresAt time.Time) {
	s.entries.Store(token, session{username: username, expiresAt: expiresAt})
}

func (s *sessionStore) owner(token string) (string, bool) {
	value, ok := s.entries.Load(token)
	if !ok {
		return "", false
	}
	entry := value.(session)
	if !time.Now().Before(entry.expiresAt) {
		s.entries.CompareAndDelete(token, entry)
		return "", false
	}
	return entry.username, true
}

func (s *sessionStore) delete(token string) {
	s.entries.Delete(token)
}

func (s *sessionStore) purgeExpired(now time.Time) {
	s.entries.Range(func(token, value any) bool {
		entry := value.(session)
		if !now.Before(entry.expiresAt) {
			s.entries.CompareAndDelete(token, entry)
		}
		return true
	})
}

func (s *sessionStore) cleanup(ctx context.Context) {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-ticker.C:
			s.purgeExpired(now)
		}
	}
}
