# GIT CRATE KNOWLEDGE BASE

**Crate**: `aghub-git` — clone/fetch with credential injection + pluggable
fetch backends (`RepoFetchBackend`: gix shallow / GitHub REST).

**Used by**: `aghub-api`, `aghub-cli`, `skill-update`, `aghub-cc-plugins`, and
`aghub-core` (pure source normalization / redaction only — `source_coordinate`
and transfer's credential check; core never fetches).

## GOTCHAS

- **`inject_credentials` is HTTPS-only** — every other scheme is rejected
  (`credentials.rs`). Do not "fix" SSH by injecting into scp-style URLs.
- **Tokens never in error strings** — a whole SOURCE string goes through `redact_source_credentials`; `redact_url_userinfo` is for free text and stops at whitespace, so on a source it leaks a password that contains a space.
- **Ask "does this carry a secret?" via `source_has_credentials`, never `redact_* != input`** — the redactor over-redacts on purpose (any `@` after a `:`). The predicate parses URL forms (an `ssh://` user is not a secret) and keeps the over-detection only for ambiguous scheme-less shapes.
- **`system_git.rs` shells out to the real `git` binary** so OS credential
  helpers (Windows Credential Manager, TFS/Azure DevOps) work. The gate is
  `should_try_system_git` (`backend.rs`) and it has NO token condition: gix
  failed first, the URL is https, the host is not github.com, and `git` is on
  PATH. Do **not** collapse that path into pure `gix`.
- Auth precedence: explicit `CloneOptions::with_credentials` wins; env
  `GIT_USERNAME` / `GIT_PASSWORD` is the fallback. Token resolution lives in
  the **callers** — cli `source`/`check` map env `GITHUB_TOKEN`, then fall back to
  `credential_fill_password` (git helpers; github.com included); the api
  resolves per-source tokens from its `credentials/` store (no `GITHUB_TOKEN`
  env). Do not add either mapping here.
- **Which backend serves a fetch is decided at RUNTIME, and each caches
  separately.** `GithubRest` yields to `GixShallow` on any non-2xx **at resolve**
  — a rate-limited anonymous request included — so a token-less dev machine
  routinely exercises gix while a user with a token exercises REST. **Timing is
  the whole rule**: a `RestFallback` raised AFTER a successful resolve (a
  `truncated` tree, or blob admission refusing a skill bigger than the remaining
  budget) is a clean error from `SkillRepository::list`, but `fetch` /
  `fetch_pinned` re-resolve the same ref over gix and materialize ONLY if the tip
  is the same commit (gix cannot fetch a commit by OID, so the equality is the
  pin); and `resolve_tip` falls back to ls-refs, not to `GixShallow::resolve`. A
  fetch/caching change verified on one path says NOTHING about the other.
  Assert on request COUNT through the `HttpTransport` seam, never on
  wall-clock: a timing only measures whichever path that machine happened
  to take.

- **REST blobs persist across processes** in a content-addressed `BlobStore`
  (`<app data>/cache/github-blobs`), attached ONLY by `SkillRepository::new()`;
  `GithubRest::new` and `with_http_transport` get none, so tests never write
  the real data root. Every read re-hashes (a mismatch is a miss), so the store
  needs no invalidation — only a size bound: both stores evict
  least-recently-used past a byte cap, once per store instance on its first
  write, and every hit refreshes the entry's mtime. Never drop that touch: the
  ETag store gains one full tree per upstream commit (the tree URL names its
  SHA), and an LRU without it evicts an unmoved source's entry, turning its free
  304 into a charged 200. With a store attached, a `materialize` needing more
  than `MAX_REST_BLOBS` downloads declines with `BULK_HANDOFF`: gix serves the
  same commit with zero REST quota, its files backfill the store, and the
  handoff is NOT recorded as a `rateLimited`/`unavailable` fallback. The check
  sits in `materialize`, never `read_blobs` — `list` reads blobs too, and a
  decline there is a clean error, not a re-gix.
- **Commit and tree GETs are conditional** against an `EtagStore`
  (`<app data>/cache/github-etags`, attached with the blob store): GitHub does
  not charge an authorized `304`, so re-checking an unmoved source is free.
  Entries are keyed by URL, never token — the server decides each 304 for the
  request's own credential. A 304 serves the stored body but keeps the 304's
  headers, so the rate-limit reading stays live.

- **A gix major bump can silently break auth detection.** skill-update's
  `map_git_error` classifies `Auth` by matching the error STRING, and no test
  feeds it a real gix error. After the bump, run a private repo over gix with
  and without a token (shallow fetch + materialize, clone) before trusting it.

## WHERE TO LOOK

| Task                            | File                           |
| ------------------------------- | ------------------------------ |
| Clone                           | `src/clone.rs`                 |
| Bare shallow (depth-1) fetch    | `src/fetch.rs`                 |
| Fetch backend trait             | `src/backend.rs`               |
| GitHub REST backend             | `src/github_rest.rs`           |
| Remote refs / branch listing    | `src/remote.rs`                |
| Materialize staged tree entries | `src/stage.rs` + `src/tree.rs` |
| Credential inject               | `src/credentials.rs`           |
| Source/URL normalize            | `src/source.rs`                |
| System-git fallback             | `src/system_git.rs`            |
| Redact                          | `src/redact.rs`                |

`backend.rs` (`RepoFetchBackend`) is the seam `skill-update`'s fallback chain
plugs into: `GithubRest` (github.com only, `HttpTransport` test seam) →
`GixShallow` → system git.

## ANTI-PATTERNS

- NEVER hardcode credentials
- NEVER log or return URLs with userinfo still present
- NEVER hold `TempDir` past the scope that needs the tree (auto-delete on drop)
