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
  (see "Files the user wrote")
- `internal/subagent` sub-agent files, markdown and Codex TOML
- `internal/load` one or every agent's MCP servers, sub-agents and skills per scope
- `internal/skills` discovery, link shapes and the health report
- `internal/update` which installed skills differ from their source (`check`, `source list`,
  `source diff`); one source is fetched at a time to stay in the memory budget
- `internal/settings` which agents are managed, and whether the CLI gives hints (`agents.json`)
- `internal/audit` static checks of a skill folder for known warning signs (Go only, see below)
- `internal/inference` the provider inventory, a SQLite database shared with the Rust build (its
  migrations are byte copies of `crates/inference/migrations`)
- `internal/keyring` the native keyring backends, items laid out as the Rust build's; their tests
  write to the real keyring and run only in CI (`ci/native-keyring.sh`)
- `internal/remote` aghub-api on other machines over the system's ssh, for the desktop app, which
  reaches it through `remote`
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

The same check looks at what an install or update brings in, before anything of it is written; see
"Edited skills and warning signs".

Change a rule only after measuring it on real skills (mattpocock/skills, anthropics/skills,
vercel-labs/agent-skills, mvanhorn/last30days-skill): a block on an honest skill teaches people to
ignore it. Test fixtures put risky strings together at run time, for Windows antivirus.

## Hints

Not in the Rust build. After a command, at most one line on stderr names the next useful command
(`internal/cli/hints.go`): updates found, a broken link, a blocked network, copies left after a delete,
a skill only one agent has. Only at a terminal, never with `--json` or while `CI` is set; stdout, files
and exit codes stay as they are. There is no `--quiet` flag. Switch them off with `AGHUB_NO_HINTS=1` in
the environment, or for good with `"hints": false` in `<app data>/agents.json`. This build keeps that key
when it changes the agents; the Rust build drops it. Every new hint goes into `hintLines`, where a test runs its
command lines through the parser.

## Networks that block git (#120)

Not in the Rust build. `update.Repository` tries GitHub REST, then git, then the web ZIP download
(`internal/git/archive.go`), the last only for failures a plain download gets around: never for a
refused credential or a missing ref. The ZIP's comment is the commit that gets pinned.

A ZIP is not always what git fetches (`.gitattributes` `export-ignore`, `export-subst`, line
endings, LFS). With a REST tree every blob is verified against it; without one, a rule that could
reach a selected skill (also `.gitignore export-ignore`), a `.gitattributes` missing from its
folder, or one that is not in the ZIP and cannot be read, refuses the fetch. One case gets past
it: a subfolder left out as a whole together with the `.gitattributes` that says so. Of a whole
repository (plugins) only the root's is asked for, because github.com slows down whoever asks for one
file per folder. `source sync
<source> --archive <file.zip>` imports a ZIP downloaded in a browser with no network at all; it
refuses on the rules it finds in the ZIP, but a `.gitattributes` that leaves itself out hides its
rules, and refusing every ZIP without one would refuse nearly all. So it warns; `check` cannot
tell later either, because the commit matches. The ZIP's top folder must be named after
`<source>`, and after `--ref` when one is given.

The default branch's name, which the lock records, is what the server states (GitHub's
`commits.atom` feed, the GitLab and Gitea APIs); when it states none, the lock holds no ref and
later runs follow HEAD. A ref GitHub serves only because the branch was renamed counts as missing.

