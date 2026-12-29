# Intake: Clone Group Support and Exact Repo Match Precedence

**Change**: 261229-oyth-clone-group-exact-match
**Created**: 2026-12-29

## Origin

Initiated from a `/fab-discuss` session followed by `/fab-proceed`.

> Add group support to `hop clone`: `hop clone <group>` should clone every repo in that hop.yaml group that isn't already on disk.
>
> Current behaviour
> - `hop clone shllai`, where shllai is a configured group, falls through to repo-name matching and opens fzf. Without a TTY it exits 3 with "no TTY for interactive selection".
> - pull/push/sync already accept a group through resolveTargets (src/cmd/hop/resolve.go). newCloneCmd in src/cmd/hop/clone.go calls resolveOne instead, so clone never sees groups.
>
> Wanted behaviour
> 1. `hop clone <group>`: exact, case-sensitive group match, with the same precedence as pull/push/sync (group before repo name). Reuse resolveTargets or hasConfiguredGroup; don't write a second resolver.
> 2. Same per-repo behaviour as `hop clone --all`: skip repos already cloned, report a path that exists but isn't a git repo, continue after a failure, finish with `summary: cloned=N skipped=M failed=K`, and exit 1 if any failed. Extract cloneAll's loop into a helper that takes repos.Repos, and use it for both.
> 3. An empty group is a successful batch: summary with zeros, exit 0.
> 4. A batch prints nothing to stdout and doesn't cd.
> 5. Unchanged: `hop clone <name>`, `hop clone <url>` (including --group, which stays URL-only), `hop clone --all`, and bare `hop clone`.
> 6. Tab completion for `hop clone` offers group names as well as repo names (completeCloneArg in repo_completion.go).
>
> Related bug: please check, and fix it as a separate commit or change
> - `hop clone hexokit` is ambiguous when hexokit-website also exists, because MatchOne (src/internal/repos/repos.go) only does substring matching. An exact repo name should win over substring matches when exactly one repo has that name. This affects every command that uses resolveByName, so cover it with tests.
>
> Tests: group with a mix of missing and cloned repos, empty group, one failure in the middle, group name that is also a repo name or substring, no TTY, unchanged --all and URL forms, completion. Use temp dirs and local bare repos, no network. Isolate config by setting HOME: hop ignores $HOP_CONFIG.
>
> Docs: command Use/Short text, docs/specs/cli-surface.md, docs/site/skill.md (then `just sync-skill`), docs/site/workflows.md and README if they cover clone. docs/specs/config-resolution.md still says $HOP_CONFIG is honoured, but the code ignores it; correct that too.

Key decisions resolved during `/fab-discuss` before `/fab-proceed`:
1. **Single change**: Bundle `hop clone <group>`, `MatchOne` exact-match precedence (+ eager worktree completion preservation), `--group` non-URL rejection, and doc/spec updates into one fab change.
2. **Case-sensitive exact match**: In `Repos.MatchOne`, exact repo-name matching uses case-sensitive equality (`r.Name == query`), matching hop's existing case-sensitive exact matching for group names (`hasConfiguredGroup`) and worktree names (`resolveWorktreePath`).
3. **Reject `--group` on non-URL forms**: Passing `--group` with any non-URL form (`hop clone --group <g>`, `hop clone --group <g> <name|group>`, `hop clone --all --group <g>`) fails fast with exit 2 and a clear hint pointing at `hop clone <group>`, rather than silently ignoring the flag.

## Why

1. **No group-level clone**: Users with grouped `hop.yaml` registries (e.g., `shllai`, `work`, `vendor`) can batch-pull/push/sync a group (`hop shllai pull`), and can clone every repo across all groups (`hop clone --all`), but cannot materialize just one group. Running `hop clone shllai` falls through to repo-name matching and opens fzf (or exits 3 with no TTY), forcing users to script manual `git clone` loops.
2. **Silent `--group` footgun**: Because `--group` is only consumed by `cloneURL`, running `hop clone --group shllai` (intending to clone the `shllai` group) silently drops the flag and opens fzf over all repos (or exits 3 with no TTY). Rejecting `--group` on non-URL forms with exit 2 turns a silent footgun into immediate guidance.
3. **Ambiguous exact repo names**: `Repos.MatchOne` only does case-insensitive substring matching, so `hop clone hexokit` (or `hop hexokit where`, `hop hexokit`, etc.) is ambiguous whenever another repo contains that substring (e.g., `hexokit-website`). Every command using `resolveByName` hits fzf or exits 3 without a TTY even when the user typed the exact repo name.
4. **Spec and doc drift**: `docs/specs/config-resolution.md` still documents the removed `$HOP_CONFIG` / `$XDG_CONFIG_HOME` search chain (code uses only `$HOME/.config/hop/hop.yaml`), `docs/specs/cli-surface.md` has a stale `$HOP_CONFIG` mention under `hop config scan`, and both `README.md` and `docs/site/workflows.md` advise `hop --all clone` (which actually exits 2 — `clone` is a subcommand, not a batch verb).

