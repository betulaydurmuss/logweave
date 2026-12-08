# How logweave is put together

```
cmd/logweave       cat, stats, serve
internal/parse     one line of any format into a record; joining stack traces
internal/query     the query language
internal/store     the timeline: ordering, search, histograms, fields, following files
internal/demo      five invented logs with an incident in them
internal/server    the panel: JSON API, stream of new lines, embedded page
```

## Reading

`parse.Parser` reads the lines of one source. It tries the formats in a
fixed order (JSON for lines starting with `{`, syslog for `<`, then the
access log, syslog without a priority and logfmt) and falls back to free
text with a leading timestamp. It remembers the time of the last line, so a
line without one can borrow it, and the current year for syslog stamps.

`parse.Reader` sits in front of it and holds each record back until the
next one starts, so the lines of a stack trace can be added to it.

## The timeline

`store.Store` keeps every record in one slice ordered by time and then by
arrival. Files are mostly in order, so a new record nearly always goes at
the end; one that arrives late is put in place with a binary search. When
the store holds more than its limit it lets the oldest go, a twentieth at
a time.

`Follow` reads a file from the start (or its last few bytes with `-tail`)
and then checks it twice a second. A file that is replaced or truncated,
as log rotation does, is read again from its beginning; one that does not
exist yet is waited for. A line is only taken once its newline has been
written.

## Answering

- `Search` walks backwards from the newest record, stopping at the time
  range of the query, and counts every match while it collects a page.
  The next page continues after the last record shown.
- `Histogram` counts matches per bucket over the time range: in total, by
  level and by source, with errors apart. That is what the panel draws as
  threads.
- `Fields` reads the newest matches and keeps, for each field, how often it
  appears, its most common values (up to 5 000 distinct ones are tracked)
  and whether every value is a number.
- `Around` gives the lines of the same source on either side of one
  record.

## The panel

The server answers those four questions over JSON and streams new lines
that match the current query as server-sent events, a batch at most four
times a second. The page is plain JavaScript: `weave.js` draws the threads
and handles dragging across them, `app.js` the rest. Nothing in the panel
writes anywhere.
