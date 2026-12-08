package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/betulaydurmuss/logweave/internal/demo"
)

func call(args ...string) (int, string, string) {
	var out, errb bytes.Buffer
	code := run(args, &out, &errb)
	return code, out.String(), errb.String()
}

func files(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	write := func(name, s string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("app.log", "2026-02-03T10:00:00Z INFO starting\n2026-02-03T10:00:02Z ERROR failed to connect\n\tat db.connect\n")
	write("api.jsonl", `{"time":"2026-02-03T10:00:01Z","level":"warn","msg":"slow request","ms":900,"path":"/a b"}`+"\n")
	write("access.log", `10.0.0.1 - - [03/Feb/2026:10:00:03 +0000] "GET / HTTP/1.1" 502 10 "-" "curl"`+"\n")
	return dir
}

func TestUsage(t *testing.T) {
	if code, _, stderr := call(); code != 2 || !strings.Contains(stderr, "serve") {
		t.Fatalf("%d %s", code, stderr)
	}
	if code, out, _ := call("version"); code != 0 || out != "logweave dev\n" {
		t.Fatal(out)
	}
	if code, _, _ := call("cat"); code != 2 {
		t.Fatal("cat without files")
	}
	if code, _, _ := call("serve"); code != 2 {
		t.Fatal("serve without files or demo")
	}
	if code, _, _ := call("serve", "-demo", "x.log"); code != 2 {
		t.Fatal("serve with both")
	}
}

func TestCat(t *testing.T) {
	dir := files(t)
	code, out, _ := call("cat", filepath.Join(dir, "*"))
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if code != 0 || len(lines) != 4 {
		t.Fatalf("%d\n%s", code, out)
	}
	order := []string{"starting", "slow request", "failed to connect", "GET / 502"}
	for i, want := range order {
		if !strings.Contains(lines[i], want) {
			t.Errorf("line %d %q, want %q", i, lines[i], want)
		}
	}
	if !strings.Contains(lines[1], `path="/a b"`) || !strings.Contains(lines[2], "(+1 lines)") || !strings.Contains(lines[3], "access.log") {
		t.Errorf("details:\n%s", out)
	}

	code, out, _ = call("cat", "-q", "level>=error", "-format", "json", filepath.Join(dir, "*"))
	if code != 0 || strings.Count(out, "\n") != 2 {
		t.Fatalf("%d\n%s", code, out)
	}
	var r map[string]any
	if err := json.Unmarshal([]byte(strings.Split(out, "\n")[0]), &r); err != nil || r["level"] != "error" {
		t.Fatalf("%v %v", err, r)
	}
	if code, out, _ = call("cat", "-format", "raw", "-limit", "1", filepath.Join(dir, "*")); code != 0 || !strings.HasPrefix(out, "10.0.0.1") {
		t.Fatalf("raw %q", out)
	}
	if code, _, stderr := call("cat", "-q", "zebra", filepath.Join(dir, "*")); code != 1 || !strings.Contains(stderr, "nothing matched") {
		t.Fatalf("%d %s", code, stderr)
	}
	if code, _, stderr := call("cat", "-q", "level>loud", filepath.Join(dir, "*")); code != 1 || !strings.Contains(stderr, "not a level") {
		t.Fatalf("%d %s", code, stderr)
	}
	if code, _, stderr := call("cat", filepath.Join(dir, "*.none")); code != 1 || !strings.Contains(stderr, "no files match") {
		t.Fatalf("%d %s", code, stderr)
	}
	if code, _, _ := call("cat", "-format", "xml", filepath.Join(dir, "*")); code != 1 {
		t.Fatal("bad format")
	}

	old := stdin
	defer func() { stdin = old }()
	stdin = strings.NewReader("ts=2026-02-03T10:00:00Z level=info msg=piped k=v\n")
	if code, out, _ := call("cat", "-"); code != 0 || !strings.Contains(out, "stdin") || !strings.Contains(out, "piped") {
		t.Fatalf("stdin %d %q", code, out)
	}
}

func TestStats(t *testing.T) {
	dir := files(t)
	code, out, _ := call("stats", filepath.Join(dir, "app.log"), filepath.Join(dir, "access.log"))
	if code != 0 || !strings.Contains(out, "access.log") || !strings.Contains(out, "4 records") && !strings.Contains(out, "3 records from 2 sources") {
		t.Fatalf("%d\n%s", code, out)
	}
	if !strings.Contains(out, "access") || !strings.Contains(out, "text") {
		t.Fatalf("formats\n%s", out)
	}
}

func TestDemoFilesParse(t *testing.T) {
	dir := t.TempDir()
	shop, err := demo.New(dir, time.Now(), 3)
	if err != nil {
		t.Fatal(err)
	}
	shop.History(time.Now())
	shop.Close()
	code, out, _ := call("stats", filepath.Join(dir, "*"))
	if code != 0 || strings.Count(out, "\n") < 7 {
		t.Fatalf("%d\n%s", code, out)
	}
}

func TestNames(t *testing.T) {
	n := sourceNames([]string{"a/x.log", "b/x.log", "c/y.log", "-"})
	if n["a/x.log"] != "a/x.log" || n["c/y.log"] != "y.log" || n["-"] != "stdin" {
		t.Fatalf("%v", n)
	}
	if _, err := expandFollow([]string{"-"}); err == nil {
		t.Fatal("stdin followed")
	}
	if f, err := expandFollow([]string{"later.log"}); err != nil || f[0] != "later.log" {
		t.Fatal("missing file dropped")
	}
	for _, ok := range []string{"127.0.0.1:1", "localhost:1", "[::1]:1"} {
		if err := checkListen(ok, false); err != nil {
			t.Error(err)
		}
	}
	if err := checkListen("0.0.0.0:1", false); err == nil {
		t.Error("any address allowed")
	}
	if code, _, stderr := call("serve", "-addr", "0.0.0.0:0", "-listen-any", "x.log"); code != 1 || !strings.Contains(stderr, "needs -token") {
		t.Fatalf("%d %s", code, stderr)
	}
	if got := panelURL("127.0.0.1:8752", "t"); got != "http://127.0.0.1:8752/?token=t" {
		t.Fatal(got)
	}
}
