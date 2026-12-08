<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/assets/wordmark-dark.svg">
    <img src="docs/assets/wordmark-light.svg" alt="logweave" width="460">
  </picture>
</p>

<p align="center">
  <a href="https://github.com/betulaydurmuss/logweave/actions/workflows/ci.yml"><img src="https://github.com/betulaydurmuss/logweave/actions/workflows/ci.yml/badge.svg" alt="ci"></a>
  <a href="https://github.com/betulaydurmuss/logweave/actions/workflows/codeql.yml"><img src="https://github.com/betulaydurmuss/logweave/actions/workflows/codeql.yml/badge.svg" alt="codeql"></a>
  <a href="go.mod"><img src="https://img.shields.io/badge/go-1.25-00add8" alt="go 1.25"></a>
  <a href="LICENSE"><img src="https://img.shields.io/badge/license-MIT-blue" alt="MIT"></a>
</p>

logweave reads log files of every common format (JSON lines, logfmt, nginx
and Apache access logs, syslog, and plain text that starts with a time),
puts their lines into one timeline, and lets you ask it questions like
`level>=warn status>=500 -source:access.log since:1h`. It works out the
format of each line by itself, keeps stack traces together, and follows
files as they grow and rotate.

On the command line it merges and filters; in the browser it shows each
file as a thread across time, with errors as red knots, so you can see
where trouble starts and which service it reaches next.

One binary, no dependencies, nothing written anywhere.

![Five files woven into one timeline](docs/screenshots/stream.png)

## Quick start

```sh
go install github.com/betulaydurmuss/logweave/cmd/logweave@latest

logweave cat -q 'level>=error since:1h' /var/log/app/*.log   # merged, in time order
logweave stats /var/log/nginx/access.log api.jsonl           # what each file holds
logweave serve /var/log/app/*.log                            # the panel on http://127.0.0.1:8752/
logweave serve -demo                                         # five invented logs with an incident
```

## On the command line

```
$ logweave cat -q 'level>=warn -source:access.log since:2026-12-08T17:20:00 until:2026-12-08T17:21:30' *
2026-12-08 17:20:00.000  system.log   ERROR  pool shop/app: no more connections allowed (max_client_conn 50)  app=pgbouncer  host=db1
2026-12-08 17:20:04.376  api.jsonl    ERROR  query timed out waiting for a connection  dur_ms=3362.1  error="pq: canceling..."
2026-12-08 17:20:25.123  api.jsonl    WARN   slow request  dur_ms=622.7  method=GET  path=/api/search  status=200
2026-12-08 17:20:27.181  worker.log   WARN   job failed, will retry  attempt=1  backoff=2s  err="database is busy"  job=send-receipt
2026-12-08 17:20:29.181  worker.log   WARN   job failed, will retry  attempt=2  backoff=4s  err="database is busy"  job=send-receipt
...
```

`-format json` writes one record per line for `jq` and friends, `-format
raw` the lines as they were written, and `-limit` keeps the newest few.
Use `-` to read standard input. `cat` exits 1 when nothing matches.

```
$ logweave stats *
source       records  format  from                 to                   error  warn  info   other
access.log   16011    access  2026-12-08 16:00:00  2026-12-08 17:59:59  575    164   15272  0
api.jsonl    16011    json    2026-12-08 16:00:00  2026-12-08 17:59:59  575    327   15109  0
billing.log  965      text    2026-12-08 16:00:03  2026-12-08 17:59:41  58     0     907    0
system.log   148      syslog  2026-12-08 16:00:00  2026-12-08 17:59:27  1      0     147    0
worker.log   4413     logfmt  2026-12-08 16:00:00  2026-12-08 17:59:59  45     441   3927   0
```

## Queries

| | |
|---|---|
| `timeout`, `"connection refused"` | words and phrases anywhere in the line |
| `level>=warn` | levels compare by severity |
| `status>=500`, `latency>250ms` | numbers and durations compare as such |
| `service=api`, `path=/api/*`, `host!=web2` | fields, with `*` as a wildcard |
| `msg~"dial tcp .* refused"` | regular expressions |
| `has:trace_id`, `source:worker.log` | presence, and the file a line came from |
| `since:15m`, `until:2026-12-08T10:00:00Z` | time |
| `-anything` | the opposite |

All of it is in [docs/query.md](docs/query.md); how each format is read is
in [docs/formats.md](docs/formats.md).

## The panel

| Page | |
|---|---|
| Stream | The threads, one per file, over the chosen time; drag across them to zoom in. Below, every matching line, newest first and arriving live, with the sources, levels and common field values on the left to filter by. Open a line for all its fields (click one to filter on it), the line as written, and the lines around it in its file. |
| Fields | Every field in the matching lines, how many values it takes and the most common ones |
| Sources | Each file: its format, how many lines and bytes, its levels, its first and last line, and whether it is still being followed |

| | |
|---|---|
| ![Warnings, without the access log](docs/screenshots/warnings.png) | ![Fields](docs/screenshots/fields.png) |
| ![Sources](docs/screenshots/sources.png) | ![Dark](docs/screenshots/dark.png) |

It follows the system's light or dark setting. The query stays in the
address, so a view can be bookmarked or sent to a colleague.

## Command line

```
logweave cat [-q query] [-format text|json|raw] [-limit n] [-max n] file...
logweave stats file...
logweave serve [flags] file...
  -addr 127.0.0.1:8752        panel
  -tail 0                     start each file this many bytes from its end
  -max 200000                 lines kept in memory; the oldest go first
  -every 500ms                how often files are checked
  -token / $LOGWEAVE_TOKEN    require a token for the API
  -listen-any                 allow an address outside loopback (then a token is needed)
  -demo                       five invented logs from a small shop, with an incident in them
```

Files can be given as globs (`'/var/log/app/*.log'`); a file that does not
exist yet is waited for. How the pieces fit is in
[docs/architecture.md](docs/architecture.md), and
[examples/logweave.service](examples/logweave.service) runs the panel
under systemd for an SSH tunnel.

## Running it in a container

```sh
docker compose -f deploy/docker-compose.yml up --build
```

The compose file follows the host's `/var/log/*.log` read-only, with a
token, and publishes the panel on the host's loopback only.

## Security

See [SECURITY.md](SECURITY.md). In short: logweave only reads, caps line
and record sizes, runs queries in linear time, and keeps the panel, which
shows every line of every file, on loopback unless told otherwise.

## License

[MIT](LICENSE)