## What Changes

### 1. Group Support in `hop clone` (`src/cmd/hop/clone.go`)

- Extract `cloneAll`'s per-repo loop into a shared helper:
  ```go
  func cloneBatch(cmd *cobra.Command, rs repos.Repos) error
  ```
  `cloneBatch` iterates `rs` in order:
  - `stateAlreadyCloned` → `skip: already cloned at <path>` on stderr, `skipped++`, continue.
  - `statePathExistsNotGit` → `hop clone: <path> exists but is not a git repo` on stderr, `failed++`, continue.
  - `stateMissing` → `clone: <url> → <path>` on stderr, `proc.Run(ctx, "git", "clone", r.URL, r.Path)` with `cloneTimeout` (10 min):
    - `proc.ErrNotFound` → print `gitMissingHint` on stderr and abort immediately returning `errSilent` (exit 1).
    - other error → `hop clone: <url>: <err>` on stderr, `failed++`, continue.
    - success → `cloned++`.
  - After the loop, always emit `summary: cloned=%d skipped=%d failed=%d\n` to stderr.
  - Return `errSilent` (exit 1) if `failed > 0`, else `nil` (exit 0).
  - Never print to stdout and never write `WT_CD_FILE` (no `cd`).
  - An empty slice (`len(rs) == 0`, e.g., an empty group) emits `summary: cloned=0 skipped=0 failed=0\n` to stderr, nothing to stdout, and exits 0.
- `cloneAll(cmd)` loads repos via `loadRepos()` and delegates to `cloneBatch(cmd, rs)`.
- Reject `--group` on all non-URL forms:
  - When `!(len(args) == 1 && looksLikeURL(args[0]))` (i.e., `--all`, bare `hop clone`, or `hop clone <name|group>`) AND `cmd.Flags().Changed("group")`:
    return `&errExitCode{code: 2, msg: "hop clone: --group is only valid with <url>. To clone a group, run: hop clone <group>"}`.
  - Note: check `cmd.Flags().Changed("group")` (not `group != "default"`) so even `hop clone --group default` without a URL is caught cleanly, while default flag value when `--group` is omitted is unaffected.
- Route non-`--all`, non-URL positional queries through `resolveTargets(args[0], false)` (reusing `src/cmd/hop/resolve.go` — no second resolver):
  - Map `errors.Is(err, errFzfMissing)` → write `fzfMissingHint` to `cmd.ErrOrStderr()` and return `errSilent` (matching `batch_verb.go::runBatchVerb`).
  - Propagate all other errors (`errNoTTY`, `errFzfCancelled`, config errors, etc.).
  - `mode == modeBatch` → `cloneBatch(cmd, targets)` (exact, case-sensitive group match, taking precedence over repo names, including empty groups).
  - `mode == modeSingle` → `cloneOne(cmd, targets[0])`.
- Bare `hop clone` (`len(args) == 0`, `!all`) continues to call `resolveOne(cmd, "")` + `cloneOne(cmd, *repo)`.
- `hop clone <url>` (including `--group`, `--no-add`, `--no-cd`, `--name`) and `hop clone --all` remain unchanged in behavior (except `--group` rejected on `--all`).
- Update Cobra command metadata in `newCloneCmd()`:
  - `Use: "clone [<name> | <group> | <url> | --all]"`
  - `Short: "git clone a repo, a group, an ad-hoc URL, or all missing repos with --all"`

### 2. Tab Completion for `hop clone` (`src/cmd/hop/repo_completion.go`)

- Update `completeCloneArg` so that after its existing guards (`looksLikeURL(toComplete)`, `--all` changed, `len(args) >= 1`), it offers **configured group names** (including empty groups) **as well as repo names**:
  - Load config via `config.Resolve()` → `config.Load(path)` and project repos via `repos.FromConfig(cfg)`.
  - On any config error, return `nil, cobra.ShellCompDirectiveNoFileComp` silently (no stderr noise).
  - Collect group names from `cfg.Groups` and repo names from `rs`, deduplicating with a `seen` map so a group name matching a repo name is emitted only once.
  - Preserve source order.
  - Keep `completeCloneArg` free of root-only verb completion (`$2`) and eager worktree expansion (`<repo>/<wt>`).

