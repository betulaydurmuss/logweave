package parse

import (
	"strings"
	"testing"
	"time"
)

func parse(t *testing.T, line string) Record {
	t.Helper()
	p := New("test")
	p.Now = func() time.Time { return time.Date(2026, 3, 1, 0, 0, 0, 0, time.Local) }
	r, ok := p.Parse(line)
	if !ok {
		t.Fatalf("%q gave nothing", line)
	}
	return r
}

func TestJSON(t *testing.T) {
	r := parse(t, `{"time":"2026-02-03T10:11:12.345Z","level":"WARNING","msg":"slow query","db":{"table":"orders","ms":812},"tags":["a","b"],"ok":false}`)
	if r.Format != JSON || r.Level != "warn" || r.Message != "slow query" {
		t.Fatalf("%+v", r)
	}
	if !r.Time.Equal(time.Date(2026, 2, 3, 10, 11, 12, 345e6, time.UTC)) {
		t.Errorf("time %v", r.Time)
	}
	if r.Fields["db.table"] != "orders" || r.Fields["db.ms"] != "812" || r.Fields["tags"] != `["a","b"]` || r.Fields["ok"] != "false" {
		t.Errorf("fields %v", r.Fields)
	}
	if _, ok := r.Fields["time"]; ok {
		t.Error("time left in the fields")
	}
	// pino: numeric level, epoch milliseconds, no message.
	r = parse(t, `{"level":50,"time":1770000000123,"pid":7,"err":"boom"}`)
	if r.Level != "error" || r.Time.UnixMilli() != 1770000000123 || r.Message != "err=boom pid=7" {
		t.Fatalf("%+v", r)
	}
	// Not quite JSON: falls back to text.
	if r := parse(t, `{not json`); r.Format != Text {
		t.Errorf("format %s", r.Format)
	}
}

func TestLogfmt(t *testing.T) {
	r := parse(t, `ts=2026-02-03T10:00:00Z level=error msg="job failed: \"exit 2\"" job=resize attempt=3 retry`)
	if r.Format != Logfmt || r.Level != "error" || r.Message != `job failed: "exit 2"` {
		t.Fatalf("%+v", r)
	}
	if r.Fields["job"] != "resize" || r.Fields["attempt"] != "3" || r.Fields["retry"] != "true" {
		t.Errorf("fields %v", r.Fields)
	}
	// One pair is not enough to call a line logfmt.
	if r := parse(t, "starting with mode=fast"); r.Format != Text {
		t.Errorf("format %s", r.Format)
	}
}

func TestAccess(t *testing.T) {
	r := parse(t, `203.0.113.9 - alice [03/Feb/2026:10:00:01 +0100] "POST /api/orders HTTP/1.1" 502 157 "-" "curl/8.5.0" 0.231`)
	if r.Format != Access || r.Level != "error" || r.Message != "POST /api/orders 502" {
		t.Fatalf("%+v", r)
	}
	if r.Fields["status"] != "502" || r.Fields["user"] != "alice" || r.Fields["agent"] != "curl/8.5.0" || r.Fields["request_time"] != "0.231" || r.Fields["bytes"] != "157" {
		t.Errorf("fields %v", r.Fields)
	}
	if !r.Time.Equal(time.Date(2026, 2, 3, 9, 0, 1, 0, time.UTC)) {
		t.Errorf("time %v", r.Time)
	}
	if r := parse(t, `10.0.0.1 - - [03/Feb/2026:10:00:01 +0000] "GET / HTTP/1.1" 404 -`); r.Level != "warn" || r.Fields["bytes"] != "" {
		t.Errorf("%+v", r)
	}
}

func TestSyslog(t *testing.T) {
	r := parse(t, `<34>Feb  3 10:00:05 web1 sshd[4242]: Failed password for root`)
	if r.Format != Syslog || r.Level != "fatal" || r.Fields["host"] != "web1" || r.Fields["app"] != "sshd" || r.Fields["pid"] != "4242" || r.Fields["facility"] != "auth" {
		t.Fatalf("%+v", r)
	}
	if r.Time.Year() != 2026 || r.Time.Day() != 3 || r.Message != "Failed password for root" {
		t.Errorf("%v %q", r.Time, r.Message)
	}
	// A December line read early in the year belongs to last year.
	if r := parse(t, `Dec 31 23:59:59 web1 cron: done`); r.Time.Year() != 2025 || r.Level != "" {
		t.Errorf("%v %q", r.Time, r.Level)
	}
	r = parse(t, `<165>1 2026-02-03T22:14:15.003Z mymachine evntslog - ID47 [exampleSDID@32473 iut="3"] An application event`)
	if r.Format != Syslog5 || r.Level != "info" || r.Fields["app"] != "evntslog" || r.Fields["msgid"] != "ID47" || r.Message != "An application event" || !strings.HasPrefix(r.Fields["sd"], "[exampleSDID") {
		t.Fatalf("%+v", r)
	}
	if _, ok := r.Fields["pid"]; ok {
		t.Error("nil pid kept")
	}
	if r := parse(t, `<13>1 2026-02-03T22:14:15Z host app 12 - - plain`); r.Message != "plain" || r.Level != "info" {
		t.Errorf("%+v", r)
	}
}

