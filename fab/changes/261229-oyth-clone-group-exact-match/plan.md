# Plan: Clone Group Support and Exact Repo Match Precedence

**Change**: 261229-oyth-clone-group-exact-match
**Intake**: `intake.md`

## Requirements

### Match Resolution: Exact Repo Name Precedence

#### R1: Unique Exact Case-Sensitive Name Wins in `Repos.MatchOne`
`(rs Repos) MatchOne(query string) Repos` in `src/internal/repos/repos.go` SHALL prefer an exact, case-sensitive `Name` match (`r.Name == query`) over case-insensitive substring matches whenever **exactly one** repo in `rs` has `r.Name == query`. When zero repos match exactly, OR when two or more repos match exactly (cross-group name collision), `MatchOne` SHALL return all case-insensitive substring matches so ambiguous queries continue to open fzf with `[<group>]` disambiguation. Empty `query` SHALL continue returning `rs`. In `src/cmd/hop/repo_completion.go::completeRepoNames`, when the root-only eager worktree branch fires on a unique match (`len(matches) == 1` with `>= 2` worktrees), it SHALL append `<repo>/<wt>` entries onto `names` rather than replacing `names` so sibling repos sharing the prefix (e.g., `hexokit-website` alongside `hexokit`) remain visible in tab completion.

- **GIVEN** `hop.yaml` registers `hexokit` and `hexokit-website`
- **WHEN** `rs.MatchOne("hexokit")` or `resolveByName("hexokit")` runs (with or without a TTY)
- **THEN** `hexokit` is returned directly as a single match without invoking fzf
- **AND** `hop clone hexokit` and `hop hexokit where` succeed with exit 0

- **GIVEN** `hop.yaml` registers `tools` in group `default` and `tools` in group `vendor`
- **WHEN** `rs.MatchOne("tools")` runs
- **THEN** both repos are returned (ambiguous), so `resolveByName("tools")` invokes fzf (or returns `errNoTTY` with no TTY)

- **GIVEN** `hop.yaml` registers `repo` and `Repos-shared`
- **WHEN** `rs.MatchOne("REPO")` runs
- **THEN** neither matches case-sensitively (`"repo" != "REPO"`), so case-insensitive substring matching returns both repos

- **GIVEN** `hop.yaml` registers `hexokit` (cloned, with worktrees `main` and `feat-x`) and `hexokit-website`
- **WHEN** root completion runs for `toComplete = "hexokit"`
- **THEN** candidates include `hexokit`, `hexokit/main`, `hexokit/feat-x`, AND `hexokit-website`

### CLI Surface: `hop clone <group>` and `--group` Guard

#### R2: `hop clone <group>` Batch Cloning via Shared `resolveTargets` and `cloneBatch`
`newCloneCmd` in `src/cmd/hop/clone.go` SHALL support `hop clone <group>` by routing non-`--all`, non-URL single positional arguments through the existing `resolveTargets(args[0], false)` resolver (`src/cmd/hop/resolve.go`). Exact, case-sensitive group names SHALL take precedence over repo-name matching (matching `pull`/`push`/`sync`). Group clones and `hop clone --all` SHALL share a single extracted helper `cloneBatch(cmd *cobra.Command, rs repos.Repos) error` with identical per-repo behavior: skip already-cloned repos (`skip: already cloned at <path>`), report existing non-git paths (`hop clone: <path> exists but is not a git repo`) and count as failed, continue after per-repo errors (except missing `git`, which prints `gitMissingHint` and aborts immediately), emit `summary: cloned=N skipped=M failed=K` to stderr, write nothing to stdout, never write `WT_CD_FILE` (no `cd`), and exit 1 (`errSilent`) if `failed > 0`, else exit 0. An empty configured group SHALL resolve as a 0-repo batch (`summary: cloned=0 skipped=0 failed=0`, empty stdout, exit 0). Existing `hop clone <name>`, `hop clone <url>`, `hop clone --all`, and bare `hop clone` behavior SHALL remain unchanged.

- **GIVEN** group `shllai` contains 3 repos: 1 already cloned, 2 missing on disk
- **WHEN** `hop clone shllai` runs (including with no TTY)
- **THEN** the 2 missing repos are cloned, the cloned repo is skipped, stdout is empty, `WT_CD_FILE` is untouched, stderr ends with `summary: cloned=2 skipped=1 failed=0`, and exit code is 0

- **GIVEN** group `empty` is declared in `hop.yaml` with no URLs
- **WHEN** `hop clone empty` runs
- **THEN** stdout is empty, stderr shows `summary: cloned=0 skipped=0 failed=0`, and exit code is 0

