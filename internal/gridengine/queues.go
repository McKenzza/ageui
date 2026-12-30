package gridengine

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

type QueueSlots struct {
	Used      int  `json:"used_slots"`
	Total     int  `json:"total_slots"`
	Available *int `json:"available_slots,omitempty"`
	Reserved  *int `json:"reserved_slots,omitempty"`
}

func ParseQueueUsage(output string) (map[string]QueueSlots, error) {
	result := make(map[string]QueueSlots)
	output = strings.TrimSpace(output)
	if output == "" {
		return result, nil
	}
	header, rows, _ := strings.Cut(output, "\n")
	columns := strings.Fields(header)
	if len(columns) < 2 || columns[0] != "CLUSTER" || columns[1] != "QUEUE" {
		return nil, fmt.Errorf("unexpected qstat cluster queue header")
	}
	// The first two header words describe a single field in each row.
	used := slices.Index(columns[2:], "USED") + 1
	total := slices.Index(columns[2:], "TOTAL") + 1
	available := slices.Index(columns[2:], "AVAIL") + 1
	reserved := slices.Index(columns[2:], "RES") + 1
	if used == 0 || total == 0 {
		return nil, fmt.Errorf("qstat cluster queue header is missing slot columns")
	}
	for _, line := range strings.Split(rows, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.Trim(line, "- \t") == "" {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) <= max(used, total) {
			return nil, fmt.Errorf("incomplete qstat cluster queue row")
		}
		busy, busyErr := strconv.Atoi(fields[used])
		capacity, capacityErr := strconv.Atoi(fields[total])
		if busyErr != nil || capacityErr != nil || busy < 0 || capacity < 0 {
			return nil, fmt.Errorf("invalid qstat cluster queue slot counts")
		}
		slots := QueueSlots{Used: busy, Total: capacity}
		slots.Available = optionalQueueCount(fields, available)
		slots.Reserved = optionalQueueCount(fields, reserved)
		result[fields[0]] = slots
	}
	return result, nil
}

func optionalQueueCount(fields []string, column int) *int {
	if column <= 0 || column >= len(fields) {
		return nil
	}
	return nonnegativeInt(fields[column])
}

type QueueSetting struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// NamePattern matches a single Grid Engine resource or object name.
const NamePattern = `^[A-Za-z0-9_][A-Za-z0-9_.-]*$`

var complexNamePattern = regexp.MustCompile(NamePattern)

// Preserve unknown attributes, command arguments, and the order of overrides.
func ParseQueueConfig(name, raw string) ([]QueueSetting, error) {
	invalid := errors.New("invalid queue configuration")
	if !utf8.ValidString(raw) || strings.ContainsRune(raw, 0) {
		return nil, invalid
	}
	seen := map[string]bool{}
	var settings []QueueSetting
	var line strings.Builder
	for part := range strings.Lines(raw) {
		part = strings.TrimSpace(part)
		if part == "" || strings.HasPrefix(part, "#") {
			continue
		}
		text, more := strings.CutSuffix(part, "\\")
		line.WriteString(text)
		if more {
			line.WriteByte(' ')
			continue
		}
		field := line.String()
		line.Reset()
		i := strings.IndexAny(field, " \t")
		if i < 1 || len(settings) >= 1024 {
			return nil, invalid
		}
		key, value := field[:i], strings.TrimSpace(field[i:])
		if !complexNamePattern.MatchString(key) || seen[key] || value == "" || key == "qname" && value != name {
			return nil, invalid
		}
		seen[key] = true
		settings = append(settings, QueueSetting{key, value})
	}
	if line.Len() != 0 || !seen["qname"] || !seen["hostlist"] {
		return nil, invalid
	}
	return settings, nil
}