func TestText(t *testing.T) {
	cases := []struct{ in, level, msg string }{
		{"2026-02-03 10:00:00,123 ERROR [main] Connection refused", "error", "[main] Connection refused"},
		{"[2026-02-03T10:00:00Z] [warn] disk at 91%", "warn", "disk at 91%"},
		{"2026/02/03 10:00:00 listening on :8080", "", "listening on :8080"},
		{"1770000000 INFO tick", "info", "tick"},
		{"Tue Feb  3 10:00:00 2026 something", "", "something"},
		{"no time at all, but an exception happened", "error", "no time at all, but an exception happened"},
	}
	for _, c := range cases {
		r := parse(t, c.in)
		if r.Format != Text || r.Level != c.level || r.Message != c.msg {
			t.Errorf("%q: %s %q %q", c.in, r.Format, r.Level, r.Message)
		}
	}
	if r := parse(t, "2026-02-03 10:00:00,123 ERROR x"); r.Time.Nanosecond() != 123e6 {
		t.Errorf("comma fraction: %v", r.Time)
	}
}

func TestInferredTime(t *testing.T) {
	p := New("s")
	a, _ := p.Parse("2026-02-03T10:00:00Z first")
	b, _ := p.Parse("no time here")
	if !b.Time.Equal(a.Time) || !b.Inferred || a.Inferred || b.Line != 2 {
		t.Fatalf("%+v", b)
	}
	if _, ok := p.Parse("   "); ok {
		t.Error("blank line parsed")
	}
}

func TestReader(t *testing.T) {
	rd := NewReader(New("app"))
	lines := []string{
		"2026-02-03T10:00:00Z ERROR handler failed",
		"java.lang.NullPointerException",
		"\tat com.example.Foo.bar(Foo.java:12)",
		"\tat com.example.Main.main(Main.java:3)",
		"Caused by: java.io.IOException",
		"2026-02-03T10:00:01Z INFO next",
	}
	var got []Record
	for _, l := range lines {
		if r, ok := rd.Push(l); ok {
			got = append(got, r)
		}
	}
	if r, ok := rd.Flush(); ok {
		got = append(got, r)
	}
	// "java.lang.NullPointerException" is not indented, so it is a record
	// of its own; the frames and "Caused by" join it.
	if len(got) != 3 {
		t.Fatalf("%d records: %+v", len(got), got)
	}
	if !strings.Contains(got[1].Raw, "Main.java:3") || !strings.Contains(got[1].Message, "Caused by") || got[2].Line != 6 {
		t.Fatalf("%+v", got[1:])
	}
	if _, ok := rd.Flush(); ok {
		t.Error("second flush")
	}
}

func TestTimestamp(t *testing.T) {
	ok := []string{"2026-02-03T10:00:00Z", "2026-02-03T10:00:00.123+03:00", "2026-02-03 10:00:00", "2026-02-03 10:00:00.5 +0000", "1770000000.5", "1770000000123456", "1770000000123456789", "03/Feb/2026:10:00:00 +0000", "Mon, 02 Feb 2026 10:00:00 GMT"}
	for _, s := range ok {
		if _, good := Timestamp(s); !good {
			t.Errorf("%q not parsed", s)
		}
	}
	for _, s := range []string{"", "yesterday", "12", "2026-13-45"} {
		if _, good := Timestamp(s); good {
			t.Errorf("%q parsed", s)
		}
	}
}

func TestLevels(t *testing.T) {
	if Severity("warn") <= Severity("info") || Severity("bogus") != 0 || Severity("fatal") != 6 {
		t.Fatal("severity order")
	}
	r := Record{Level: "info", Message: "m", Source: "s", Format: "json", Fields: map[string]string{"k": "v"}}
	for name, want := range map[string]string{"level": "info", "msg": "m", "message": "m", "source": "s", "format": "json", "k": "v"} {
		if v, ok := r.Field(name); !ok || v != want {
			t.Errorf("%s: %q", name, v)
		}
	}
	if _, ok := r.Field("missing"); ok {
		t.Error("missing field found")
	}
}