- **GIVEN** group `shllai` has 3 missing repos and the 2nd target path exists as a non-git directory (or fails to clone)
- **WHEN** `hop clone shllai` runs
- **THEN** the 1st and 3rd repos are cloned, the 2nd is reported on stderr, stderr ends with `summary: cloned=2 skipped=0 failed=1`, and exit code is 1

- **GIVEN** a configured group `alpha` exists AND a repo named `alpha` (or `alpha-tool`) exists in another group
- **WHEN** `hop clone alpha` runs
- **THEN** the group `alpha` wins (batch mode) over the repo match

- **GIVEN** a configured group `shllai` exists (lowercase)
- **WHEN** `hop clone SHLLAI` runs
- **THEN** it does NOT match group `shllai` (case-sensitive) and falls through to repo-name matching

#### R3: Reject `--group` on Non-URL `hop clone` Forms
When `cmd.Flags().Changed("group")` is true and the invocation is NOT the URL form (`len(args) == 1 && looksLikeURL(args[0])`), `hop clone` SHALL fail fast before any config load or clone operation with exit code 2 (`*errExitCode{code: 2}`) and stderr message `hop clone: --group is only valid with <url>. To clone a group, run: hop clone <group>`. `hop clone --group <name> <url>` SHALL remain unchanged.

- **GIVEN** `hop.yaml` defines group `shllai`
- **WHEN** the user runs `hop clone --group shllai` (or `hop clone --group shllai foo`, or `hop clone --all --group shllai`)
- **THEN** stderr prints `hop clone: --group is only valid with <url>. To clone a group, run: hop clone <group>`
- **AND** exit code is 2, with no fzf invocation and no clones performed

- **GIVEN** a git URL and `--group vendor`
- **WHEN** the user runs `hop clone --group vendor <url>`
- **THEN** URL clone proceeds into the `vendor` group as before

#### R4: `hop clone` Tab Completion Includes Group Names
`completeCloneArg` in `src/cmd/hop/repo_completion.go` SHALL offer configured group names (including empty groups) as well as repo names from `hop.yaml`, deduplicated in source order when a group name equals a repo name. Completion SHALL continue returning `nil, cobra.ShellCompDirectiveNoFileComp` silently on config load errors, when `looksLikeURL(toComplete)` is true, when `--all` is changed, or when `len(args) >= 1`.

- **GIVEN** `hop.yaml` defines group `shllai` (with repos `hop`, `wt`) and empty group `sandbox`
- **WHEN** `__complete clone ""` runs
- **THEN** candidates include `shllai`, `sandbox`, `hop`, and `wt` without duplicates

- **GIVEN** `hop.yaml` defines group `hop` containing repo `hop`
- **WHEN** `__complete clone ""` runs
- **THEN** `hop` appears only once in the candidate list

### Documentation & Specifications

#### R5: Update CLI Help Text, Skill Bundle, Workflows, and README
`newCloneCmd()` in `src/cmd/hop/clone.go` SHALL set `Use: "clone [<name> | <group> | <url> | --all]"` and update `Short` to mention cloning a group. `docs/specs/cli-surface.md`, `docs/site/skill.md` (synced to `src/cmd/hop/skill.md` via `just sync-skill`), `docs/site/workflows.md`, and `README.md` SHALL document `hop clone <group>`, `--group` non-URL rejection, and exact-name match precedence; `docs/site/workflows.md` and `README.md` SHALL fix the invalid `hop --all clone` reference to `hop clone --all`.

- **GIVEN** `docs/site/skill.md` is updated
- **WHEN** `just sync-skill` and `just test` run
- **THEN** `src/cmd/hop/skill.md` is byte-identical to `docs/site/skill.md` and `skill_test.go` passes

#### R6: Correct Stale `$HOP_CONFIG` Spec Drift
`docs/specs/config-resolution.md` SHALL be updated to match the actual single-fixed-path implementation (`$HOME/.config/hop/hop.yaml`, no `$HOP_CONFIG` or `$XDG_CONFIG_HOME` env-var overrides, dotfiles sync via symlink), and the stale `$HOP_CONFIG` mention in `docs/specs/cli-surface.md` (under `hop config scan`) SHALL be removed.

- **GIVEN** a reader inspects `docs/specs/config-resolution.md` and `docs/specs/cli-surface.md`
- **WHEN** they check how `hop.yaml` is located
- **THEN** neither spec claims `$HOP_CONFIG` or `$XDG_CONFIG_HOME` is honored

### Design Decisions

