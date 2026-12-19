# Upstream Sync Log

A living, **complete** record of how this fork has handled every upstream-only
commit — ported, already-present, deferred, skipped, or N/A — so nothing is
silently forgotten. Maintain this on every sync. Provenance also lives in commit
messages, but this is the discoverable, durable home.

## ⚠️ Two different "upstreams" — don't confuse them

- **Fork upstream — [`aghub-app/aghub`](https://github.com/aghub-app/aghub)**
  (formerly `AkaraChen/aghub`; GitHub redirects the old name): the repo this
  fork descends from. **This file tracks it.** On the Mac mini / Orca clones its
  `git remote` is **`upstream`** and ours, `audichuang/aghub`, is
  **`origin`** — push commits and release tags to `origin` only. Older clones
  may still name them `origin` (upstream) / `fork` (ours), and
  `scripts/release.sh` still pushes to a remote named `fork`: check
  `git remote -v` before any push.
- **Skills-ecosystem upstream — vercel-labs `npx skills` package**: the skill CLI we
  stay round-trip compatible with. Documented by the `npx-skills-contract` and
  `upstream-skills-flow` skills + `CONTEXT.md` ("Skill folder hash" = its GitHub tree
  SHA). **NOT this file.** When those skills say "upstream" they mean the npx package.

## Fork baseline

- This fork ships its **own** version line (`v2.x`), independent of upstream's
  `v1.x`: never compare a fork tag with an upstream tag.
- **Last reviewed upstream release**: `v1.9.2`
- `git remote`: `origin = https://github.com/audichuang/aghub.git` (ours — push
  here); `upstream = https://github.com/aghub-app/aghub.git`.
- **merge-base** with upstream: `ca48d93`.
- **Last full review**: upstream `main` @ `2a846f29` (2026-10-20) — **74 further
  upstream-only commits** since `72f296f0` (37 dependency bumps). Tally: **2
  ported** (`fac3eaac` lock extensions, `c070f642` Windows `ver` decoding) ·
  borrowable ideas only from `c922f92e` (repository provenance from an existing
  checkout/worktree/submodule) and `69d50f2d` (in-place sync from the detail page;
  our `source sync` already covers the flow) · the rest skipped: a GPUI desktop
  rewrite (`1919a130` + ~20 `feat:` commits imported from another repo), market
  and #282-UI fixes, `672490ee` (macOS entitlement for the skill-audit we removed),
  and `61a7ee79` (release glob we do not have). Upstream shipped `v1.9.1`/`v1.9.2`.
- **Prior full review**: upstream `main` @ `72f296f0` (2026-09-06) — **127 further
  upstream-only commits** since `c1801ede`. Tally: **1 ported**
  (`bc827425` JetBrains icon) · 1 ported-then-reverted (`1b510d77` skill-audit,
  removed 2026-09-22) · 1 already-present · 1 N/A · **5
  deferred** (product calls, below) · ~113 skipped-or-deps (89 dependency bumps
    - ~17 `fix/feat(desktop)` on the #282 UI + 2 large parallel-solution features).
      Upstream is shipping a **1.9.0-beta** line (`v1.9.0-beta.1`, plus a beta update
      channel and beta Windows bundles); our fork keeps its own v2.x line.
      This was the first batch since `ca48d93` with substantial **Rust backend**
      work — four new crates upstream (`skill-audit`, `mcp-catalog`, `prompt`,
      `usage`), of which we took one and later removed it.
- **Earlier full review**: upstream `main` @ `c1801ede` (2026-07-16) — **97 further
  upstream-only commits** since `01bf2d57`. Tally: **1 ported** (TS7, shipped
  v2.7.0) · ~75 skipped
  (desktop "resource-list interaction v2" + library-page redesign — built on the
  agent-hub-revamp #282 UI this fork never adopted; `@dnd-kit/core`,
  `use-list-selection`, `use-resource-groups`, `lib/store/groups`,
  `agent-coverage-matrix` etc. don't exist here) · ~19 dependency bumps · 1 CI
  bump (`actions/upload-artifact` 6→7) · 1 TS7 upgrade. **Zero Rust-backend
  commits** in the whole batch — the range touches only `crates/desktop` +
  lockfiles + one `.github` action. Notes: the CI bump is **N/A here** (our
  `release.yml` uploads via `softprops/action-gh-release@v3`, never uses
  `actions/upload-artifact`); the **TS7 upgrade is the only cleanly portable item**
  (independent of the UI, swaps `tsc`→native `@typescript/native` tsgo). UI is a
  rewrite against the #282 architecture, not a port (product call, not a sync).
  Borrowable UI _ideas_ (reimplement, don't cherry-pick): agent-coverage-matrix
  view + right-click context menus — our `use-multi-select` already does
  shift-range/bulk selection, so those parts aren't new.
- **Earlier review**: upstream `main` @ `01bf2d57` (2026-07) — **55 further
  upstream-only commits** since `714b971`. Tally of that batch:
  2 ported (backend fixes below) · 1 deferred (usage-monitoring feature, product
  call) · ~22 skipped (desktop UI built on the agent-hub-revamp #282 architecture
  this fork never adopted — `global-search`/`agent-overview-card`/
  `resource-page-toolbar` don't exist here) · ~30 dependency bumps.
- **Earliest review**: upstream `main` @ `714b971` — 52 upstream-only commits since
  `ca48d93` (2026-06). Tally: 8 ported · 5 already-present · 2 deferred (security)
  · 3 skipped (product) · 2 upstream-tests · 1 partial · 2 upstream-internal · 29
  dependency bumps. Every one is dispositioned below.

## ✅ Ported from upstream (active backport work)

| Upstream           | Our commit | Crate      | What                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                              |
| ------------------ | ---------- | ---------- | ----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `3ad9f1c`          | `b5a7857`  | core       | copy-mode skill import preserves the full source tree (scripts/refs/assets/body), not just a synthesized `SKILL.md`                                                                                                                                                                                                                                                                                                                                                                                               |
| `52a938c`          | `37ca1e7`  | cc-plugins | tarball extraction path validation (zip-slip / `..` / absolute / symlink / hardlink)                                                                                                                                                                                                                                                                                                                                                                                                                              |
| `ffeec65`          | `a1ee462`  | agents     | Codex sub-agent I/O hardening (O_NOFOLLOW read + staging-temp/rename write) — **codex `.toml` reader only** (`agents/codex/sub_agent.rs`); the generic `.md` sub-agent path was hardened separately (see PR #209 row)                                                                                                                                                                                                                                                                                             |
| `bc827425`         | `5c1141f9` | desktop    | JetBrains AI icon: `agent-icons.tsx` keys the glob by `${id}.svg` but the asset is `jetbrains_ai.svg`. The only id in the roster with that mismatch; AGENTS.md's SVG step (now step 7) had recorded it as a live bug for releases                                                                                                                                                                                                                                                                                 |
| `91bd12d` (subset) | `1ef6980`  | api        | `/skills/content` + `/skills/tree` constrained to allow-listed roots (delete-by-path already covered by our `assert_contained`)                                                                                                                                                                                                                                                                                                                                                                                   |
| `2f13f0c`          | `30856f7`  | api        | git-scan credentials restricted to `github.com`                                                                                                                                                                                                                                                                                                                                                                                                                                                                   |
| `398c7e8`          | `31da70c`  | ci         | validate Homebrew release tag format in `release.yml` before touching the tap (also fixes the prior `aghub vv<tag>` commit-message double-v)                                                                                                                                                                                                                                                                                                                                                                      |
| `1858167`          | `b87566b0` | cc-plugins | marketplace `github_owner_repo` only resolves owner/repo when the source host is genuinely GitHub (filter on `RemoteSourceType::Github`) — a non-github plugin URL no longer mis-resolves to a github raw-manifest fetch. Ports verbatim; our `aghub-git` already exposes `source_type`                                                                                                                                                                                                                           |
| `9ba3a64`          | `b87566b0` | desktop    | deep-link MCP import review hardening — per-field transport review (command/args/env or url/headers/timeout) + a warning Alert and a mandatory consent checkbox that gates Install for stdio (executable) MCPs. `aghub://` links are an external attack surface                                                                                                                                                                                                                                                   |
| `PR #209` (open)   | `9b54de54` | agents     | generic `.md` sub-agent I/O symlink hardening (`sub_agents.rs`: Claude/OpenCode path) — reject symlinked path components + non-regular files on read, staging-temp + `create_new` + rename on write. Ported verbatim (portable `symlink_metadata`, not `a1ee462`'s unix-only O_NOFOLLOW). **Not a main commit** — surfaced by upstream-PR review, so not in the 52-commit tally                                                                                                                                   |
| `b95e1f61`         | `e5f324d7` | agents     | correct config paths for trae / jetbrains-ai / augmentcode — the descriptors declared MCP/skill files these agents never read (invented home dotfolders). augmentcode → real `~/.augment/settings.json` (global only, no project file, drop `.augmentcode` marker); trae → drop unattested global MCP/skills, keep project `.trae/`, `global_data_dir` = OS config dir; jetbrains-ai → MCP unsupported (GUI-only). Our descriptors were still upstream's pre-fix state; cherry-picked clean with its test updates |
| `e7628f2a`         | `2b7db710` | core       | `ConfigManager::validate` spawns the agent CLI via `validate_command`; from the console-less desktop app on Windows that flashed a console window. Set `CREATE_NO_WINDOW` (new `pub(crate)` const in `lib.rs`, `#[cfg(windows)]`), mirroring the api/cc-plugins/skills-linker convention. Cherry-picked clean                                                                                                                                                                                                     |
| `fac3eaac`         | `525673ac` | skill      | shared-lock extensions survive aghub writes — `#[serde(flatten)] extra` on all five lock structs (global + project, root, entry, `dismissed`); a rewritten entry merges the replaced one's `extra`. Re-implemented (our entry has `contentHash`/`refCommit` and every struct literal), not cherry-picked; tests proven red without the flatten and without the merge                                                                                                                                              |
| `c070f642`         | `957d16ed` | desktop    | Windows `ver` read with `cmd /D /U` and decoded as UTF-16LE — on a localized Windows the OEM-code-page output failed `from_utf8` and the diagnostics' OS version came back empty. The decoder is `cfg(any(windows, test))` so Linux CI tests it                                                                                                                                                                                                                                                                   |
| `25a18462`         | `2e636c90` | desktop    | TS7 native compiler — desktop `build`/`typecheck` swap `tsc` → `@typescript/native` (npm alias `typescript@^7`, Go-based tsgo); root peerDep `typescript` → `^7`. Hand-applied (not cherry-picked); parity vs classic tsc verified. Shipped in v2.7.0                                                                                                                                                                                                                                                             |

## ✅ Already present in this fork (implemented earlier, independent of the v2.1.3/2.1.4 work)

| Upstream                             | Note                                                                                                                  |
| ------------------------------------ | --------------------------------------------------------------------------------------------------------------------- |
| `dcc7603a` docs: api crate is Rocket | Our `AGENTS.md` already documents `crates/api` as "Rocket v0.5 under /api/v1/"; nothing to port. (`72f296f0` review.) |

Verified by code inspection (`git show` on both sides), not titles. These are NOT
exact patch-id matches — they were re-implemented in our own commits:

| Upstream  | Our commit | What                                                                            |
| --------- | ---------- | ------------------------------------------------------------------------------- |
| `bcba0fd` | `2d420a1`  | Windows tray + autostart (tray setup + autostart plugin + UI toggle)            |
| `1cf2386` | `bff88ba`  | stop console windows flashing on Windows subprocess spawns (`CREATE_NO_WINDOW`) |
| `99d9b9d` | `ac7a455`  | market table installs header single-line                                        |
| `da760f4` | `fd07e07`  | show real install counts + sort market by installs                              |
| `426628e` | `199a280`  | sort enabled plugins on top of the plugin list                                  |

## ✅ Our hardening beyond upstream (found via review / CI, not in upstream)

| Our commit          | Crate           | What                                                                                                                                                                                                                                                                                                                             |
| ------------------- | --------------- | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `cac06b6`           | cc-plugins      | build tarball target from the **canonical** root — fixes macOS/Windows `/var`→`/private` canonicalize-prefix bug that broke extraction (Linux `/tmp` isn't a symlink, so it passed locally)                                                                                                                                      |
| `a455f4c`           | cc-plugins      | component-wise, symlink-rejecting extraction dir creation (follow-up to `37ca1e7`)                                                                                                                                                                                                                                               |
| `408c787` `be9c465` | api/core/agents | accept 403-or-404 for refused reads; `#[cfg(unix)]` tests simulating the macOS canonicalize-prefix gotcha on Linux (symlinked tmp dir)                                                                                                                                                                                           |
| `b53fb2f` `e187cff` | ci              | release 3-platform test gate + per-tag concurrency group; `just preflight`                                                                                                                                                                                                                                                       |
| `9b54de54`          | core            | `transfer.rs` batch copy-delete now routes `remove_dir_all` through a containment guard (`allowed_skill_roots` + `assert_contained`), mirroring `manager::skill` removal — closes an unguarded `remove_dir_all` (canonicalize-escape). Inspired by upstream PR #216's principle (its literal "reconcile" fn does not exist here) |

## ⏸️ Deferred — security-relevant, intentionally not yet

| Upstream                                                              | Why not yet                                                                                                                                                                                       |
| --------------------------------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `43acac8` API token auth (`ApiAuth`) + `109e343` `TrustedLocalOrigin` | Collides with this fork's multi-connection / SSH-remote server model (token injection over the SSH tunnel). The API is same-host-trusted for now — see `crates/api/AGENTS.md` CORS note. Revisit. |
| (CORS tightening — part of the same change)                           | Tied to the token-auth work above; deferred together.                                                                                                                                             |

### Deferred — product calls from the `72f296f0` review

These are real, self-contained upstream features this fork does not have. Each is
a "do we want it", not a "can we port it".

| Upstream                                         | What it is                                                                                                                                               | Porting shape                                                                                                                                                       |
| ------------------------------------------------ | -------------------------------------------------------------------------------------------------------------------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `d26124b3` MCP marketplace (`mcp-catalog` crate) | live search/install against the official MCP Registry (`registry.modelcontextprotocol.io`, no auth, `MCP_REGISTRY_URL` overridable); replaces a mock tab | **backend is a clean lift** (crate + `GET /mcp-market/search` + one DTO); the install modal is #282 UI and needs redoing against our MCP add dialog. Next candidate |
| `f27b8f38` rules: agent instruction files        | `rule_paths` on the descriptor + a core rules module + 3 routes; edit CLAUDE.md/AGENTS.md/GEMINI.md in-app                                               | portable — descriptor field, core module, routes; desktop page is #282 UI                                                                                           |
| `9307e73e` prompt library (`prompt` crate)       | local prompt store (`prompts.json`, atomic writes, `{{var}}` extraction) + CRUD routes                                                                   | zero coupling; the only question is whether we want the feature                                                                                                     |
| `e59a46b1` usage / ccusage (`usage` crate)       | configurable ccusage runtime + usage views (was already deferred at the `01bf2d57` review)                                                               | large, desktop-heavy; deferral stands                                                                                                                               |
| `eeb63118` provider model discovery              | fetch model lists from provider APIs                                                                                                                     | our `crates/inference` has diverged hard (+1527/−3196 vs upstream) and the desktop form is rewritten — this is a reimplementation, not a port                       |

## ⏭️ Skipped — product choices (revisit per roadmap)

| Upstream                                                                   | Note                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                        |
| -------------------------------------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `324b2ba` inference: agent provider model routing                          | Feature; self-contained but not a product priority here.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                    |
| `3af4a98` desktop: PostHog analytics                                       | We don't want bundled analytics by default (no PostHog symbols in our tree).                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                |
| `e8f94ab` desktop: 'auto-check updates' setting                            | Optional UX; skipped.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                       |
| `336f6a8d` skills: manage universal + native installations (130 files)     | **Parallel solution, not a port.** Upstream's own answer to divergent copies / link state — the exact ground v2.18 rewrote (`.aghub` Master, `classify`, `linker`). Adopting it means undoing v2.18.                                                                                                                                                                                                                                                                                                                                                                                        |
| `4bea46b0` + `b938ce38` discover Codex-provided skills (79 files)          | Same reason: provider ownership + runtime visibility built on upstream's discovery, which our v2.18 discovery no longer resembles.                                                                                                                                                                                                                                                                                                                                                                                                                                                          |
| `1b510d77` skill security audit (crate + gate) — **ported, then reverted** | Ported as `skill-audit` (`ee241e98`) + the gate at our two fetched seams (`b75e18e5`); both REMOVED 2026-09-22. A YARA rule set cannot tell a vendor's own `curl … \| sh` install line from an attack, and a Critical finding refused updates that were not malicious — while an aliased read of the same secret walked past it. Do not re-port: the gate's design and the rejected alternatives are kept in `docs/adr/0002-skill-security-audit-gate.md`, marked superseded. Side benefit of the revert: the `yara-x` git-rev dep (wasmtime + cranelift on all three CI platforms) is gone |
| ~17 `fix/feat(desktop)` in the `c1801ede..72f296f0` range                  | Built on the agent-hub-revamp (#282) UI this fork never adopted; the target files do not exist here. Includes the settings/prompt/rule panel splits, provider drafts, agent filter labels, sidebar controls, beta update channel, what's-new wizard and store-migration renames.                                                                                                                                                                                                                                                                                                            |

## 🧪 Upstream tests — covered by our own, not separately ported

| Upstream                                | Note                                                                                    |
| --------------------------------------- | --------------------------------------------------------------------------------------- |
| `f04f142` route-level mutation coverage | We wrote our own route-level tests alongside the ported fixes (`crates/api` mod tests). |
| `f34a95c` harden route mutation tests   | Same — superseded by our test coverage for the ported routes.                           |

## 🟡 Partially present — revisit if needed

| Upstream                                                    | Status                                                                                                         |
| ----------------------------------------------------------- | -------------------------------------------------------------------------------------------------------------- |
| `88dc33e` keep starred skills on top across ungrouped lists | Only partially similar; our code still keeps single-item / unknown ungrouped lists separate. Not a full match. |

## 🔧 Upstream-internal — N/A to this fork

| Upstream                                      | Note                                                                                                         |
| --------------------------------------------- | ------------------------------------------------------------------------------------------------------------ |
| `b014ccb` init: skill                         | Upstream repo housekeeping.                                                                                  |
| `e1080c2` chore: release v1.2.2               | Upstream's own release commit (our line is separate).                                                        |
| `bfbd00dc` fix(release): beta Windows bundles | Our `release.yml` publishes via `softprops/action-gh-release@v3` and has no beta channel; nothing to change. |
| `5df21fde` docs(brand): lowercase aghub       | Upstream branding sweep over files this fork has rewritten.                                                  |

## 📦 Dependency bumps — not individually tracked (29)

27 `chore(deps*)` version bumps + `d5668ed` (KIT-43 catalog centralization) +
`5b44a26` (align react-dom with react). We bump dependencies on our own cadence;
not mirrored one-for-one. Re-evaluate in bulk during a sync if a security advisory
or a needed feature lands upstream.

## Fork-only (not present in upstream AkaraChen/aghub)

- **Hermes agent** (2026-07-14): Nous Research Hermes Agent — global-only, YAML
  MCP at `~/.hermes/config.yaml`. Spec:
  `docs/specs/2026-07-14-hermes-agent-support.md`. Does not exist upstream.
- **Oh My Pi (`omp`) agent** (2026-09-06): `can1357/oh-my-pi`, a fork of pi.
  `json_map` MCP on the default `type` tag with a native `enabled` bool, at
  `~/.omp/agent/mcp.json` / `.omp/mcp.json`; skills at `.omp/agent/skills` +
  `~/.agents/skills` (global) and `.omp/skills` + `.agents/skills` (project).
  Does not exist upstream.
- **Coverage matrix page + MCP bulk-manage-agents** (2026-07-16, v2.7.0):
  desktop `/coverage` grid (skill·mcp × agent, click-to-reconcile, name filter)
  and generalizing the skill bulk-manage-agents dialog to MCP. Spec:
  `docs/specs/2026-07-16-desktop-coverage-matrix.md`. Fork-original — the
  upstream `agent-coverage-matrix.tsx` is a different thing (≈ our existing skill
  bulk dialog), deliberately NOT ported (see the c1801ede review above).

## Fork-divergence adaptations (why our ports are not verbatim copies)

- **Reuse, don't duplicate**: ported the _protection_, but reused our existing
  `install_layout` (copy) and `aghub_core::skills::removal::{allowed_skill_roots,
  assert_contained}` instead of upstream's parallel `copy_dir_recursive` / `canonical_*`
  helpers — one definition, no drift.
- **Universal-install symlinks**: content/tree must still list `.claude/skills/foo →
  .agents/skills/foo` symlinks (a real feature here), so we containment-check the symlink
  target against the allow-listed roots instead of upstream's blanket reject.
- **Host-scoped credentials**: the github.com guard applies to the _explicit_ credential
  path + a session same-host check, NOT a blanket rule — preserves this fork's host-scoped
  private-repo scanning (`resolve_token_for_source`).

## Upstream release monitor

`.github/workflows/upstream-monitor.yml` (Mon/Thu 09:00 UTC + `workflow_dispatch`)
reads upstream's latest **stable** release (`releases/latest`: no drafts, no
pre-releases) and compares it with the `**Last reviewed upstream release**` line
in Fork baseline — upstream tags against that baseline only, never against our
`v2.x` tags. A newer release opens ONE issue labelled `upstream-sync`, titled
`Upstream release <tag> (aghub-app/aghub)`, unless an issue with that title
already exists open or closed (closing it without syncing does not reopen it).
Keep the line's exact shape — the workflow parses
`` - **Last reviewed upstream release**: `vX.Y.Z` `` and fails when it is missing.
After a sync, set it to the upstream release you reviewed up to, then close the
issue with `Closes #N` in the sync PR.

## Doing the next sync

On the Mac mini, never run local `cargo`, `rustup`, `just preflight` or the
pre-push hook (it calls `cargo`). Run the Rust half remotely —
`rust-remote fmt --all -- --check`, `rust-remote clippy --workspace --all-targets -- -D warnings`,
`rust-remote test --workspace` (or `nextest run --workspace`) and
`rust-remote test --workspace --doc` — and the non-Rust half locally (`bun`
format/lint/typecheck/tests, `node scripts/check-*.mjs`,
`bash scripts/check-string-tabs.sh`, `actionlint`). Only when all of it is
green, push with `git push --no-verify`. `rust-remote` carries no env vars, so
split any `just` recipe that wraps cargo instead of running it.

```bash
git fetch upstream main
git log --no-merges --oneline 72f296f0..upstream/main      # full upstream-only list + count
git log --no-merges --cherry-pick --right-only 72f296f0...upstream/main    # not-yet-equivalent
git show <sha>                                            # inspect a candidate
# For "is it already here?" check our own history by content, not by title:
git log --oneline -S '<distinctive snippet>' -- <path>
# Port (reuse our infra where it diverges) → `just preflight` → push → CI green
# on all 3 platforms → then update this file:
#   1. add a row to ✅ Ported (upstream SHA ↔ our commit) OR ✅ Already-present
#   2. remove it from the other sections
#   3. bump "Last full review" SHA + the tally count above
#   4. bump "Last reviewed upstream release" (the upstream-monitor baseline)
```

### Triage judgment (how to spend the time, learned from prior syncs)

- **Filter deps first, then bucket by crate.** Drop the `chore(deps*)` bumps (~half
  the batch) up front. Of what's left, the high-value ports are the ones touching
  the **Rust backend** (`agents`/`core`/`api`/`cli`); `fix(desktop)` commits are
  usually not.
- **Our desktop has diverged hard — check the file exists before porting UI.** Most
  upstream `fix(desktop)`/`feat(desktop)` work builds on the agent-hub-revamp (#282)
  UI this fork never adopted. Before attempting a desktop port, confirm the target
  file/component even exists here (`ls`/grep the path from the diff); if it doesn't,
  it's a rewrite against a different UI, not a port — skip unless we want the feature.
- **Confirm "already fixed here?" by reading OUR current code, not the title.** A
  clean `git cherry-pick -n <sha>` that auto-merges is strong evidence our side was
  still the pre-fix state; if it conflicts, our code already diverged — inspect before
  resolving.
- **Port mechanics:** `git cherry-pick -n -x <sha>` (the `-x` records provenance) →
  run the affected test suites (the fix's own test updates come along and should go
  green) → **split into one commit per upstream SHA** by passing explicit file lists
  to `git commit`, so each port keeps its own provenance line.
- **Two standing gotchas:** push to `audichuang/aghub` only, never upstream
  (`aghub-app/aghub`) — the remote names differ per clone; and any
  `#[cfg(windows)]` item must carry the same `cfg` as its use site, or Windows CI
  clippy goes red on merge (unused-const / dead-code) even though local Linux is green.