**Is git reachable?** `git.Reach` is the one answer, for skills and plugins. It runs `git ls-remote`
(for plugins over https and ssh, as claude tries both) and beside it asks the host's web server for
its front page through aghub's own HTTP client. git gets 6 s or six times what the web answer took,
whichever is longer, at most 30 s; while the web does not answer either, git gets the full 30 s. So a
slow network is not taken for a blocked one: there both are slow. A git that is slow by itself (a
virus scanner, a busy machine) looks like one that hangs. A skill is then fetched as a ZIP, and where that
fails or is refused, git runs once more with all its time (30 s for a listing, 30 s for a fetch); if it
gets there, the host is remembered as slow and git is not cut short again for 10 minutes. Only a list of
branches stays short: the ZIP route knows just the default one, and says so. So a git that hangs costs
seconds where the ZIP works, and one full wait per command where nothing does. A plugin marketplace
would stay a copy, so for plugins and `doctor --network` the check is patient: a second
`ls-remote` starts beside the first, and both get 14 s more (20 s on a normal network). git commands of the skill routes
run as before; only one still running after 2 s is watched this way and ended when git does not get
through, so a git that works costs no extra request. A hang is remembered for 10 minutes, per host,
in the process and in `<app data>/cache/git-hangs.json` (ignored when unreadable), and forgotten
when git answers.

Other failures are remembered for one run (`update.Repositories`: a command, or a request to the
server), per host with its port, and only those of the network itself: no name, no connection, a proxy
that refuses, no answer in time. What the server answers, such as a 403, is about that repository alone;
so is a fetch that runs out of time at a host that lists its refs. A check whose listing met the network
itself does not go on to a fetch, which would wait for the same again (`FetchError.Network`).

When no route works the error ends with the `source sync --archive` command that does what was asked
(`update.ByHand`): `--update` with the skills of that source and ref, `--install-missing` only for an
install, and `--yes`, `--overwrite-edits` and `--accept-findings` only when the command had them.

**Stopping.** Whatever waits for the network runs under `git.Life()`, and `git.Stop()` ends it, so that
its temp folders are removed the usual way. Ctrl-C, SIGTERM and SIGHUP do that in the commands that fetch
(`internal/cli/signals.go`); a write under way is finished, none is begun (the mutation lock
refuses its outermost taker after a stop, also one that waits for it), then the program dies of the signal. The server does it for requests that still run 5 s
after it was told to stop. Two things may finish first: a plugin
install by claude, which would leave the plugin enabled without its files, and local git commands.
`kill -9` still leaves both git and its folder.

| Situation                                                      | Rust                                         | Go                                                                |
| -------------------------------------------------------------- | -------------------------------------------- | ----------------------------------------------------------------- |
| Ctrl-C or SIGTERM during a fetch                               | the clone folder stays in the temp directory | it is removed, no git stays                                       |
| The server is told to stop during a fetch                      | waits until the remote answers               | ends the fetch after 5 s, answers the request, removes the folder |
| A stop while a write waits for another aghub process           | dies at once, nothing is written             | the same; without the wait                                        |
| The server is told to stop during an update check              | drops it, the skill lock stays as it is      | the same                                                          |
| An update check that runs out of time                          | the fetch goes on behind it                  | the fetch is ended                                                |
| One repository of a host answers 403 or 500                    | its others are fetched                       | the same                                                          |
| The next request to the server after an outage                 | asks the host again                          | the same                                                          |
| A command ends while its git still runs                        | no git stays                                 | the same                                                          |
| No route to the source works                                   | (no ZIP route)                               | the error names the import that does what was asked, and no more  |
| A new pin of an external plugin in a marketplace held as a ZIP | (no ZIP route)                               | the plugin's next ZIP is judged by the new pin                    |
| A ZIP with prerelease rc.2 of a plugin installed as rc.10      | (no ZIP route)                               | refused as older, by the rules of SemVer                          |
| A source comes as a ZIP because git broke off                  | (no ZIP route)                               | a `note:` line on stderr, `zipBecause` in `--json`                |

