package demo

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/betulaydurmuss/logweave/internal/query"
	"github.com/betulaydurmuss/logweave/internal/store"
)

func TestHistory(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 2, 3, 18, 0, 0, 0, time.Local)
	shop, err := New(dir, now, 7)
	if err != nil {
		t.Fatal(err)
	}
	shop.History(now)
	shop.Close()

	st := store.New(0)
	formats := map[string]string{}
	for _, name := range Files {
		f, err := os.Open(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := st.Read(name, f); err != nil {
			t.Fatal(err)
		}
		_ = f.Close()
	}
	for _, src := range st.Sources() {
		for fmtName := range src.Formats {
			formats[src.Name] = fmtName
		}
		if len(src.Formats) != 1 {
			t.Errorf("%s has formats %v", src.Name, src.Formats)
		}
	}
	want := map[string]string{"api.jsonl": "json", "access.log": "access", "worker.log": "logfmt", "billing.log": "text", "system.log": "syslog"}
	for k, v := range want {
		if formats[k] != v {
			t.Errorf("%s read as %q, want %q", k, formats[k], v)
		}
	}
	stats := st.Stats()
	if stats.Records < 15000 || stats.First.Before(now.Add(-2*time.Hour-time.Minute)) {
		t.Fatalf("%+v", stats)
	}
	count := func(s string) int {
		q, err := query.Parse(s, now)
		if err != nil {
			t.Fatal(err)
		}
		return st.Search(q, 0, 1).Matched
	}
	during := "since:" + now.Add(-40*time.Minute).Format(time.RFC3339) + " until:" + now.Add(-31*time.Minute).Format(time.RFC3339)
	before := "since:" + now.Add(-60*time.Minute).Format(time.RFC3339) + " until:" + now.Add(-51*time.Minute).Format(time.RFC3339)
	if d, b := count("status=504 "+during), count("status=504 "+before); d < 100 || b != 0 {
		t.Errorf("504s during the incident %d, before %d", d, b)
	}
	if n := count("source:billing.log PSQLException"); n < 5 {
		t.Errorf("billing stack traces %d", n)
	}
	if n := count(`source:worker.log msg="job failed, will retry"`); n < 20 {
		t.Errorf("worker retries %d", n)
	}
	if n := count("pgbouncer"); n != 3 {
		t.Errorf("pool lines %d", n)
	}
	if n := count("trace_id=* level=info source:api.jsonl"); n < 10000 {
		t.Errorf("api lines %d", n)
	}
}

func TestLive(t *testing.T) {
	dir := t.TempDir()
	shop, err := New(dir, time.Now(), 1)
	if err != nil {
		t.Fatal(err)
	}
	defer shop.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 600*time.Millisecond)
	defer cancel()
	shop.Live(ctx)
	b, err := os.ReadFile(filepath.Join(dir, "access.log"))
	if err != nil || len(b) == 0 {
		t.Fatalf("no live lines: %v", err)
	}
}
