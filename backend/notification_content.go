package main

import (
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
)

const maxNotices = 50

// Keep job-controlled text on one line and never include the submission
// command, environment, paths or credentials in email.
func mailLabel(value string) string {
	var b strings.Builder
	for _, r := range value {
		if b.Len() >= 180 {
			b.WriteString("…")
			break
		}
		if unicode.IsPrint(r) {
			b.WriteRune(r)
		} else {
			b.WriteByte(' ')
		}
	}
	return strings.TrimSpace(b.String())
}

func mailDuration(seconds float64) string {
	n := int64(math.Round(seconds))
	return fmt.Sprintf("%02d:%02d:%02d", n/3600, n/60%60, n%60)
}

type jobNotice struct {
	reason                          string
	favorite                        *favoriteNotice
	id, submitted, started, ended   int64
	name, queue, node, event, tasks string
	slots, minutes                  int
	failed, exit                    int64
	runtime, cpu                    *float64
	vmem                            float64
	array                           *arraySummary
	actionFailed                    bool
}

func activeNotice(j job, event string, minutes int) jobNotice {
	n := jobNotice{id: int64(j.ID), submitted: j.SubmittedAt, started: j.StartedAt, name: j.Name, event: event, slots: j.Slots, minutes: minutes, tasks: j.Tasks}
	if j.Queue != nil {
		n.queue = *j.Queue
	}
	if j.Node != nil {
		n.node = *j.Node
	}
	return n
}

func completedNotice(j historyJob, cols []string) jobNotice {
	n := jobNotice{id: j.ID, submitted: j.Submitted, started: j.Started, ended: j.Ended, name: j.Name, queue: j.Queue, node: j.Node, event: "completed successfully", failed: j.Failed, exit: j.ExitStatus, runtime: accountingRuntime(cols, j), cpu: accountingCPU(cols)}
	if j.Failed != 0 || j.ExitStatus != 0 {
		n.event = "failed"
	}
	n.slots, _ = strconv.Atoi(extendedAccountingValue(cols, 34))
	n.vmem, _ = strconv.ParseFloat(extendedAccountingValue(cols, 42), 64)
	if math.IsInf(n.vmem, 0) || math.IsNaN(n.vmem) {
		n.vmem = 0
	}
	return n
}

type notificationBatch struct {
	urgent bool
	events []jobNotice
	count  int
}
type jobMail map[string]*notificationBatch

func (mail jobMail) add(owner string, n jobNotice) {
	b := mail[owner]
	if b == nil {
		b = &notificationBatch{}
		mail[owner] = b
	}
	b.count++
	if n.event == "failed" || n.event == "entered error state (Eqw)" || n.actionFailed {
		b.urgent = true
	}
	if len(b.events) < maxNotices {
		b.events = append(b.events, n)
	}
}

func (b *notificationBatch) render(cluster, owner, origin, language string, loc *time.Location) string {
	return b.view(cluster, owner, origin, language, loc).plain()
}