### 3. Exact Repo Name Precedence in `MatchOne` (`src/internal/repos/repos.go` & `src/cmd/hop/repo_completion.go`)

- Update `(rs Repos) MatchOne(query string) Repos`:
  - Empty query (`query == ""`) still returns `rs`.
  - First (or in a single pass), collect exact case-sensitive matches (`r.Name == query`) and case-insensitive substring matches (`strings.Contains(strings.ToLower(r.Name), strings.ToLower(query))`).
  - If `len(exact) == 1`, return `exact` (exact name wins over substring matches like `hexokit-website`).
  - Otherwise (0 exact matches, OR 2+ exact matches such as cross-group name collisions `tools [default]` / `tools [vendor]`), return all case-insensitive substring matches so ambiguous queries continue to open fzf with group disambiguation.
- Preserve sibling candidates in eager pre-slash worktree completion (`src/cmd/hop/repo_completion.go::completeRepoNames`):
  - Because `rs.MatchOne("hexokit")` now returns 1 match even when `hexokit-website` exists, `completeRepoNames`'s root-only eager branch (`len(matches) == 1` with `>= 2` worktrees) must **append** `<repo>/<wt>` entries onto `names` rather than replacing `names` with only `[repo, repo/wt1, ...]`. That keeps `hexokit-website` visible during `hop hexokit<TAB>` while preserving identical output when only one repo exists.

### 4. Tests (Temp Dirs + Local Bare Repos, No Network, `HOME`-Isolated)

- **`src/internal/repos/repos_test.go`**:
  - Exact case-sensitive match beats substring matches (`hexokit` beats `hexokit-website`).
  - Cross-group exact collision (two repos both named `tools` in different groups) still returns multiple matches (ambiguous).
  - Case mismatch on exact name (`"REPO"` against `["repo", "Repos-shared"]`) still falls through to case-insensitive substring matching (returns 2).
  - Unchanged behavior for unique substring, empty query, zero matches.
- **`src/cmd/hop/resolve_test.go`**:
  - `resolveByName("hexokit")` resolves directly to `hexokit` without invoking `pickResolve` even when `hexokit-website` exists (including under no TTY).
  - Cross-group exact collision (`tools` in two groups) still invokes `pickResolve` / returns `errNoTTY` with no TTY.
- **`src/cmd/hop/clone_test.go`**:
  - `hop clone <group>` with a mix of missing and already-cloned repos (local bare repos, no network): clones missing, skips cloned, nothing on stdout, `WT_CD_FILE` untouched, stderr ends with `summary: cloned=N skipped=M failed=0`, exit 0.
  - `hop clone <empty-group>`: stderr `summary: cloned=0 skipped=0 failed=0`, empty stdout, exit 0.
  - `hop clone <group>` with a failure in the middle (e.g. path exists and is not a git repo, or broken URL): continues cloning remaining repos, emits `summary: cloned=... skipped=... failed=1`, exits 1.
  - Precedence: group name that is also a repo name or substring of a repo name clones the group (batch mode), not the single repo.
  - Case-sensitivity: `hop clone SHLLAI` does NOT match group `shllai`.
  - No TTY (`withIsTTY(t, false)`): `hop clone <group>` succeeds without needing a TTY; `hop clone hexokit` (exact match with `hexokit-website` present) succeeds without needing a TTY.
  - `--group` rejected on non-URL forms (`hop clone --group shllai`, `hop clone --group shllai foo`, `hop clone --all --group shllai`): exit 2 with hint mentioning `hop clone <group>`.
  - Unchanged `--all`, `<name>`, `<url>` (including `--group <g> <url>`), and bare `hop clone`.
- **`src/cmd/hop/repo_completion_test.go`**:
  - `hop clone <TAB>` offers both group names (including empty groups) and repo names, deduplicated when a group name equals a repo name.
  - URL prefix, `--all`, and second positional still suppress completion on `clone`.
  - Eager worktree completion on root with `hexokit` (2+ worktrees) + `hexokit-website`: `completeRepoNames` for `"hexokit"` includes `hexokit`, `hexokit/<wt>`, AND `hexokit-website`.

### 5. Documentation & Specs

- **`docs/specs/cli-surface.md`**:
  - Update `hop clone` subcommand inventory row (`hop clone [<name> | <group>] | --all`) and note `--group` is rejected (exit 2) on non-URL forms.
  - Add Behavioral Scenario for `hop clone <group>` (mixed missing/cloned, empty group, middle failure, group-over-repo precedence, no stdout / no cd).
  - Update Match Resolution Algorithm & Behavioral Scenarios to document case-sensitive exact-name precedence over substring matching (and adjust the "Ambiguous substring match" scenario so the ambiguous query is `web`, not exact `webapp`).
  - Remove stale `$HOP_CONFIG` mention in `hop config scan` scenario (line 325).
