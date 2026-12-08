# Queries

A query is a list of terms separated by spaces. A line matches when every
term matches. Put a `-` in front of any term to turn it around.

| Term | Matches |
|---|---|
| `timeout` | the word anywhere in the line as written, in any case |
| `"connection refused"` | the phrase |
| `level>=warn` | warnings and worse; levels compare by severity: trace, debug, info, warn, error, fatal |
| `level=error` | exactly errors; `warning`, `err`, `crit` and the like are understood |
| `status>=500` | numbers compare as numbers |
| `latency>250ms` | durations compare as durations; a bare number in the line is taken as seconds, the way nginx writes `request_time` |
| `service=api` | a field equal to a value, in any case; `:` works as well as `=` |
| `path=/api/*` | `*` stands for anything |
| `host!=web2` | not equal, or missing |
| `msg~"dial tcp .* refused"` | a regular expression, in any case |
| `has:trace_id` | the field is present |
| `field=` | the field is missing or empty |
| `source:access.log` | lines from one file; `format:json` lines of one format |
| `since:15m`, `since:2h`, `since:3d`, `since:today` | lines from then on |
| `until:2026-12-08T10:00:00Z` | lines up to then; any timestamp logweave can read works |
| `-debug`, `-source:worker.log` | anything above, turned around |

Field names are those of the lines themselves, as the Fields page lists
them: JSON keys (nested ones joined with dots, as in `db.table`), logfmt
keys, and the fields logweave gives other formats:

| Format | Fields |
|---|---|
| access log | `remote`, `user`, `method`, `path`, `proto`, `status`, `bytes`, `referer`, `agent`, `request_time` |
| syslog | `host`, `app`, `pid`, `facility`; RFC 5424 adds `msgid` and `sd` |

Every line also has `level`, `msg`, `source` and `format`.

## In the panel

- The time buttons add a `since:` of their own; a range dragged across the
  threads replaces it until you double-click.
- Clicking a source on the left hides it (`-source:...`), clicking a level
  keeps that level and worse, clicking a field value adds `field=value`.
- Opening a line shows every field; clicking a value adds it to the query.
- The address keeps the query, so a view can be bookmarked or shared.

## On the command line

```sh
logweave cat -q 'level>=error since:1h' /var/log/app/*.log
logweave cat -q 'status>=500 -path=/healthz' -format json access.log | jq .
logweave cat -q 'msg~"deadline exceeded"' -limit 20 api.jsonl worker.log
```

`cat` exits 1 when a query matches nothing, so scripts can test for lines.
