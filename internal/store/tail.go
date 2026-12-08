package store

import (
	"bufio"
	"context"
	"errors"
	"io"
	"os"
	"time"

	"github.com/betulaydurmuss/logweave/internal/parse"
)

// maxLine caps a single line; longer ones are cut.
const maxLine = 1 << 20

// Read loads everything from r as source name and returns the number of
// records added.
func (s *Store) Read(name string, r io.Reader) (int, error) {
	rd := parse.NewReader(parse.New(name))
	br := bufio.NewReaderSize(r, 64<<10)
	var batch []parse.Record
	var bytes int64
	n := 0
	flush := func() {
		s.Add(name, bytes, batch)
		n += len(batch)
		batch, bytes = batch[:0], 0
	}
	for {
		line, err := readLine(br)
		if len(line) > 0 || err == nil {
			bytes += int64(len(line)) + 1
			if rec, ok := rd.Push(line); ok {
				batch = append(batch, rec)
				if len(batch) >= 2000 {
					flush()
				}
			}
		}
		if err != nil {
			if rec, ok := rd.Flush(); ok {
				batch = append(batch, rec)
			}
			flush()
			if errors.Is(err, io.EOF) {
				return n, nil
			}
			return n, err
		}
	}
}

// readLine reads up to a newline, cutting lines longer than maxLine.
func readLine(br *bufio.Reader) (string, error) {
	var buf []byte
	for {
		chunk, isPrefix, err := br.ReadLine()
		if len(buf) < maxLine {
			buf = append(buf, chunk[:min(len(chunk), maxLine-len(buf))]...)
		}
		if err != nil {
			return string(buf), err
		}
		if !isPrefix {
			return string(buf), nil
		}
	}
}

// FollowOptions configure Follow.
type FollowOptions struct {
	// Tail starts this many bytes from the end of the file instead of at
	// the beginning; 0 reads it all.
	Tail int64
	// Every is how often the file is checked for new lines.
	Every time.Duration
}

// Follow reads a file and keeps reading what is appended to it until ctx
// is done. A file that is truncated or replaced (rotated) is read again
// from the start; a file that does not exist yet is waited for.
func (s *Store) Follow(ctx context.Context, name, path string, opt FollowOptions) error {
	if opt.Every <= 0 {
		opt.Every = 500 * time.Millisecond
	}
	s.Register(name, path, true)
	var (
		f      *os.File
		info   os.FileInfo
		offset int64
		rd     *parse.Reader
		part   []byte
	)
	defer func() {
		if f != nil {
			_ = f.Close()
		}
	}()
	open := func(first bool) bool {
		if f != nil {
			_ = f.Close()
			f = nil
		}
		var err error
		f, err = os.Open(path) //nolint:gosec // the user names the files to read
		if err != nil {
			s.Fail(name, err.Error())
			return false
		}
		info, _ = f.Stat()
		offset = 0
		if first && opt.Tail > 0 && info.Size() > opt.Tail {
			offset = info.Size() - opt.Tail
			// Start at the next whole line.
			buf := make([]byte, 64<<10)
			if n, _ := f.ReadAt(buf, offset); n > 0 {
				for i := 0; i < n; i++ {
					if buf[i] == '\n' {
						offset += int64(i) + 1
						break
					}
				}
			}
		}
		rd = parse.NewReader(parse.New(name))
		part = part[:0]
		return true
	}
	first := true
	tick := time.NewTicker(opt.Every)
	defer tick.Stop()
	for {
		if f == nil {
			// Tail applies to a file that was there at the start; one that
			// appears later is read from its beginning.
			open(first)
			first = false
		}
		if f != nil {
			if st, err := os.Stat(path); err == nil {
				switch {
				case !os.SameFile(st, info):
					open(false) // rotated
				case st.Size() < offset:
					open(false) // truncated
				}
			}
			s.drain(name, f, &offset, &part, rd)
		}
		select {
		case <-ctx.Done():
			return nil
		case <-tick.C:
		}
	}
}

// drain reads what is new in f from offset and adds whole lines.
func (s *Store) drain(name string, f *os.File, offset *int64, part *[]byte, rd *parse.Reader) {
	buf := make([]byte, 256<<10)
	var batch []parse.Record
	var bytes int64
	for {
		n, err := f.ReadAt(buf, *offset)
		if n > 0 {
			*offset += int64(n)
			bytes += int64(n)
			data := append(*part, buf[:n]...)
			start := 0
			for i, c := range data {
				if c == '\n' {
					line := data[start:i]
					if len(line) > maxLine {
						line = line[:maxLine]
					}
					if rec, ok := rd.Push(string(line)); ok {
						batch = append(batch, rec)
					}
					start = i + 1
				}
			}
			rest := data[start:]
			if len(rest) > maxLine {
				rest = rest[:maxLine]
			}
			*part = append((*part)[:0], rest...)
		}
		if err != nil || n == 0 {
			break
		}
	}
	// Nothing more for now: let the held-back record go, so the last line
	// of a quiet file shows up.
	if rec, ok := rd.Flush(); ok {
		batch = append(batch, rec)
	}
	if len(batch) > 0 || bytes > 0 {
		s.Add(name, bytes, batch)
	}
}
