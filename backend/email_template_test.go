package main

import (
	"bytes"
	"io"
	"mime"
	"mime/multipart"
	"net/mail"
	"strings"
	"testing"
	"time"
)

func TestEmailAlternatives(t *testing.T) {
	v := testMailView("ru-RU, en;q=0.8", "cluster", "alice")
	var wire bytes.Buffer
	if err := writeMailBody(&wire, v.plain(), v.html()); err != nil {
		t.Fatal(err)
	}
	message, err := mail.ReadMessage(&wire)
	if err != nil {
		t.Fatal(err)
	}
	typ, params, err := mime.ParseMediaType(message.Header.Get("Content-Type"))
	if err != nil || typ != "multipart/alternative" {
		t.Fatal(typ, err)
	}
	parts := multipart.NewReader(message.Body, params["boundary"])
	for _, want := range []string{"text/plain", "text/html"} {
		part, err := parts.NextPart()
		if err != nil {
			t.Fatal(err)
		}
		kind, charset, err := mime.ParseMediaType(part.Header.Get("Content-Type"))
		if err != nil || kind != want || charset["charset"] != "UTF-8" {
			t.Fatal(kind, err)
		}
		body, err := io.ReadAll(part)
		if err != nil || !bytes.Contains(body, []byte("Тестовое письмо")) || bytes.Contains(body, []byte("<html")) != (want == "text/html") {
			t.Fatal("wrong MIME part", want, err)
		}
	}
	if _, err = parts.NextPart(); err != io.EOF {
		t.Fatal(err)
	}
	if queuedHTML("") != "" || queuedHTML("invalid") != "" {
		t.Fatal("invalid fallback")
	}
}

func TestNotificationHTML(t *testing.T) {
	a := arraySummary{Total: 10, Success: 6, Errors: 1, FailedIDs: []int64{4}, End: 1700000000}
	b := notificationBatch{events: []jobNotice{
		a.notice(historyJobKey{42, 1699990000}, "<img src=x onerror=alert(1)>"),
		{id: 43, event: "started"}, {id: 44, event: "completed successfully", ended: 1700000010}, {id: 45, event: "waiting for at least", minutes: 30},
	}, count: 54}
	v := b.view("cluster", "alice", "https://ui.example.org", "ru", time.UTC)
	html := v.html()
	for _, want := range []string{"&lt;img", "Массив #42", "7 / 10", `width="60%" bgcolor="#119568"`, `width="10%" bgcolor="#d63148"`, "#b42338", "#087450", "#915400", "#1558ba", "Открыть в AgeUI", `href="https://ui.example.org/?job=42&amp;submitted=1699990000&amp;completed=1"`, "50 других событий"} {
		if !strings.Contains(html, want) {
			t.Errorf("missing %s", want)
		}
	}
	for _, bad := range []string{"ZgotmplZ", "<img", "<script"} {
		if strings.Contains(html, bad) {
			t.Error(bad)
		}
	}
}

func TestQueuedPlainTextUpgrade(t *testing.T) {
	s, err := openJobShares(metricsConfig{driver: "sqlite", sqlitePath: t.TempDir() + "/old.db", clusterID: "test"})
	if err != nil {
		t.Fatal(err)
	}
	defer s.db.Close()
	if _, err = s.db.Exec(`CREATE TABLE ageui_notification_queue(cluster_id TEXT,id TEXT,owner TEXT,subscription TEXT,body TEXT,created BIGINT,due BIGINT,attempts INTEGER,PRIMARY KEY(cluster_id,id));
 INSERT INTO ageui_notification_queue VALUES('test','old','alice','saved','Job #42',1,1,0)`); err != nil {
		t.Fatal(err)
	}
	if err = s.initNotifications(t.Context()); err != nil {
		t.Fatal(err)
	}
	d, err := s.claimDelivery(t.Context(), time.Now())
	if err != nil || d.body != "Job #42" || d.viewData != "" {
		t.Fatal(d, err)
	}
}
