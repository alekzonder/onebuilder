# Run Report And Builds From A Directory Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** After a run onebuilder POSTs one JSON report of what became of every build of the config to `report.url`, and `--from <dir> --build <name>` builds from a working tree on disk, uncommitted changes included, marking the artifact `modified`.

**Architecture:** The module protocol gets an optional `modified` key (request and artifact), version 1 kept. A new package `internal/runreport` owns the report format, the memory of the last reported outcome per build, the queue of undelivered reports (one file `report.json` in the config's state directory) and the HTTP delivery; the runner composes a report at the end of a run, under the lock, when one is due, and flushes the queue. `--from` replaces fetch/checkout with a read-only look at a directory (`source.OpenWorkdir`) and runs the forced builds there without failure, cache or block memory.

**Tech Stack:** Go, cobra, yaml.v3, `net/http` + `crypto/x509`, git CLI; tests on temporary local repositories, `httptest` on loopback, the fake module of `internal/testmods`, fake `docker` in `PATH`.

**Spec:** `docs/superpowers/specs/2026-12-05-run-report-and-build-from-directory-design.md` (Russian, binding; items marked «решение автора дизайна» are decided).

## Global Constraints

- `make check` passes after every task (gofmt, vet, golangci-lint, `go test -race`); gocyclo ≤ 25, never raised, no `//nolint:gocyclo`: split functions (`Run`, `stages`, `validate` are near the limit).
- Every new behaviour has a test. Tests use no network except loopback (`httptest`) and write only under `t.TempDir()`; git on local temporary repositories; docker and onenotify via fake executables first in `PATH`.
- Everything printed, logged or sent is English.
- The word `onedeploy` and the notion of a release appear nowhere in onebuilder's code, comments, config keys, output or docs added by this plan.
- A build from a directory never runs `git checkout`, `clean`, `reset`, `fetch` (or anything else that writes) in that directory; the directory, `.git` included, stays byte-for-byte unchanged, untracked files included.
- The report never carries test or build output (`output`, `log_file` are left out).
- A failed delivery never changes the exit code and never makes `Run` return an error.
- Report contract, verbatim: top-level keys `format` (`1`), `config`, `revision`, `subject`, `source` (`repository` | `directory`), `complete`, `builds_error` (only when set), `builds`; build statuses `built`, `skipped`, `failed`, `gave_up`, `blocked`; build keys as in `-o json` minus `output` and `log_file`, plus `modified` (every `built` entry, `true`/`false`) and `"tests": "skipped"`.
- Config keys verbatim: `report.url`, `report.token_file`, `report.ca_file`, `report.timeout` (default `10s`). `${VAR}` in `report.url` is expanded like `source.url`; the URL and the token are never logged or printed.
- Protocol: `pkg/module.ProtocolVersion` stays `1`; `modified` is optional everywhere (`omitempty`); the docker label is `io.onebuilder.modified=true`; the command module gets `MODIFIED=1` and may print `modified` as a third word of `current`.
- At most 20 undelivered reports are kept (the newest); they are sent oldest first, then the new one; sending stops at the first failure.
- State files are written atomically with `internal/fsutil.WriteFileAtomic`; a missing or corrupt state file reads as empty; the state directory can still be deleted at any time.
- User-visible changes are documented in `docs/` in the same task; pages link by site route (`/configuration#report`), never by `.md` path; `make docs-build` passes whenever `docs/` changes.
- Commits: `chg:` / `fix:` / `docs:`, lower case, imperative, no `Co-Authored-By` or any other trailer; linear history, rebase only.

## Review Focus

1. `report.url` with a secret in it (`https://h/x?token=${T}`) and a receiver that cannot be reached: Go's `*url.Error` embeds the URL, so a naive `err.Error()` puts the secret in the log; the logged error must hold neither the URL nor the token (Task 4 test `TestDeliverErrorHidesURLAndToken`).
2. `git status` in the working tree refreshes a stale `.git/index` as a side effect; with a tracked file whose mtime changed but content did not, a `--from` run must still leave `.git/index` byte-identical (`--no-optional-locks`) (Task 6 test `TestOpenWorkdirLeavesTreeUntouched`, Task 7 test `TestFromLeavesDirectoryUntouched`).
3. A receiver that is down for many runs: one loud warning (WARN, stderr) on the first failure, quiet INFO after, no new report on runs where nothing changed, exit code and statuses unchanged, all queued reports delivered oldest first once it is back, and an INFO line that delivery works again (Task 5 test `TestReportReceiverDown`).
4. A receiver that answers `302` or takes longer than `report.timeout`: a redirect is not followed (it would re-send the bearer token elsewhere or turn the POST into a GET) and counts as not delivered; the timeout bounds the call (Task 4 tests `TestDeliverRedirectIsNotDelivered`, `TestDeliverTimeout`).
5. `--from .`, `--from ../work`, `--from` through a symlink, and `--from` a subdirectory of the tree: the first three work and the module gets the absolute root; the last is an error that names the root (Task 6 test `TestOpenWorkdirPaths`, Task 7 CLI test `TestRunFromSubdirectory`).

---

### Task 1: `modified` in the protocol, the SDK, both modules and the decision

**Files:**
- Modify: `pkg/module/protocol.go`, `cmd/onebuilder-docker/build.go`, `cmd/onebuilder-docker/current.go`, `cmd/onebuilder-docker/docker.go` (label constant), `cmd/onebuilder-command/command.go`, `internal/testmods/fakemod/main.go`, `internal/plan/plan.go`, `internal/runner/build.go` (pass the flag)
- Modify docs: `docs/module-protocol.md`, `docs/modules/docker.md`, `docs/modules/command.md`, `docs/how-it-decides.md`
- Test: `pkg/module/run_test.go`, `cmd/onebuilder-docker/docker_test.go`, `cmd/onebuilder-command/command_test.go`, `internal/plan/plan_test.go`, `internal/cli/cli_test.go`

**Interfaces:**
- Produces:
  - `module.Artifact.Modified bool` (`json:"modified,omitempty"`): the artifact was built from a tree with uncommitted changes.
  - `module.BuildRequest.Modified bool` (`json:"modified,omitempty"`): build this as a modified tree.
  - `const modifiedLabel = "io.onebuilder.modified"` in `cmd/onebuilder-docker`.
  - `run.modified bool` field in `internal/runner` (always `false` in this task), passed as `BuildRequest.Modified`.
  - `plan.Decide`: unchanged signature; when it skips and `art.Modified`, the reason gets the suffix ` (modified tree)`: `already built from a1b2c3d (modified tree)`, `no changes in watched paths (modified tree)`.
  - Fake module: `build` returns and stores `Artifact.Modified = req.Modified`; appends `"<version> <revision> modified\n"` to `builds.log` when modified (unchanged line otherwise).

- [ ] **Step 1: failing tests**
  - `pkg/module`: `TestBuildPassesModified`: a build request JSON with `"modified": true` reaches the handler as `req.Modified == true`; an artifact with `Modified: true` is written as `"modified":true`; with `false` the key is absent from the output.
  - docker: `TestBuildModifiedLabel`: `build` with `Modified: true` calls `docker build` with `--label io.onebuilder.modified=true` and returns `Artifact.Modified == true`; without it no such label (assert on the recorded calls). `TestBuildCustomCommandModified`: `$LABELS` contains the label and an image lacking it is rejected (`lacks label io.onebuilder.modified=true`). `TestCurrentReadsModified`: labels with `io.onebuilder.modified=true` → `Artifact.Modified == true`; without → `false`.
  - command: `TestBuildModifiedEnv`: the build command sees `MODIFIED=1` when `Modified`, `MODIFIED=` (empty) otherwise, even when the environment of the module has `MODIFIED=x`; returns `Artifact.Modified == req.Modified`. `TestCurrentModifiedWord`: `echo 12 9f8e7d6 modified` → `{Version:"12", Revision:"9f8e7d6", Modified:true}`; `echo 12 9f8e7d6 other` → error containing `third word must be "modified"`; four words → error.
  - plan: `TestDecideModifiedReason`: `art{Revision: rev, Modified: true}` → `Reason == "already built from <short> (modified tree)"`, `Build == false`; with no watched change → `"no changes in watched paths (modified tree)"`; a build decision keeps its reason unchanged.
  - cli: `TestStatusShowsModifiedTree`: the fake registry's `current.json` holds an artifact with the current commit and `"modified": true`; `onebuilder status` prints a line containing `(modified tree)`.
- [ ] **Step 2:** `go test ./pkg/... ./cmd/... ./internal/plan/ ./internal/cli/` fails.
- [ ] **Step 3:** implement. Docker: `labels()` appends `{modifiedLabel, "true"}` only when `req.Modified`; `currentArtifact` sets `Modified: labels[modifiedLabel] == "true"`. Command: always append `MODIFIED=1` or `MODIFIED=` to the build env; `current` accepts 3 words when the third is exactly `modified`; update the error text for other counts to `expected "<version> <revision> [modified]" or nothing`.
- [ ] **Step 4:** docs: `module-protocol` (`modified` in the `build` request and in the artifact of `build`/`current`; a module that publishes `modified` must report it from `current`; an old module ignores it; protocol stays `1` under "Compatibility"); `modules/docker` (the label, in "What a build does" and "The current version"); `modules/command` (`MODIFIED`, the third word, in `current` and `build`); `how-it-decides` (the two skip reasons with ` (modified tree)` in the table).
- [ ] **Step 5:** `make check && make docs-build` pass.
- [ ] **Step 6:** commit `chg: add the modified mark to the module protocol and the bundled modules`.

### Task 2: `--no-test`

**Files:**
- Modify: `internal/runner/result.go`, `internal/runner/build.go`, `internal/notify/text.go`, `internal/output/output.go`, `internal/cli/run.go`
- Modify docs: `docs/output-and-exit-codes.md`, `docs/notifications.md`, `docs/how-it-decides.md`, `docs/getting-started.md` ("Day to day")
- Test: `internal/runner/runner_test.go`, `internal/notify/notify_test.go`, `internal/output/output_test.go`, `internal/cli/cli_test.go`

**Interfaces:**
- Produces:
  - `runner.Options.NoTest bool`.
  - `const runner.TestsSkipped = "skipped"`; `BuildResult.Tests string` (`json:"tests,omitempty"`), set to `TestsSkipped` on a `built` result when `NoTest` and the build has a `test` command (a build without tests skipped nothing and gets no key).
  - `notify.BuildInfo.TestsSkipped bool`; `notify.Built` adds the line `tests: skipped (--no-test)` right before `took:`.
  - Text output of a built row: `(<module>, <took>, tests skipped)` instead of `(<module>, <took>)`.
  - Flag `--no-test` on `run` and on the root command: `skip the tests of the builds named by --build`. Without `--build`: error `--no-test needs --build: tests are skipped only for builds named on the command line`.
  - The build log gets `# test: skipped (--no-test)` instead of running the command.

- [ ] **Step 1: failing tests**
  - runner `TestRunNoTest`: build `api` with `test: "exit 1"`, `Options{Only: []string{"api"}, NoTest: true}` → `Status == built`, `Tests == "skipped"`; the BUILT message text contains `tests: skipped (--no-test)`. Same build without `test` → `Tests == ""`.
  - notify `TestBuiltTextTestsSkipped`: exact text with the line before `took:`.
  - output `TestWriteTextTestsSkipped`: the row ends with `(docker, 2m 41s, tests skipped)`; `-o json` carries `"tests": "skipped"`.
  - cli `TestRunNoTestNeedsBuild`: `--no-test` alone → exit 2, stderr contains `--no-test needs --build`; `--build api --no-test` → exit 0.
- [ ] **Step 2:** fails. **Step 3:** implement (`job.testsSkipped bool` set in `test()`, copied in `built()`). **Step 4:** docs: the flag in "Day to day" and in `how-it-decides` next to `--build`; the `tests` key in the JSON key table; the line in "A published version" of `notifications`.
- [ ] **Step 5:** `make check && make docs-build` pass.
- [ ] **Step 6:** commit `chg: add --no-test to skip the tests of the named builds`.

### Task 3: `internal/runreport` — the format, the memory and the queue

**Files:**
- Create: `internal/runreport/report.go`, `internal/runreport/memory.go`
- Modify: `AGENTS.md` (repository map row `internal/runreport` | the run report: its format, the memory of reported outcomes, the queue of undelivered reports, delivery)
- Test: `internal/runreport/report_test.go`, `internal/runreport/memory_test.go`

**Interfaces:**
- Produces (package `runreport`, no import of `runner`):
  - `const Format = 1`; `const SourceRepository = "repository"`, `SourceDirectory = "directory"`.
  - `type Report struct { Format int "format"; Config string "config"; Revision string "revision"; Subject string "subject"; Source string "source"; Complete bool "complete"; BuildsError string "builds_error,omitempty"; Builds []Build "builds" }` (JSON tags as quoted; `Builds` is marshalled as `[]` when empty).
  - `type Build struct` with JSON keys, in this order: `config`, `build`, `module`, `status`, `version,omitempty`, `revision,omitempty`, `ref,omitempty`, `reason,omitempty`, `stage,omitempty`, `error,omitempty`, `attempt,omitempty`, `attempts,omitempty`, `duration_ms`, `modified,omitempty` (`*bool`), `tests,omitempty`.
  - Outcome classes: `const ClassOK = "ok"`, `ClassFailed = "failed"`, `ClassGaveUp = "gave_up"`, `ClassBlocked = "blocked"`; `func Class(status string) string` maps `built`, `skipped` → `ok`, `failed`, `gave_up`, `blocked` → themselves.
  - `const FileName = "report.json"`, `const MaxPending = 20`.
  - `type Memory struct { Outcomes map[string]string "outcomes"; BuildsError bool "builds_error"; FailingSince *time.Time "failing_since,omitempty"; Pending []json.RawMessage "pending" }`.
  - `func Load(dir string) *Memory` — reads `<dir>/report.json`; missing or corrupt → empty memory, never nil.
  - `func (m *Memory) Save(dir string) error` — `fsutil.WriteFileAtomic(<dir>/report.json, …, 0o640)`.
  - `func (m *Memory) Due(r *Report) bool` — true when a build of `r` is `built`; or `Class(status)` differs from `m.Outcomes[build]` (a build missing from the memory differs); or, for `Source == SourceRepository` only, `(r.BuildsError != "") != m.BuildsError`.
  - `func (m *Memory) Remember(r *Report)` — `Complete`: `Outcomes` becomes exactly the classes of `r.Builds` (empty when `builds_error`); otherwise only the builds of `r` are merged in. `BuildsError` is updated only for `SourceRepository`.
  - `func (m *Memory) Queue(body []byte) (dropped int)` — appends; keeps the newest `MaxPending`.
  - `func (m *Memory) Flush(send func(body []byte) error) (delivered int, err error)` — sends `Pending` oldest first, removes each delivered one, stops at and returns the first error.

- [ ] **Step 1: failing tests**
  - `TestReportJSON`: the spec's example (three builds: built with `modified: false`, failed with stage/error/attempt/attempts, skipped with reason) marshals to JSON whose top-level keys are exactly `format, config, revision, subject, source, complete, builds` and whose per-build keys are those given (`builds_error` absent); a report with `BuildsError` and no builds has `"builds":[]` and `"builds_error"`.
  - `TestClass`: the five statuses.
  - `TestDue`: table — empty memory + skipped → true; memory `api:ok` + skipped → false; + built → true; `api:failed` + failed (attempt 2) → false; `api:failed` + gave_up → true; `api:ok` + blocked → true; memory `BuildsError: false` + repository report with `builds_error` → true; same with `SourceDirectory` → false.
  - `TestRemember`: complete report `{api}` over memory `{api, web}` → `{api}`; partial report `{api}` over `{api:failed, web:failed}` → `{api:ok, web:failed}`; a directory report leaves `BuildsError` alone.
  - `TestQueueKeepsNewest`: 23 queued → 20 kept, the first three dropped, `dropped` sums to 3.
  - `TestFlush`: three pending, `send` fails on the second → `delivered == 1`, the error returned, two left, the first left is the one that failed; all succeed → empty, order of `send` calls oldest first; bodies are sent byte-for-byte as queued.
  - `TestLoadSave`: round trip; file mode `0640`; garbage in `report.json` → empty memory; missing dir → empty memory.
- [ ] **Step 2:** `go test ./internal/runreport/` fails. **Step 3:** implement. **Step 4:** passes.
- [ ] **Step 5:** `make check` passes.
- [ ] **Step 6:** commit `chg: add the format, the memory and the queue of the run report`.

### Task 4: the `report` config section and delivery

**Files:**
- Modify: `internal/config/types.go`, `internal/config/load.go`, `internal/config/config.go` (default)
- Create: `internal/runreport/deliver.go`
- Modify docs: `docs/configuration.md` (full reference + section `## report`), `examples/myapp.yaml`
- Test: `internal/config/config_test.go`, `internal/runreport/deliver_test.go`

**Interfaces:**
- Consumes: package `runreport` (Task 3).
- Produces:
  - `config.Report struct { URL string "url"; TokenFile string "token_file"; CAFile string "ca_file"; Timeout Duration "timeout" }`, `Config.Report Report` (`yaml:"report"`); default `Timeout` 10s; `TokenFile`, `CAFile` resolved against the config's directory.
  - `func (c *Config) validateReport() error`, called from `validate`. Errors (none prints the URL):
    - `report.url must be an http:// or https:// URL with a host`
    - `report.token_file and report.ca_file need report.url`
    - `report.token_file: the token would be sent in clear text; use https in report.url, or a loopback address` (http and a host that is not `localhost` or a loopback IP)
    - `report.timeout must be positive`
    - `${VAR}` errors as for `source.url`, prefixed `report.url: `.
  - `type runreport.Target struct { URL, TokenFile, CAFile string; Timeout time.Duration }`.
  - `func runreport.Deliver(ctx context.Context, t Target, body []byte) error` — `POST t.URL`, `Content-Type: application/json`, `Authorization: Bearer <token>` when `TokenFile` (read at each call, surrounding whitespace trimmed), `User-Agent: onebuilder/<version.Version>`; `CAFile` certificates trusted in addition to the system roots; redirects not followed; any `2xx` → nil. Errors:
    - `cannot read report.token_file: <os error>`, `report.token_file is empty`
    - `cannot read report.ca_file: <os error>`, `report.ca_file holds no PEM certificate`
    - `no answer within <timeout>`
    - `cannot reach the receiver: <cause>` — the cause is `(*url.Error).Err`, never the URL
    - `the receiver answered <resp.Status>` for every other status, 3xx included.

- [ ] **Step 1: failing tests**
  - config `TestReport`: defaults (`URL == ""`, `Timeout == 10s`); `url: ${REPORT_URL}` expands; relative `token_file` becomes absolute against the config dir; every error above (assert substrings; assert the error does not contain the URL's path or query); `http://127.0.0.1:8080/x` and `http://localhost/x` with a token load; `http://deploy.example/x` with a token fails; without a token loads.
  - `TestDocsMentionEveryConfigKey` keeps passing (it forces `report:`, `token_file:`, `ca_file:` into `docs/configuration.md` and `examples/myapp.yaml`); `TestExampleConfigsLoad` keeps passing (use an `https://` URL in the example).
  - deliver (`httptest` on loopback): `TestDeliverPosts` (method, path as given, content type, body byte-for-byte, bearer header, no header without `TokenFile`, token file `"secret\n"` → `Bearer secret`); `TestDeliverStatus` (`204` → nil; `500` → `the receiver answered 500 Internal Server Error`); `TestDeliverRedirectIsNotDelivered` (`302` → error, the redirect target never hit); `TestDeliverTimeout` (handler sleeps past `Timeout: 100ms` → `no answer within 100ms`); `TestDeliverCA` (`httptest.NewTLSServer`, its certificate PEM-written to `t.TempDir()` as `CAFile` → nil; without `CAFile` → error); `TestDeliverErrorHidesURLAndToken` (URL `http://127.0.0.1:<closed port>/p?token=s3cr3t` with token file `t0ken` → error contains neither `s3cr3t` nor `t0ken` nor `/p`); missing token file → `cannot read report.token_file`.
- [ ] **Step 2:** fails. **Step 3:** implement. **Step 4:** docs: `report` in the full reference and in `examples/myapp.yaml` (commented explanation, `https://` URL); section `## report` in `configuration.md` with each key, the clear-text token rule, the 600 mode of the token file, and a link to `/output-and-exit-codes#run-report` (the section arrives in Task 5; until then the link checker must pass, so add the target heading `## Run report` with a one-line stub in `output-and-exit-codes.md` now).
- [ ] **Step 5:** `make check && make docs-build` pass.
- [ ] **Step 6:** commit `chg: add the report config section and the delivery of a report`.

### Task 5: composing and delivering the report in a run

**Files:**
- Modify: `internal/runner/runner.go`, `internal/runner/build.go`, `internal/runner/result.go`, `internal/runner/repobuilds.go`
- Create: `internal/runner/report.go`
- Modify docs: `docs/output-and-exit-codes.md` (`## Run report`, JSON key `modified`), `docs/how-it-decides.md` (`## The run report`, `report.json` in the State table)
- Test: `internal/runner/report_test.go`

**Interfaces:**
- Consumes: `runreport.*` (Tasks 3, 4), `config.Report` (Task 4), `BuildResult.Tests` (Task 2).
- Produces:
  - `BuildResult.Modified *bool` (`json:"modified,omitempty"`), set on every `built` result to `run.modified` (false in repository runs); so `-o json` carries `"modified": false` on built builds.
  - `run.subject string`, filled once after a successful sync with `repo.Subject(ctx, rev)`; `info4notify` uses it instead of calling git per notification.
  - `func (b BuildResult) reportBuild() runreport.Build` — every field but `Output`, `LogFile`.
  - `func (x *run) composeReport(res *ConfigResult) *runreport.Report` — `Source` = `SourceRepository` (Task 7 makes it `SourceDirectory` for `--from` runs), `Complete` = `len(x.opts.Only) == 0`, `Revision` = `res.Revision`, `Subject` = `x.subject`, `BuildsError` = `res.BuildsError`.
  - `func (x *run) finish(ctx context.Context, res *ConfigResult, runErr error)` — called on every return of `Run` after the lock is taken (deferred before `unlock`). Does nothing when `DryRun`, `cfg.Report.URL == ""` or `ctx.Err() != nil`. When `runErr == nil && res.SourceError == ""`: compose; if `mem.Due(r)` then `mem.Remember(r)` and `mem.Queue(json)`. Then `mem.Flush` with `runreport.Deliver`, then `mem.Save`. Never returns an error.
  - Log lines (attribute `config` on all):
    - delivered: INFO `run report delivered` (`revision`)
    - first failure (`FailingSince == nil`, then set to now): WARN `run report not delivered` (`error`, `waiting` = queued count)
    - later failures: INFO with the same message
    - first success after failures: INFO `run reports delivered again` (`delivered`), `FailingSince` cleared
    - queue overflow: WARN `oldest undelivered run reports dropped` (`dropped`)
    - `Save` failure: WARN `cannot save the run report state` (`error`).

- [ ] **Step 1: failing tests** (`report_test.go`; an `httptest` receiver records bodies and answers a settable status; config gets `report: { url: <srv.URL>/r }` through `env.extra`)
  - `TestReportBuildKeysMatchJSONOutput`: by reflection, the JSON keys of `BuildResult` minus `output`, `log_file` equal the JSON keys of `runreport.Build`; `runreport.Class` of each of `StatusBuilt…StatusBlocked` is not `""`.
  - `TestReportFirstRun`: two builds, first run → exactly one POST; body: `format 1`, `config "app"`, `revision` = upstream HEAD, `subject` = its message, `source "repository"`, `complete true`, both builds `built` with `"modified": false`, no `output`/`log_file` key anywhere in the body.
  - `TestReportOnlyWhenSomethingChanged`: second run, no new commit → no POST; commit outside `watch` (built → skipped) → no POST; failing test commit → POST with `failed`; same commit again (attempt 2) → no POST; gave up → POST; fix → POST.
  - `TestReportPartial`: `Only: [api]` → `complete false`, only `api` in `builds`; a following full run where nothing builds and `web` stays ok → no POST.
  - `TestReportBuildsError` (repository mode): broken builds file → POST with `builds_error` and `"builds": []`; next run, still broken → no POST; fixed → POST.
  - `TestReportReceiverDown` (Review Focus 3): receiver answers 503; run 1 (builds) → one attempt, `Run` error nil, status `built`, log has one `level=WARN msg="run report not delivered"`; run 2 on a new commit → one attempt (stops at the oldest), the log has an INFO line and still one WARN; receiver back to 200, run 3 on a new commit → three POSTs whose `revision`s are commit 1, 2, 3 in that order, `report.json` has no pending entry, INFO `run reports delivered again`.
  - `TestReportNotComposed`: `DryRun` → no POST and no `report.json`; a locked config → nothing; with one report queued (receiver 503) and then an unreachable `source.url` and the receiver back → the queued report is POSTed and no new one; no `report.url` → no `report.json`.
  - `TestReportNoTest`: `Only: [api], NoTest: true` with a test command → the built entry has `"tests": "skipped"`.
- [ ] **Step 2:** `go test ./internal/runner/` fails. **Step 3:** implement; keep `Run` under the complexity limit (the deferred `finish`, no new branches in `Run` itself). **Step 4:** passes.
- [ ] **Step 5:** docs: `## Run report` in `output-and-exit-codes.md` — the request (`POST`, headers), the full example of the spec, the table of top-level keys, the build keys (link to the JSON key table), when a report is made (something built, or an outcome class / `builds_error` changed against the last report made; `--build` compares and updates only its builds; none with `--dry-run`, in `status`, when locked, when the repository cannot be fetched), delivery (`2xx`, queue of 20, oldest first, stops at the first failure, under the lock at the end of the run, also on runs that cannot fetch), exit code never affected, and that the report never carries output; `modified` in the JSON key table; in `how-it-decides` `## The run report` (short, links to the section) and the row `report.json` | the outcomes last reported, the reports not delivered yet | one extra or one lost report.
- [ ] **Step 6:** `make check && make docs-build` pass.
- [ ] **Step 7:** commit `chg: send a report of the run to report.url`.

### Task 6: `source.OpenWorkdir` — a read-only look at a working tree

**Files:**
- Create: `internal/source/workdir.go`
- Test: `internal/source/workdir_test.go`

**Interfaces:**
- Produces:
  - `type Workdir struct { Root, Revision, Subject string; Modified bool }` — `Root` absolute with symlinks resolved, `Revision` the full id of `HEAD`, `Subject` its first line, `Modified` true when `git status --porcelain` prints anything (untracked non-ignored files count).
  - `func OpenWorkdir(ctx context.Context, dir string, timeout time.Duration) (*Workdir, error)`. It runs only `git --no-optional-locks -c safe.directory=* <cmd>` with `rev-parse --show-toplevel`, `rev-parse --verify HEAD^{commit}`, `log -1 --format=%s HEAD`, `status --porcelain`; nothing else (reuse `Repo.git` with a `Repo{Timeout: timeout}` whose args are prefixed, or a sibling helper). Errors:
    - `cannot use <dir>: <os error>` (missing, not a directory)
    - `<dir> is not in a git working tree`
    - `<dir> is not the root of its git working tree (the root is <root>)`
    - `<dir> has no commits`

- [ ] **Step 1: failing tests** (a local repository made by the test, env `GIT_CONFIG_GLOBAL=/dev/null`)
  - `TestOpenWorkdirClean`: `Revision` = HEAD, `Subject` = message, `Modified == false`.
  - `TestOpenWorkdirModified`: a changed tracked file → true; a staged change → true; an untracked file → true; only an ignored file (listed in `.gitignore`, committed) → false.
  - `TestOpenWorkdirPaths` (Review Focus 5): a relative path (`t.Chdir` into the parent, `"work"`), and a symlink to the tree → `Root` equals `filepath.EvalSymlinks` of the tree; a subdirectory → error containing `is not the root` and the root; a plain temp dir → `is not in a git working tree`; a fresh `git init` → `has no commits`; a missing path → `cannot use`.
  - `TestOpenWorkdirLeavesTreeUntouched` (Review Focus 2): make the index stale (`os.Chtimes` on a tracked file, content unchanged), add an untracked file; snapshot every file under the tree, `.git` included (path → mode + bytes); `OpenWorkdir`; snapshot again; equal.
- [ ] **Step 2:** fails. **Step 3:** implement. **Step 4:** `go test -race ./internal/source/` passes.
- [ ] **Step 5:** `make check` passes.
- [ ] **Step 6:** commit `chg: read the commit and the state of a working tree without changing it`.

### Task 7: `--from <dir>`

**Files:**
- Modify: `internal/runner/runner.go`, `internal/runner/build.go`, `internal/runner/result.go`, `internal/runner/repobuilds.go`, `internal/runner/report.go`, `internal/state/state.go`, `internal/notify/text.go`, `internal/output/output.go`, `internal/cli/run.go`, `internal/cli/root.go` (help text)
- Create: `internal/runner/from.go`
- Modify docs: `docs/getting-started.md`, `docs/how-it-decides.md`, `docs/notifications.md`, `docs/output-and-exit-codes.md`
- Test: `internal/runner/from_test.go`, `internal/state/state_test.go`, `internal/notify/notify_test.go`, `internal/output/output_test.go`, `internal/cli/from_test.go`

**Interfaces:**
- Consumes: `source.OpenWorkdir` (Task 6), `run.modified`, `run.subject`, `BuildResult.Modified`, `composeReport` (Tasks 1, 5), `Options.NoTest` (Task 2).
- Produces:
  - `runner.Options.From string` — absolute path of the directory; requires `Only`.
  - `run.srcDir string` — `cfg.SourceDir()` normally, `Workdir.Root` with `From`; used for `job.dir()`, `SourceDir` of both module requests and `ONEBUILDER_SOURCE`.
  - `func (x *run) fromDir(ctx context.Context) ([]*config.Build, error)` in `from.go`, called by `Run` before the lock: `OpenWorkdir(ctx, From, cfg.Source.Timeout)`; sets `x.rev`, `x.subject`, `x.modified`, `x.srcDir`; builds from the config, or with `source.builds_file` from `<root>/<builds_file>` read from disk (`os.ReadFile`), parsed with `ParseBuilds`, every enabled build's module and params checked as in repository mode, then `targets` and `loadDisabled`. Errors (exit 2, no lock, no report): `there is no <builds_file> in <root>`, `<root>/<builds_file>: <cause>`, `there is no build "x" in <root>/<builds_file>`.
  - In a `From` run: no `Sync`, no `Checkout` (before or after tests), no read or write of failure memory, cache-to-skip, blocked memory, source/builds-file memory; notifications only `BUILT` and `BUILD FAILED` (`notify.Failed`, never `GaveUp`, `Blocked`, `Unblocked`, `BuildsFile*`). A `current` error gives `Status failed`, `Stage "current"`, `BUILD FAILED`. A failure sets no `Attempt`/`Attempts`.
  - `func (s *state.Store) ClearCached(build string) error` — a published `From` build removes the cache entry of that build, so the next normal run asks the module (see the note below). This and `report.json` are the only state a `From` run writes.
  - `notify.BuildInfo.SourceDir string`, `Modified bool`; `notify.Built` adds `source: <dir>` or `source: <dir> (modified tree)` right after the revision line when `SourceDir != ""`; `failureLines` omits the `attempt:` line when `Attempts == 0`.
  - Text output: a built row with `Modified` true shows `a1b2c3d (modified tree)  (docker, 1m 12s)`.
  - Flag `--from <dir>`: `build from this directory as it is on disk, uncommitted changes included; needs --build`. CLI errors (exit 2): `--from needs --build: name the builds to build from the directory`; `--from cannot be used with --rebuild, --retry or --dry-run`; `--from builds one config at a time; the --build values name several`. `--no-test` stays allowed with `--from`. The path is made absolute with `filepath.Abs`. Add the example `onebuilder -c /etc/onebuilder/myapp.yaml --build api --from .`.
  - Report of a `From` run: `source "directory"`, `complete false`, `revision`/`subject` of the directory's HEAD; the memory compares and updates only its builds (Task 3 already does so for non-complete reports; `BuildsError` untouched for directory reports).

  Note on the cache: the spec says a `--from` run does not touch the cache, but also that the next normal run shows `already built from a1b2c3d (modified tree)` and rebuilds when the artifact's commit is not in the repository. The cache usually holds the branch head and would skip the build before the module is asked, defeating both; removing the one entry is what deleting state already allows, so it is the chosen reading.

- [ ] **Step 1: failing tests** (runner: the work tree is `git clone` of the upstream into `e.root/work`, plus edits)
  - `TestFromBuildsDirtyTree`: an uncommitted change and an untracked file `services/api/new.txt`; spec `api` with `params: {probe: "new.txt"}`; the upstream URL broken (proves no fetch); `Options{Only: [api], From: work}` → `built`, version `1`, `Revision` = HEAD of work, `*Modified == true`; fake `builds.log` = `1 <rev> modified`; fake `probe` = `present`; titles exactly `BUILT app/api 1`, its text contains `source: <work> (modified tree)`; `cfg.SourceDir()` does not exist; the state dir holds only `lock` (and `report.json` when a URL is set).
  - `TestFromLeavesDirectoryUntouched` (Review Focus 2): test command `true`, a stale index (`os.Chtimes`), untracked and ignored files; snapshot of `work` incl. `.git` before and after a `From` run → equal.
  - `TestFromNextRunSkipsModifiedArtifact`: normal run (cache set at HEAD), `From` run with work at the same HEAD plus a change, normal run → `api` `skipped`, `Reason == "already built from <short> (modified tree)"`.
  - `TestFromUnpushedCommitRebuilds`: a local commit in work; `From`; normal run → `built`, reason `revision <short> of the artifact is not in the repository`.
  - `TestFromFailureLeavesNoMemory`: `test: "exit 1"` → `failed`, stage `test`, `Attempt == 0`; title `BUILD FAILED app/api` without an `attempt:` line; no `failed/` dir. Fake `current.json` with an error → `failed`, stage `current`, `BUILD FAILED`, no `blocked/` dir. Existing failure memory that would make `api` give up is left as it was.
  - `TestFromBuildsFileOnDisk` (repository mode): the builds file in work has an uncommitted build `worker` → `Only: [worker], From: work` builds it; a broken file on disk → `Run` returns an error mentioning `<work>/.onebuilder.yaml`, no `lock` file created, no POST.
  - `TestFromReport`: with `report.url` → one POST, `source "directory"`, `complete false`, `revision` = work HEAD, the build has `"modified": true`.
  - state `TestClearCached`; notify `TestBuiltTextFromDirectory`, `TestFailedTextWithoutAttempts`; output `TestWriteTextModifiedTree`.
  - cli `from_test.go`: `TestRunFromNeedsBuild`, `TestRunFromConflicts` (each of `--rebuild`, `--retry`, `--dry-run`), `TestRunFromOneConfig` (two configs, `--build a/api --build b/api --from .`), `TestRunFromSubdirectory` (exit 2, stderr names the root), `TestRunFromText` (exit 0, stdout line matches `BUILT\s+myapp/api\s+1\s+[0-9a-f]{7} \(modified tree\)\s+\(fake, `), `TestRunFromNoTest` (`--build api --from <dir> --no-test` builds without running a failing test).
- [ ] **Step 2:** `go test ./internal/...` fails. **Step 3:** implement; branch on `x.opts.From != ""` through small helpers (e.g. `x.remembers() bool` = not `DryRun` and not `From`) so `stages`, `current`, `built`, `fail` stay under the complexity limit. **Step 4:** `go test -race ./internal/...` passes.
- [ ] **Step 5:** docs: `getting-started` — a section `## When the pipeline is broken` with the spec's console example, the requirements (the host with the config, docker, the registry login), that nothing in the directory is changed, how the mark is seen and that the next commit touching the build's paths replaces the manual build; the flag in "Day to day". `how-it-decides` — `## Builds from a directory` (HEAD and subject, `modified` when `git status --porcelain` is not empty, `source.ref` ignored, builds file from disk, next free version, same lock and `--wait`, no failure/blocked memory, the cache entry removed, which notifications, what the next normal run does). `notifications` — the `source:` line and the attempt line left out. `output-and-exit-codes` — the text row with `(modified tree)`, `"source": "directory"` in the report section, exit code 2 for an unusable directory or builds file.
- [ ] **Step 6:** `make check && make docs-build` pass; `git diff $(git merge-base main HEAD) -U0 -- . ':!docs/superpowers' | grep '^+' | grep -iE 'onedeploy|releas'` prints nothing.
- [ ] **Step 7:** commit `chg: build from a directory with --from`.

---

## Self-review

- **Spec coverage:** report config, `${VAR}`, token rules, timeout default → Task 4; request format, keys, statuses → Tasks 3, 5; when a report is composed, class comparison, `--build`/`--from` partial memory, `complete` replacement, no report for dry run / status / locked / fetch failure → Tasks 3, 5, 7; delivery, `2xx`, loud/quiet warning, queue of 20, oldest first, stop on failure, also on fetch failure and `--from`, exit code untouched → Tasks 4, 5, 7; `--from` rules (needs `--build`, one config, conflicts, root check, HEAD/subject, `git status --porcelain`, `source.ref` ignored, module paths, no clone use, builds file from disk, tests, version, lock/`--wait`, no state, notifications, broken file → exit 2 no report, `source: directory`) → Tasks 6, 7; next normal run → Tasks 1, 7; protocol `modified`, version 1, docker label, command `MODIFIED` and third word → Task 1; mark visible in output, skip reason, `-o json`, report, `status`, `BUILT` → Tasks 1, 5, 7; `--no-test` → Task 2; docs pages and `examples/` → Tasks 1, 2, 4, 5, 7.
- **Type consistency:** `Options.NoTest`, `Options.From`, `BuildResult.Tests`/`Modified`, `run.modified`/`subject`/`srcDir`, `runreport.Memory` methods, `runreport.Deliver(ctx, Target, []byte)`, `source.OpenWorkdir(ctx, dir, timeout)`, `state.Store.ClearCached(build)` are named the same in every task that uses them.
- **Review Focus:** each of the five lines has a named test in its owning task.
