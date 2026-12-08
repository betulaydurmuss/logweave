# Security policy

## Reporting a vulnerability

Please report vulnerabilities privately through GitHub's
[security advisories](https://github.com/betulaydurmuss/logweave/security/advisories/new)
rather than a public issue.

## What logweave touches

- It only reads: the files named on the command line, or standard input
  for `cat`. Nothing is written, deleted or sent anywhere.
- Lines are cut at 1 MB and a stack trace stops growing at 64 KB, so one
  odd line cannot take the memory. The panel keeps at most `-max` records
  (200 000 by default) and lets the oldest go.
- Regular expressions in queries use Go's RE2, which runs in linear time,
  so a query cannot hang the server.

## The panel

- Logs often hold things that should not leave the machine: addresses,
  user names, tokens in URLs. The panel listens on `127.0.0.1:8752`. An
  address outside loopback needs `-listen-any`, and then also a token
  (`-token` or `$LOGWEAVE_TOKEN`).
- With a token set, every API request must carry it as a bearer header or
  a `token` query parameter, compared in constant time. `/healthz` is the
  only open route.
- Lines are shown as text, never as HTML, and the pages are served under a
  strict content security policy: scripts and styles come from the binary
  itself, nothing inline, no third-party hosts.
