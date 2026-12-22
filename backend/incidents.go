package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"
)

const incidentSchema = `CREATE TABLE IF NOT EXISTS ageui_incidents (
 cluster_id TEXT NOT NULL, channel TEXT NOT NULL, snapshot TEXT NOT NULL,
 PRIMARY KEY(cluster_id,channel))`
const reminderSeconds = 30 * 60

// Only pinned objects are tracked. An empty state is a healthy baseline.
// Item links an open incident to its existing inbox row across leader changes.
type incident struct {
	State, Path, Kind   string
	Started, Last, Item int64
	Changes             int
	Baseline            bool
}
type incidentSnapshot struct {
	at     time.Time
	nodes  map[string]nodeStatus
	queues map[string]map[string]*string
	events []clusterEvent
}

func newIncidentSnapshot(at time.Time, nodes []nodeStatus, events []clusterEvent) incidentSnapshot {
	x := incidentSnapshot{at: at, nodes: map[string]nodeStatus{}, queues: map[string]map[string]*string{}, events: events}
	for _, node := range nodes {
		x.nodes[node.Name] = node
		for _, q := range node.Queues {
			name, _, _ := strings.Cut(q.Name, "@")
			if x.queues[name] == nil {
				x.queues[name] = map[string]*string{}
			}
			x.queues[name][node.Name] = q.State
		}
	}
	return x
}

func (x incidentSnapshot) nodeSignal(name string, p favoriteNotifications) (string, string, bool) {
	node, ok := x.nodes[name]
	if !ok {
		if p.NodeAvailability {
			return "missing", "node_missing", true
		}
		return "", "", false
	}
	unreachable, known := nodeReachability(node.Queues)
	if !known {
		return "", "", false
	}
	flags := ""
	if p.NodeLoad {
		for _, q := range node.Queues {
			if q.State != nil && strings.ContainsAny(*q.State, "aA") {
				flags = "a"
				break
			}
		}
	}
	if p.NodeAvailability && unreachable {
		return flags + "u", "node_unreachable", true
	}
	return flags, "load_alarm", true
}

// The first sample establishes a baseline. Confirm a new problem only on
// the next successful sample, even if its flags changed in the meantime.
func (i *incident) observe(n *favoriteNotice, state string, now int64) (update, alert bool) {
	if state == "" || state == "-" {
		if i.Last == 0 {
			*i = incident{}
			return false, false
		}
		switch i.Kind {
		case "node_missing":
			n.Kind = "node_returned"
		case "node_unreachable":
			n.Kind = "node_reachable"
		case "load_alarm":
			n.Kind = "load_recovered"
		}
		n.Severity = "recovery"
		n.Ended = now
		state = "-"
	} else {
		if i.Baseline {
			return false, false
		}
		switch {
		case n.Kind == "node_unreachable" || n.Kind == "queue_changed" && strings.ContainsAny(state, "Eu"):
			n.Severity = "error"
		default:
			n.Severity = "warning"
		}
	}
	if i.Started == 0 {
		*i = incident{State: state, Kind: n.Kind, Path: "- → " + state, Started: now, Changes: 1}
		return false, false
	}
	if now <= i.Started {
		return false, false
	}
	changed := state != i.State
	if changed {
		i.State = state
		i.Changes++
		i.Path += " → " + state
		if i.Changes > 20 {
			parts := strings.Split(i.Path, " → ")
			i.Path = "… → " + strings.Join(parts[len(parts)-20:], " → ")
		}
	}
	alert = i.Last == 0 || n.Ended > 0 || now-i.Last >= reminderSeconds
	if alert {
		i.Last = now
	}
	n.Started, n.Change, n.Transitions = i.Started, i.Path, i.Changes
	return changed || alert, alert
}

type incidentKey struct{ Owner, Category, Name, Host string }

func (k incidentKey) id() string { data, _ := json.Marshal(k); return string(data) }