- **`docs/specs/config-resolution.md`**:
  - Update Search Order, `hop config init`, `hop config where`, scenarios, and Design Decisions to match the actual implementation: single fixed path `$HOME/.config/hop/hop.yaml` (no `$HOP_CONFIG`, no `$XDG_CONFIG_HOME`, dotfiles sync via symlink).
- **`docs/site/skill.md`** + run `just sync-skill` (updating `src/cmd/hop/skill.md`):
  - Document `hop clone [<name>|<group>|<url>|--all]` and exact-name match precedence.
- **`docs/site/workflows.md`** and **`README.md`**:
  - Fix stale `hop --all clone` typo to `hop clone --all` and note `hop clone <group>`.

## Affected Memory

- `cli/subcommands`: (modify) Document `hop clone <group>` batch behavior, `--group` non-URL exit-2 rejection, `cloneBatch` helper, and `completeCloneArg` group+repo completion.
- `cli/match-resolution`: (modify) Document case-sensitive exact-match precedence in `Repos.MatchOne` (unique exact match wins before substring fallback; cross-group exact collisions remain ambiguous), `hop clone` using `resolveTargets`, and eager completion preserving sibling candidates.

## Impact

- `src/cmd/hop/clone.go` — `cloneBatch` extraction, `resolveTargets` routing, `--group` non-URL guard, `Use`/`Short` help text.
- `src/cmd/hop/repo_completion.go` — `completeCloneArg` group + repo candidates with dedup; `completeRepoNames` eager worktree branch preserving sibling repo names.
- `src/internal/repos/repos.go` — `MatchOne` exact case-sensitive match precedence.
- `src/internal/repos/repos_test.go`, `src/cmd/hop/resolve_test.go`, `src/cmd/hop/clone_test.go`, `src/cmd/hop/repo_completion_test.go` — unit and integration coverage.
- `docs/specs/cli-surface.md`, `docs/specs/config-resolution.md`, `docs/site/skill.md`, `src/cmd/hop/skill.md` (via `just sync-skill`), `docs/site/workflows.md`, `README.md`.
- `docs/memory/cli/subcommands.md`, `docs/memory/cli/match-resolution.md` (updated at hydrate).
- Toolkit standards check: run `shll standards` for `principles`, `skill`, `readme-extraction`, `help-dump`, `config-home` as needed during apply/review since CLI surface, help output, `README.md`, and `docs/site/` are modified.

## Open Questions

None — all design decisions were resolved during `/fab-discuss`.

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Bundle `hop clone <group>`, `MatchOne` exact-match fix, `--group` rejection, and doc/spec fixes in a single fab change | Discussed — user explicitly chose a single change for all items | S:95 R:90 A:95 D:100 |
| 2 | Certain | `Repos.MatchOne` exact match is case-sensitive (`r.Name == query`) and wins only when `len(exact) == 1` | Discussed — user explicitly chose case-sensitive exact match, matching hop's case-sensitive group and worktree exact matches; cross-group duplicates remain ambiguous | S:95 R:90 A:95 D:95 |
| 3 | Certain | Reject `--group` on any non-URL `hop clone` invocation with exit 2 and a hint pointing to `hop clone <group>` | Discussed — user explicitly confirmed rejecting `--group` on non-URL forms | S:95 R:95 A:95 D:95 |
| 4 | Certain | Reuse `resolveTargets` for `hop clone` group/name resolution and extract `cloneBatch(cmd, rs)` shared by `cloneAll` and group clone | Explicitly specified in prompt requirements #1 and #2; avoids a second resolver | S:95 R:95 A:95 D:95 |
| 5 | Confident | Preserve sibling repo names when `completeRepoNames`'s eager worktree branch fires on an exact match (`append` onto `names` instead of replacing) | Prevents `hop hexokit<TAB>` from hiding `hexokit-website` once `MatchOne("hexokit")` returns 1 match; existing single-repo eager-completion tests produce identical output | S:80 R:95 A:90 D:85 |
| 6 | Confident | Deduplicate completion candidates in `completeCloneArg` (emitting group names and repo names in source order without duplicates) | Prevents duplicate entries when a group shares a name with a repo while surfacing empty groups too | S:85 R:95 A:90 D:85 |

6 assumptions (4 certain, 2 confident, 0 tentative, 0 unresolved).
