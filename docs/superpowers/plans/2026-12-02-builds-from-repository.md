# Builds From The Repository Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** A config can take its `builds` from a file in the repository it builds, read from the freshly fetched commit; a build without `watch` runs on every new commit; `--rebuild` forces every enabled build.

**Architecture:** `source.builds_file` in the infra config switches a config to "repository mode": its own `builds` key is then forbidden, and the runner reads the file with `git show <rev>:<path>` after the fetch, under the lock, and resolves it with the config's `defaults`. A broken file is handled like an unreachable repository: nothing builds, one notification when it starts and one when it ends, exit code 1. The path of the builds file starts every build when it changed since the build's artifact.

**Tech Stack:** Go, cobra, yaml.v3, git CLI; tests on temporary local repositories with `internal/testmods`.

**Spec:** `docs/superpowers/specs/2026-12-02-builds-from-repository-design.md`

## Global Constraints

- `make check` passes (gofmt, vet, golangci-lint with gocyclo ≤ 25, `go test -race`); no `//nolint:gocyclo`.
- Tests use no network and write only under `t.TempDir()`.
- Everything printed, logged or sent is English.
- The module protocol and the bundled modules do not change.
- No new state is required: the state directory can be deleted at any time; state files are written atomically.
- Infra mode (no `source.builds_file`) keeps its behaviour, except the `watch` default.
- `docs/` reflects every user-visible change; pages link by site route; `make docs-build` passes.
- Commits: `chg:` / `fix:` / `docs:`, lower case, imperative, no attribution trailers; linear history, rebase only.

## Review Focus

1. A builds file that is empty or holds only comments, or `builds: []`: zero builds, no error, exit 0 (Task 1 test).
2. `ignore: ["**/*.yaml"]` on a build while the builds file `.onebuilder.yaml` changed: the build still runs (Task 2 test).
3. The builds file stays broken over several new commits and over a `--dry-run`: exactly one failure notification, the dry run writes no memory (Task 4 test).
4. `--build api` while another enabled build of the file has an unknown module: nothing builds, the memory is not cleared, no "recovered" notification (Task 4 test).
5. A build removed from the file while its cache and failure files remain in the state directory: the run ignores them and succeeds (Task 4 test).

---

### Task 1: config — `source.builds_file`, parsing a builds file, `watch` default

**Files:**
- Modify: `internal/config/types.go`, `internal/config/load.go`, `internal/config/config.go`
- Test: `internal/config/config_test.go`

**Interfaces:**
- Produces:
  - `Source.BuildsFile string` (`yaml:"builds_file"`), cleaned slash path relative to the repository root, `""` when unset.
  - `func (c *Config) ParseBuilds(data []byte) ([]Build, error)` — strict decode of a document whose only key is `builds`; applies `c.Defaults`, `${VAR}`; rejects duplicate names; empty input gives no builds.
  - `func (c *Config) WithBuilds(builds []Build) *Config` — a shallow copy of the config with these builds.
  - `Build.Watch` is empty when the build sets no `watch` (no more default from `dir`).

- [ ] **Step 1: failing tests** in `config_test.go`:
  - `TestBuildsFile`: a config with `source.builds_file: ./ci/../.onebuilder.yaml` and no `builds` loads, `cfg.Source.BuildsFile == ".onebuilder.yaml"`, `len(cfg.Builds) == 0`.
  - `TestBuildsFileErrors`: `builds_file: /abs`, `builds_file: ../x` → error containing `source.builds_file`; `builds_file` together with `builds: []` or with a build → error containing `cannot be set together with source.builds_file`.
  - `TestParseBuilds`: defaults of the config apply (`defaults.fail_attempts: 7` → `FailAttempts == 7`); `${VAR}` in `params` expands; unknown top-level key `name: x` → error containing `field name not found`; duplicate names → error; `""`, `"# nothing\n"`, `"builds: []\n"` → zero builds, nil error.
  - `TestWatchDefault`: a build with `dir: services/api` and no `watch` has `len(Watch) == 0`.
  - Fix existing tests that assert the old default.
- [ ] **Step 2:** `go test ./internal/config/` fails.
- [ ] **Step 3:** implement. `Load` and `ParseBuilds` share one helper that turns `[]rawBuild` into `[]Build`; `Load` rejects a non-nil `builds` when `BuildsFile != ""`; the path check reuses `cleanDir`'s rule. Remove the `watch` default from `override`.
- [ ] **Step 4:** `go test ./internal/config/` passes.
- [ ] **Step 5:** commit `chg: read builds from a file given by source.builds_file`.

### Task 2: plan — empty `watch` covers everything, a path that always starts a build

**Files:**
- Modify: `internal/plan/match.go`, `internal/plan/plan.go`, `internal/runner/build.go` (the call)
- Test: `internal/plan/plan_test.go`

**Interfaces:**
- Produces:
  - `Match(watch, ignore []string, file string) bool`: with empty `watch` every path not covered by `ignore` matches.
  - `Decide(art, rev, hasCommit, changed, watch, ignore []string, always string) (Decision, error)`: a changed path equal to `always` (when not `""`) counts regardless of `watch` and `ignore`.

- [ ] **Step 1: failing tests**: `Match(nil, nil, "a/b.go")` true; `Match(nil, []string{"**/*.md"}, "README.md")` false; `Decide` with changed `[".onebuilder.yaml"]`, `watch: ["services/api/"]`, `ignore: ["**/*.yaml"]`, `always: ".onebuilder.yaml"` → `Build` true, `Reason == "changed: .onebuilder.yaml"`; same with `always: ""` → `Build` false.
- [ ] **Step 2:** fails. **Step 3:** implement; runner passes `""` for now. **Step 4:** `go test ./internal/plan/ ./internal/runner/` passes.
- [ ] **Step 5:** commit `chg: build on every new commit when a build has no watch`.

