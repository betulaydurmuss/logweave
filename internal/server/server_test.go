package server

import (
	"bufio"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/betulaydurmuss/logweave/internal/parse"
	"github.com/betulaydurmuss/logweave/internal/store"
)

var t0 = time.Date(2026, 2, 3, 10, 0, 0, 0, time.UTC)

func setup(t *testing.T, token string) (*httptest.Server, *store.Store) {
	t.Helper()
	st := store.New(0)
	var recs []parse.Record
	for i := range 100 {
		lvl, status := "info", "200"
		if i%10 == 0 {
			lvl, status = "error", "502"
		}
		recs = append(recs, parse.Record{Time: t0.Add(time.Duration(i) * time.Second), Level: lvl, Message: "req " + status, Raw: "req " + status, Format: "json", Fields: map[string]string{"status": status}})
	}
	st.Add("api", 1000, recs)
	st.Add("db", 10, []parse.Record{{Time: t0.Add(50 * time.Second), Level: "error", Message: "slow", Raw: "slow", Format: "logfmt"}})
	srv := httptest.NewServer(New(Options{Store: st, Token: token, Meta: Meta{Version: "test", Mode: "demo"}, Heartbeat: 50 * time.Millisecond, Now: func() time.Time { return t0.Add(time.Hour) }}))
	t.Cleanup(srv.Close)
	return srv, st
}

func get(t *testing.T, url string, v any) int {
	t.Helper()
	resp, err := http.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	if v != nil {
		if err := json.Unmarshal(b, v); err != nil {
			t.Fatalf("%s: %v: %s", url, err, b)
		}
	}
	return resp.StatusCode
}

func TestAPI(t *testing.T) {
	srv, _ := setup(t, "")
	var meta struct {
		Mode  string      `json:"mode"`
		Stats store.Stats `json:"stats"`
	}
	if code := get(t, srv.URL+"/api/meta", &meta); code != 200 || meta.Mode != "demo" || meta.Stats.Records != 101 {
		t.Fatalf("%d %+v", code, meta)
	}
	var page struct {
		store.Page
		Words []string `json:"words"`
	}
	get(t, srv.URL+"/api/search?q=status%3E%3D500+req&limit=3", &page)
	if page.Matched != 10 || len(page.Records) != 3 || !page.More || page.Cursor == 0 || page.Words[0] != "req" {
		t.Fatalf("%+v", page)
	}
	var next store.Page
	get(t, srv.URL+"/api/search?q=status%3E%3D500&limit=50&before="+itoa(page.Cursor), &next)
	if len(next.Records) != 7 || next.More {
		t.Fatalf("next %+v", next)
	}
	var bad map[string]string
	if code := get(t, srv.URL+"/api/search?q=level%3Eloud", &bad); code != 400 || !strings.Contains(bad["error"], "not a level") {
		t.Fatalf("%d %v", code, bad)
	}

	var h store.Histogram
	get(t, srv.URL+"/api/histogram?n=10", &h)
	if len(h.Total) != 10 || len(h.Lanes) != 2 || h.Lanes[1].Bad[5] != 1 {
		t.Fatalf("%+v", h)
	}
	get(t, srv.URL+"/api/histogram?n=10&from="+t0.Format(time.RFC3339)+"&to="+t0.Add(10*time.Second).Format(time.RFC3339), &h)
	if !h.From.Equal(t0) || h.Total[0] != 1 {
		t.Fatalf("ranged %+v", h)
	}

	var fs []store.FieldStat
	get(t, srv.URL+"/api/fields?q=source:api", &fs)
	found := false
	for _, f := range fs {
		if f.Name == "status" && f.Distinct == 2 && f.Numeric {
			found = true
		}
	}
	if !found {
		t.Fatalf("%+v", fs)
	}
	var srcs []store.Source
	get(t, srv.URL+"/api/sources", &srcs)
	if len(srcs) != 2 || srcs[0].Records != 100 {
		t.Fatalf("%+v", srcs)
	}
	var around []parse.Record
	if code := get(t, srv.URL+"/api/context/"+itoa(page.Records[0].Seq)+"?n=2", &around); code != 200 || len(around) != 5 {
		t.Fatalf("%d %d", code, len(around))
	}
	if code := get(t, srv.URL+"/api/context/99999", nil); code != 404 {
		t.Fatal(code)
	}
	if code := get(t, srv.URL+"/api/context/x", nil); code != 400 {
		t.Fatal(code)
	}
	resp, err := http.Get(srv.URL + "/")
	if err != nil || resp.StatusCode != 200 || resp.Header.Get("Content-Security-Policy") == "" {
		t.Fatalf("page %v", err)
	}
	_ = resp.Body.Close()
}

func itoa(n uint64) string {
	b, _ := json.Marshal(n)
	return string(b)
}

func TestToken(t *testing.T) {
	srv, _ := setup(t, "s3cret")
	if code := get(t, srv.URL+"/api/sources", nil); code != 401 {
		t.Fatal(code)
	}
	if code := get(t, srv.URL+"/api/sources?token=s3cret", nil); code != 200 {
		t.Fatal(code)
	}
	req, _ := http.NewRequest("GET", srv.URL+"/api/meta", nil)
	req.Header.Set("Authorization", "Bearer s3cret")
	resp, err := http.DefaultClient.Do(req)
	if err != nil || resp.StatusCode != 200 {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if code := get(t, srv.URL+"/healthz", nil); code != 200 {
		t.Fatal(code)
	}
}

func TestStream(t *testing.T) {
	srv, st := setup(t, "")
	resp, err := http.Get(srv.URL + "/api/stream?q=level%3Derror")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	sc := bufio.NewScanner(resp.Body)
	for sc.Scan() {
		if sc.Text() == "event: hello" {
			break
		}
	}
	st.Add("api", 0, []parse.Record{
		{Time: t0.Add(200 * time.Second), Level: "info", Message: "quiet", Raw: "quiet"},
		{Time: t0.Add(201 * time.Second), Level: "error", Message: "loud", Raw: "loud"},
	})
	for sc.Scan() {
		line := sc.Text()
		if strings.HasPrefix(line, "data:") && strings.Contains(line, "loud") {
			if strings.Contains(line, "quiet") {
				t.Fatal("unmatched record streamed")
			}
			return
		}
	}
	t.Fatal("no records event")
}

func TestStreamBadQuery(t *testing.T) {
	srv, _ := setup(t, "")
	if code := get(t, srv.URL+"/api/stream?q=%22open", nil); code != 400 {
		t.Fatal(code)
	}
}
