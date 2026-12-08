# Formats

logweave decides the format of every line on its own, so one file may mix
them. Each line becomes a record with a time, a level, a message and
fields.

| Format | Recognised by | Time | Level | Message |
|---|---|---|---|---|
| JSON lines | a line that is a JSON object | `time`, `ts`, `timestamp`, `@timestamp`, `t`, `date` | `level`, `lvl`, `severity`, `levelname`; numeric levels of bunyan and pino too | `msg`, `message`, `@message`, `text`, `event` |
| logfmt | two or more `key=value` pairs, starting with one | as for JSON | as for JSON | as for JSON |
| access log | nginx or Apache combined format, with an optional request time at the end | the bracketed stamp | from the status: 5xx error, 4xx warn, else info | method, path and status |
| syslog | `<PRI>` and/or `Mmm dd hh:mm:ss host app[pid]:` (RFC 3164) | the stamp, in this year (or last, for December lines read in January) | from the priority | the text after the tag |
| syslog 5424 | `<PRI>1 ` | the RFC 3339 stamp | from the priority | the text after the structured data |
| text | anything else | a timestamp at the start of the line, if there is one | a level word after the time, or words like "exception" and "failed" | the rest of the line |

When JSON or logfmt has no message, the fields themselves become the
message, so nothing is hidden.

## Times

Readable timestamps: RFC 3339 with or without zone and fraction,
`2006-01-02 15:04:05` with a fraction after a dot or a comma, `2006/01/02`,
the access-log stamp, `Mon Jan 2 15:04:05 2006`, RFC 1123, and Unix
seconds, milliseconds, microseconds or nanoseconds. Times without a zone
are local. A line with no time takes the time of the line before it in the
same file, and says so.

## Lines that belong together

A line that starts with a space or a tab, `at `, `Caused by:`,
`goroutine `, `Traceback`, `...` or `}` is joined to the record before
it, so a stack trace stays one record. While following a file, a record
is let go when the file goes quiet, so the last line always shows up; a
trace written in pieces seconds apart may then be split.

## Levels

Levels are normalised to `trace`, `debug`, `info`, `warn`, `error` and
`fatal`. `warning`, `err`, `crit`, `critical`, `panic`, `emerg`,
`notice` and their short forms are understood.