func (s *jobShareStore) publishSnapshot(ctx context.Context, x incidentSnapshot, owners map[favoriteKey][]string, subs map[string]subscription, channel, origin string) error {
	zones := map[string]*time.Location{}
	// Fetch time zones in one query per snapshot, without opening a second
	// connection inside the SQLite transaction. Missing profiles use UTC.
	if channel == "email" && len(subs) > 0 && len(owners) > 0 {
		rows, err := s.db.QueryContext(ctx, "SELECT owner,timezone FROM ageui_profiles WHERE cluster_id=$1 AND timezone<>''", s.cluster)
		if err == nil {
			locations := map[string]*time.Location{}
			for rows.Next() {
				var user, zone string
				if err = rows.Scan(&user, &zone); err != nil {
					rows.Close()
					return err
				}
				if subs[user].favoriteNotifications == (favoriteNotifications{}) {
					continue
				}
				if _, ok := locations[zone]; !ok {
					locations[zone], _ = profileLocation(zone)
				}
				zones[user] = locations[zone]
			}
			rows.Close()
			if err = rows.Err(); err != nil {
				return err
			}
		}
	}
	tx, err := workerTx(ctx, s.db)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var raw string
	err = tx.QueryRowContext(ctx, "SELECT snapshot FROM ageui_incidents WHERE cluster_id=$1 AND channel=$2", s.cluster, channel).Scan(&raw)
	old := map[string]incident{}
	if err == nil {
		if err = json.Unmarshal([]byte(raw), &old); err != nil {
			return err
		}
	} else if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	next := map[string]incident{}
	// A missing host is not evidence that its queue recovered. Keep an
	// already confirmed incident until the instance can be observed again.
	for id, prior := range old {
		if prior.Last == 0 {
			continue
		}
		var k incidentKey
		if err = json.Unmarshal([]byte(id), &k); err != nil {
			return err
		}
		if k.Category == "queue" && subs[k.Owner].QueueState && slices.Contains(owners[favoriteKey{"queue", k.Name}], k.Owner) {
			if _, exists := x.queues[k.Name][k.Host]; !exists {
				next[id] = prior
			}
		}
	}
	mail := jobMail{}
	var stats noticeStats
	now := x.at.Unix()
	type batchKey struct{ owner, kind string }
	capacity := map[batchKey][]inboxItem{}
	emit := func(owner string, n favoriteNotice, link *incident, alert bool) error {
		if channel == "email" {
			if alert {
				mail.add(owner, jobNotice{favorite: &n})
			}
			return nil
		}
		details, _ := json.Marshal(n)
		item := inboxItem{Kind: n.Kind, Category: n.Category, Severity: n.Severity, Details: details, Created: now}
		if link == nil {
			key := batchKey{owner, n.Kind}
			capacity[key] = append(capacity[key], item)
			return nil
		}
		if link.Item != 0 {
			g, err := s.readGroup(ctx, tx, owner, link.Item)
			if err != nil {
				return err
			}
			for j, m := range g.Members {
				var prior favoriteNotice
				if err = json.Unmarshal(m.Details, &prior); err != nil {
					return err
				}
				if prior.Name == n.Name && prior.Related == n.Related && prior.Started == n.Started {
					g.Members[j] = item
					_, err = s.writeGroup(ctx, tx, owner, link.Item, g, alert, now)
					return err
				}
			}
			return errors.New("incident member missing")
		}
		id, err := s.appendGroup(ctx, tx, owner, "favorite/"+n.Kind, []inboxItem{item}, true, &stats)
		link.Item = id
		return err
	}
	track := func(k incidentKey, kind, state string, known bool) error {
		id := k.id()
		current, found := old[id]
		if !known {
			if found {
				next[id] = current
			}
			return nil
		}
		if !found {
			next[id] = incident{Baseline: state != "" && state != "-"}
			return nil
		}
		n := favoriteNotice{Category: k.Category, Name: k.Name, Related: k.Host, At: x.at, Kind: kind}
		pending := current.Started != 0 && current.Last == 0
		update, alert := current.observe(&n, state, now)
		if pending && current.Started == 0 {
			stats.suppressed++
		}
		if update && !alert {
			stats.aggregated++
		}
		if update {
			if err := emit(k.Owner, n, &current, alert); err != nil {
				return err
			}
			if n.Ended != 0 {
				current = incident{}
			}
		}
		next[id] = current
		return nil
	}
	for key, users := range owners {
		for _, user := range users {
			p := subs[user].favoriteNotifications
			k := incidentKey{Owner: user, Category: key.kind, Name: key.name}
			if key.kind == "node" && (p.NodeAvailability || p.NodeLoad) {
				state, kind, known := x.nodeSignal(key.name, p)
				if err = track(k, kind, state, known); err != nil {
					return err
				}
			} else if key.kind == "queue" && p.QueueState {
				for host, value := range x.queues[key.name] {
					k.Host = host
					state := ""
					if value != nil {
						state = *value
					}
					// Queue instances expose host alarms too. Avoid a second notification
					// for flags already covered by this user's pinned node in this channel.
					if slices.Contains(owners[favoriteKey{"node", host}], user) {
						if p.NodeLoad {
							state = strings.NewReplacer("a", "", "A", "").Replace(state)
						}
						if p.NodeAvailability {
							if down, _ := nodeReachability(x.nodes[host].Queues); down {
								state = strings.ReplaceAll(state, "u", "")
							}
						}
					}
					if err = track(k, "queue_changed", state, value != nil); err != nil {
						return err
					}
				}
			}
		}
	}
	for _, e := range x.events {
		n, ok := capacityNotice(e)
		if !ok {
			continue
		}
		for _, user := range owners[favoriteKey{n.Category, n.Name}] {
			if sub := subs[user]; sub.matches(n.Kind) && sub.updated <= now {
				if err = emit(user, n, nil, true); err != nil {
					return err
				}
			}
		}
	}
	for key, items := range capacity {
		if _, err = s.appendGroup(ctx, tx, key.owner, "favorite/"+key.kind, items, false, &stats); err != nil {
			return err
		}
	}
	encoded, err := json.Marshal(next)
	if err != nil {
		return err
	}
	if string(encoded) != raw && (raw != "" || len(next) > 0) {
		_, err = tx.ExecContext(ctx, `INSERT INTO ageui_incidents(cluster_id,channel,snapshot) VALUES($1,$2,$3)
 ON CONFLICT(cluster_id,channel) DO UPDATE SET snapshot=excluded.snapshot`, s.cluster, channel, string(encoded))
		if err != nil {
			return err
		}
	}
	if err = s.queueBatches(ctx, tx, subs, mail, zones, x.at, origin); err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	if channel == "inbox" {
		s.notificationMetrics().record(stats)
	}
	return nil
}
