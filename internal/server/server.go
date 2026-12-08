// Package server hosts the panel: a JSON API over the timeline, a stream
// of new matching lines, and the embedded page. Nothing in it writes.
package server

import (
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/betulaydurmuss/logweave/internal/parse"
	"github.com/betulaydurmuss/logweave/internal/query"
	"github.com/betulaydurmuss/logweave/internal/store"
)

// Meta describes the running instance to the panel.
type Meta struct {
	Version string    `json:"version"`
	Started time.Time `json:"started"`
	Mode    string    `json:"mode"`
}

// Options configure New.
type Options struct {
	Store *store.Store
	Log   *slog.Logger
	// Token, when set, must accompany every API request as a bearer token
	// or a token query parameter.
	Token     string
	Meta      Meta
	Heartbeat time.Duration
	// Now anchors relative times in queries; time.Now when nil.
	Now func() time.Time
}

// Server is an http.Handler.
type Server struct {
	opt Options
	st  *store.Store
	mux *http.ServeMux
}

// New wires the routes.
func New(opt Options) *Server {
	if opt.Heartbeat <= 0 {
		opt.Heartbeat = 15 * time.Second
	}
	if opt.Now == nil {
		opt.Now = time.Now
	}
	s := &Server{opt: opt, st: opt.Store, mux: http.NewServeMux()}
	s.mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = w.Write([]byte("ok\n"))
	})
	s.mux.Handle("GET /api/meta", s.guard(func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, struct {
			Meta
			Stats store.Stats `json:"stats"`
		}{s.opt.Meta, s.st.Stats()})
	}))
	s.mux.Handle("GET /api/search", s.guard(s.search))
	s.mux.Handle("GET /api/histogram", s.guard(s.histogram))
	s.mux.Handle("GET /api/fields", s.guard(s.fields))
	s.mux.Handle("GET /api/sources", s.guard(func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, http.StatusOK, s.st.Sources()) }))
	s.mux.Handle("GET /api/context/{seq}", s.guard(s.context))
	s.mux.Handle("GET /api/stream", s.guard(s.stream))
	s.mux.Handle("GET /", uiHandler())
	return s
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("X-Frame-Options", "DENY")
	h.Set("Content-Security-Policy", "default-src 'self'; img-src 'self' data:; style-src 'self'; script-src 'self'; connect-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'none'")
	start := time.Now()
	s.mux.ServeHTTP(w, r)
	if s.opt.Log != nil && r.URL.Path != "/api/stream" {
		s.opt.Log.Debug("http", "method", r.Method, "path", r.URL.Path, "took", time.Since(start))
	}
}

func (s *Server) guard(h http.HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.opt.Token != "" {
			got := r.URL.Query().Get("token")
			if v, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer "); ok {
				got = v
			}
			if subtle.ConstantTimeCompare([]byte(got), []byte(s.opt.Token)) != 1 {
				w.Header().Set("WWW-Authenticate", `Bearer realm="logweave"`)
				writeError(w, http.StatusUnauthorized, "missing or wrong token")
				return
			}
		}
		w.Header().Set("Cache-Control", "no-store")
		h(w, r)
	})
}

// query reads ?q=, answering 400 itself when it does not parse.
func (s *Server) query(w http.ResponseWriter, r *http.Request) (*query.Query, bool) {
	q, err := query.Parse(r.URL.Query().Get("q"), s.opt.Now())
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return nil, false
	}
	return q, true
}

func intParam(r *http.Request, name string, def, lo, hi int) int {
	v, err := strconv.Atoi(r.URL.Query().Get(name))
	if err != nil {
		return def
	}
	return min(max(v, lo), hi)
}

func timeParam(r *http.Request, name string) time.Time {
	t, _ := time.Parse(time.RFC3339Nano, r.URL.Query().Get(name))
	return t
}

func (s *Server) search(w http.ResponseWriter, r *http.Request) {
	q, ok := s.query(w, r)
	if !ok {
		return
	}
	before, _ := strconv.ParseUint(r.URL.Query().Get("before"), 10, 64)
	p := s.st.Search(q, before, intParam(r, "limit", 200, 1, 2000))
	writeJSON(w, http.StatusOK, struct {
		store.Page
		Words []string `json:"words"`
	}{p, nonNil(q.Words)})
}

func (s *Server) histogram(w http.ResponseWriter, r *http.Request) {
	q, ok := s.query(w, r)
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, s.st.Histogram(q, timeParam(r, "from"), timeParam(r, "to"), intParam(r, "n", 120, 10, 600)))
}

func (s *Server) fields(w http.ResponseWriter, r *http.Request) {
	q, ok := s.query(w, r)
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, s.st.Fields(q, intParam(r, "scan", 20000, 100, 200000), intParam(r, "top", 8, 1, 50)))
}

func (s *Server) context(w http.ResponseWriter, r *http.Request) {
	seq, err := strconv.ParseUint(r.PathValue("seq"), 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "not a record number")
		return
	}
	recs, ok := s.st.Around(seq, intParam(r, "n", 10, 1, 200))
	if !ok {
		writeError(w, http.StatusNotFound, "that record is no longer kept")
		return
	}
	writeJSON(w, http.StatusOK, recs)
}

// stream sends new records that match ?q= as they arrive, a batch at a
// time, at most a few times a second.
func (s *Server) stream(w http.ResponseWriter, r *http.Request) {
	q, ok := s.query(w, r)
	if !ok {
		return
	}
	fl, ok := w.(http.Flusher)
	if !ok {
		writeError(w, http.StatusInternalServerError, "streaming unsupported")
		return
	}
	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-cache")
	h.Set("X-Accel-Buffering", "no")
	batches, cancel := s.st.Subscribe()
	defer cancel()
	if err := sse(w, "hello", s.st.Stats()); err != nil {
		return
	}
	fl.Flush()
	beat := time.NewTicker(s.opt.Heartbeat)
	defer beat.Stop()
	send := time.NewTicker(250 * time.Millisecond)
	defer send.Stop()
	var pending []*parse.Record
	for {
		select {
		case <-r.Context().Done():
			return
		case <-beat.C:
			if _, err := fmt.Fprint(w, ": beat\n\n"); err != nil {
				return
			}
			fl.Flush()
		case b, ok := <-batches:
			if !ok {
				return
			}
			for _, rec := range b.Records {
				if q.Match(rec) && len(pending) < 1000 {
					pending = append(pending, rec)
				}
			}
		case <-send.C:
			if len(pending) == 0 {
				continue
			}
			if err := sse(w, "records", pending); err != nil {
				return
			}
			pending = pending[:0]
			fl.Flush()
		}
	}
}

func sse(w http.ResponseWriter, event string, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event, b)
	return err
}

func nonNil[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]string{"error": msg})
}
