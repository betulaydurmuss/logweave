// Package query reads the small query language of logweave and matches
// records against it.
//
//	timeout                     the word anywhere in the line, any case
//	"connection refused"        a phrase
//	level>=warn                 levels compare by severity
//	status>=500 latency>250ms   numbers and durations compare as such
//	service=api path=/v1/*      equality, with * as a wildcard
//	msg~"dial tcp .* refused"   a regular expression, any case
//	source:nginx  host!=web2    ":" means "=", "!=" means not equal
//	has:trace_id                the field is present
//	-debug  -source:worker      a leading "-" negates any term
//	since:15m  until:2026-12-08T10:00:00Z
//
// Terms are joined by AND.
package query

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/betulaydurmuss/logweave/internal/parse"
)

// Query is a parsed query.
type Query struct {
	Raw   string
	Since time.Time
	Until time.Time
	terms []term
	// Words are the plain words and phrases searched for, to mark in
	// results.
	Words []string
}

type term struct {
	neg   bool
	text  string // lower-cased, for a text term
	key   string
	op    string
	value string
	re    *regexp.Regexp
	num   float64
	isNum bool
	dur   time.Duration
	isDur bool
	sev   int
}

var ops = []string{">=", "<=", "!=", "=", ">", "<", "~", ":"}

var reKey = regexp.MustCompile(`^[A-Za-z_@][\w.@-]*$`)

// tokens splits on spaces, keeping quoted parts together.
func tokens(s string) ([]string, error) {
	var out []string
	var cur strings.Builder
	in := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == '\\' && in && i+1 < len(s):
			cur.WriteByte(c)
			cur.WriteByte(s[i+1])
			i++
		case c == '"':
			in = !in
			cur.WriteByte(c)
		case (c == ' ' || c == '\t' || c == '\n') && !in:
			if cur.Len() > 0 {
				out = append(out, cur.String())
				cur.Reset()
			}
		default:
			cur.WriteByte(c)
		}
	}
	if in {
		return nil, errors.New("a quote is not closed")
	}
	if cur.Len() > 0 {
		out = append(out, cur.String())
	}
	return out, nil
}

func unquote(s string) string {
	if len(s) >= 2 && s[0] == '"' && s[len(s)-1] == '"' {
		if u, err := strconv.Unquote(s); err == nil {
			return u
		}
		return s[1 : len(s)-1]
	}
	return s
}

// Parse reads a query. now anchors relative times such as since:15m.
func Parse(s string, now time.Time) (*Query, error) {
	q := &Query{Raw: strings.TrimSpace(s)}
	toks, err := tokens(s)
	if err != nil {
		return nil, err
	}
	for _, tok := range toks {
		t := term{}
		if len(tok) > 1 && tok[0] == '-' {
			t.neg = true
			tok = tok[1:]
		}
		key, op, value := split(tok)
		switch {
		case key == "":
			t.text = strings.ToLower(unquote(tok))
			if t.text == "" {
				continue
			}
			if !t.neg {
				q.Words = append(q.Words, unquote(tok))
			}
		case (key == "since" || key == "until") && op == ":" && !t.neg:
			at, err := when(value, now)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", key, err)
			}
			if key == "since" {
				q.Since = at
			} else {
				q.Until = at
			}
			continue
		case key == "has" && op == ":":
			t.key, t.op = value, "has"
		default:
			if op == ":" {
				op = "="
			}
			t.key, t.op, t.value = strings.ToLower(key), op, value
			if t.key == "message" {
				t.key = "msg"
			}
			if err := t.prepare(); err != nil {
				return nil, fmt.Errorf("%s: %w", tok, err)
			}
		}
		q.terms = append(q.terms, t)
	}
	return q, nil
}

// split finds the key, operator and value of a field term; key is empty
// for a plain word.
func split(tok string) (string, string, string) {
	if strings.HasPrefix(tok, `"`) {
		return "", "", ""
	}
	best, bestOp := -1, ""
	for _, op := range ops {
		if i := strings.Index(tok, op); i > 0 && (best < 0 || i < best || i == best && len(op) > len(bestOp)) {
			best, bestOp = i, op
		}
	}
	if best < 0 || !reKey.MatchString(tok[:best]) {
		return "", "", ""
	}
	value := unquote(tok[best+len(bestOp):])
	if value == "" && bestOp != "=" && bestOp != "!=" {
		return "", "", ""
	}
	return tok[:best], bestOp, value
}

