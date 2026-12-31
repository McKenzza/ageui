package main

import (
	"errors"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// Only the operation and its operands cross the wire. The agent chooses the
// executable and fixed options. A new local command has no implicit remote grant.
type agentOperation struct {
	name, program, prefix, grant string
	operands                     []string
}

const (
	agentName  = "[a-zA-Z0-9_][a-zA-Z0-9_.-]*"
	agentID    = "[1-9][0-9]*"
	agentTasks = agentID + "(-" + agentID + "(:" + agentID + ")?)?"
	agentJob   = agentID + "([.]" + agentTasks + ")?"
	agentQueue = agentName + "@" + agentName
	agentUser  = agentName + "(@" + agentName + ")?"
)

var agentOperations = []agentOperation{
	{"jobs", "qstat", "-xml -u", "", []string{agentUser + "|[*]"}},
	{"holds", "qstat", "-xml -u", "", []string{agentUser + "|[*]", "-s", "hu|ho"}},
	{"job", "qstat", "-j", "", []string{agentID}},
	{"priority", "qstat", "-xml -j", "", []string{agentID}},
	{"quotas", "qquota", "-xml -u", "", []string{agentUser}},
	{"usage", "qstat", "-g c", "", nil},
	{"nodes", "qhost", "-xml -q -F", "", []string{agentName + "(," + agentName + ")*"}},
	{"allocations", "qhost", "-xml -q -j", "", nil},
	{"allocation", "qhost", "-xml -q -j -h", "", []string{agentName}},
	{"resources", "qconf", "-sc", "", nil},
	{"queue", "qconf", "-sq", "", []string{agentName}},
	{"access-lists", "qconf", "-sul", "", nil},
	{"hosts", "qconf", "-sel", "", nil},
	{"groups", "qconf", "-shgrpl", "", nil},
	{"group", "qconf", "-shgrp_resolved", "", []string{"@" + agentName}},
	{"managers", "qconf", "-sm", "", nil},
	{"operators", "qconf", "-so", "", nil},
	{"hold", "qhold", "-h", "jobs", []string{"u|o", agentJob}},
	{"release", "qrls", "-h", "jobs", []string{"u|o", agentJob}},
	{"cancel", "qdel", "", "jobs", []string{agentID}},
	{"cancel-tasks", "qdel", "", "jobs", []string{agentID, "-t", agentTasks}},
	{"job-state", "qmod", "", "jobs", []string{"-sj|-usj|-rj", agentJob}},
	{"set-priority", "qalter", "-p", "jobs", []string{"-?[0-9]{1,4}", agentID}},
	{"queue-state", "qmod", "", "queues", []string{"-cq|-sq|-usq|-e|-d", agentQueue + "(," + agentQueue + ")*"}},
	{"queue-setting", "qconf", "-mattr queue", "queues", []string{"slots|seq_no|priority", "-?[0-9]+|\\[" + agentName + "=[0-9]+\\]", agentName}},
	{"queue-host", "qconf", "", "queues", []string{"-aattr|-dattr", "queue", "hostlist", "@?" + agentName, agentName}},
	{"queue-list", "qconf", "-rattr queue", "queues", []string{"user_lists|xuser_lists|load_thresholds", "[a-zA-Z0-9_@.][a-zA-Z0-9_@.,=:%+\\[\\]-]*", agentName}},
	{"role", "qconf", "", "roles", []string{"-am|-dm|-ao|-do", agentUser}},
}

var operandPatterns = func() map[string]*regexp.Regexp {
	patterns := map[string]*regexp.Regexp{}
	for _, op := range agentOperations {
		for _, pattern := range op.operands {
			if patterns[pattern] == nil {
				patterns[pattern] = regexp.MustCompile("^(" + pattern + ")$")
			}
		}
	}
	return patterns
}()

func (op agentOperation) valid(args []string) bool {
	if len(args) != len(op.operands) {
		return false
	}
	for i, s := range args {
		if !operandPatterns[op.operands[i]].MatchString(s) {
			return false
		}
	}
	switch op.name {
	case "quotas":
		return validQuotaUser(args[0])
	case "hold", "release", "job-state":
		id, tasks, _ := strings.Cut(args[1], ".")
		return validAgentID(id) && validTaskSelection(tasks)
	case "cancel-tasks":
		return validAgentID(args[0]) && validTaskSelection(args[2])
	case "job", "cancel", "priority":
		return validAgentID(args[0])
	case "set-priority":
		_, ok := parsePriority(args[0])
		return ok && validAgentID(args[1])
	case "queue-list":
		return validQueueSetting(args[0], args[1])
	case "queue-setting":
		field, raw := args[0], args[1]
		if strings.HasPrefix(raw, "[") {
			if field != "slots" {
				return false
			}
			_, raw, _ = strings.Cut(strings.TrimSuffix(raw, "]"), "=")
		}
		return validQueueNumber(field, raw)
	}
	return true
}

func agentCommand(program string, args []string) (string, []string, error) {
	for _, op := range agentOperations {
		prefix := strings.Fields(op.prefix)
		if op.program == program && len(args) >= len(prefix) && slices.Equal(prefix, args[:len(prefix)]) && op.valid(args[len(prefix):]) {
			return op.name, args[len(prefix):], nil
		}
	}
	return "", nil, errors.New("unsupported Grid Engine operation")
}

func validAgentID(s string) bool {
	id, err := strconv.ParseUint(s, 10, 32)
	return err == nil && id > 0
}