#### Case-sensitive exact match before case-insensitive substring match in `MatchOne`
**Decision**: Check `r.Name == query` (case-sensitive) and return the single exact match when `len(exact) == 1`; otherwise return all case-insensitive substring matches.
**Why**: Eliminates ambiguity when one repo name is a prefix/substring of another (e.g., `hexokit` vs `hexokit-website`), stays consistent with hop's case-sensitive exact matching for groups (`hasConfiguredGroup`) and worktrees (`resolveWorktreePath`), and preserves fzf `[group]` disambiguation when two groups contain repos with the same name.
**Rejected**: Case-insensitive exact match (deviates from group/worktree exact-match sensitivity and would change case-only queries like `"REPO"` against `["repo", "Repos-shared"]`).
*Introduced by*: 261229-oyth-clone-group-exact-match

#### Reject `--group` on non-URL `hop clone` invocations
**Decision**: Check `cmd.Flags().Changed("group")` on every non-URL branch in `newCloneCmd` and return exit 2 with a hint pointing to `hop clone <group>`.
**Why**: Prevents the silent footgun where `hop clone --group shllai` drops `--group` and opens fzf over all repos (or exits 3 with no TTY), while steering users to the actual group-clone syntax.
**Rejected**: Silently ignoring `--group` on non-URL forms (status quo hides a common user mistake).
*Introduced by*: 261229-oyth-clone-group-exact-match

## Tasks

### Phase 1: Core Implementation

- [x] T001 Implement case-sensitive unique exact-name precedence in `Repos.MatchOne` (`src/internal/repos/repos.go`), update eager pre-slash worktree completion in `src/cmd/hop/repo_completion.go::completeRepoNames` to append worktree candidates onto `names`, and add unit tests in `src/internal/repos/repos_test.go`, `src/cmd/hop/resolve_test.go`, and `src/cmd/hop/repo_completion_test.go` <!-- R1 -->
- [x] T002 Extract `cloneBatch(cmd *cobra.Command, rs repos.Repos) error` from `cloneAll` in `src/cmd/hop/clone.go`, route non-`--all`/non-URL positional args through `resolveTargets`, reject `--group` on all non-URL forms with exit 2 and hint, and update `Use`/`Short` command text <!-- R2, R3, R5 -->
- [x] T003 [P] Update `completeCloneArg` in `src/cmd/hop/repo_completion.go` to offer deduplicated configured group names (including empty groups) and repo names while preserving URL/`--all`/2nd-arg suppression and silent error handling <!-- R4 -->

### Phase 2: Test Coverage

- [x] T004 Add `hop clone <group>`, `--group` non-URL rejection, no-TTY, precedence, and clone tab-completion tests in `src/cmd/hop/clone_test.go` and `src/cmd/hop/repo_completion_test.go` using temp dirs, local bare repos, and `HOME` isolation (no network) <!-- R2, R3, R4 -->

### Phase 3: Documentation & Specs

- [x] T005 Update `docs/specs/cli-surface.md`, `docs/specs/config-resolution.md`, `docs/site/skill.md` (and run `just sync-skill` to refresh `src/cmd/hop/skill.md`), `docs/site/workflows.md`, and `README.md`, then verify full `just test` passes <!-- R5, R6 -->

## Acceptance

### Functional Completeness

- [x] A-001 R1: `Repos.MatchOne` returns the single repo when exactly one repo has `r.Name == query` (case-sensitive), and returns all case-insensitive substring matches when 0 or 2+ repos match exactly
- [x] A-002 R2: `hop clone <group>` resolves exact, case-sensitive group names via `resolveTargets` (group before repo name) and executes through `cloneBatch` shared with `hop clone --all`
- [x] A-003 R2: `cloneBatch` emits per-repo `clone:`/`skip:`/error lines and `summary: cloned=N skipped=M failed=K` to stderr, emits nothing to stdout, does not write `WT_CD_FILE`, and exits 1 iff `failed > 0`
- [x] A-004 R3: `hop clone` with `--group` on any non-URL form exits 2 with the hint pointing to `hop clone <group>` without invoking fzf or cloning
- [x] A-005 R4: `completeCloneArg` emits configured group names (including empty groups) and repo names without duplicates, and suppresses on URL prefix, `--all`, or 2nd positional
- [x] A-006 R5: `hop clone --help`, `docs/specs/cli-surface.md`, `docs/site/skill.md` + `src/cmd/hop/skill.md`, `docs/site/workflows.md`, and `README.md` document `hop clone <group>`, `--group` rejection, and exact-name match precedence, with `hop --all clone` corrected to `hop clone --all`
- [x] A-007 R6: `docs/specs/config-resolution.md` documents the fixed `$HOME/.config/hop/hop.yaml` path with no `$HOP_CONFIG`/`$XDG_CONFIG_HOME` override claims, and stale `$HOP_CONFIG` wording is removed from `docs/specs/cli-surface.md`