func (t *term) prepare() error {
	switch t.op {
	case "~":
		re, err := regexp.Compile("(?i)" + t.value)
		if err != nil {
			return errors.New("not a valid regular expression")
		}
		t.re = re
	case "=", "!=":
		if strings.Contains(t.value, "*") {
			pattern := "(?is)^" + strings.ReplaceAll(regexp.QuoteMeta(t.value), `\*`, ".*") + "$"
			t.re = regexp.MustCompile(pattern)
		}
	}
	if t.key == "level" {
		if l := parse.NormalizeLevel(t.value); l != "" {
			t.value = l
			t.sev = parse.Severity(l)
		} else if t.op != "~" {
			return fmt.Errorf("%q is not a level; use one of %s", t.value, strings.Join(parse.Levels, ", "))
		}
		return nil
	}
	if d, err := time.ParseDuration(t.value); err == nil && strings.IndexFunc(t.value, isUnit) >= 0 {
		t.dur, t.isDur = d, true
	} else if f, err := strconv.ParseFloat(t.value, 64); err == nil {
		t.num, t.isNum = f, true
	}
	if (t.op == ">" || t.op == "<" || t.op == ">=" || t.op == "<=") && !t.isNum && !t.isDur {
		return errors.New("compare with a number or a duration")
	}
	return nil
}

func isUnit(r rune) bool {
	return r == 's' || r == 'm' || r == 'h' || r == 'µ' || r == 'u' || r == 'n'
}

// when reads 15m (that long ago), today, or a timestamp.
func when(v string, now time.Time) (time.Time, error) {
	switch v {
	case "today":
		y, m, d := now.Date()
		return time.Date(y, m, d, 0, 0, 0, 0, now.Location()), nil
	case "now":
		return now, nil
	}
	if d, err := time.ParseDuration(v); err == nil {
		return now.Add(-d), nil
	}
	if n, err := strconv.Atoi(strings.TrimSuffix(v, "d")); err == nil && strings.HasSuffix(v, "d") {
		return now.AddDate(0, 0, -n), nil
	}
	if t, ok := parse.Timestamp(v); ok {
		return t, nil
	}
	return time.Time{}, fmt.Errorf("%q: want 15m, 2h, 3d, today or a timestamp", v)
}

// Empty tells whether the query matches everything.
func (q *Query) Empty() bool {
	return len(q.terms) == 0 && q.Since.IsZero() && q.Until.IsZero()
}

// Match tells whether a record fits the query.
func (q *Query) Match(r *parse.Record) bool {
	if !q.Since.IsZero() && r.Time.Before(q.Since) {
		return false
	}
	if !q.Until.IsZero() && r.Time.After(q.Until) {
		return false
	}
	var low string
	for i := range q.terms {
		t := &q.terms[i]
		var ok bool
		if t.text != "" {
			if low == "" {
				low = strings.ToLower(r.Raw)
			}
			ok = strings.Contains(low, t.text)
		} else {
			ok = t.field(r)
		}
		if ok == t.neg {
			return false
		}
	}
	return true
}

func (t *term) field(r *parse.Record) bool {
	v, present := r.Field(t.key)
	if t.op == "has" {
		return present
	}
	switch t.op {
	case "=":
		return t.equal(v, present)
	case "!=":
		return !t.equal(v, present)
	}
	if !present {
		return false
	}
	if t.op == "~" {
		return t.re.MatchString(v)
	}
	var c int
	switch {
	case t.key == "level":
		s := parse.Severity(v)
		if s == 0 {
			return false
		}
		c = compare(float64(s), float64(t.sev))
	case t.isDur:
		d, err := time.ParseDuration(v)
		if err != nil {
			// A bare number next to a duration is taken as seconds, as
			// nginx writes request_time.
			f, ferr := strconv.ParseFloat(v, 64)
			if ferr != nil {
				return false
			}
			d = time.Duration(f * float64(time.Second))
		}
		c = compare(float64(d), float64(t.dur))
	default:
		f, err := strconv.ParseFloat(v, 64)
		if err != nil {
			return false
		}
		c = compare(f, t.num)
	}
	switch t.op {
	case ">":
		return c > 0
	case ">=":
		return c >= 0
	case "<":
		return c < 0
	default:
		return c <= 0
	}
}

func (t *term) equal(v string, present bool) bool {
	if !present {
		return t.value == ""
	}
	if t.re != nil && t.op != "~" {
		return t.re.MatchString(v)
	}
	if t.isNum {
		if f, err := strconv.ParseFloat(v, 64); err == nil {
			return f == t.num
		}
	}
	return strings.EqualFold(v, t.value)
}

func compare(a, b float64) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}