**A git that lists but cannot download.** Some proxies answer `ls-remote` and break every pack, so
listing refs does not show that git works. `git.Download` does: a shallow fetch as aghub's own,
thrown away, at most 30 s, ended as stalled below 1000 bytes a second for 15 s. It fetches instead of
cloning, because git 2.8 to 2.13 has no `clone --no-tags`. `doctor --network` runs it on aghub's own
repository (about 7 MB; a smaller probe would pass a proxy that only breaks larger transfers). A
probe that is only too slow is said to be that (advice code `gitSlow`), not broken. Plugins run it
on the repository claude failed on, and make a copy only on positive evidence that the pack broke:
git's `RPC failed`, with no HTTP status or with 200, 403 or 407. A timeout, a 5xx or 429 of the
server, a refused object (`fsckObjects`), a full disk and everything else keep claude's answer.
Skills need no probe: their own fetch fails and the ZIP takes over, once per source and command
(`apply-update` fetches twice, to check and to write). It is tried again for the next source of the
host: remembering the host would send a private repository that only git can read to a ZIP that does
not exist.

**Which route was taken.** Nothing is printed for the API or git; `-v` shows the route on stderr
(`backend=rest`, `gix`, `ls-refs` or `zip`). Where the ZIP stood in for git, stderr says
`note: fetched <owner>/<repo> as a ZIP, because git did not get through: <git's reason>`, once per
source, and the `--json` answers of `source sync`, `apply-update` and `check` gain `zipBecause`.

**Plugins** (`internal/plugins`, `Installer.Apply`, the one way in for both surfaces). claude only
installs through git, so for a GitHub source git cannot reach, the repository ZIP is downloaded into
`<app data>/plugin-marketplaces/<name>/` (`marketplace/` plus `origin.json`: repository and commit)
and claude is pointed there with `plugin marketplace add <dir>`. claude then keeps the installed
plugins, their scope and enabled state. What claude 2.1.358 does by itself (probed with a git that
always fails): `marketplace add` and `update` of a GitHub source, and `install`/`update` of a plugin
with its own repository, all need git; a plugin that is a folder of an already cloned marketplace
installs without. With a git that hangs, claude was still waiting after 15 minutes, so aghub watches
it as above and ends it. claude runs first: a marketplace becomes a copy, which claude cannot turn
back, only when git is not installed, or failed for claude and again for `git.Reach`, or the pack of
the `git.Download` after it broke, or hung for a
patient one. Only `install` of a plugin with its own repository asks git beforehand: a claude
that is ended there leaves the plugin enabled, and every later claude command then tries to clone it.
Where a ZIP cannot stand in, the user gets the reason after those checks, or after 20 s where claude
may do without git. claude's git is given the system's proxy, as aghub's is. `git credential fill` (the token of a
download) gets 10 s; Rust waits for it. After a helper hung, the process leaves them alone for a minute,
and later commands give them 2 s until one answers or the 10 minutes are over.

- A copy stays a copy when git works again (claude refuses to switch a declared marketplace back):
  aghub keeps updating it over the ZIP, claude's own auto-update reads only the folder.
- A plugin never goes to a lower version; one that had a version and lost it is refused. A refused or
  failed step puts the previous copy back.
- claude reserves the official marketplaces' names for GitHub sources: a marketplace of
  `anthropics/*` never becomes a copy, claude's own answer stands. Its plugins from other
  repositories need a network where git works.
- Last resort: `plugin marketplace add <owner/repo> --archive <file.zip>` and
  `plugin marketplace update <name> --archive <file.zip>`; the second also takes the ZIP of a
  repository the marketplace's plugins come from. It updates the installed plugins the ZIP holds; one
  without a version always, since only claude can tell whether its files changed. An error names the
  ZIP that is missing and the commands to run with it, and a marketplace that arrives without the
  plugins of other repositories says which of the installed ones still need theirs.
- A plugin claude downloads itself (source `archive`) needs claude to get through the proxy, which it
  cannot where that asks for NTLM or Negotiate.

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
Every HTTP client wraps its transport in `git.ThroughProxy` for this. "Automatically detect settings"
(WPAD) and settings a group policy makes for the whole machine count as Windows reports them. The
settings and what a script answered, failures too, are read again after a minute. Not covered: a
second proxy of a PAC answer when the first is down. `doctor --network --json` is

    {"proxy": {"source": "environment|system|none", "url": "…", "pacUrl": "…", "authSchemes": ["NTLM"]},
     "interceptor": "CN=…",
     "routes": [{"route": "github-api|git-https|zip-download|release-download", "ok": true, "url": "…", "detail": "…"}],
     "advice": ["…"]}