### Task 3: source, state, notify — the pieces the runner needs

**Files:**
- Modify: `internal/source/source.go`, `internal/state/state.go`, `internal/notify/text.go`
- Test: `internal/source/source_test.go`, `internal/state/state_test.go`, `internal/notify/text_test.go`

**Interfaces:**
- Produces:
  - `func (r *Repo) File(ctx context.Context, rev, path string) ([]byte, error)` — the content of the file in the commit; `source.ErrNoFile` (wrapped) when the commit has no such file.
  - `func (s *Store) BuildsFailed() *Since`, `SetBuildsFailed(msg string, now time.Time) (first bool, err error)`, `ClearBuildsFailed() (*Since, error)`.
  - `notify.BuildsFileFailed(cfg, file, rev, errText string) Message` — level error, title `BUILDS FILE FAILED <cfg>`, text `file: <file>\nrevision: <short rev>\nerror: <one line>\nnothing is built until the file is fixed`.
  - `notify.BuildsFileRecovered(cfg, file string, since, now time.Time) Message` — level ok, title `BUILDS FILE RECOVERED <cfg>`.

- [ ] **Step 1: failing tests**: `File` returns the content at an older commit after the file changed; a missing path gives `errors.Is(err, source.ErrNoFile)`; an invalid rev is an error. State: first/second `SetBuildsFailed`, `ClearBuildsFailed` returns the record, independent of `SourceFailed`. Notify: exact title and text.
- [ ] **Step 2:** fails. **Step 3:** implement. **Step 4:** passes.
- [ ] **Step 5:** commit `chg: add reading a file of a commit and the memory of a broken builds file`.

### Task 4: runner — repository mode and `--rebuild`

**Files:**
- Modify: `internal/runner/runner.go`, `internal/runner/build.go`, `internal/runner/result.go`
- Create: `internal/runner/repobuilds.go`
- Test: `internal/runner/runner_test.go` (or a new `repobuilds_test.go`)

**Interfaces:**
- Consumes: Task 1–3.
- Produces:
  - `Options.Rebuild bool` — every enabled build is forced; reason `forced by --rebuild`.
  - `ConfigResult.BuildsError string` (`json:"builds_error,omitempty"`).
  - `Runner.Run` in repository mode: lock → sync → read and parse the file → find modules and check `params` of every enabled build and of the builds named in `Options.Only` → pick the targets → build. Infra mode keeps its order.
  - An unknown name in `Options.Only` in repository mode: error `there is no build "x" in <file> at <short rev>`; the memory of a broken file is not touched.

- [ ] **Step 1: failing tests** (repository with a builds file, the fake module of `internal/testmods`):
  - a build listed in the file is built; a commit that adds a second build builds only the new one when the file… no: the file changed, so both build — assert both `built`.
  - a commit that changes only the builds file rebuilds a build whose `watch` does not cover it, reason `changed: <file>`; the next run skips.
  - a build without `watch` and with `dir: services/api` builds after a commit that touches only `README.md`.
  - broken file (bad YAML; missing file; unknown module; `params` rejected by the schema): `BuildsError` set, `Revision` set, no builds, one failure notification; a second run and a run on a new still-broken commit send nothing; `DryRun` writes no memory; after the fix one `BUILDS FILE RECOVERED`.
  - Review Focus 4 and 5.
  - `Rebuild`: an up-to-date enabled build is built again with reason `forced by --rebuild`, a disabled one is not; works in infra mode.
- [ ] **Step 2:** fails. **Step 3:** implement; keep `Run` under the complexity limit by moving repository mode into `repobuilds.go`. **Step 4:** `go test -race ./internal/runner/` passes.
- [ ] **Step 5:** commit `chg: read the builds from the fetched commit, add forcing every build`.

### Task 5: output and CLI

**Files:**
- Modify: `internal/output/output.go`, `internal/cli/run.go`, `internal/cli/validate.go`, `internal/cli/status.go`
- Test: `internal/output/output_test.go`, `internal/cli/*_test.go`

**Interfaces:**
- Consumes: `ConfigResult.BuildsError`, `Options.Rebuild`.
- Produces: flag `--rebuild` of `run` and of the root command; exit code 1 for `BuildsError`; text row `FAILED  <config>  builds: <error>`.

- [ ] **Step 1: failing tests**: `ExitCode` is 1 with `BuildsError`; the text row; `--rebuild --build x` is a usage error (`--rebuild cannot be used with --build`); `--build api` on a repository-mode config passes `selectBuilds`; `validate` on a repository-mode config prints `<file>: ok, builds are read from <builds_file> in the repository (checked by "onebuilder status")`; `status` shows the builds error and exits 1.
- [ ] **Step 2:** fails. **Step 3:** implement. **Step 4:** `go test -race ./...` passes.
- [ ] **Step 5:** commit `chg: add --rebuild and report a broken builds file`.

### Task 6: documentation

**Files:**
- Modify: `docs/configuration.md`, `docs/how-it-decides.md`, `docs/notifications.md`, `docs/output-and-exit-codes.md`, `docs/getting-started.md` if it describes `watch`, `AGENTS.md` only if a rule changed (none expected)

- [ ] **Step 1:** document `source.builds_file` with a section "Builds in the repository" (format, what is allowed, trust, broken file, `validate`/`status`), the new `watch` rule and how to get the old one (`watch: [<dir>/]`), `--rebuild`, the two notifications, `builds_error` and the exit code.
- [ ] **Step 2:** `make check && make docs-build` pass (the config package has a test that reads the docs).
- [ ] **Step 3:** commit `docs: describe builds in the repository and --rebuild`.
