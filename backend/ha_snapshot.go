package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"time"
)

// Snapshots are immutable after publication. Only encode when a source changes.
// Topology is deliberately omitted from the public node JSON.
type clusterSnapshot struct {
	Jobs       map[string][]job
	JobsAt     time.Time
	JobsStale  bool
	Slots      map[string]queueSlots
	SlotsAt    *time.Time
	SlotsStale bool
	Hosts      map[string]queueHostMembership
	HostsStale bool
	Nodes      nodeStatusSnapshot
	Topology   map[string]nodeTopology
	Archive    *archiveStatus
}

type snapshotVersion struct {
	jobs                              time.Time
	nodes, slots                      *time.Time
	hosts                             uint64
	jobsStale, nodesStale, slotsStale bool
	archive                           archiveStatus
}

func (a *application) captureSnapshot() (clusterSnapshot, snapshotVersion) {
	var s clusterSnapshot
	a.jobs.mu.RLock()
	s.Jobs, s.JobsAt, s.JobsStale = a.jobs.byOwner, a.jobs.updatedAt, a.jobs.stale
	a.jobs.mu.RUnlock()
	q := a.queueUsage.snapshot()
	s.Slots, s.SlotsAt, s.SlotsStale = q.slots, q.UpdatedAt, q.Stale
	a.queueHosts.mu.RLock()
	s.Hosts, s.HostsStale = a.queueHosts.membership, a.queueHosts.stale
	hosts := a.queueHosts.revision
	a.queueHosts.mu.RUnlock()
	a.nodeStatus.mu.RLock()
	s.Nodes = a.nodeStatus.snapshot
	a.nodeStatus.mu.RUnlock()
	s.Archive = a.historyArchive.currentStatus()
	v := snapshotVersion{jobs: s.JobsAt, nodes: s.Nodes.UpdatedAt, slots: s.SlotsAt, hosts: hosts, jobsStale: s.JobsStale, nodesStale: s.Nodes.Stale, slotsStale: s.SlotsStale}
	if s.Archive != nil {
		v.archive = *s.Archive
	}
	return s, v
}

func (a *application) installSnapshot(s clusterSnapshot) {
	jobs := summarizeQueueJobs(s.Jobs)
	a.jobs.mu.Lock()
	if !s.JobsAt.Before(a.jobs.updatedAt) {
		a.jobs.byOwner, a.jobs.byQueue, a.jobs.updatedAt, a.jobs.stale = s.Jobs, jobs, s.JobsAt, s.JobsStale
	}
	a.jobs.mu.Unlock()
	a.queueUsage.mu.Lock()
	a.queueUsage.slots, a.queueUsage.updatedAt, a.queueUsage.stale = s.Slots, s.SlotsAt, s.SlotsStale
	a.queueUsage.mu.Unlock()
	a.queueHosts.mu.Lock()
	a.queueHosts.membership, a.queueHosts.stale = s.Hosts, s.HostsStale
	a.queueHosts.mu.Unlock()
	for i, node := range s.Nodes.Nodes {
		s.Nodes.Nodes[i].topology = s.Topology[node.Name]
	}
	resources, total := summarizeQueueResources(s.Nodes.Nodes)
	a.nodeStatus.mu.Lock()
	a.nodeStatus.snapshot, a.nodeStatus.queueResources, a.nodeStatus.totalQueueMemory = s.Nodes, resources, total
	a.nodeStatus.mu.Unlock()
	if s.Archive != nil && a.historyArchive != nil {
		a.historyArchive.mu.Lock()
		a.historyArchive.status = *s.Archive
		a.historyArchive.mu.Unlock()
	}
}

func (a *application) publishSnapshots(ctx context.Context) {
	ticker := time.NewTicker(haInterval)
	defer ticker.Stop()
	var last snapshotVersion
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		s, v := a.captureSnapshot()
		if s.JobsAt.IsZero() {
			continue
		}
		if v != last {
			s.Topology = make(map[string]nodeTopology)
			for _, node := range s.Nodes.Nodes {
				if node.topology.CPU != "" {
					s.Topology[node.Name] = node.topology
				}
			}
			data, err := json.Marshal(s)
			if err == nil {
				write, cancel := context.WithTimeout(ctx, 5*time.Second)
				_, err = workerExec(write, a.ha.db, `INSERT INTO ageui_ha_snapshot(cluster,revision,payload,updated)
 VALUES($1,1,$2,now()) ON CONFLICT(cluster) DO UPDATE SET revision=ageui_ha_snapshot.revision+1,payload=excluded.payload,updated=now()`, a.ha.cluster, data)
				cancel()
			}
			if err != nil {
				slog.Warn("ha_snapshot_write_failed")
				continue
			}
			last = v
		}
		a.ha.markSynced()
	}
}

func (a *application) pullSnapshot(ctx context.Context) error {
	h := a.ha
	var data []byte
	var revision int64
	err := h.db.QueryRowContext(ctx, `SELECT revision, CASE WHEN revision<>$2 THEN payload END FROM ageui_ha_snapshot
 WHERE cluster=$1 AND updated>now()-interval '90 seconds'`, h.cluster, h.revision).Scan(&revision, &data)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if revision != h.revision {
		var s clusterSnapshot
		if err = json.Unmarshal(data, &s); err != nil {
			return err
		}
		a.installSnapshot(s)
		h.revision = revision
	}
	h.markSynced()
	return nil
}
