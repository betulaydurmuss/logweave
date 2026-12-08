// Package store keeps the records of every source in one timeline, ordered
// by time, and answers searches, histograms and field summaries over it.
package store

import (
	"sort"
	"sync"
	"time"

	"github.com/betulaydurmuss/logweave/internal/parse"
	"github.com/betulaydurmuss/logweave/internal/query"
)

// DefaultMax is how many records are kept unless told otherwise.
const DefaultMax = 200000

// Source is where records come from, and what came.
type Source struct {
	Name    string         `json:"name"`
	Path    string         `json:"path"`
	Records int            `json:"records"`
	Bytes   int64          `json:"bytes"`
	Formats map[string]int `json:"formats"`
	Levels  map[string]int `json:"levels"`
	First   time.Time      `json:"first,omitzero"`
	Last    time.Time      `json:"last,omitzero"`
	Seen    time.Time      `json:"seen,omitzero"`
	Error   string         `json:"error,omitempty"`
	Follow  bool           `json:"follow"`
}

// Batch is what subscribers hear: the records just added.
type Batch struct {
	Records []*parse.Record
}

// Store is the timeline. It is safe for concurrent use.
type Store struct {
	mu      sync.RWMutex
	recs    []*parse.Record
	max     int
	seq     uint64
	dropped int
	sources map[string]*Source
	order   []string
	subs    map[chan Batch]struct{}
	now     func() time.Time
}

// New returns an empty store that keeps at most max records, dropping the
// oldest first.
func New(max int) *Store {
	if max <= 0 {
		max = DefaultMax
	}
	return &Store{max: max, sources: map[string]*Source{}, subs: map[chan Batch]struct{}{}, now: time.Now}
}

func less(a, b *parse.Record) bool {
	if !a.Time.Equal(b.Time) {
		return a.Time.Before(b.Time)
	}
	return a.Seq < b.Seq
}

// Register announces a source before any of its records arrive.
func (s *Store) Register(name, path string, follow bool) *Source {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.source(name, path, follow)
}

func (s *Store) source(name, path string, follow bool) *Source {
	src := s.sources[name]
	if src == nil {
		src = &Source{Name: name, Path: path, Formats: map[string]int{}, Levels: map[string]int{}, Follow: follow}
		s.sources[name] = src
		s.order = append(s.order, name)
	}
	return src
}

// Fail notes a problem with a source.
func (s *Store) Fail(name, msg string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if src := s.sources[name]; src != nil {
		src.Error = msg
	}
}

// Add puts records into the timeline. Records may arrive out of order;
// most arrive near the end and are placed cheaply.
func (s *Store) Add(source string, bytes int64, recs []parse.Record) {
	if len(recs) == 0 && bytes == 0 {
		return
	}
	s.mu.Lock()
	src := s.source(source, "", false)
	src.Bytes += bytes
	src.Seen = s.now()
	src.Error = ""
	added := make([]*parse.Record, 0, len(recs))
	for i := range recs {
		r := recs[i]
		s.seq++
		r.Seq = s.seq
		r.Source = source
		p := &r
		src.Records++
		src.Formats[r.Format]++
		src.Levels[r.Level]++
		if src.First.IsZero() || r.Time.Before(src.First) {
			src.First = r.Time
		}
		if r.Time.After(src.Last) {
			src.Last = r.Time
		}
		n := len(s.recs)
		if n == 0 || !less(p, s.recs[n-1]) {
			s.recs = append(s.recs, p)
		} else {
			at := sort.Search(n, func(i int) bool { return less(p, s.recs[i]) })
			s.recs = append(s.recs, nil)
			copy(s.recs[at+1:], s.recs[at:])
			s.recs[at] = p
		}
		added = append(added, p)
	}
	if over := len(s.recs) - s.max; over > 0 {
		// Drop in chunks so trimming does not copy on every add.
		over = max(over, s.max/20)
		over = min(over, len(s.recs))
		s.recs = append(s.recs[:0:0], s.recs[over:]...)
		s.dropped += over
	}
	subs := make([]chan Batch, 0, len(s.subs))
	for ch := range s.subs {
		subs = append(subs, ch)
	}
	s.mu.Unlock()
	for _, ch := range subs {
		select {
		case ch <- Batch{Records: added}:
		default:
		}
	}
}

// Subscribe returns a channel of added records and a function to stop.
// A slow subscriber misses batches rather than holding up the store.
func (s *Store) Subscribe() (<-chan Batch, func()) {
	ch := make(chan Batch, 64)
	s.mu.Lock()
	s.subs[ch] = struct{}{}
	s.mu.Unlock()
	return ch, func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		if _, ok := s.subs[ch]; ok {
			delete(s.subs, ch)
			close(ch)
		}
	}
}