`url`, `pacUrl`, `authSchemes` and `interceptor` (the company authority that signs what a proxy
opened) are absent when empty; `detail` and `advice` are prose.

`ci/windows-network.ps1` rebuilds a company Windows PC on a CI runner: a firewall that stops git and
aghub, a proxy known to the Windows settings only (`ci/blockproxy`), a company certificate. Each
scenario installs, checks and updates with `aghub-cli` and through `aghub-api` and must leave the
files git leaves; the plugin scenarios do so with the real claude program from npm, without a login. `bash ci/real-github.sh` runs install, check and diff against the real github.com
with a git that always fails (macOS, Linux). `.github/workflows/go-windows-network.yml` runs them all
on every push to go-cli and on pull requests that touch these packages.

## The Rust CLI's own tests

    bash go/ci/rust-cli-tests.sh [ssh-host]

compiles `crates/cli/tests` and runs them against this build, on the host in a copy that is removed
afterwards. The build gets the tag `testhooks`: the tests serve their sources through hooks only a
Rust debug build has. `ci/rust-cli-tests-known.txt` lists the tests expected to fail, with the reason;
the run fails when that list and the outcome differ in either direction.

## Other machines over ssh

`internal/remote` is `crates/remote` with the Tauri commands that use it; the incidents behind the
flags are in `docs/history/remote.md`. Every script reaches the machine as one base64 word in a fixed
`bash -lc` command, whatever the login shell. The API there may be this build or Rust's: a Rust 2.44.3
one answers 404 "Route … not found" to `POST /doctor/network`, which the network check shows, and lacks `POST /archives`,
which the app asks for only after a server said that a source is blocked, as Rust's never does.

What differs from Rust:

- One ssh carries the tunnel and a script that ends the server when the ssh loses its input, and the ssh
  when the server ends. So nothing is left on the machine when the app is killed, on any system, and a
  server that dies is noticed. A link that drops in silence is noticed after 45 to 60 s (`ServerAliveInterval`).
- A host such as `-oProxyCommand=…` is a host, never an option.
- Connecting twice joins the attempt under way. `Disconnect` ends one too.
- A connection edited to lead elsewhere is made anew, not served by the old tunnel.
- The new binary goes over ssh's own input, not scp. It is run before it replaces the old one.
- An install comes from `$AGHUB_REMOTE_API_BINARY` for machines like this one, else from the release:
  `aghub-api-<triple>.tar.gz` for macOS arm64 and Linux amd64 and arm64, where Rust unpacks the `.deb` for
  Linux amd64 and has cargo build for the others. An app without a version stamped in asks for 2.44.3, which has
  the archive of Linux amd64 only. Any other machine (an Intel Mac) still needs `cargo install` of the Rust
  server from the release's tag (`$AGHUB_REMOTE_INSTALL_GIT_URL`, `_TAG`, `_BRANCH`), which ends when
  `crates/` leaves the repository. Rust also takes the git remote and branch of the folder the app was started in.
- `Include` in an included ssh configuration starts at `~/.ssh`, as ssh has it.

`vm_test.go` runs a real sshd, unprivileged, with its own port, keys and home, and the user's ssh with
a configuration of its own (macOS, Linux). On ubuntu it also connects to the Rust server
(`$AGHUB_API_ORACLE`).

## Files the user wrote

Adding, changing, enabling, disabling or deleting an MCP server changes that server's entry only
(`internal/format/keep*.go`); Rust writes the whole file anew. What Rust loses:

| Format                      | Lost by Rust, kept here                                                                                                                                       |
| --------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| TOML (codex, grok, mistral) | comments, blank lines, key and section order, spelling of numbers and strings, layout of arrays and inline tables, CRLF, byte order mark, no final line break |
| YAML (hermes)               | comments, blank lines, spelling of numbers and strings, flow style, anchors, CRLF                                                                             |
| JSONC (all others)          | blank lines at either end of the server map when one is added; the other servers' entries where it spells them differently                                    |

