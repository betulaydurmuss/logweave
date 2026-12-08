package parse

import (
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

var (
	timeKeys  = []string{"time", "ts", "timestamp", "@timestamp", "t", "date", "datetime", "logtime"}
	levelKeys = []string{"level", "lvl", "severity", "loglevel", "levelname", "log.level", "@level"}
	msgKeys   = []string{"msg", "message", "@message", "text", "event", "log"}
)

// lift takes the time, level and message out of a set of fields.
func lift(fields map[string]string, r *Record) {
	for _, k := range timeKeys {
		if v, ok := fields[k]; ok {
			if t, ok := Timestamp(v); ok {
				r.Time = t
				delete(fields, k)
				break
			}
		}
	}
	for _, k := range levelKeys {
		if v, ok := fields[k]; ok {
			if l := level(v); l != "" {
				r.Level = l
				delete(fields, k)
				break
			}
			if n, err := strconv.Atoi(v); err == nil {
				// bunyan and pino write levels as numbers.
				r.Level = map[int]string{10: "trace", 20: "debug", 30: "info", 40: "warn", 50: "error", 60: "fatal"}[n]
				if r.Level != "" {
					delete(fields, k)
					break
				}
			}
		}
	}
	for _, k := range msgKeys {
		if v, ok := fields[k]; ok {
			r.Message = v
			delete(fields, k)
			break
		}
	}
	if len(fields) > 0 {
		r.Fields = fields
	}
}

func parseJSON(s string, r *Record) bool {
	dec := json.NewDecoder(strings.NewReader(s))
	dec.UseNumber()
	var m map[string]any
	if dec.Decode(&m) != nil {
		return false
	}
	fields := map[string]string{}
	flatten("", m, fields)
	r.Format = JSON
	lift(fields, r)
	if r.Message == "" {
		r.Message = summary(r.Fields)
	}
	return true
}

func flatten(prefix string, v any, out map[string]string) {
	switch x := v.(type) {
	case map[string]any:
		for k, val := range x {
			key := k
			if prefix != "" {
				key = prefix + "." + k
			}
			flatten(key, val, out)
		}
	case []any:
		b, _ := json.Marshal(x)
		out[prefix] = string(b)
	case nil:
		out[prefix] = ""
	case string:
		out[prefix] = x
	default:
		out[prefix] = fmt.Sprint(x)
	}
}

// summary writes fields as k=v for records that have no message.
func summary(fields map[string]string) string {
	keys := make([]string, 0, len(fields))
	for k := range fields {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	for i, k := range keys {
		if i > 0 {
			b.WriteByte(' ')
		}
		b.WriteString(k + "=" + fields[k])
	}
	return b.String()
}

// SplitLogfmt splits key=value pairs; values may be quoted.
func SplitLogfmt(s string) (map[string]string, int) {
	out := map[string]string{}
	pairs := 0
	i := 0
	for i < len(s) {
		for i < len(s) && s[i] == ' ' {
			i++
		}
		start := i
		for i < len(s) && s[i] != '=' && s[i] != ' ' {
			i++
		}
		key := s[start:i]
		if i >= len(s) || s[i] != '=' {
			if key != "" {
				out[key] = "true"
			}
			continue
		}
		i++
		var val string
		if i < len(s) && s[i] == '"' {
			var b bytes.Buffer
			i++
			for i < len(s) && s[i] != '"' {
				if s[i] == '\\' && i+1 < len(s) {
					i++
				}
				b.WriteByte(s[i])
				i++
			}
			i++
			val = b.String()
		} else {
			vs := i
			for i < len(s) && s[i] != ' ' {
				i++
			}
			val = s[vs:i]
		}
		if key != "" {
			out[key] = val
			pairs++
		}
	}
	return out, pairs
}

func parseLogfmt(s string, r *Record) bool {
	first := strings.IndexByte(s, '=')
	if first <= 0 || strings.ContainsAny(s[:first], " \"") {
		return false
	}
	fields, pairs := SplitLogfmt(s)
	if pairs < 2 {
		return false
	}
	r.Format = Logfmt
	lift(fields, r)
	if r.Message == "" {
		r.Message = summary(r.Fields)
	}
	return true
}

// The combined access log of nginx and Apache, with an optional request
// time at the end.
var reAccess = regexp.MustCompile(`^(\S+) \S+ (\S+) \[([^\]]+)\] "(\S+) (\S+)(?: (\S+))?" (\d{3}) (\d+|-)(?: "([^"]*)" "([^"]*)")?(?: (\S+))?`)

func parseAccess(s string, r *Record) bool {
	m := reAccess.FindStringSubmatch(s)
	if m == nil {
		return false
	}
	t, err := time.Parse("02/Jan/2006:15:04:05 -0700", m[3])
	if err != nil {
		return false
	}
	r.Format = Access
	r.Time = t
	f := map[string]string{"remote": m[1], "method": m[4], "path": m[5], "status": m[7]}
	if m[2] != "-" {
		f["user"] = m[2]
	}
	if m[6] != "" {
		f["proto"] = m[6]
	}
	if m[8] != "-" {
		f["bytes"] = m[8]
	}
	if m[9] != "" && m[9] != "-" {
		f["referer"] = m[9]
	}
	if m[10] != "" {
		f["agent"] = m[10]
	}
	if m[11] != "" {
		f["request_time"] = m[11]
	}
	r.Fields = f
	r.Message = m[4] + " " + m[5] + " " + m[7]
	switch {
	case m[7] >= "500":
		r.Level = "error"
	case m[7] >= "400":
		r.Level = "warn"
	default:
		r.Level = "info"
	}
	return true
}

func priority(s string) (int, string, bool) {
	end := strings.IndexByte(s, '>')
	if !strings.HasPrefix(s, "<") || end < 2 || end > 4 {
		return 0, s, false
	}
	n, err := strconv.Atoi(s[1:end])
	if err != nil || n > 191 {
		return 0, s, false
	}
	return n, s[end+1:], true
}

func syslogLevel(pri int) string {
	switch sev := pri % 8; {
	case sev <= 2:
		return "fatal"
	case sev == 3:
		return "error"
	case sev == 4:
		return "warn"
	case sev <= 6:
		return "info"
	default:
		return "debug"
	}
}

var facilities = []string{"kern", "user", "mail", "daemon", "auth", "syslog", "lpr", "news", "uucp", "cron", "authpriv", "ftp", "ntp", "audit", "alert", "clock", "local0", "local1", "local2", "local3", "local4", "local5", "local6", "local7"}

// RFC 5424: <PRI>1 TIMESTAMP HOST APP PROCID MSGID [SD] MSG
func parseSyslog5424(s string, r *Record) bool {
	pri, rest, ok := priority(s)
	if !ok || !strings.HasPrefix(rest, "1 ") {
		return false
	}
	parts := strings.SplitN(rest[2:], " ", 6)
	if len(parts) < 5 {
		return false
	}
	f := map[string]string{"facility": facilities[min(pri/8, len(facilities)-1)]}
	if t, ok := Timestamp(parts[0]); ok {
		r.Time = t
	}
	for i, k := range []string{"host", "app", "pid", "msgid"} {
		if parts[i+1] != "-" {
			f[k] = parts[i+1]
		}
	}
	msg := ""
	if len(parts) == 6 {
		msg = parts[5]
		if strings.HasPrefix(msg, "[") {
			if end := strings.Index(msg, "] "); end >= 0 {
				f["sd"] = msg[:end+1]
				msg = msg[end+2:]
			} else if strings.HasSuffix(msg, "]") {
				f["sd"], msg = msg, ""
			}
		} else {
			msg = strings.TrimPrefix(msg, "- ")
		}
	}
	r.Format = Syslog5
	r.Level = syslogLevel(pri)
	r.Fields = f
	r.Message = strings.TrimPrefix(msg, "\uFEFF")
	return true
}

var reSyslog = regexp.MustCompile(`^([A-Z][a-z]{2} [ 0-9]\d \d\d:\d\d:\d\d) (\S+) ([^\s:\[]+)(?:\[(\d+)\])?: ?(.*)$`)

// RFC 3164: [<PRI>]Mmm dd hh:mm:ss host tag[pid]: msg
func (p *Parser) parseSyslog3164(s string, r *Record) bool {
	pri, rest, hasPri := priority(s)
	m := reSyslog.FindStringSubmatch(rest)
	if m == nil {
		return false
	}
	t, err := time.ParseInLocation("Jan _2 15:04:05", m[1], time.Local)
	if err != nil {
		return false
	}
	now := p.Now()
	t = t.AddDate(now.Year(), 0, 0)
	if t.After(now.Add(48 * time.Hour)) {
		t = t.AddDate(-1, 0, 0) // a December line read in January
	}
	r.Time = t
	r.Format = Syslog
	r.Fields = map[string]string{"host": m[2], "app": m[3]}
	if m[4] != "" {
		r.Fields["pid"] = m[4]
	}
	r.Message = m[5]
	if hasPri {
		r.Level = syslogLevel(pri)
		r.Fields["facility"] = facilities[min(pri/8, len(facilities)-1)]
	}
	return true
}

// reStamp finds a timestamp at the start of a line of free text.
var reStamp = regexp.MustCompile(`^\[?(\d{4}[-/]\d\d[-/]\d\d[T ]\d\d:\d\d:\d\d(?:[.,]\d+)?(?:Z|[+-]\d\d:?\d\d| ?UTC)?|\d{10}(?:\.\d+)?|[A-Z][a-z]{2} [A-Z][a-z]{2} [ 0-9]\d \d\d:\d\d:\d\d \d{4})\]?[ \t]*`)

func parseText(s string, r *Record) {
	r.Format = Text
	if m := reStamp.FindStringSubmatch(s); m != nil {
		if t, ok := Timestamp(m[1]); ok {
			r.Time = t
			s = s[len(m[0]):]
		}
	}
	// A level word right after the time, as in "ERROR something" or
	// "[warn] something".
	if w, rest, ok := strings.Cut(s, " "); ok {
		if l := level(w); l != "" && len(strings.Trim(w, "[]:<>")) >= 3 {
			r.Level = l
			s = strings.TrimLeft(rest, " -:")
		}
	}
	r.Message = s
}

var layouts = []string{
	time.RFC3339Nano,
	"2006-01-02T15:04:05.999999999",
	"2006-01-02 15:04:05.999999999Z07:00",
	"2006-01-02 15:04:05.999999999 -0700",
	"2006-01-02 15:04:05Z07:00",
	"2006-01-02 15:04:05.999999999",
	"2006-01-02 15:04:05 UTC",
	"2006-01-02 15:04:05UTC",
	"2006/01/02 15:04:05.999999999",
	"2006-01-02T15:04:05.999999999-0700",
	"02/Jan/2006:15:04:05 -0700",
	"Mon Jan _2 15:04:05 2006",
	"Mon Jan _2 15:04:05 MST 2006",
	time.RFC1123Z,
	time.RFC1123,
}

// Timestamp reads the timestamps logs are written with, and Unix seconds
// or milliseconds. Times without a zone are taken as local time.
func Timestamp(s string) (time.Time, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return time.Time{}, false
	}
	if c := s[0]; c >= '0' && c <= '9' && !strings.ContainsAny(s, "-/: ") {
		f, err := strconv.ParseFloat(s, 64)
		if err != nil {
			return time.Time{}, false
		}
		switch {
		case f > 1e17: // nanoseconds
			return time.Unix(0, int64(f)).UTC(), true
		case f > 1e14: // microseconds
			return time.UnixMicro(int64(f)).UTC(), true
		case f > 1e11: // milliseconds
			return time.UnixMilli(int64(f)).UTC(), true
		case f > 1e8:
			sec := int64(f)
			return time.Unix(sec, int64((f-float64(sec))*1e9)).UTC(), true
		}
		return time.Time{}, false
	}
	// time.Parse reads a comma before the fraction of a second as well
	// as a dot, as some loggers write it.
	for _, l := range layouts {
		if t, err := time.ParseInLocation(l, s, time.Local); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}
