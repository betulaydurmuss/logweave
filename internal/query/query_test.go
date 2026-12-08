package query

import (
	"strings"
	"testing"
	"time"

	"github.com/betulaydurmuss/logweave/internal/parse"
)

var now = time.Date(2026, 2, 3, 12, 0, 0, 0, time.UTC)

func rec(level, msg string, fields map[string]string) *parse.Record {
	raw := msg
	for k, v := range fields {
		raw += " " + k + "=" + v
	}
	return &parse.Record{Time: now.Add(-10 * time.Minute), Source: "api", Format: "json", Level: level, Message: msg, Fields: fields, Raw: raw}
}

func TestMatch(t *testing.T) {
	r := rec("error", "upstream timed out: dial tcp 10.0.0.5:5432: connection refused", map[string]string{
		"status": "502", "latency": "812ms", "request_time": "0.231", "service": "api", "path": "/v1/orders/42", "host": "web1",
	})
	yes := []string{
		"", "refused", "REFUSED", `"connection refused"`, "level>=warn", "level=error", "level:err", "level<=fatal",
		"status>=500", "status=502", "status!=200", "latency>250ms", "request_time>200ms", "request_time<1",
		"service=api", "service:API", "path=/v1/*", "msg~\"dial tcp .* refused\"", "has:host", "-has:trace_id",
		"-debug", "-source:worker", "source:api", "format:json", "since:15m", "until:now", "since:today",
		"level>=warn status>=500 refused -web2", "missing!=x", "missing=",
	}
	for _, s := range yes {
		q, err := Parse(s, now)
		if err != nil {
			t.Fatalf("%q: %v", s, err)
		}
		if !q.Match(r) {
			t.Errorf("%q should match", s)
		}
	}
	no := []string{
		"zebra", "level>error", "level<warn", "status<500", "status=200", "latency<500ms", "service=worker",
		"path=/v2/*", "msg~^timeout", "has:trace_id", "-refused", "since:5m", "until:20m", "host!=web1", "missing=x",
		"refused zebra",
	}
	for _, s := range no {
		q, err := Parse(s, now)
		if err != nil {
			t.Fatalf("%q: %v", s, err)
		}
		if q.Match(r) {
			t.Errorf("%q should not match", s)
		}
	}
}

func TestLevelOnUnleveled(t *testing.T) {
	r := rec("", "plain line", nil)
	q, _ := Parse("level>=info", now)
	if q.Match(r) {
		t.Error("a line without a level passed a level filter")
	}
	q, _ = Parse("level!=error", now)
	if !q.Match(r) {
		t.Error("level!= should pass a line without a level")
	}
}

func TestErrors(t *testing.T) {
	cases := map[string]string{
		`"unclosed`:          "not closed",
		"msg~(":              "regular expression",
		"level>=loud":        "not a level",
		"status>high":        "number or a duration",
		"since:last-tuesday": "want 15m",
	}
	for in, want := range cases {
		_, err := Parse(in, now)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: %v, want %q", in, err, want)
		}
	}
}

func TestParts(t *testing.T) {
	q, err := Parse(`timeout "two words" -noise since:1h until:2026-02-03T11:59:00Z 10:30 a=b`, now)
	if err != nil {
		t.Fatal(err)
	}
	if !q.Since.Equal(now.Add(-time.Hour)) || !q.Until.Equal(time.Date(2026, 2, 3, 11, 59, 0, 0, time.UTC)) {
		t.Errorf("range %v %v", q.Since, q.Until)
	}
	if strings.Join(q.Words, "|") != "timeout|two words|10:30" {
		t.Errorf("words %q", q.Words)
	}
	if q.Empty() {
		t.Error("not empty")
	}
	e, _ := Parse("   ", now)
	if !e.Empty() {
		t.Error("blank query not empty")
	}
	if d, _ := Parse("since:2d", now); !d.Since.Equal(now.AddDate(0, 0, -2)) {
		t.Errorf("2d: %v", d.Since)
	}
	// A word ending with a colon is a word, not a field.
	w, _ := Parse("error:", now)
	if len(w.Words) != 1 {
		t.Errorf("%+v", w)
	}
}