// Stats describe the whole timeline.
type Stats struct {
	Records int       `json:"records"`
	Dropped int       `json:"dropped"`
	Max     int       `json:"max"`
	First   time.Time `json:"first,omitzero"`
	Last    time.Time `json:"last,omitzero"`
	Sources int       `json:"sources"`
}

// Stats returns counts and bounds.
func (s *Store) Stats() Stats {
	s.mu.RLock()
	defer s.mu.RUnlock()
	st := Stats{Records: len(s.recs), Dropped: s.dropped, Max: s.max, Sources: len(s.sources)}
	if n := len(s.recs); n > 0 {
		st.First, st.Last = s.recs[0].Time, s.recs[n-1].Time
	}
	return st
}

// Sources lists the sources in the order they were first seen.
func (s *Store) Sources() []Source {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]Source, 0, len(s.order))
	for _, n := range s.order {
		src := *s.sources[n]
		src.Formats = copyMap(src.Formats)
		src.Levels = copyMap(src.Levels)
		out = append(out, src)
	}
	return out
}

func copyMap(m map[string]int) map[string]int {
	out := make(map[string]int, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

// Page is a run of matching records, newest first.
type Page struct {
	Records []*parse.Record `json:"records"`
	// Matched counts every match within the scanned range.
	Matched int `json:"matched"`
	// More is set when older matches remain past this page.
	More bool `json:"more"`
	// Cursor continues the search with the next page.
	Cursor uint64 `json:"cursor,omitempty"`
}

// Search returns up to limit records that match q, newest first. A
// non-zero before continues after the record with that sequence number.
func (s *Store) Search(q *query.Query, before uint64, limit int) Page {
	if limit <= 0 {
		limit = 200
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	end := len(s.recs)
	if !q.Until.IsZero() {
		end = sort.Search(len(s.recs), func(i int) bool { return s.recs[i].Time.After(q.Until) })
	}
	start := 0
	if !q.Since.IsZero() {
		start = sort.Search(len(s.recs), func(i int) bool { return !s.recs[i].Time.Before(q.Since) })
	}
	p := Page{Records: []*parse.Record{}}
	skipping := before != 0
	for i := end - 1; i >= start; i-- {
		r := s.recs[i]
		if skipping {
			if r.Seq == before {
				skipping = false
			}
			continue
		}
		if !q.Match(r) {
			continue
		}
		p.Matched++
		if len(p.Records) < limit {
			p.Records = append(p.Records, r)
		} else {
			p.More = true
		}
	}
	if p.More && len(p.Records) > 0 {
		p.Cursor = p.Records[len(p.Records)-1].Seq
	}
	return p
}

// Histogram counts matches over time, by level and by source.
type Histogram struct {
	From  time.Time `json:"from"`
	To    time.Time `json:"to"`
	Step  float64   `json:"step"` // seconds
	Total []int     `json:"total"`
	// Levels counts per bucket, for each of parse.Levels and "" (none).
	Levels map[string][]int `json:"levels"`
	// Lanes are each source's matches per bucket, and its errors.
	Lanes []Lane `json:"lanes"`
}

// Lane is one source in a histogram.
type Lane struct {
	Source string `json:"source"`
	Count  []int  `json:"count"`
	Bad    []int  `json:"bad"` // error and fatal
}

// Histogram buckets the matches of q between from and to (the whole
// timeline when zero) into n buckets.
func (s *Store) Histogram(q *query.Query, from, to time.Time, n int) Histogram {
	if n <= 0 {
		n = 120
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	h := Histogram{Levels: map[string][]int{}, Lanes: []Lane{}}
	if len(s.recs) == 0 {
		return h
	}
	if from.IsZero() {
		from = s.recs[0].Time
		if !q.Since.IsZero() && q.Since.After(from) {
			from = q.Since
		}
	}
	if to.IsZero() {
		to = s.recs[len(s.recs)-1].Time
		if !q.Until.IsZero() && q.Until.Before(to) {
			to = q.Until
		}
	}
	if !to.After(from) {
		to = from.Add(time.Second)
	}
	h.From, h.To = from, to
	step := to.Sub(from) / time.Duration(n)
	if step <= 0 {
		step = 1
	}
	h.Step = step.Seconds()
	h.Total = make([]int, n)
	for _, l := range append([]string{""}, parse.Levels...) {
		h.Levels[l] = make([]int, n)
	}
	lanes := map[string]*Lane{}
	for _, name := range s.order {
		l := &Lane{Source: name, Count: make([]int, n), Bad: make([]int, n)}
		lanes[name] = l
	}
	lo := sort.Search(len(s.recs), func(i int) bool { return !s.recs[i].Time.Before(from) })
	for _, r := range s.recs[lo:] {
		if r.Time.After(to) {
			break
		}
		if !q.Match(r) {
			continue
		}
		b := min(int(r.Time.Sub(from)/step), n-1)
		h.Total[b]++
		h.Levels[r.Level][b]++
		if l := lanes[r.Source]; l != nil {
			l.Count[b]++
			if parse.Severity(r.Level) >= parse.Severity("error") {
				l.Bad[b]++
			}
		}
	}
	for _, name := range s.order {
		h.Lanes = append(h.Lanes, *lanes[name])
	}
	return h
}

// FieldStat summarises one field among the matches.
type FieldStat struct {
	Name     string   `json:"name"`
	Count    int      `json:"count"`
	Distinct int      `json:"distinct"`
	Top      []Value  `json:"top"`
	Numeric  bool     `json:"numeric"`
	Sources  []string `json:"sources"`
}

// Value is a field value and how often it occurred.
type Value struct {
	Value string `json:"value"`
	Count int    `json:"count"`
}

// maxDistinct bounds how many distinct values are tracked per field.
const maxDistinct = 5000

// Fields summarises the fields of the newest scan matches of q.
func (s *Store) Fields(q *query.Query, scan, top int) []FieldStat {
	if scan <= 0 {
		scan = 20000
	}
	if top <= 0 {
		top = 8
	}
	type acc struct {
		count   int
		values  map[string]int
		numeric bool
		sources map[string]bool
	}
	fields := map[string]*acc{}
	note := func(name, v, src string) {
		a := fields[name]
		if a == nil {
			a = &acc{values: map[string]int{}, numeric: true, sources: map[string]bool{}}
			fields[name] = a
		}
		a.count++
		a.sources[src] = true
		if _, ok := a.values[v]; ok || len(a.values) < maxDistinct {
			a.values[v]++
		}
		if a.numeric && !isNumber(v) {
			a.numeric = false
		}
	}
	s.mu.RLock()
	seen := 0
	for i := len(s.recs) - 1; i >= 0 && seen < scan; i-- {
		r := s.recs[i]
		if !q.Match(r) {
			continue
		}
		seen++
		note("level", r.Level, r.Source)
		note("source", r.Source, r.Source)
		for k, v := range r.Fields {
			note(k, v, r.Source)
		}
	}
	s.mu.RUnlock()
	out := make([]FieldStat, 0, len(fields))
	for name, a := range fields {
		fs := FieldStat{Name: name, Count: a.count, Distinct: len(a.values), Numeric: a.numeric}
		for v, c := range a.values {
			fs.Top = append(fs.Top, Value{v, c})
		}
		sort.Slice(fs.Top, func(i, j int) bool {
			if fs.Top[i].Count != fs.Top[j].Count {
				return fs.Top[i].Count > fs.Top[j].Count
			}
			return fs.Top[i].Value < fs.Top[j].Value
		})
		if len(fs.Top) > top {
			fs.Top = fs.Top[:top]
		}
		for src := range a.sources {
			fs.Sources = append(fs.Sources, src)
		}
		sort.Strings(fs.Sources)
		out = append(out, fs)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Count != out[j].Count {
			return out[i].Count > out[j].Count
		}
		return out[i].Name < out[j].Name
	})
	return out
}

func isNumber(v string) bool {
	if v == "" {
		return false
	}
	dot := false
	for i, c := range v {
		switch {
		case c >= '0' && c <= '9':
		case c == '.' && !dot:
			dot = true
		case c == '-' && i == 0:
		default:
			return false
		}
	}
	return true
}

// Around returns the records of the same source just before and after
// the record with sequence number seq, for context.
func (s *Store) Around(seq uint64, n int) ([]*parse.Record, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	at := -1
	for i := len(s.recs) - 1; i >= 0; i-- {
		if s.recs[i].Seq == seq {
			at = i
			break
		}
	}
	if at < 0 {
		return nil, false
	}
	src := s.recs[at].Source
	var before, after []*parse.Record
	for i := at - 1; i >= 0 && len(before) < n; i-- {
		if s.recs[i].Source == src {
			before = append(before, s.recs[i])
		}
	}
	for i := at + 1; i < len(s.recs) && len(after) < n; i++ {
		if s.recs[i].Source == src {
			after = append(after, s.recs[i])
		}
	}
	out := make([]*parse.Record, 0, len(before)+1+len(after))
	for i := len(before) - 1; i >= 0; i-- {
		out = append(out, before[i])
	}
	out = append(out, s.recs[at])
	return append(out, after...), true
}
