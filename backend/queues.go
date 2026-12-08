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
func gridEngineSpool(root, cell string) (string, error) {
	if !filepath.IsLocal(cell) || filepath.Base(cell) != cell || cell == "." {
		return "", fmt.Errorf("invalid Grid Engine cell name")
	}
	cellDir := filepath.Join(root, cell)
	spool := filepath.Join(cellDir, "spool", "qmaster")
	configured, err := readGridEngineField(filepath.Join(cellDir, "common", "bootstrap"), "qmaster_spool_dir")
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	if configured != "" {
		spool = configured
		if !filepath.IsAbs(spool) {
			spool = filepath.Join(cellDir, spool)
		}
	}

	return spool, nil
}

func readGridEngineQueues(root, cell string) ([]string, error) {
	return readGridEngineNames(root, cell, "cqueues", "qname", "")
}

func readGridEngineNodes(root, cell string) ([]string, error) {
	return readGridEngineNames(root, cell, "exec_hosts", "hostname", "global")
}

func readGridEngineNames(root, cell, directory, field, exclude string) ([]string, error) {
	spool, err := gridEngineSpool(root, cell)
	if err != nil {
		return nil, err
	}
	dir := filepath.Join(spool, directory)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	names := make(map[string]struct{})
	for _, entry := range entries {
		if !entry.Type().IsRegular() || strings.HasPrefix(entry.Name(), ".") {
			continue
		}
		name, err := readGridEngineField(filepath.Join(dir, entry.Name()), field)
		if errors.Is(err, os.ErrNotExist) {
			continue // A concurrent Grid Engine update may have removed the file.
		}
		if err != nil {
			return nil, err
		}
		if name != "" && name != exclude && !strings.ContainsRune(name, '@') {
			names[name] = struct{}{}
		}
	}

	result := make([]string, 0, len(names))
	for name := range names {
		result = append(result, name)
	}
	sort.Strings(result)
	return result, nil
}

func readGridEngineField(path, field string) (string, error) {
	fields, err := readGridEngineFields(path, field)
	return fields[field], err
}

func readGridEngineFields(path string, names ...string) (map[string]string, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()

	fields := make(map[string]string, len(names))
	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 4096), 1024*1024)
	var field string
	var value strings.Builder
	for scanner.Scan() {
		line, _, _ := strings.Cut(scanner.Text(), "#")
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if field == "" {
			end := strings.IndexAny(line, " \t")
			if end < 0 {
				continue
			}
			field, line = line[:end], strings.TrimSpace(line[end:])
		}
		part, continued := strings.CutSuffix(line, "\\")
		value.WriteString(part)
		if continued {
			value.WriteByte(' ')
			continue
		}
		for _, name := range names {
			if name == field {
				fields[field] = strings.TrimSpace(value.String())
				break
			}
		}
		if len(fields) == len(names) {
			break
		}
		field = ""
		value.Reset()
	}
	return fields, scanner.Err()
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
