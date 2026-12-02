# Contributing to xns-cli

`xns-cli` is developed on GitLab at
[gitlab.com/scpcorp/xns-cli](https://gitlab.com/scpcorp/xns-cli). The GitHub
repository, [github.com/xns-cloud/xns-cli](https://github.com/xns-cloud/xns-cli),
is a read-only mirror.

- **Bug reports and feature requests:** open an issue on GitLab.
- **Changes:** open a merge request on GitLab. Pull requests on GitHub cannot
  be merged.

## Getting the code

```bash
git clone https://gitlab.com/scpcorp/xns-cli.git
cd xns-cli
```

You need Go 1.20 or newer. Dependencies are vendored in `vendor/`, and every
build and test uses them (`-mod=vendor`). Do not run `go mod tidy`: it
rewrites `go.mod` and `go.sum` against a tree the vendored copy no longer
matches.

## Layout

- `cmd/xns/` — the program's entry point.
- `command/` — the commands; the XNS commands (`register`, `auth`, `mcp`) are
  in `command/xns_*.go`.
- `internal/credentials/` — the `~/.xns/credentials` store.
- `storage/` — the S3 client.
- `e2e/` — end-to-end tests that build `xns` and run it against an in-memory
  S3 server.

## Building and testing

```bash
make build    # writes ./xns (xns.exe when GOOS is windows)
make test     # unit and end-to-end tests
make check    # go vet, staticcheck, unparam, semgrep, formatting, generated code
```

`make bootstrap` installs the tools `make check` uses. Please add tests for
your change, and make sure `make test` and `make check` pass before you open a
merge request; CI runs the same tests and builds every platform.

## License

By contributing you agree that your work is released under the MIT license
in [LICENSE](LICENSE). `xns` is built on s5cmd (MIT); see [NOTICE](NOTICE).
