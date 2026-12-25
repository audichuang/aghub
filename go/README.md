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

## Windows

`.github/workflows/go-windows.yml` is the only proof that the port works on Windows: parity and unit
tests with Defender on (nothing excluded; on arm64 the Go toolchain is), on three Windows images and as a standard user (name and profile in Chinese,
with and without Developer Mode), plus path, git, console and memory scenarios. `ci/paritygate -shard`
splits the suite over machines and `-merge` proves each test ran once. The `ci/windows-*.ps1` scripts
change the registry, Defender and local users: disposable runners only.

## Memory

    AGHUB_ORACLE=/opt/homebrew/bin/aghub-cli go run ./ci/memory

Peak RSS of `check --online` and `source diff` against 13 local sources, next to Rust's; it
fails above 64 MB, and CI runs it on every OS, on Windows also with Defender fully on. Defender
reads the memory of a program it has not seen before, which makes its whole image resident, so the
shipped builds (`ci/build.sh`) use `ci/overlay` to drop a 32 MiB buffer of the standard library's
FIPS module from it. A plain `go build` still has that buffer.

## Adding a case

Add a row to the table in `internal/parity/cases_test.go`:

    {name: "what it pins", args: line("-p get skills --json"), fixture: inProject(".claude")},

A fixture is a `func(*sandbox)`; write files with `s.write` under `s.Home` or
`s.Project`, set `s.Vars` and `s.Dir`. Porting a command: replace its `stub` and
drop its row from `TestUnportedCommandsFail`.
