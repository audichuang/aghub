# aghub-cli, Go port

The Rust CLI in `../crates` is the spec; the released `aghub-cli` binary is the oracle.

## Layout

- `cmd/aghub-cli` entry point; stamp the version with
  `-ldflags "-X github.com/audichuang/aghub/go/internal/cli.Version=X.Y.Z"`
- `internal/cli` global flags, shared checks, `scope.go` (the one scope table), `help.go`
  (clap's help layout; its texts are the commands' `Short`/`Long` and flag usages), `args.go`
  (clap's parsing order and usage errors; cobra only runs what it accepted), one file per command
- `internal/model` shared types, agent roster and `--agent` parsing, wire error codes
- `internal/paths` app data root, home/config dirs, project root, path resolution
- `internal/agents` one descriptor per agent (paths, skill dirs, capabilities, dialects)
- `internal/output` serde_json-style JSON, tabled-style tables, the stderr logger
- `internal/jsonc` the one JSON package: ordered objects, plain JSON like serde_json
  (`strict.go`), JSONC read and patched in place like jsonc-parser; both check a document
  against a `Type` while reading, as serde does, so errors have its words and positions
- `internal/serdeyaml` the one YAML package: reads and writes like serde_yaml, `libyaml.go`
  being a port of libyaml's scanner and parser
- `internal/format` parse and serialize every MCP config dialect (`toml_parse.go` reads TOML
  like the toml crate, error text included)
- `internal/subagent` sub-agent files, markdown and Codex TOML
- `internal/load` one or every agent's MCP servers, sub-agents and skills per scope
- `internal/skills` discovery, link shapes and the health report
- `internal/update` which installed skills differ from their source (`check`, `source list`,
  `source diff`); one source is fetched at a time to stay in the memory budget
- `internal/settings` which agents are managed (`agents.json`)
- `internal/inference` the provider inventory, a SQLite database shared with the Rust build (its
  migrations are byte copies of `crates/inference/migrations`)
- `internal/keyring` the native keyring backends, items laid out as the Rust build's; their tests
  write to the real keyring and run only in CI (`ci/native-keyring.sh`)
- `internal/parity` differential tests

## Parity

    AGHUB_ORACLE=/opt/homebrew/bin/aghub-cli go test ./...

Without `AGHUB_ORACLE` the parity tests skip locally and fail when `CI` is set.
The Go side is the test binary re-run as the CLI, so source edits invalidate
go test's cache; a replaced oracle does not (use `-count=1`).
Every run gets a temp HOME and a clean environment. On Windows the oracle ignores
HOME, so they additionally need `AGHUB_PARITY_REAL_HOME=1` and use the real
profile: only on a disposable runner (it refuses if agent config already exists,
and removes what the runs added). Sandboxes go under `RUNNER_TEMP` there, outside
the profile.

## Memory

    AGHUB_ORACLE=/opt/homebrew/bin/aghub-cli go run ./ci/memory

Peak RSS of `check --online` and `source diff` against 13 local sources, next to Rust's; it
fails above 64 MB, and CI runs it on every OS.

## Adding a case

Add a row to the table in `internal/parity/cases_test.go`:

    {name: "what it pins", args: line("-p get skills --json"), fixture: inProject(".claude")},

A fixture is a `func(*sandbox)`; write files with `s.write` under `s.Home` or
`s.Project`, set `s.Vars` and `s.Dir`. Porting a command: replace its `stub` and
drop its row from `TestUnportedCommandsFail`.

## HTTP API

`cmd/aghub-api` is `server.Main`; the desktop app embeds the same server with
`server.Start`. Everything else is `internal/api`, whose handlers stay thin
adapters over the packages above.

To add a surface, write one file in `internal/api` whose `init` binds routes of
the table in `routes.go`: `handle("POST /x/{id}", serve)`. A handler returns a
value to send as JSON (`created`, `noContent`, `plainText` for the other
shapes) or an error (`errors.go`); the guard, CORS, `{agent}` and the body limit
are applied before it. Every bound route but a GET runs one at a time behind the
mutation gate (the skill lock is reentrant within a process, so it cannot keep
two requests apart): a GET that writes must take `lockGate` itself, and
`handleUngated` is for a route with its own lock or no write. A route nobody
bound answers 501.

Known differences, all on requests no client of ours sends: net/http answers
some itself with a plain-text 400 where Rust goes on or answers otherwise (a
stray `%` or a control character in the target; a missing, repeated or
malformed `Host`), and there is no IDNA mapping of an `Origin` host (non-ASCII
or `xn--`), which is refused either way.

Its parity cases go in the table of `internal/parity/api_cases_test.go`, or a new
`api_<surface>_test.go` with a `Test` calling `runAPICase`:

    AGHUB_ORACLE=/opt/homebrew/bin/aghub-cli AGHUB_API_ORACLE=$HOME/.local/bin/aghub-api go test ./internal/parity -run TestAPI

CI builds that oracle from the checkout (`cargo build -p aghub-api`). Rust writes
maps in random order, so give a seeded env or header map one key.