- `Serialize` first runs the Rust writer (`rewrite`), for its errors and as the intended result. If that
  writer loses nothing on this file (`Settled`), its bytes are written. Otherwise the original is
  edited, and the result is used only if it reads back as the same configuration (`Same`).
- A deleted server takes along the comments inside it and the comment lines touching it from above; a
  comment set off by a blank line stays. So do those below its last line in TOML: they may be
  another server, commented out. In YAML the ones below that are indented deeper than its name go.
- A renamed server gets its new name in place, with all its comments. In a JSON file without comments
  it moves to the end of the map, as in Rust.
- A JSON config that starts with a byte order mark, which Rust refuses, is read and keeps it. Not so
  for aghub's own files (lock files, `agents.json`), which no editor writes.
- `enabled = true` in a Codex server is what its absence means, so it does not stand in the way of
  renaming or moving the server, as it does in Rust. A field aghub does not know still does.
- A changed value takes along the comments inside the old value (a list of args, say).
- Still rewritten whole, comments lost: a file where the edit does not read back right. Known case:
  Hermes entries that share a YAML anchor, when the one with the anchor changes. A non-empty
  `mcp_servers: {…}` in flow style is rewritten, the rest of the file is not.
- `internal/parity/kept_config_test.go` compares such files by content (`treeDiff`), and by bytes where
  Rust loses nothing. `TestSerializeKeepsTheRestOfTheFile` generates files; `AGHUB_KEEP_SEEDS=60000`
  runs more of them.

### Sub-agent files

A command writes the file of the sub-agent it names and no other (`internal/parity/review_writes_test.go`).
Updating one still rewrites that file's own frontmatter: its YAML or TOML comments go, as in Rust.

| Situation                                                                          | Rust                                                                              | Go                                                                                    |
| ---------------------------------------------------------------------------------- | --------------------------------------------------------------------------------- | ------------------------------------------------------------------------------------- |
| Deleting one sub-agent                                                             | rewrites all others: comments lost, a second file where name and file name differ | the others keep their bytes and times; one that is read-only does not stop the delete |
| A definition with CRLF line ends or a byte order mark                              | all of it is instruction; an update puts a second frontmatter on top              | read as any other; an update keeps the line ends and the mark                         |
| Frontmatter that starts with `---` and cannot be read (`description: Use when: x`) | an update, rename or copy puts a second frontmatter on top                        | `INVALID_CONFIG` naming the file, nothing is written; a delete works                  |
| Updating one whose file is not named after it                                      | the change goes into a second file and does not take effect                       | its own file is changed                                                               |
| Renaming a Codex sub-agent (API)                                                   | keys aghub does not know (`model`) are gone                                       | kept                                                                                  |
| Updating one of two files that declare the same name                               | `RESOURCE_EXISTS`, nothing is written                                             | the first of them is changed, the other keeps its bytes                               |
| Frontmatter with nothing between its two `---` lines                               | an update, rename or copy puts a second frontmatter on top                        | `INVALID_CONFIG` that says name and description are missing; nothing is written       |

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
| An update killed between its two renames                   | the only copy stays in the backup, "no installed copy" | the next write puts it back first, then updates; also in a group of skills, at any depth      |
| `delete skills` when the Master cannot go                  | the link goes, the next delete exits 0                 | nothing goes, it says what stays and exits 1; a later delete finishes                         |
| `delete skills` when the Master holds a locked file        | the link goes, half the Master may go too              | nothing goes, it says what stays and exits 1                                                  |
| `delete skills` that fails halfway (`skills/drop_test.go`) | the link and what was deleted by then are gone         | what is left of the Master, and its links, are put back; exit 1, a later delete finishes      |
| `delete skills` when no agent reads the Master any more    | "nothing to remove", exit 0                            | names the folder and `--all-agents`, exit 1                                                   |
| `add skills` fails on I/O, such as a full disk             | "Resource already exists"                              | the I/O error                                                                                 |
| An update check on a full disk                             | "(network)", exit 0                                    | "the disk is full"; `apply-update --outdated` exits 1                                         |
| Temporary entries of a killed run                          | stay for good                                          | the next command that takes the scope's mutation lock removes them, or puts back an only copy |
| An empty folder where an agent's link belongs              | "Resource already exists"                              | replaced by the link                                                                          |
| Any backup that cannot be deleted                          | stays under its name                                   | renamed to `.aghub-stage-*` first, so that it never comes back after a delete                 |
| `delete skills` preview when no agent reads the Master     | "nothing on disk to remove", exit 0                    | the answer and exit code of `--yes`; both say that nothing was removed                        |
| A Rust backup (`target`) of a skill that is present        | stays; never put back                                  | removed, so that the skill does not come back after a delete                                  |
| Creating a skill by hand whose name exists with other text | success, the new text is dropped                       | `RESOURCE_EXISTS` (API 409)                                                                   |

