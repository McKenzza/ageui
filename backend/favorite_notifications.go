package main

import (
	"context"
	"errors"
	"net/url"
	"strings"
	"time"
)

type favoriteNotifications struct {
	NodeAvailability bool `json:"favoriteNodeAvailability,omitempty"`
	NodeLoad         bool `json:"favoriteNodeLoad,omitempty"`
	NodeSlots        bool `json:"favoriteNodeSlots,omitempty"`
	QueueState       bool `json:"favoriteQueueState,omitempty"`
	QueueSlots       bool `json:"favoriteQueueSlots,omitempty"`
	QueueMembers     bool `json:"favoriteQueueMembers,omitempty"`
}

type favoriteNotice struct {
	Category    string    `json:"-"`
	Kind        string    `json:"-"`
	Severity    string    `json:"-"`
	At          time.Time `json:"-"`
	Name        string    `json:"name"`
	Related     string    `json:"related,omitempty"`
	Change      string    `json:"change,omitempty"`
	Started     int64     `json:"started,omitempty"`
	Ended       int64     `json:"ended,omitempty"`
	Transitions int       `json:"transitions,omitempty"`
}

type favoriteKey struct{ kind, name string }

// Availability and queue state come from consecutive snapshots in incidents.go.
// Capacity changes do not require a second observation.
func capacityNotice(e clusterEvent) (favoriteNotice, bool) {
	n := favoriteNotice{Category: "node", Name: e.Object, Kind: e.Kind, At: e.At, Severity: "info"}
	switch e.Kind {
	case "slots_changed":
	case "queue_slots_changed", "queue_added", "queue_removed":
		n.Category = "queue"
		n.Name, n.Related, _ = strings.Cut(e.Object, "@")
		if e.Kind == "queue_removed" {
			n.Severity = "warning"
		}
	default:
		return n, false
	}
	before, after := e.Before, e.After
	if before == "" {
		before = "-"
	}
	if after == "" {
		after = "-"
	}
	n.Change = before + " → " + after
	return n, true
}

func (p favoriteNotifications) matches(kind string) bool {
	switch kind {
	case "node_added", "node_missing", "node_returned", "node_unreachable", "node_reachable":
		return p.NodeAvailability
	case "load_alarm", "load_recovered":
		return p.NodeLoad
	case "slots_changed":
		return p.NodeSlots
	case "queue_changed":
		return p.QueueState
	case "queue_slots_changed":
		return p.QueueSlots
	case "queue_added", "queue_removed":
		return p.QueueMembers
	}
	return false
}

func (n favoriteNotice) card(t func(string) string, origin string, loc *time.Location) mailCard {
	tone := n.Severity
	if tone == "recovery" {
		tone = "success"
	}
	c := mailCard{Title: mailLabel(n.Name), Status: t(n.Kind), Tone: tone, Codes: mailLabel(n.Change), Note: n.At.In(loc).Format("2006-01-02 15:04:05 -0700")}
	if n.Started > 0 {
		c.Note = time.Unix(n.Started, 0).In(loc).Format("2006-01-02 15:04:05 -0700") + " → " + c.Note + " · " + mailDuration(float64(n.At.Unix()-n.Started))
	}
	if n.Related != "" {
		label := "Node"
		if n.Category == "node" {
			label = "Queue"
		}
		c.Fields = []mailField{{Label: t(label), Value: mailLabel(n.Related)}}
	}
	if origin != "" {
		c.Action = t("Open in AgeUI")
		c.Link = origin + "/?" + n.Category + "=" + url.QueryEscape(n.Name)
	}
	return c
}

func (s *jobShareStore) favoriteOwners(ctx context.Context) (map[favoriteKey][]string, error) {
	const query = "SELECT kind,name,owner FROM ageui_favorites WHERE cluster_id=$1"
	rows, err := s.db.QueryContext(ctx, query, s.cluster)
	if err != nil {
		if err = s.ensureFavorites(ctx); err != nil {
			return nil, err
		}
		rows, err = s.db.QueryContext(ctx, query, s.cluster)
		if err != nil {
			return nil, err
		}
	}
	defer rows.Close()
	owners := map[favoriteKey][]string{}
	for rows.Next() {
		var key favoriteKey
		var owner string
		if err = rows.Scan(&key.kind, &key.name, &owner); err != nil {
			return nil, err
		}
		owners[key] = append(owners[key], owner)
	}
	return owners, rows.Err()
}

func (a *application) notifyFavorites(parent context.Context, at time.Time, nodes []nodeStatus, events []clusterEvent) error {
	ctx, cancel := context.WithTimeout(parent, 5*time.Second)
	defer cancel()
	s := a.shares
	if err := s.ensureInbox(ctx); err != nil {
		return err
	}
	owners, err := s.favoriteOwners(ctx)
	if err != nil {
		return err
	}
	snapshot := newIncidentSnapshot(at, nodes, events)
	inbox, err := s.inboxSubscriptions(ctx)
	if err == nil {
		err = s.publishSnapshot(ctx, snapshot, owners, inbox, "inbox", a.origin)
	}
	if a.mailer == nil {
		return err
	}
	subs, emailErr := s.subscriptions(ctx, "")
	if emailErr == nil {
		emailErr = s.publishSnapshot(ctx, snapshot, owners, subs, "email", a.origin)
	}
	return errors.Join(err, emailErr)
}
