// Package parse reads log lines of the common formats into one shape:
// JSON lines, logfmt, nginx and Apache access logs, syslog (RFC 3164 and
// RFC 5424) and plain text that starts with a timestamp. The format is
// worked out line by line, so a file that mixes them is fine.
package parse

import (
	"strings"
	"time"
)

// Formats.
const (
	JSON     = "json"
	Logfmt   = "logfmt"
	Access   = "access"
	Syslog   = "syslog"
	Syslog5  = "syslog5424"
	Text     = "text"
	Continue = "continued"
)

// Levels are the normalised levels, from least to most severe.
var Levels = []string{"trace", "debug", "info", "warn", "error", "fatal"}

// Severity orders a level; unknown levels are 0, below trace.
func Severity(level string) int {
	for i, l := range Levels {
		if l == level {
			return i + 1
		}
	}
	return 0
}

// Record is one log entry, whatever it was written as.
type Record struct {
	Seq    uint64    `json:"seq"`
	Time   time.Time `json:"time"`
	Source string    `json:"source"`
	Line   int       `json:"line"`
	Format string    `json:"format"`
	// Inferred is set when the line had no time of its own and took the
	// time of the line before it.
	Inferred bool              `json:"inferred,omitempty"`
	Level    string            `json:"level"`
	Message  string            `json:"msg"`
	Fields   map[string]string `json:"fields,omitempty"`
	Raw      string            `json:"raw"`
}

// Field returns a field by name, including the built-in ones.
func (r *Record) Field(name string) (string, bool) {
	switch name {
	case "level":
		return r.Level, r.Level != ""
	case "msg", "message":
		return r.Message, true
	case "source":
		return r.Source, true
	case "format":
		return r.Format, true
	}
	v, ok := r.Fields[name]
	return v, ok
}

// NormalizeLevel turns the many ways of writing a level into one of
// Levels, or "" when it is not a level.
func NormalizeLevel(s string) string { return level(s) }

// level normalises the many ways of writing a level.
func level(s string) string {
	switch strings.ToLower(strings.Trim(s, "[]<>: ")) {
	case "trace", "trc", "finest", "verbose":
		return "trace"
	case "debug", "dbg", "fine", "d":
		return "debug"
	case "info", "inf", "information", "informational", "notice", "i":
		return "info"
	case "warn", "warning", "wrn", "w":
		return "warn"
	case "error", "err", "eror", "e", "severe":
		return "error"
	case "fatal", "panic", "crit", "critical", "alert", "emerg", "emergency", "ftl", "dpanic", "f":
		return "fatal"
	}
	return ""
}

// guessLevel looks for a level word near the start of a free-text message.
func guessLevel(msg string) string {
	head := msg
	if len(head) > 48 {
		head = head[:48]
	}
	for _, w := range strings.FieldsFunc(head, func(r rune) bool {
		return r == ' ' || r == '[' || r == ']' || r == ':' || r == '|' || r == '(' || r == ')'
	}) {
		if len(w) >= 3 {
			if l := level(w); l != "" {
				return l
			}
		}
	}
	low := strings.ToLower(msg)
	switch {
	case strings.Contains(low, "panic:"), strings.Contains(low, "fatal"):
		return "fatal"
	case strings.Contains(low, "exception"), strings.Contains(low, "error"), strings.Contains(low, "failed"):
		return "error"
	case strings.Contains(low, "warning"):
		return "warn"
	}
	return ""
}

// Parser reads the lines of one source. It remembers the time of the last
// line, for lines without one, and the year, for syslog stamps that leave
// it out.
type Parser struct {
	Source string
	// Now gives the year for syslog lines that have none.
	Now  func() time.Time
	line int
	last time.Time
}

// New returns a parser for a source.
func New(source string) *Parser {
	return &Parser{Source: source, Now: time.Now}
}

// IsContinuation tells whether a line belongs to the record before it: an
// indented line, a stack frame or "Caused by".
func IsContinuation(line string) bool {
	if line == "" {
		return false
	}
	if line[0] == ' ' || line[0] == '\t' {
		return true
	}
	for _, p := range []string{"Caused by:", "at ", "goroutine ", "Traceback (most recent call last)", "...", "}"} {
		if strings.HasPrefix(line, p) {
			return true
		}
	}
	return false
}

// Parse reads one line. Empty lines give nothing.
func (p *Parser) Parse(line string) (Record, bool) {
	p.line++
	line = strings.TrimRight(line, "\r\n")
	if strings.TrimSpace(line) == "" {
		return Record{}, false
	}
	r := Record{Source: p.Source, Line: p.line, Raw: line}
	ok := false
	t := strings.TrimLeft(line, " \t")
	switch {
	case strings.HasPrefix(t, "{"):
		ok = parseJSON(t, &r)
	case strings.HasPrefix(t, "<"):
		ok = parseSyslog5424(t, &r) || p.parseSyslog3164(t, &r)
	}
	if !ok {
		ok = parseAccess(t, &r) || p.parseSyslog3164(t, &r) || parseLogfmt(t, &r)
	}
	if !ok {
		parseText(t, &r)
	}
	if r.Time.IsZero() {
		r.Time, r.Inferred = p.last, true
	} else {
		p.last = r.Time
	}
	if r.Level == "" {
		r.Level = guessLevel(r.Message)
	}
	return r, true
}
