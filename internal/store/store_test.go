package store

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/betulaydurmuss/logweave/internal/parse"
	"github.com/betulaydurmuss/logweave/internal/query"
)

var t0 = time.Date(2026, 2, 3, 10, 0, 0, 0, time.UTC)

func recAt(sec int, level, msg string, fields map[string]string) parse.Record {
	return parse.Record{Time: t0.Add(time.Duration(sec) * time.Second), Level: level, Message: msg, Raw: msg, Fields: fields, Format: "json"}
}

func q(t *testing.T, s string) *query.Query {
	t.Helper()
	qq, err := query.Parse(s, t0.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	return qq
}

func TestOrderAndSearch(t *testing.T) {
	s := New(0)
	s.Add("api", 100, []parse.Record{recAt(1, "info", "a1", nil), recAt(5, "error", "a5 boom", map[string]string{"status": "500"}), recAt(9, "info", "a9", nil)})
	s.Add("db", 50, []parse.Record{recAt(3, "warn", "d3 slow", nil), recAt(7, "info", "d7", nil)})
	p := s.Search(q(t, ""), 0, 10)
	var got []string
	for _, r := range p.Records {
		got = append(got, r.Message)
	}
	if strings.Join(got, " ") != "a9 d7 a5 boom d3 slow a1" || p.Matched != 5 || p.More {
		t.Fatalf("%v %+v", got, p)
	}
	if p.Records[0].Source != "api" || p.Records[1].Source != "db" {
		t.Error("sources")
	}
	p = s.Search(q(t, "level>=warn"), 0, 1)
	if len(p.Records) != 1 || p.Records[0].Message != "a5 boom" || !p.More || p.Matched != 2 {
		t.Fatalf("%+v", p)
	}
	p = s.Search(q(t, "level>=warn"), p.Cursor, 1)
	if len(p.Records) != 1 || p.Records[0].Message != "d3 slow" || p.More {
		t.Fatalf("second page %+v", p)
	}
	p = s.Search(q(t, "since:"+t0.Add(4*time.Second).Format(time.RFC3339)+" until:"+t0.Add(8*time.Second).Format(time.RFC3339)), 0, 10)
	if p.Matched != 2 {
		t.Fatalf("range %+v", p)
	}
	st := s.Stats()
	if st.Records != 5 || !st.First.Equal(t0.Add(time.Second)) || !st.Last.Equal(t0.Add(9*time.Second)) || st.Sources != 2 {
		t.Fatalf("%+v", st)
	}
	srcs := s.Sources()
	if len(srcs) != 2 || srcs[0].Name != "api" || srcs[0].Records != 3 || srcs[0].Bytes != 100 || srcs[0].Levels["error"] != 1 || srcs[1].Formats["json"] != 2 {
		t.Fatalf("%+v", srcs)
	}
}

func TestTrim(t *testing.T) {
	s := New(100)
	for i := range 250 {
		s.Add("x", 0, []parse.Record{recAt(i, "info", fmt.Sprint(i), nil)})
	}
	st := s.Stats()
	if st.Records > 100 || st.Dropped < 150 || st.Records+st.Dropped != 250 {
		t.Fatalf("%+v", st)
	}
	if p := s.Search(q(t, ""), 0, 1); p.Records[0].Message != "249" {
		t.Fatal("newest dropped")
	}
}

func TestHistogramFieldsAround(t *testing.T) {
	s := New(0)
	for i := range 60 {
		lvl := "info"
		if i >= 50 {
			lvl = "error"
		}
		s.Add("api", 0, []parse.Record{recAt(i, lvl, "req", map[string]string{"status": fmt.Sprint(200 + (i/50)*300), "path": "/p" + fmt.Sprint(i%3)})})
	}
	s.Add("db", 0, []parse.Record{recAt(30, "error", "slow", map[string]string{"ms": "900"})})
	h := s.Histogram(q(t, ""), time.Time{}, time.Time{}, 6)
	if len(h.Total) != 6 || h.Total[5] != 10 || h.Levels["error"][5] != 10 || h.Levels["info"][0] != 10 || len(h.Lanes) != 2 {
		t.Fatalf("%+v", h)
	}
	if h.Lanes[1].Source != "db" || h.Lanes[1].Bad[3] != 1 || h.Lanes[0].Bad[5] != 10 {
		t.Fatalf("lanes %+v", h.Lanes)
	}
	sum := 0
	for _, n := range h.Total {
		sum += n
	}
	if sum != 61 || h.Step <= 0 {
		t.Fatalf("total %d", sum)
	}

	fs := s.Fields(q(t, "source:api"), 0, 2)
	byName := map[string]FieldStat{}
	for _, f := range fs {
		byName[f.Name] = f
	}
	st := byName["status"]
	if st.Count != 60 || st.Distinct != 2 || !st.Numeric || st.Top[0].Value != "200" || st.Top[0].Count != 50 {
		t.Fatalf("status %+v", st)
	}
	if p := byName["path"]; p.Numeric || p.Distinct != 3 || len(p.Top) != 2 {
		t.Fatalf("path %+v", p)
	}
	if _, ok := byName["ms"]; ok {
		t.Fatal("db field in an api query")
	}

	last := s.Search(q(t, "source:api"), 0, 1).Records[0]
	ctx, ok := s.Around(last.Seq, 3)
	if !ok || len(ctx) != 4 || ctx[3].Seq != last.Seq || ctx[0].Source != "api" {
		t.Fatalf("around %d", len(ctx))
	}
	if _, ok := s.Around(999999, 3); ok {
		t.Fatal("unknown seq")
	}
	empty := New(0).Histogram(q(t, ""), time.Time{}, time.Time{}, 10)
	if len(empty.Total) != 0 {
		t.Fatal("empty histogram")
	}
}

func TestSubscribe(t *testing.T) {
	s := New(0)
	ch, stop := s.Subscribe()
	s.Add("x", 0, []parse.Record{recAt(1, "info", "hi", nil)})
	select {
	case b := <-ch:
		if len(b.Records) != 1 || b.Records[0].Seq == 0 {
			t.Fatalf("%+v", b)
		}
	case <-time.After(time.Second):
		t.Fatal("no batch")
	}
	stop()
	stop()
	s.Add("x", 0, []parse.Record{recAt(2, "info", "after", nil)})
}

func TestRead(t *testing.T) {
	s := New(0)
	in := "2026-02-03T10:00:00Z ERROR first\n\tat frame\n" + strings.Repeat("x", maxLine+10) + "\n{\"msg\":\"json\",\"level\":\"info\"}"
	n, err := s.Read("stdin", strings.NewReader(in))
	if err != nil || n != 3 {
		t.Fatalf("%d %v", n, err)
	}
	p := s.Search(q(t, "frame"), 0, 10)
	if len(p.Records) != 1 || !strings.Contains(p.Records[0].Raw, "\tat frame") {
		t.Fatalf("%+v", p)
	}
	long := s.Search(q(t, "xxxx"), 0, 1).Records[0]
	if len(long.Raw) != maxLine {
		t.Fatalf("long line %d", len(long.Raw))
	}
}

func TestFollow(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "app.log")
	_ = os.WriteFile(path, []byte("2026-02-03T10:00:00Z INFO one\n2026-02-03T10:00:01Z INFO two\n"), 0o600)
	s := New(0)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- s.Follow(ctx, "app", path, FollowOptions{Every: 20 * time.Millisecond}) }()
	wait := func(n int) {
		t.Helper()
		deadline := time.Now().Add(3 * time.Second)
		for s.Stats().Records < n {
			if time.Now().After(deadline) {
				t.Fatalf("have %d records, want %d", s.Stats().Records, n)
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	wait(2)
	f, _ := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o600)
	_, _ = f.WriteString("2026-02-03T10:00:02Z WARN thr")
	wait(2)
	_, _ = f.WriteString("ee\n")
	_ = f.Close()
	wait(3)
	if r := s.Search(q(t, "level=warn"), 0, 1).Records; len(r) != 1 || r[0].Message != "three" {
		t.Fatalf("partial line joined wrongly: %+v", r)
	}
	// Truncate and start over, as logrotate's copytruncate does.
	_ = os.WriteFile(path, []byte("2026-02-03T10:00:03Z INFO after rotate\n"), 0o600)
	wait(4)
	if s.Sources()[0].Path != path || !s.Sources()[0].Follow {
		t.Fatalf("%+v", s.Sources()[0])
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}

	// A file that is missing at first is waited for.
	late := filepath.Join(dir, "late.log")
	s2 := New(0)
	ctx2, cancel2 := context.WithCancel(context.Background())
	defer cancel2()
	go func() { _ = s2.Follow(ctx2, "late", late, FollowOptions{Every: 20 * time.Millisecond, Tail: 10}) }()
	time.Sleep(60 * time.Millisecond)
	if src := s2.Sources(); len(src) != 1 || src[0].Error == "" {
		t.Fatalf("missing file not reported: %+v", src)
	}
	_ = os.WriteFile(late, []byte("2026-02-03T10:00:00Z INFO an old line that is long\n2026-02-03T10:00:01Z INFO x\n"), 0o600)
	deadline := time.Now().Add(3 * time.Second)
	for s2.Stats().Records < 1 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	// Tail only applies to the first open, which failed, so the whole
	// file is read once it appears.
	if s2.Stats().Records != 2 {
		t.Fatalf("late file: %d records", s2.Stats().Records)
	}
}
