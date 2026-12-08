package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/betulaydurmuss/logweave/internal/parse"
	"github.com/betulaydurmuss/logweave/internal/query"
	"github.com/betulaydurmuss/logweave/internal/store"
)

func init() {
	register(command{"cat", "merge files into one timeline, filtered by a query", catCmd})
	register(command{"stats", "say what each file holds: formats, levels, time span", statsCmd})
}

// expand turns arguments into files: globs are expanded, "-" is stdin.
func expand(args []string) ([]string, error) {
	var out []string
	for _, a := range args {
		if a == "-" {
			out = append(out, a)
			continue
		}
		if strings.ContainsAny(a, "*?[") {
			m, err := filepath.Glob(a)
			if err != nil {
				return nil, err
			}
			if len(m) == 0 {
				return nil, fmt.Errorf("%s: no files match", a)
			}
			out = append(out, m...)
			continue
		}
		out = append(out, a)
	}
	return out, nil
}

// sourceName is the name a file goes by: its base name, unless two files
// share one.
func sourceNames(files []string) map[string]string {
	names := map[string]string{}
	count := map[string]int{}
	for _, f := range files {
		count[filepath.Base(f)]++
	}
	for _, f := range files {
		switch {
		case f == "-":
			names[f] = "stdin"
		case count[filepath.Base(f)] > 1:
			names[f] = filepath.ToSlash(f)
		default:
			names[f] = filepath.Base(f)
		}
	}
	return names
}

func load(st *store.Store, files []string, stdin io.Reader) error {
	names := sourceNames(files)
	for _, f := range files {
		if f == "-" {
			if _, err := st.Read("stdin", stdin); err != nil {
				return err
			}
			continue
		}
		fh, err := os.Open(f) //nolint:gosec // the user names the files to read
		if err != nil {
			return err
		}
		st.Register(names[f], f, false)
		_, err = st.Read(names[f], fh)
		_ = fh.Close()
		if err != nil {
			return fmt.Errorf("%s: %w", f, err)
		}
	}
	return nil
}

var stdin io.Reader = os.Stdin

func catCmd(args []string, stdout, stderr io.Writer) error {
	fs := newFlags("cat", stderr, "file... (- for stdin)")
	q := fs.String("q", "", `query, like 'level>=warn status>=500 "timeout"'`)
	format := fs.String("format", "text", "output: text, json (one record per line) or raw (the lines as written)")
	limit := fs.Int("limit", 0, "print only the newest n matches")
	maxRecs := fs.Int("max", 2_000_000, "records kept in memory while merging")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() == 0 {
		fs.Usage()
		return errUsage
	}
	switch *format {
	case "text", "json", "raw":
	default:
		return fmt.Errorf("format %q: want text, json or raw", *format)
	}
	query, err := query.Parse(*q, time.Now())
	if err != nil {
		return err
	}
	files, err := expand(fs.Args())
	if err != nil {
		return err
	}
	st := store.New(*maxRecs)
	if err := load(st, files, stdin); err != nil {
		return err
	}
	n := *limit
	if n <= 0 {
		n = st.Stats().Records
	}
	page := st.Search(query, 0, max(n, 1))
	recs := page.Records
	// Search gives newest first; print in time order.
	for i, j := 0, len(recs)-1; i < j; i, j = i+1, j-1 {
		recs[i], recs[j] = recs[j], recs[i]
	}
	enc := json.NewEncoder(stdout)
	width := 0
	for _, s := range st.Sources() {
		width = max(width, len(s.Name))
	}
	for _, r := range recs {
		var err error
		switch *format {
		case "json":
			err = enc.Encode(r)
		case "raw":
			_, err = fmt.Fprintln(stdout, r.Raw)
		default:
			_, err = fmt.Fprintln(stdout, Line(r, width))
		}
		if err != nil {
			return err
		}
	}
	if page.Matched == 0 && !query.Empty() {
		fmt.Fprintln(stderr, "logweave: nothing matched")
		return errFailed
	}
	return nil
}

// Line writes a record as one line of text: time, source, level, message
// and fields.
func Line(r *parse.Record, width int) string {
	var b strings.Builder
	b.WriteString(r.Time.Local().Format("2006-01-02 15:04:05.000"))
	b.WriteString("  ")
	b.WriteString(r.Source)
	b.WriteString(strings.Repeat(" ", max(width-len(r.Source), 0)))
	b.WriteString("  ")
	lvl := strings.ToUpper(r.Level)
	if lvl == "" {
		lvl = "-"
	}
	fmt.Fprintf(&b, "%-5s  ", lvl)
	msg, _, _ := strings.Cut(r.Message, "\n")
	b.WriteString(msg)
	keys := make([]string, 0, len(r.Fields))
	for k := range r.Fields {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		v := r.Fields[k]
		if strings.ContainsAny(v, " \"=") || v == "" {
			v = fmt.Sprintf("%q", v)
		}
		b.WriteString("  " + k + "=" + v)
	}
	if strings.Contains(r.Message, "\n") {
		b.WriteString(fmt.Sprintf("  (+%d lines)", strings.Count(r.Message, "\n")))
	}
	return b.String()
}

func statsCmd(args []string, stdout, stderr io.Writer) error {
	fs := newFlags("stats", stderr, "file...")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() == 0 {
		fs.Usage()
		return errUsage
	}
	files, err := expand(fs.Args())
	if err != nil {
		return err
	}
	st := store.New(5_000_000)
	if err := load(st, files, stdin); err != nil {
		return err
	}
	tw := tabwriter.NewWriter(stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "source\trecords\tformat\tfrom\tto\terror\twarn\tinfo\tother")
	for _, s := range st.Sources() {
		format := ""
		best := 0
		for f, n := range s.Formats {
			if n > best || n == best && f < format {
				format, best = f, n
			}
		}
		if len(s.Formats) > 1 {
			format += fmt.Sprintf(" +%d", len(s.Formats)-1)
		}
		other := s.Records - s.Levels["error"] - s.Levels["fatal"] - s.Levels["warn"] - s.Levels["info"]
		fmt.Fprintf(tw, "%s\t%d\t%s\t%s\t%s\t%d\t%d\t%d\t%d\n", s.Name, s.Records, format,
			stamp(s.First), stamp(s.Last), s.Levels["error"]+s.Levels["fatal"], s.Levels["warn"], s.Levels["info"], other)
	}
	_ = tw.Flush()
	all := st.Stats()
	fmt.Fprintf(stdout, "\n%d records from %d sources, %s to %s\n", all.Records, all.Sources, stamp(all.First), stamp(all.Last))
	return nil
}

func stamp(t time.Time) string {
	if t.IsZero() {
		return "-"
	}
	return t.Local().Format("2006-01-02 15:04:05")
}
