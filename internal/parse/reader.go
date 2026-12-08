package parse

import "strings"

// Reader turns a source's lines into records, joining the lines of a
// stack trace or a wrapped message onto the record they belong to. A
// record is held back until the next one starts, or until Flush.
type Reader struct {
	p       *Parser
	pending *Record
}

// NewReader returns a reader for a source.
func NewReader(p *Parser) *Reader { return &Reader{p: p} }

// maxJoined caps how much a record can grow by continuation lines.
const maxJoined = 64 << 10

// Push reads a line and returns the record it completed, if any.
func (r *Reader) Push(line string) (Record, bool) {
	line = strings.TrimRight(line, "\r\n")
	if r.pending != nil && IsContinuation(line) && len(r.pending.Raw) < maxJoined {
		r.p.line++
		r.pending.Raw += "\n" + line
		r.pending.Message += "\n" + line
		return Record{}, false
	}
	rec, ok := r.p.Parse(line)
	if !ok {
		return Record{}, false
	}
	prev := r.pending
	r.pending = &rec
	if prev == nil {
		return Record{}, false
	}
	return *prev, true
}

// Flush returns the record held back, if any.
func (r *Reader) Flush() (Record, bool) {
	if r.pending == nil {
		return Record{}, false
	}
	rec := *r.pending
	r.pending = nil
	return rec, true
}
