package main

import (
	"cmp"
	"context"
	"io"
	"slices"
	"strings"
)

// Only fixed column expressions may be used in ORDER BY.
func historySortColumn(field string, postgres bool) string {
	switch field {
	case "id":
		return "job_id"
	case "ended":
		return "ended"
	case "owner":
		return "owner_name"
	case "name":
		return "name_search"
	case "queue":
		return "queue_search"
	case "node":
		return "node_search"
	}
	key := map[string]string{"task": "task_number", "runtime": "runtime_seconds", "exit": "exit_status", "failed": "failed"}[field]
	if key == "" {
		return ""
	}
	if postgres {
		return "COALESCE((payload::json->>'" + key + "')::double precision,-1)"
	}
	return "COALESCE(json_extract(payload,'$." + key + "'),-1)"
}

// Keep the seek keys unique even when IDs are reused or owners share an ID.
// The snapshot supplies the sort value for columns not encoded in the cursor.
func (a *historyArchive) sortedPage(owner string, f historyFilters, snap archiveSnapshot, where string, args []any) (string, []any, string, bool, error) {
	field := f.sortBy
	if field == "" {
		field = "ended"
	}
	columns := []string{"job_id", "submitted"}
	if field != "id" && field != "owner" {
		columns = append([]string{historySortColumn(field, a.postgres)}, columns...)
	}
	if f.cluster {
		if field == "owner" {
			columns = append([]string{"owner_name"}, columns...)
		} else {
			columns = append(columns, "owner_name")
		}
	}
	reverse := snap.lastSize > 0 || (snap.seek != nil && snap.seek.reverse)
	direction, op := " DESC", "<"
	if f.ascending != reverse {
		direction, op = " ASC", ">"
	}
	order := " ORDER BY " + strings.Join(columns, direction+",") + direction
	if snap.seek == nil {
		return where, args, order, reverse, nil
	}
	k := snap.seek.key
	if f.cluster && k.Owner == "" {
		return "", nil, "", false, errHistoryCursor
	}
	values := []any{k.ID, k.Submitted}
	if f.cluster {
		values = append(values, k.Owner)
	}
	keys := "(" + strings.Join(columns, ",") + ")"
	switch field {
	case "ended", "id":
		if field == "ended" {
			values = append([]any{k.Ended}, values...)
		}
		where, args = historyCondition(where, args, " AND "+keys+op+"("+strings.Repeat("%s,", len(values)-1)+"%s)", values...)
	default:
		if f.cluster {
			owner = k.Owner
		}
		where, args = historyCondition(where, args, " AND "+keys+op+"(SELECT "+strings.Join(columns, ",")+
			" FROM ageui_history_job WHERE cluster=$1 AND version_at<=$2 AND (valid_until IS NULL OR valid_until>$2) AND owner_name=%s AND job_id=%s AND submitted=%s)", owner, k.ID, k.Submitted)
	}
	return where, args, order, reverse, nil
}

type tailSort struct {
	indexes []int
	text    []string
	numbers []float64
}

func (s *tailSort) add(index int, field string, job historyJob, line string) {
	s.indexes = append(s.indexes, index)
	switch field {
	case "name", "queue", "node":
		value := job.Name
		if field == "queue" {
			value = job.Queue
		} else if field == "node" {
			value = job.Node
		}
		s.text = append(s.text, strings.Clone(strings.ToLower(value)))
	case "exit", "failed", "task", "runtime":
		value := float64(-1)
		switch field {
		case "exit":
			value = float64(job.ExitStatus)
		case "failed":
			value = float64(job.Failed)
		case "task":
			if task := accountingTask(strings.SplitN(line, ":", 37)); task != nil {
				value = float64(*task)
			}
		case "runtime":
			if seconds := accountingRuntime(strings.SplitN(line, ":", 37), job); seconds != nil {
				value = *seconds
			}
		}
		s.numbers = append(s.numbers, value)
	}
}

func (s *tailSort) page(ctx context.Context, file io.ReaderAt, records []accountingRecord, owner string, snap historySnapshot, f historyFilters, number, limit int, page *historyPage) error {
	order := make([]int, len(s.indexes))
	for i := range order {
		order[i] = i
	}
	record := func(i int) accountingRecord { return records[s.indexes[i]] }
	slices.SortFunc(order, func(i, j int) int {
		if !f.ascending {
			i, j = j, i
		}
		a, b := record(i), record(j)
		var primary int
		switch {
		case f.sortBy == "ended":
			primary = cmp.Compare(a.ended, b.ended)
		case f.sortBy == "owner" && f.cluster:
			primary = cmp.Compare(*a.owner, *b.owner)
		case s.text != nil:
			primary = cmp.Compare(s.text[i], s.text[j])
		case s.numbers != nil:
			primary = cmp.Compare(s.numbers[i], s.numbers[j])
		}
		diff := cmp.Or(primary, cmp.Compare(a.key.id, b.key.id), cmp.Compare(a.key.submitted, b.key.submitted))
		if diff == 0 && f.cluster {
			return cmp.Compare(*a.owner, *b.owner)
		}
		return diff
	})
	start := 0
	if number > 0 {
		start = (number - 1) * limit
	} else if snap.before != snap.end {
		index := slices.IndexFunc(order, func(i int) bool { return record(i).offset == snap.before })
		if index < 0 {
			return errHistoryCursor
		}
		start = index + 1
	}
	cursor := func(pos int) string {
		if pos == 0 {
			return page.SnapshotCursor
		}
		prev := record(order[pos-1])
		return snap.cursor(prev.offset, snap.isOlder(prev))
	}
	page.PageCursor = cursor(start)
	end := min(start+limit, len(order))
	if end < len(order) {
		page.NextCursor = cursor(end)
	}
	for _, i := range order[start:end] {
		if err := ctx.Err(); err != nil {
			return err
		}
		r := record(i)
		if f.cluster {
			owner = *r.owner
		}
		line, job, err := readIndexedJob(file, r, owner)
		if err != nil {
			return err
		}
		if f.cluster {
			job.Owner = owner
		}
		columns := strings.SplitN(line, ":", 37)
		job.TaskNumber = accountingTask(columns)
		job.RuntimeSeconds = accountingRuntime(columns, job)
		page.Jobs = append(page.Jobs, job)
	}
	return nil
}
