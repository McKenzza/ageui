package main

import (
	"encoding/json"
	"io/fs"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

func TestLocalesMatchEnglishKeysAndPlaceholders(t *testing.T) {
	load := func(path string) map[string]string {
		t.Helper()
		content, err := assets.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		source := strings.TrimSpace(string(content))
		source = strings.TrimSuffix(strings.TrimPrefix(source, "export default "), ";")
		var dictionary map[string]string
		if err := json.Unmarshal([]byte(source), &dictionary); err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		return dictionary
	}
	english := load("static/locales/en.js")
	paths, err := fs.Glob(assets, "static/locales/*.js")
	if err != nil {
		t.Fatal(err)
	}
	placeholder := regexp.MustCompile(`\{\w+\}`)
	for _, path := range paths {
		t.Run(filepath.Base(path), func(t *testing.T) {
			dictionary := load(path)
			for key, reference := range english {
				translation := dictionary[key]
				if strings.TrimSpace(translation) == "" {
					t.Errorf("missing translation for %q", key)
					continue
				}
				want := placeholder.FindAllString(reference, -1)
				got := placeholder.FindAllString(translation, -1)
				slices.Sort(want)
				slices.Sort(got)
				if !slices.Equal(got, want) {
					t.Errorf("%s placeholders = %v, want %v", key, got, want)
				}
			}
			for key := range dictionary {
				if _, exists := english[key]; !exists {
					t.Errorf("unexpected translation key %q", key)
				}
			}
		})
	}
}