### Edited skills and warning signs

Two protections the Rust build does not have. `internal/skills` decides both under the mutation
lock, before its first write (`edited.go`, `inspect.go`), from two fields of `skills.Mutation`;
commands and routes only set the fields and word the answer. `internal/parity/guard_test.go` and
`api_guard_test.go` run them on both builds, and the Rust one has to fail.

| Situation                                                                              | Rust                              | Go                                                                                                                           |
| -------------------------------------------------------------------------------------- | --------------------------------- | ---------------------------------------------------------------------------------------------------------------------------- |
| `apply-update --outdated`, `source sync --update` meet an edited skill                 | the edits are gone                | the skill is kept and listed with the command that replaces it, the others are updated, exit 0; `--overwrite-edits` replaces |
| The same for one named skill, or `source accept-rename`                                | the edits are gone                | nothing is written, `SKILL_LOCALLY_EDITED`, exit 1                                                                           |
| `check --online`, `source diff`, previews                                              | say nothing of edits              | name the edited skills; `"edited": true` in `--json`                                                                         |
| `source accept-rename` when another copy, which no agent lists, has edits              | that copy is deleted              | `SKILL_LOCALLY_EDITED`: every folder the rename would delete is compared                                                     |
| `source accept-rename`, other content under the old name's folder or link              | it is deleted                     | it stays, `--overwrite-edits` or not: only what declares the old name goes, and dangling links of that name                  |
| The same with one copy as recorded and one with edits, no `refCommit`                  | both are deleted                  | `SKILL_LOCALLY_EDITED`: the copy as recorded tells about the other                                                           |
| `source accept-rename` preview of an edited skill                                      | "would install"                   | the refusal of `--yes`                                                                                                       |
| `source accept-rename` preview when no managed agent has the skill                     | "would install"                   | the refusal of `--yes`, exit 1                                                                                               |
| Update previews: no copy, a copy unlike its Master, a bad source                       | "would update"                    | the refusal of `--yes`, exit 1 (`checkResync` decides both)                                                                  |
| The installed copy cannot be hashed (10,000 files, 256 MiB, no access)                 | overwritten                       | counts as edited                                                                                                             |
| The refusal of such a copy                                                             | (has none)                        | says that it could not be compared and why, not that it was edited; `"uncompared"` in `--json`; same code and way out        |
| Updating such a copy when it is the Master                                             | "failed to hash Master", for good | `SKILL_LOCALLY_EDITED`; `--overwrite-edits` replaces it                                                                      |
| `source accept-rename --overwrite-edits` of a skill with a file nobody can read        | "Failed to snapshot old skill"    | renamed: folders are moved aside and not copied, and put back when a later step fails                                        |
| `source accept-rename` when Windows cannot delete the old copy                         | "Partial removal failure", exit 1 | renamed; a warning names the folder that is left                                                                             |
| `source accept-rename` preview when the content under the new name has a block finding | "would install"                   | the refusal of `--yes`; it fetches the source, and says on stderr when it could not                                          |
| `source accept-rename` preview of a new name that the source does not have             | "would install"                   | the refusal of `--yes`, exit 1                                                                                               |
| New or updated content has a block finding of `audit`                                  | installed                         | that skill is not written, `SKILL_AUDIT_BLOCKED` with the findings, the others go on, exit 1; `--accept-findings` installs   |
| The same in a preview                                                                  | "would update"                    | that row is refused with its findings, exit 1                                                                                |
| Its lesser findings                                                                    | not mentioned                     | one line on stderr per skill                                                                                                 |
| The check cannot run                                                                   | (has none)                        | as a block finding, `SKILL_AUDIT_FAILED` with the reason                                                                     |
| The content changes between a refusal and the yes to it (API, `judged`)                | (has none)                        | `SKILL_CONTENT_CHANGED`, nothing is written                                                                                  |
| A local folder changes between its check and the copy of it                            | the new content is installed      | `SKILL_CONTENT_CHANGED`, nothing is written                                                                                  |

