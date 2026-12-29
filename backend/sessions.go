package main

import (
	"context"
	"sync"
	"time"
)

const defaultSessionTTL = 24 * time.Hour

type session struct {
	generation   int64
	mappingIDs   string
	profileEmail string
	email        emailAddress
	info         *sessionInfo
	refreshAt    time.Time
	refresh      string // sealed refresh credentials
	binding      oidcBinding
	username     string
	expiresAt    time.Time
}

type sessionStore struct {
	entries    sync.Map
	refreshing sync.Map
}

func (s *sessionStore) start(token, username string, expiresAt time.Time) {
	s.entries.Store(token, session{username: username, expiresAt: expiresAt})
}

func (s *sessionStore) owner(token string) (string, bool) {
	entry, ok := s.load(token)
	return entry.username, ok
}
func (s *sessionStore) load(token string) (session, bool) {
	value, ok := s.entries.Load(token)
	if !ok {
		return session{}, false
	}
	entry := value.(session)
	if !time.Now().Before(entry.expiresAt) {
		s.entries.CompareAndDelete(token, entry)
		return session{}, false
	}
	return entry, true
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