func (b *notificationBatch) view(cluster, owner, origin, language string, loc *time.Location) mailView {
	if language == "" {
		language = "en"
	}
	view := mailView{Language: language, Cluster: mailLabel(cluster), Owner: mailLabel(owner), Zone: loc.String()}
	t := notificationText(language)
	for _, n := range b.events {
		if n.favorite != nil {
			view.Cards = append(view.Cards, n.favorite.card(t, origin, loc))
			continue
		}
		title := t("Job")
		if n.array != nil {
			title = t("Array")
		}
		c := mailCard{Title: fmt.Sprintf("%s #%d", title, n.id), Status: t(n.event), Tone: n.tone(), Name: mailLabel(n.name)}
		if n.minutes > 0 {
			c.Status += fmt.Sprintf(" %d %s", n.minutes, t("minutes"))
		}
		if n.ended > 0 && n.array == nil {
			c.Codes = fmt.Sprintf("failed=%d, exit status=%d", n.failed, n.exit)
		}
		field := func(label, value string) {
			if value != "" {
				c.Fields = append(c.Fields, mailField{t(label), value})
			}
		}
		field("Reason", n.reason)
		field("Tasks", mailLabel(n.tasks))
		field("Queue", mailLabel(n.queue))
		field("Node", mailLabel(n.node))
		if n.slots > 0 {
			field("Slots", strconv.Itoa(n.slots))
		}
		stamp := func(label string, ts int64) {
			if ts > 0 && ts < 253402300800 {
				field(label, time.Unix(ts, 0).In(loc).Format("2006-01-02 15:04:05 -0700"))
			}
		}
		stamp("Submitted", n.submitted)
		stamp("Started", n.started)
		if n.array != nil && n.event != "all expected tasks reported" {
			stamp("Last task end", n.ended)
		} else {
			stamp("Ended", n.ended)
		}
		if n.runtime != nil {
			if n.array != nil {
				field("Observed span", mailDuration(*n.runtime))
			} else {
				field("Duration", mailDuration(*n.runtime))
			}
		}
		if n.array != nil {
			a := n.array
			field("Successful tasks", strconv.Itoa(a.Success))
			field("Failed tasks", strconv.Itoa(a.Errors))
			if len(a.FailedIDs) > 0 {
				ids := make([]string, len(a.FailedIDs))
				for i, id := range a.FailedIDs {
					ids[i] = strconv.FormatInt(id, 10)
				}
				if a.Errors > len(ids) {
					ids = append(ids, "…")
				}
				field("Failed task IDs", strings.Join(ids, ", "))
			}
			if a.Total > 0 {
				c.Progress = fmt.Sprintf("%d / %d", a.Success+a.Errors, a.Total)
				width := func(count int) string {
					if count == 0 {
						return ""
					}
					return strconv.FormatFloat(100*float64(count)/float64(a.Total), 'f', -1, 64)
				}
				c.SuccessWidth = width(a.Success)
				c.ErrorWidth = width(a.Errors)
				c.Pending = a.Success+a.Errors < a.Total
			}
		} else if n.failed != 0 {
			field("Diagnosis", t("Grid Engine reported an execution failure"))
		} else if n.exit == 137 {
			field("Diagnosis", t("Possible SIGKILL. Check memory limits and node logs."))
		} else if n.exit == 139 {
			field("Diagnosis", t("Possible segmentation fault"))
		}
		if n.cpu != nil {
			field("CPU", mailDuration(*n.cpu))
		}
		if n.vmem > 0 {
			field("Peak virtual memory", fmt.Sprintf("%.2f MiB", n.vmem/(1<<20)))
		}
		if origin != "" && n.submitted > 0 {
			link := fmt.Sprintf("%s/?job=%d&submitted=%d", origin, n.id, n.submitted)
			if n.ended > 0 {
				link += "&completed=1"
			}
			c.Action, c.Link = t("Open in AgeUI"), link
		}
		view.Cards = append(view.Cards, c)
	}
	if more := b.count - len(b.events); more > 0 {
		view.Omitted = more
		view.More = fmt.Sprintf("... %d %s.", more, t("more events"))
	}
	return view
}

// A positive task number identifies an array. Without a trusted task range
// the accounting stream only proves that these particular tasks finished.
type arraySummary struct {
	Success, Errors, Total int
	FailedIDs              []int64
	CPU, Peak              float64
	CPUCount               int
	Start, End             int64
	Seen                   []byte
}

func (a *arraySummary) add(id int64, n taskUsage) {
	if n.failed {
		a.Errors++
		if len(a.FailedIDs) < 30 {
			a.FailedIDs = append(a.FailedIDs, id)
		}
	} else {
		a.Success++
	}
	if n.cpu != nil {
		a.CPU += *n.cpu
		a.CPUCount++
	}
	a.Peak = max(a.Peak, n.vmem)
	if n.started > 0 && (a.Start == 0 || n.started < a.Start) {
		a.Start = n.started
	}
	a.End = max(a.End, n.ended)
}
func (a *arraySummary) notice(key historyJobKey, name string) jobNotice {
	n := jobNotice{id: key.id, submitted: key.submitted, name: name, event: "task results in this update", array: a, started: a.Start, ended: a.End, vmem: a.Peak}
	if a.Total > 0 {
		n.event = "progress"
		if a.Success+a.Errors == a.Total {
			n.event = "all expected tasks reported"
		}
	}
	if a.CPUCount == a.Success+a.Errors {
		n.cpu = &a.CPU
	}
	if a.Start > 0 && a.End >= a.Start {
		elapsed := float64(a.End - a.Start)
		n.runtime = &elapsed
	}
	slices.Sort(a.FailedIDs)
	return n
}