The check covers `source sync`, `apply-update`, `source accept-rename`, `add skills --from` and the
routes below; an update is judged only by what it adds to the installed copy. It knows known signs
and is no proof of safety.

"Edited" means the installed files do not have the hash the lock recorded, and that this proves
something. Not counted: line ends changed by git, files the hash or the copier leaves out, a copy
that already is what would be installed. Without a usable recorded hash nothing is compared, and the update goes
on. With one, a copy that cannot be read completely counts as edited, since nobody can tell. The recorded hash is of the source folder, so where the copy differs from it by our own doing (the
source has a `metadata.json`, or aghub renamed the skill) the lock entry gets one more field,
`"installedHash": "<recorded hash> <hash of what was written>"`, or `"<recorded hash> edited"` for a
skill that was edited before the rename. It counts only while the first half is the recorded hash, so
an update by the Rust build, which keeps the field, voids it.

A skill installed by the Rust build has no such field, and then a different hash proves nothing by
itself: the source may have had such files and dropped them since. The update fetches the source once
more, at the lock's `refCommit` and before it takes the lock (`internal/update/recorded.go`), and
compares with that. A rename has no network, so the field gets a third hash, of the content before the
rename, which the next update compares the same way. Where that commit cannot be had (no `refCommit`,
history rewritten, only a ZIP at hand) the update goes on if the new source has files that are not
copied, and else the skill is kept: the wrong answer there costs one `--overwrite-edits`.

A preview of a delete does not look for the backup of a killed run: it says that nothing is there,
and `--yes` puts the skill back and deletes it.

An update killed before it recorded its hash, after which the source moved on, looks edited too.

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

What the user has to decide (see "Edited skills and warning signs") is an error with status 409, or a
row with `"success": false`, with `code` `SKILL_LOCALLY_EDITED`, `SKILL_AUDIT_BLOCKED` or
`SKILL_AUDIT_FAILED`, `skill`, and `findings` as `audit --json` has them. The same request goes through
with an optional boolean:

| Route                                                                     | Replace edits     | Accept findings   |
| ------------------------------------------------------------------------- | ----------------- | ----------------- |
| `/skills/apply-update`, `/skills/apply-updates`, `/skills/accept-rename`  | `overwriteEdits`  | `acceptFindings`  |
| `/skills/git/sync`                                                        | `overwrite_edits` | `accept_findings` |
| `/skills/git/install`, `/skills/install`, `/agents/{agent}/skills/import` | -                 | `accept_findings` |

A refusal also has `judged`, the skill's name with a hash of the content it is about. The request that says yes
sends all of them back in its own optional `judged` (`skills.Mutation.Judged`): other content is refused with
`SKILL_CONTENT_CHANGED`, and a skill that is not in it is refused as if nobody had said yes. Without the field a
yes is to whatever the source holds by then. A scan session stays after a refusal.

`/skills/check-updates` and `/skills/sources/diff` mark an edited skill with `"edited": true`.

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