### Behavioral Correctness

- [x] A-008 R1: `completeRepoNames`'s root eager worktree expansion preserves sibling repos (e.g., `hexokit-website`) when an exact match (`hexokit`) triggers `<repo>/<wt>` expansion
- [x] A-009 R2: Existing `hop clone <name>`, `hop clone <url>` (including `--group`, `--no-add`, `--no-cd`, `--name`), `hop clone --all`, and bare `hop clone` behaviors remain unchanged

### Scenario Coverage

- [x] A-010 R1: Tests cover exact match beating substring (`hexokit` vs `hexokit-website`), cross-group exact collision remaining ambiguous, case-mismatch falling through to substring, `resolveByName` under no TTY, and root eager completion with sibling repo
- [x] A-011 R2: Tests cover `hop clone <group>` with mixed missing/cloned local bare repos, empty group (0/0/0 summary, exit 0), middle failure continuing batch (exit 1), group-over-repo precedence, case-sensitive group mismatch, no TTY, and empty stdout / untouched `WT_CD_FILE`
- [x] A-012 R3: Tests cover `--group` rejected on bare `hop clone --group <g>`, `hop clone --group <g> <name>`, and `hop clone --all --group <g>` (exit 2), while `hop clone --group <g> <url>` still succeeds
- [x] A-013 R4: Tests cover `hop clone` tab completion returning group names (including empty groups) + repo names with deduplication

### Edge Cases & Error Handling

- [x] A-014 R2: Missing `git` during `cloneBatch` prints `gitMissingHint` once and aborts returning `errSilent`; `errFzfMissing` from `resolveTargets` prints `fzfMissingHint` and returns `errSilent`

### Code Quality

- [x] A-015 Pattern consistency: New code follows surrounding package naming, error-handling (`errExitCode`/`errSilent`), and test fixture patterns (`HOME` isolation, local bare repos, no network)
- [x] A-016 No unnecessary duplication: `hop clone <group>` reuses `resolveTargets` (no second resolver) and shares `cloneBatch` with `cloneAll`
- [x] A-017 Code quality principles & anti-patterns: Functions stay focused (<=50 lines without clear reason), no magic strings duplicated, `test-alongside` satisfied and full `just test` passes

### Security

- [x] A-018 R2: All subprocess calls in `cloneBatch` continue routing through `internal/proc.Run` with `exec.CommandContext`, explicit argument slices, and `cloneTimeout` (Constitution Principle I)

## Notes

- Check items as you review: `- [x]`
- All acceptance items must pass before `/fab-continue` (hydrate)
- If an item is not applicable, mark checked and prefix with **N/A**: `- [x] A-NNN **N/A**: {reason}`

## Deletion Candidates

- `src/cmd/hop/repo_completion.go:57-66,99` (`isRoot := cmd.Parent() == nil` guard and non-root fallback branches in `completeRepoNames`) — `completeCloneArg` was the only non-root caller of `completeRepoNames`; now that it calls `loadConfigAndRepos` directly, `rootCmd` is the sole caller so the non-root branches are redundant.

## Deferred Findings

- should-fix — `src/cmd/hop/clone_test.go:531-541` — `reuse-existing-utility`: `initNamedBareRepo` duplicates `initBareRepo`'s (`src/cmd/hop/clone_test.go:230-251`) `git init --bare -b main` setup and omits its `exec.LookPath("git")` skip guard; `initBareRepo` can delegate to `initNamedBareRepo(t, dir, "source")` with the `LookPath` guard shared.

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Extract `cloneBatch(cmd *cobra.Command, rs repos.Repos) error` and call it from both `cloneAll` and group-mode `newCloneCmd` | Directly matches intake §1 and avoids duplicating the per-repo clone loop | S:95 R:95 A:95 D:95 |
| 2 | Certain | Check `cmd.Flags().Changed("group")` rather than `group != "default"` for non-URL rejection | Ensures even explicit `hop clone --group default` without a URL is rejected while leaving omitted `--group` unaffected | S:90 R:95 A:95 D:95 |
| 3 | Confident | In `completeCloneArg`, emit group names (in `cfg.Groups` order) followed by repo names (in `rs` order), skipping duplicates | Preserves YAML source order while surfacing empty groups and avoiding duplicate entries on group/repo name collisions | S:85 R:95 A:90 D:85 |

3 assumptions (2 certain, 1 confident, 0 tentative).
