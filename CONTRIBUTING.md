# Contributing

Issues and pull requests are welcome.

- Keep to the standard library; logweave has no dependencies and should
  stay that way.
- Run `go test -race ./...` and `golangci-lint run` before opening a pull
  request.
- A line read wrongly is the most useful report there is: add it, with the
  record you expect, to `internal/parse/parse_test.go`. Replace anything
  private in it first.
- A new format belongs in `internal/parse/formats.go`, tried in an order
  that keeps it from catching lines of other formats, and in
  `docs/formats.md`.
- The panel is plain HTML, CSS and JavaScript under `internal/server/ui`.
  The content security policy forbids inline scripts and styles, including
  `style` attributes.
- Commit messages follow [Conventional Commits](https://www.conventionalcommits.org/).
