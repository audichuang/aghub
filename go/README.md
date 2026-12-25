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

## Networks that block git (#120)

Not in the Rust build. `update.Repository` tries GitHub REST, then git, then the web ZIP download
(`internal/git/archive.go`), the last only for failures a plain download gets around: never for a
refused credential or a missing ref. The ZIP's comment is the commit that gets pinned.

A ZIP is not always what git fetches (`.gitattributes` `export-ignore`, `export-subst`, line
endings, LFS). With a REST tree every blob is verified against it; without one, a rule that could
reach a selected skill (also `.gitignore export-ignore`), a `.gitattributes` missing from its
folder, or one that is not in the ZIP and cannot be read, refuses the fetch. One case gets past
it: a subfolder left out as a whole together with the `.gitattributes` that says so. `source sync
<source> --archive <file.zip>` imports a ZIP downloaded in a browser with no network at all; it
refuses on the rules it finds in the ZIP, but a `.gitattributes` that leaves itself out hides its
rules, and refusing every ZIP without one would refuse nearly all. So it warns; `check` cannot
tell later either, because the commit matches. The ZIP's top folder must be named after
`<source>`, and after `--ref` when one is given.

The default branch's name, which the lock records, is what the server states (GitHub's
`commits.atom` feed, the GitLab and Gitea APIs); when it states none, the lock holds no ref and
later runs follow HEAD. A ref GitHub serves only because the branch was renamed counts as missing.

Run against the real services: github.com with public repositories (install, check, diff). For
gitlab.com, codeberg.org and gitea.com only the download, its commit and the default branch;
installing from them is untested, and so is Gitea's or Forgejo's behaviour elsewhere. For private
repositories only `curl` showed that GitHub's ZIP address accepts a token; aghub has not been run
against one. Other hosts get an error naming the manual import.

Proxy: the environment, else Windows' Internet Settings or `scutil --proxy`. PAC scripts and NTLM
are not supported and `doctor --network` says when they are in the way. Its `--json` is

    {"proxy": {"source": "environment|system|none", "url": "…", "pacUrl": "…", "authSchemes": ["NTLM"]},
     "routes": [{"route": "github-api|git-https|zip-download|release-download", "ok": true, "url": "…", "detail": "…"}],
     "advice": ["…"]}

`url`, `pacUrl` and `authSchemes` are absent when empty; `detail` and `advice` are prose.

`bash ci/real-github.sh` runs install, check and diff against the real github.com with a git that
always fails; CI runs it and `ci/system-proxy.sh` by hand (workflow_dispatch).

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

Peak RSS of `check --online` and `source diff` against 13 local sources, next to Rust's, and of
the update commands against a 100 MB repository ZIP; it fails above 64 MB, and CI runs it on every
OS.

## Adding a case

Add a row to the table in `internal/parity/cases_test.go`:

    {name: "what it pins", args: line("-p get skills --json"), fixture: inProject(".claude")},

A fixture is a `func(*sandbox)`; write files with `s.write` under `s.Home` or
`s.Project`, set `s.Vars` and `s.Dir`. Porting a command: replace its `stub` and
drop its row from `TestUnportedCommandsFail`.
