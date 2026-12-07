//go:build browser

package main

import (
	"context"
	"fmt"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

func TestHistoryInBrowser(t *testing.T) {
	chrome := os.Getenv("AGEUI_TEST_CHROME")
	if chrome == "" {
		t.Fatal("set AGEUI_TEST_CHROME to the path of a Chromium or Chrome binary")
	}
	files, err := fs.Sub(assets, "static")
	if err != nil {
		t.Fatal(err)
	}
	index, err := fs.ReadFile(files, "index.html")
	if err != nil {
		t.Fatal(err)
	}
	static := http.FileServer(http.FS(files))
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, strings.Replace(string(index), "<head>", `<head><script src="/browser-fixture.js"></script>`, 1))
	})
	mux.HandleFunc("GET /browser-fixture.js", func(w http.ResponseWriter, r *http.Request) {
		http.ServeFile(w, r, "testdata/history-browser.js")
	})
	mux.Handle("/", static)
	server := httptest.NewServer(mux)
	defer server.Close()

	for _, width := range []int{500, 1366} {
		t.Run(fmt.Sprint(width), func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			args := []string{
				"--headless", "--no-first-run", "--disable-background-networking", "--disable-dev-shm-usage",
				"--user-data-dir=" + t.TempDir(), fmt.Sprintf("--window-size=%d,900", width),
				"--virtual-time-budget=5000", "--dump-dom",
			}
			if os.Getenv("AGEUI_TEST_CHROME_NO_SANDBOX") == "1" {
				args = append(args, "--no-sandbox")
			}
			output, err := exec.CommandContext(ctx, chrome, append(args, server.URL)...).CombinedOutput()
			for _, line := range strings.Split(string(output), "\n") {
				if !strings.Contains(line, "<body") || !strings.Contains(line, "data-browser-result=") {
					continue
				}
				if err == nil && strings.Contains(line, `data-browser-result="passed"`) {
					return
				}
				t.Fatalf("browser checks failed (%v): %s", err, strings.TrimSpace(line))
			}
			t.Fatalf("browser did not report a result (%v)", err)
		})
	}
}
