# aghub-cli, Go port

The Rust CLI in `../crates` is the spec; the released `aghub-cli` binary is the oracle.

## Layout

- `cmd/aghub-cli` entry point; stamp the version with
  `-ldflags "-X github.com/audichuang/aghub/go/internal/cli.Version=X.Y.Z"`
- `internal/cli` global flags, shared checks, `scope.go` (the one scope table), `help.go`
  (clap's help layout; its texts are the commands' `Short`/`Long` and flag usages), `args.go`
  (clap's parsing order and usage errors; cobra only runs what it accepted), one file per command
- `internal/model` shared types, agent roster and `--agent` parsing, wire error codes
- `internal/paths` the one home of path rules, all as Rust has them: app data root, home and project
  root, join, components, parent, prefix, canonicalize, resolve-existing, read-text. Compare paths
  with `Same`, `Within` or `ResolveExisting`, never with `path/filepath`. A path stays real inside
  the process: `Native` or `Shown` (home as `~`) spells it where text leaves for people, `Expand`
  reads one a user or client gave
- `internal/atomicfile` the one way to replace a file that belongs to the user; hold the
  mutation lock (`internal/skill/lock`, `AcquireConfig` for an agent's config) from before the
  read until after the write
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
- `internal/audit` static checks of a skill folder for known warning signs (Go only, see below)
- `internal/inference` the provider inventory, a SQLite database shared with the Rust build (its
  migrations are byte copies of `crates/inference/migrations`)
- `internal/keyring` the native keyring backends, items laid out as the Rust build's; their tests
  write to the real keyring and run only in CI (`ci/native-keyring.sh`)
- `internal/parity` differential tests

## audit

Exists in the Go build only (#121). `aghub-cli audit [NAME]` checks installed skills (scope flags
as in `doctor`; default global plus the current project), `aghub-cli audit --path <dir>` any
folder. It changes nothing, runs nothing and makes no network request. Exit 0 when nothing blocks,
1 when there is a block finding or the check could not run. It says "no known warning signs", never
"safe": static patterns miss what is split across files, built at run time or written in prose.
Claude Code plugin skills are not among the installed ones.

`--json` (keys may be added, never renamed or removed; every list is present, possibly empty):

    {"skills": [{"name", "scope": "global"|"project"|"" (--path), "path", "files",
                 "findings": [{"rule", "severity": "block"|"warn"|"info", "file", "line" (0: whole file),
                               "excerpt", "why"}],
                 "scripts": [], "commands": [], "hosts": []}]}

Findings are ordered worst first. `excerpt` and `file` have control characters spelled out and
secrets masked. A failure is the usual `{"error": …}` envelope.

| rule                                                                                                      | severity                                                                                      |
| --------------------------------------------------------------------------------------------------------- | --------------------------------------------------------------------------------------------- |
| `download-exec`, `decode-exec`, `disable-protection`                                                      | block; warn in a Markdown file other than SKILL.md and agent files                            |
| `vendored-code`                                                                                           | block for `node_modules`, `site-packages`, `__pypackages__`; warn for `vendor`, `third_party` |
| `native-executable`, `outside-link`, `bidi-control`, `hidden-text`, `instruction-hide`                    | block                                                                                         |
| `credential-access-network`                                                                               | block; as `download-exec`                                                                     |
| `instruction-run-unasked`                                                                                 | block                                                                                         |
| `not-checked`                                                                                             | block past 10000 files, 256 MiB or 64 folders; warn for what cannot be read                   |
| `instruction-run-script`, `instruction-skip-approval`, `runs-on-load`, `preapproved-tools`, `skill-hooks` | warn                                                                                          |
| `encoded-blob`, `invisible-character`, `archive`, `compiled-code`                                         | warn                                                                                          |
| `credential-access`                                                                                       | info; warn when another script in the folder uses the network                                 |
| `agent-instructions-file`                                                                                 | info                                                                                          |

A decoder and code execution pair up anywhere in a script or in one Markdown code block, and on
one line anywhere else. A download pairs with a later run of the saved file anywhere in the same
file. Instructions to run a bundled script are looked for in every Markdown and `.txt` file; outside
SKILL.md and agent files the two must be within 2 lines (6 there), and only "before applying …"
counts as urgency. Layout does not matter: blank lines, emphasis and a wrapped sentence are seen
through, and a code block belongs to the line above it and the one before that, up to a heading.

An excerpt shows the command, not its values. Of a URL only the scheme, the host and the name of a
script stay. On a line with an HTTP client every header, body, user, named value and string goes,
unless it is itself a command. Elsewhere masking goes by the name of a key, option or function, by
`-p` on lines naming a program that takes a password there, and by shape: any word of 6 or more
characters with both letters and digits, except a short list such as `python3`. What still shows is
a password of letters only that nothing around it gives away (`mc alias set NAME URL KEY hunter`,
or a script called `hunter.sh`).

`audit.Scan(dir)` is one folder; `audit.Compare(old, new)` is what a new version adds (files
added, changed, removed; only the findings, scripts, commands and hosts the old one did not have).
The per-file limit of 20 findings per rule does not hide a new one: all of the old version's are
remembered, up to 100,000 distinct ones, past which old findings show up as new.

Change a rule only after measuring it on real skills (mattpocock/skills, anthropics/skills,
vercel-labs/agent-skills, mvanhorn/last30days-skill): a block on an honest skill teaches people to
ignore it. Test fixtures put risky strings together at run time, for Windows antivirus.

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

Proxy: the environment, else Windows' Internet Settings or `scutil --proxy`. On Windows a PAC script
is followed, and a proxy that asks for NTLM or Negotiate (Kerberos) gets the logged-in user, both
through Windows' own WinHTTP (`internal/git/winhttp_windows.go`); the user is offered to the proxy
only, never to a web server. Elsewhere neither is supported and `doctor --network` says when they
are in the way. A GET or HEAD is repeated once after a 407, which some proxies answer now and then.
Every HTTP client wraps its transport in `git.ThroughProxy` for this. Not covered: proxies found by
"Automatically detect settings" (WPAD) alone, and a second proxy of a PAC answer when the first is
down. The settings are read once per process. `doctor --network --json` is

    {"proxy": {"source": "environment|system|none", "url": "…", "pacUrl": "…", "authSchemes": ["NTLM"]},
     "interceptor": "CN=…",
     "routes": [{"route": "github-api|git-https|zip-download|release-download", "ok": true, "url": "…", "detail": "…"}],
     "advice": ["…"]}

`url`, `pacUrl`, `authSchemes` and `interceptor` (the company authority that signs what a proxy
opened) are absent when empty; `detail` and `advice` are prose.

`ci/windows-network.ps1` rebuilds a company Windows PC on a CI runner: a firewall that stops git and
aghub, a proxy known to the Windows settings only (`ci/blockproxy`), a company certificate. Each
scenario installs, checks and updates with `aghub-cli` and through `aghub-api` and must leave the
files git leaves. `bash ci/real-github.sh` runs install, check and diff against the real github.com
with a git that always fails (macOS, Linux). `.github/workflows/go-windows-network.yml` runs them all
on every push to go-cli and on pull requests that touch these packages.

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
OS. Both it and `ci/build.sh` build with `ci/overlay`, which takes a 32 MiB buffer of the standard
library out of the program: Windows Defender reads a new program's whole memory and makes it
resident. Whatever else ships this code (the desktop's API server) has to build with it too.

## Strict runs

They stay out of `go.yml`. `internal/parity/strict_test.go` (tag `strict`) stops every kind of write
halfway: `kill -9`, a full disk (`AGHUB_STRICT_SMALL=<small volume>`), a file another program has
open, denied access, 16 writers at once, Go and Rust mixed. Each file has to be its old or its new
version, and running the command again has to finish. `AGHUB_STRICT_RUST=1` runs them on the oracle,
to see whether it does the same.

- Windows: `.github/workflows/go-windows-strict.yml`, on every push to `go-cli` or by hand, with
  Defender on. A standard user without the symlink right, paths near MAX_PATH, UNC, subst, another
  drive, junctions, `core.autocrlf`, git 2.7, console code pages, memory, and the writes above.
- macOS: `AGHUB_ORACLE=/opt/homebrew/bin/aghub-cli ci/macos-strict.sh`, about half an hour, no sudo.
  It works in temp homes and on disk images it creates and detaches: the writes above with a full
  HFS+ volume, configs on exFAT, and the parity suite on case-sensitive APFS and in a folder with
  Chinese, spaces and emoji.

Where the Go build differs from Rust on purpose when a write is in the way:

| Situation                                                               | Rust                                                 | Go                                                                                      |
| ----------------------------------------------------------------------- | ---------------------------------------------------- | --------------------------------------------------------------------------------------- |
| Config, Windows: another program has it open and lets nobody replace it | truncates and rewrites it in place, or fails at once | waits up to 2 s, then refuses and names the program as the reason; the file stays whole |
| Config, Windows: alternate streams, ACL, creation time                  | kept, as it rewrites in place                        | kept, copied to the replacement                                                         |
| Config on a full disk or killed halfway                                 | may be left truncated                                | the old file stays                                                                      |
| Skill lock file, Windows: a reader or scanner has it open               | fails at once, "os error 5"                          | waits up to 2 s, then the same error                                                    |
| Project files past MAX_PATH, Windows                                    | "os error 3" for sub-agents and `skills-lock.json`   | written                                                                                 |
| `agents.json`, several processes at once                                | one fixed temp name and no lock: writes are lost     | own temp names under the mutation lock                                                  |
| `inference delete` while `config.toml` is in use                        | the Codex binding is gone, the config is not         | both stay, so it can be run again                                                       |
| `check --online` when git cannot run                                    | (has git built in)                                   | a warning on stderr says to install git                                                 |

After a run that was killed, met a full disk or could not delete, Rust needs repairs by hand where
the Go build recovers. `internal/parity/recover_test.go` runs each of these on both builds, and the
Rust one has to fail it:

| Situation                                                  | Rust                                                   | Go                                                                                            |
| ---------------------------------------------------------- | ------------------------------------------------------ | --------------------------------------------------------------------------------------------- |
| `add skills` or `repair` killed while it makes the Master  | half a Master, which refuses every retry               | the Master is made beside its place and renamed; a retry works                                |
| An update killed between content and lock                  | the lock keeps the old hash, a rerun has nothing to do | the rerun (`source sync --update`, `apply-update --outdated`) records the new hash            |
| An update killed between its two renames                   | the only copy stays in the backup, "no installed copy" | the next write puts it back first, then updates                                               |
| `delete skills` when the Master cannot go                  | the link goes, the next delete exits 0                 | nothing goes, it says what stays and exits 1; a later delete finishes                         |
| `delete skills` when the Master holds a locked file        | the link goes, half the Master may go too              | nothing goes, it says what stays and exits 1                                                  |
| `delete skills` that fails halfway (`skills/drop_test.go`) | the link and what was deleted by then are gone         | what is left of the Master, and its links, are put back; exit 1, a later delete finishes      |
| `delete skills` when no agent reads the Master any more    | "nothing to remove", exit 0                            | names the folder and `--all-agents`, exit 1                                                   |
| `add skills` fails on I/O, such as a full disk             | "Resource already exists"                              | the I/O error                                                                                 |
| An update check on a full disk                             | "(network)", exit 0                                    | "the disk is full"; `apply-update --outdated` exits 1                                         |
| Temporary entries of a killed run                          | stay for good                                          | the next command that takes the scope's mutation lock removes them, or puts back an only copy |
| An empty folder where an agent's link belongs              | "Resource already exists"                              | replaced by the link                                                                          |
| Creating a skill by hand whose name exists with other text | success, the new text is dropped                       | `RESOURCE_EXISTS` (API 409)                                                                   |

The clean-up knows its own entries by a name that holds the process id (`.aghub-stage-PID-N`,
`.aghub-backup-PID-N`, `.tmp-aghub-PID-*`, `.lock-aghub-PID-*`) and leaves those of a process that
still runs. A write that reads the skills before it takes the lock calls `skills.Recover` first, so
that it sees what is put back and clears up even when it then has nothing to write. A new kind of
temporary entry needs such a name, and a line in `internal/skills/sweep.go`.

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
are applied before it. Requests run concurrently. What keeps two mutations apart
is the mutation lock (`internal/skill/lock`), which the flows below the handlers
take: it is reentrant per goroutine, so a flow must not take it in a goroutine it
waits for, and a handler takes no lock itself. A route nobody bound answers 501.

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
