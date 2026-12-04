package main

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Grid Engine stores classic queue definitions in the qmaster spool.
// bootstrap can point that spool outside the default cell directory.
func readGridEngineQueues(root, cell string) ([]string, error) {
	if !filepath.IsLocal(cell) || filepath.Base(cell) != cell || cell == "." {
		return nil, fmt.Errorf("invalid Grid Engine cell name")
	}
	cellDir := filepath.Join(root, cell)
	spool := filepath.Join(cellDir, "spool", "qmaster")
	configured, err := readGridEngineField(filepath.Join(cellDir, "common", "bootstrap"), "qmaster_spool_dir")
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	if configured != "" {
		spool = configured
		if !filepath.IsAbs(spool) {
			spool = filepath.Join(cellDir, spool)
		}
	}

	queueDir := filepath.Join(spool, "cqueues")
	entries, err := os.ReadDir(queueDir)
	if err != nil {
		return nil, err
	}
	names := make(map[string]struct{})
	for _, entry := range entries {
		if !entry.Type().IsRegular() || strings.HasPrefix(entry.Name(), ".") {
			continue
		}
		name, err := readGridEngineField(filepath.Join(queueDir, entry.Name()), "qname")
		if errors.Is(err, os.ErrNotExist) {
			continue // A concurrent Grid Engine update may have removed the file.
		}
		if err != nil {
			return nil, err
		}
		if name != "" && !strings.ContainsRune(name, '@') {
			names[name] = struct{}{}
		}
	}

	queues := make([]string, 0, len(names))
	for name := range names {
		queues = append(queues, name)
	}
	sort.Strings(queues)
	return queues, nil
}

func readGridEngineField(path, field string) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer file.Close()

	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		line, _, _ := strings.Cut(scanner.Text(), "#")
		line = strings.TrimSpace(line)
		if end := strings.IndexAny(line, " \t"); end >= 0 && line[:end] == field {
			return strings.TrimSpace(line[end:]), nil
		}
	}
	return "", scanner.Err()
}

func splitQueueInstance(instance *string) (queue, node *string) {
	if instance == nil {
		return nil, nil
	}
	name, host, _ := strings.Cut(*instance, "@")
	name, host = strings.TrimSpace(name), strings.TrimSpace(host)
	if name != "" {
		queue = &name
	}
	if host != "" && !strings.HasPrefix(host, "@") {
		node = &host
	}
	return queue, node
}
