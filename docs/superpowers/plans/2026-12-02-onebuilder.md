# onebuilder Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** A cron-driven CLI that fetches a git repository, decides per build whether watched paths changed since the last published artifact, runs tests, has a module build and publish the next version, and reports through onenotify.

**Architecture:** A Go core (`onebuilder`) owns locking, the clone, the decision, tests, version numbering, failure memory and notifications. An artifact type is a module: a separate executable `onebuilder-<name>` speaking JSON on stdin/stdout (`describe`, `current`, `build`). Two modules ship: `docker` and `command`. Version and built revision live only in the artifact; the state directory is disposable.

**Tech Stack:** Go 1.26, cobra, yaml.v3, santhosh-tekuri/jsonschema v6, bmatcuk/doublestar v4; the `git`, `docker` and `onenotify` programs at run time.

**Spec:** `docs/superpowers/specs/2026-12-02-onebuilder-design.md` (Russian). Read it first; this plan does not repeat its tables.

## Global Constraints

- Go module path `github.com/alekzonder/onebuilder`; layout and tooling as in `~/github/alekzonder/onenotify` (the "sibling"). Where a task says "copy from the sibling", copy the file and its test, replace `onenotify` with `onebuilder`, then adapt.
- `make check` must pass at the end of every task: gofmt, `go vet`, golangci-lint (gocyclo ≤ 25, never raised, no `//nolint:gocyclo`), `go test -race ./...`.
- Tests never use the network and never write outside `t.TempDir()`. git is tested on local temporary repositories (`file` transport), docker and onenotify with fake executables put first in `PATH`.
- Commit style `chg: …` / `fix: …` / `docs: …`, lower case, imperative. No attribution trailers, no merge commits.
- Everything the program prints, logs or sends is English.
- Unknown config keys are errors. State files are written atomically (temp file + rename).
- Exit codes: `0` ok / nothing to do / locked; `1` a build failed, gave up or is blocked, or the source failed; `2` onebuilder could not work.
- A module never decides whether to build, keeps no state, sends no notifications.

## Review Focus

1. **A second run while a build is in progress**: must print `LOCKED` and exit 0 without touching the clone. Test in Task 9 (`TestRunLocked`).
2. **History rewritten (force push) so the artifact's revision is not in the clone**: must build, not crash on `git diff`. Test in Task 6 (`TestDecideUnknownRevision`) and Task 5 (`TestHasCommit`).
3. **Registry down right after a commit**: must be `BLOCKED`, not count toward `fail_attempts`, notify once and once on recovery. Test in Task 9 (`TestRunBlockedNotifiesOnce`).
4. **A broken commit under a 5-minute timer**: exactly two error notifications (first failure, gave up), then silence until a new commit. Test in Task 9 (`TestRunGivesUp`).
5. **onenotify missing or exiting 2**: the build result and exit code are unchanged; a warning is logged. Test in Task 8 (`TestSendMissingProgram`) and Task 9 (`TestRunNotifyFailureDoesNotFailBuild`).

---

## File Structure

| Path | Responsibility |
|---|---|
| `cmd/onebuilder/main.go` | `os.Exit(cli.Execute(...))` |
| `cmd/onebuilder-docker/{main,docker,current,build}.go` | docker module |
| `cmd/onebuilder-command/{main,command}.go` | command module |
| `pkg/module/{protocol,run}.go` | protocol types, SDK |
| `internal/fsutil`, `internal/units`, `internal/logging`, `internal/schema`, `internal/version` | copied from the sibling |
| `internal/config/{types,load,config}.go` | config types, loading, defaults, validation |
| `internal/source/source.go` | clone, fetch, checkout, diff |
| `internal/plan/{match,plan}.go` | watch/ignore matching, decision, next version |
| `internal/state/{lock,state}.go` | lock, cache, failure memory |
| `internal/modules/{modules,exec}.go` | discovery, running module processes |
| `internal/notify/{text,send}.go` | notification texts, calling onenotify |
| `internal/runner/{runner,build,result}.go` | one run |
| `internal/output/output.go` | text/JSON report, exit code |
| `internal/rotate/{logs,builds}.go` | `logrotate` |
| `internal/cli/*.go` | cobra commands |
| `internal/testmods/` | builds module executables for tests, incl. `fakemod` |
| `examples/`, `docs/`, `README.md`, `AGENTS.md` | documentation |

---

### Task 1: Scaffold and shared packages

**Files:**
- Create: `go.mod`, `Makefile`, `.golangci.yml`, `.gitignore`, `AGENTS.md`
- Create (copied): `internal/fsutil/*`, `internal/units/*`, `internal/logging/*`, `internal/schema/*`, `internal/version/version.go`

**Interfaces:**
- Produces: `fsutil.WriteFileAtomic(path string, data []byte, perm os.FileMode) error`; `units.ParseBytes(s) (float64, error)`, `units.ParseDuration(s) (float64, error)` (seconds); `logging.Setup(file, level, format string, stderr io.Writer, stderrLevel string) (*slog.Logger, io.Closer, error)`; `schema.Compile(raw json.RawMessage) (*Schema, error)`, `(*Schema).Validate(params json.RawMessage) error`; `version.Version` (string var, default `dev`).

- [ ] **Step 1:** `go mod init github.com/alekzonder/onebuilder` (go 1.26.5); copy `Makefile`, `.golangci.yml`, `.gitignore` from the sibling. In the Makefile drop the targets `docs-build`, `docs`, `release-assets` and the `PLATFORMS` variable; `MODULES` is derived from `cmd/onebuilder-*`.
- [ ] **Step 2:** Write `AGENTS.md`: the sibling's "Commits and merges" and "Before you finish" sections without the Blume paragraphs; the repository map from the File Structure table above; design rules: the module never decides, the protocol is versioned, version and revision live only in the artifact, state files are atomic and disposable.
- [ ] **Step 3:** Copy the five packages with their tests; fix import paths.
- [ ] **Step 4:** Run `go mod tidy && make check`. Expected: all pass (lint installs `bin/golangci-lint` on first run).
- [ ] **Step 5:** Commit `chg: add the project skeleton and shared packages`.

### Task 2: Module protocol and SDK

**Files:**
- Create: `pkg/module/protocol.go`, `pkg/module/run.go`
- Test: `pkg/module/run_test.go`

**Interfaces:**
- Produces:

```go
const ProtocolVersion = 1

type Description struct {
	Protocol     int             `json:"protocol"`
	Name         string          `json:"name"`
	Version      string          `json:"version"`
	Description  string          `json:"description"`
	ParamsSchema json.RawMessage `json:"params_schema,omitempty"`
}
type Artifact struct {
	Version  string `json:"version"`
	Revision string `json:"revision,omitempty"`
	Ref      string `json:"ref,omitempty"`
	Digest   string `json:"digest,omitempty"`
}
type Error struct {
	Message     string `json:"message"`
	Conflict    bool   `json:"conflict,omitempty"`
	NextVersion string `json:"next_version,omitempty"`
}
type CurrentRequest struct {
	Protocol  int             `json:"protocol"`
	Config    string          `json:"config"`
	Build     string          `json:"build"`
	Params    json.RawMessage `json:"params"`
	Dir       string          `json:"dir"`        // absolute work dir, may not be checked out yet
	SourceDir string          `json:"source_dir"`
	TimeoutMS int64           `json:"timeout_ms"`
}
type CurrentResponse struct {
	Artifact *Artifact `json:"artifact"`
	Error    *Error    `json:"error"`
}
type BuildRequest struct {
	Protocol  int             `json:"protocol"`
	Config    string          `json:"config"`
	Build     string          `json:"build"`
	Params    json.RawMessage `json:"params"`
	Version   string          `json:"version"`
	Revision  string          `json:"revision"`
	SourceDir string          `json:"source_dir"`
	Dir       string          `json:"dir"`
	TimeoutMS int64           `json:"timeout_ms"`
}
type BuildResponse struct {
	Published bool      `json:"published"`
	Artifact  *Artifact `json:"artifact"`
	Error     *Error    `json:"error"`
}

type Module struct {
	Description Description
	Current     func(ctx context.Context, req CurrentRequest) (*Artifact, error)
	Build       func(ctx context.Context, req BuildRequest, log io.Writer) (*Artifact, error)
}
func Main(m Module)
func Run(m Module, args []string, stdin io.Reader, stdout, stderr io.Writer) int
func DecodeParams(raw json.RawMessage, v any) error       // strict: unknown keys are errors
func Conflict(message, nextVersion string) error          // Build returns it for a taken version
```

`dir` and `source_dir` in `CurrentRequest` extend the spec's example (the spec allows extra keys); the `command` module needs a working directory for its `current` command.

- [ ] **Step 1: Write the failing tests** in `run_test.go`, each calling `Run` with buffers:
  - `TestDescribe`: stdout decodes to a `Description` with `Protocol == 1` filled in by the SDK, exit 0.
  - `TestCurrentNone`: `Current` returns `(nil, nil)` → `{"artifact":null,"error":null}`.
  - `TestCurrentError`: `Current` returns an error → `error.message` set, exit 0.
  - `TestBuildPublished`: `Build` returns an artifact → `published:true`; what `Build` wrote to `log` is on stderr, not stdout.
  - `TestBuildConflict`: `Build` returns `Conflict("tag 13 already exists","57")` → `published:false`, `error.conflict:true`, `error.next_version:"57"`.
  - `TestBuildTimeout`: `timeout_ms: 50` and a `Build` that waits on `ctx.Done()` → an error response mentioning the timeout.
  - `TestBadInvocation`: no args, unknown subcommand, invalid JSON on stdin → exit 2, usage or error on stderr, nothing on stdout.
- [ ] **Step 2:** Run `go test ./pkg/module/`. Expected: FAIL, undefined symbols.
- [ ] **Step 3:** Implement, modelled on the sibling's `pkg/module/run.go`. The context passed to `Current`/`Build` carries `timeout_ms` and is cancelled on SIGINT/SIGTERM.
- [ ] **Step 4:** Run `go test -race ./pkg/module/`. Expected: PASS.
- [ ] **Step 5:** Commit `chg: add the module protocol and sdk`.

### Task 3: Finding and running modules

**Files:**
- Create: `internal/modules/modules.go`, `internal/modules/exec.go`, `internal/testmods/testmods.go`, `internal/testmods/fakemod/main.go`
- Test: `internal/modules/modules_test.go`

**Interfaces:**
- Consumes: `pkg/module` types.
- Produces:

```go
type Info struct { module.Description; Path string }
func (i *Info) Compatible() bool
func (i *Info) CompatError() error
func List(ctx context.Context, dir string) (infos []*Info, errs []error)
func Load(ctx context.Context, dir, name string) (*Info, error)
func Current(ctx context.Context, info *Info, req module.CurrentRequest, timeout time.Duration, stderr io.Writer) (*module.CurrentResponse, error)
func Build(ctx context.Context, info *Info, req module.BuildRequest, timeout time.Duration, stderr io.Writer) (*module.BuildResponse, error)
var ErrInterrupted error
// testmods
func BuildFake() (dir string, err error)          // dir holds onebuilder-fake
func Build(names ...string) (dir string, err error) // real bundled modules
```

An `error` from `Current`/`Build` means the module itself misbehaved (non-zero exit, invalid JSON, timeout, `published:false` without a message). `stderr` receives the module's stderr as it is produced.

`fakemod` is driven by its params so later tasks can script it: `{"dir": "<path>"}` names a directory where it reads `current.json` (the `CurrentResponse` to give; absent → `artifact:null`) and `build.json` (optional `BuildResponse` override), and on a published build writes `current.json` with the request's version and revision and appends `"<version> <revision>\n"` to `builds.log`. Further params: `"fail": "exit"|"garbage"|"hang"`, `"conflict_until": "N"` (versions below N are conflicts without `next_version`), `"log": "text"` written to stderr during build.

- [ ] **Step 1: Write the failing tests**: `TestListFindsFake`, `TestLoadMissing` (error names the directory), `TestCurrentRoundTrip`, `TestBuildStreamsStderr`, `TestBuildExitCode` (`module "fake" failed with exit code 3`), `TestBuildGarbage` (`returned invalid JSON`), `TestBuildTimeout` (`timed out after`), `TestBuildNotPublishedWithoutReason`.
- [ ] **Step 2:** Run `go test ./internal/modules/`. Expected: FAIL.
- [ ] **Step 3:** Copy `modules.go`, `exec.go` and `testmods` from the sibling; replace `Send` with `Current` and `Build`; write `fakemod`.
- [ ] **Step 4:** Run `go test -race ./internal/modules/`. Expected: PASS.
- [ ] **Step 5:** Commit `chg: find and run modules`.

### Task 4: Config

**Files:**
- Create: `internal/config/types.go`, `internal/config/load.go`, `internal/config/config.go`
- Test: `internal/config/config_test.go`
- Create: `examples/myapp.yaml` (the spec's full reference, with comments in English)

**Interfaces:**
- Produces:

```go
type Config struct {
	File     string          // absolute path of the file it was loaded from
	Name     string
	Log      Log             // Level, Dir, Format string; Rotate Rotate{MaxSize int64; Keep int; MaxAge time.Duration; Compress bool}
	Paths    Paths           // Modules, State string
	Source   Source          // URL, Ref, Dir, SSHKey string; Timeout time.Duration
	Notify   Notify          // Enabled bool; Command, Config string; On, Channels, Tags []string
	Defaults Defaults        // Timeout, TestTimeout time.Duration; FailAttempts int
	Builds   []Build
}
type Build struct {
	Name, Module, Dir, Test string
	Enabled                 bool
	Watch, Ignore           []string
	Env                     map[string]string
	Timeout, TestTimeout    time.Duration
	FailAttempts            int
	KeepTestFiles           bool
	NotifyOutput            bool
	Params                  json.RawMessage // ${VAR} already replaced
}
func (c *Config) StateDir() string    // <paths.state>/<name>
func (c *Config) SourceDir() string   // source.dir or <StateDir>/src
func (c *Config) LogFile() string     // <log.dir>/<name>/onebuilder.log
func (c *Config) BuildsLogDir() string // <log.dir>/<name>/builds
func (c *Config) Build(name string) *Build
func (c *Config) Notifies(event string) bool // "success" | "failure", false when !Enabled

func Load(file string) (*Config, error)
func Discover(path string) ([]string, error) // "" → default dir; a file → itself; a dir → sorted *.yaml
func DefaultDir() string // /etc/onebuilder for root, $HOME/.config/onebuilder otherwise
```

All fields are resolved after `Load`: defaults applied, per-build values inherited from `defaults`, relative paths made absolute against the config's directory, `watch` defaulted to `[<dir>/]` (or `["**"]` when `dir` is `.`).

Validation errors (each has a test): missing `name`, `source.url`, a build's `name` or `module`; names not matching `[a-z0-9][a-z0-9_.-]*` (module: `[a-z0-9][a-z0-9_-]*`); duplicate build names; `dir` absolute or containing `..`; unknown key anywhere; `notify.on` value other than `success`/`failure`; `defaults.version.strategy` other than `increment`; `fail_attempts < 1`; non-positive timeouts; an unset `${VAR}` in `params`, `env` or `source.url` (the error names the variable, never a value); `$${X}` yields a literal `${X}`.

- [ ] **Step 1: Write the failing tests**: `TestLoadDefaultsRoot`/`TestLoadDefaultsUser` (paths per the spec, switch by an overridable `isRoot`/`homeDir` package var as the sibling does), `TestLoadFull` (every key of `examples/myapp.yaml` lands in the struct; `GOFLAGS` env kept), `TestBuildInheritsDefaults`, `TestWatchDefaultsToDir`, `TestExpandEnv`, one table test `TestInvalid` over the list above, `TestDiscover` (dir sorted, file, missing dir → empty list and no error for the default dir, error for an explicit path).
- [ ] **Step 2:** Run `go test ./internal/config/`. Expected: FAIL.
- [ ] **Step 3:** Implement, following the sibling's `config` package for strict decoding, units and default paths.
- [ ] **Step 4:** Run `go test -race ./internal/config/`. Expected: PASS.
- [ ] **Step 5:** Commit `chg: load and validate configs`.

### Task 5: Source (git)

**Files:**
- Create: `internal/source/source.go`
- Test: `internal/source/source_test.go`

**Interfaces:**
- Produces:

```go
type Repo struct { URL, Ref, Dir, SSHKey string; Timeout time.Duration }
func (r *Repo) Sync(ctx context.Context) (rev string, err error) // clone --no-checkout if missing, set-url, fetch --force origin <ref>; rev = FETCH_HEAD^{commit}
func (r *Repo) HasCommit(ctx context.Context, rev string) bool
func (r *Repo) Changed(ctx context.Context, from, to string) ([]string, error) // git diff --no-renames --name-only
func (r *Repo) Checkout(ctx context.Context, rev string) error // checkout --force --detach, clean -fdx
func (r *Repo) Subject(ctx context.Context, rev string) string  // first line of the commit message, "" on error
func Short(rev string) string // first 7 characters
```

git runs with `GIT_TERMINAL_PROMPT=0`, `-c safe.directory=*`, and when `SSHKey` is set `GIT_SSH_COMMAND="ssh -o IdentitiesOnly=yes -o StrictHostKeyChecking=accept-new -i <key>"`. Errors carry git's stderr, one line.

- [ ] **Step 1: Write the failing tests** with a helper that creates an upstream repository in `t.TempDir()` and commits files: `TestSyncClonesThenFetches` (second commit is seen), `TestSyncAfterForcePush`, `TestSyncReplacesBrokenClone` (Dir exists without `.git`), `TestSyncUnknownRef` (error), `TestHasCommit` (true; false for a made-up id and for an id only the rewritten-away history had after `gc`-free check — use a random 40-hex id), `TestChangedListsRenameAsBoth`, `TestCheckoutCleansUntracked`, `TestSubject`.
- [ ] **Step 2:** Run `go test ./internal/source/`. Expected: FAIL.
- [ ] **Step 3:** Implement with `os/exec`.
- [ ] **Step 4:** Run `go test -race ./internal/source/`. Expected: PASS.
- [ ] **Step 5:** Commit `chg: sync the clone and read diffs`.

### Task 6: Plan (decision and version)

**Files:**
- Create: `internal/plan/match.go`, `internal/plan/plan.go`
- Test: `internal/plan/plan_test.go`

**Interfaces:**
- Consumes: `module.Artifact`.
- Produces:

```go
func Validate(patterns []string) error
func Match(watch, ignore []string, path string) bool
func NextVersion(current string) string // "12"→"13"; "", "abc", "0", "-1", "1.2" → "1"
func After(version string) string       // the number after a conflicting one: "13"→"14"

type Decision struct { Build bool; Reason string }
func Decide(art *module.Artifact, rev string, hasCommit func(string) bool, changed func(from string) ([]string, error), watch, ignore []string) (Decision, error)
```

Matching (doublestar v4, paths relative to the repository root): a pattern ending in `/` matches everything below it; a pattern without glob characters matches that exact path and everything below it; otherwise `doublestar.Match`. `ignore` uses the same rules and wins.

`Decide` reasons, verbatim: `no artifact yet`, `the artifact has no revision`, `revision <short> of the artifact is not in the repository`, `changed: <first path>` (plus ` and N more`), and for skips `already built from <short>`, `no changes in watched paths`.

- [ ] **Step 1: Write the failing tests**: table `TestMatch` (`services/api/` vs `services/api/main.go` yes, vs `services/apix/a` no; `libs` vs `libs/x/y.go` yes; `**/*.md` ignore beats watch; `**` matches all; `*.go` does not match `a/b.go`), `TestValidateBadPattern`, table `TestNextVersion`, `TestDecideNoArtifact`, `TestDecideNoRevision`, `TestDecideUnknownRevision`, `TestDecideSameRevision`, `TestDecideChanged`, `TestDecideOnlyIgnoredChanged`, `TestDecideDiffError`.
- [ ] **Step 2:** Run `go test ./internal/plan/`. Expected: FAIL.
- [ ] **Step 3:** Implement. `config.Load` calls `plan.Validate` on `watch` and `ignore` (add the call and a config test `TestInvalidPattern`).
- [ ] **Step 4:** Run `go test -race ./internal/plan/ ./internal/config/`. Expected: PASS.
- [ ] **Step 5:** Commit `chg: decide what to build and number versions`.

### Task 7: State

**Files:**
- Create: `internal/state/lock.go`, `internal/state/state.go`
- Test: `internal/state/state_test.go`

**Interfaces:**
- Produces:

```go
var ErrLocked error
func Lock(ctx context.Context, dir string, wait time.Duration) (unlock func(), err error) // flock on <dir>/lock; wait 0 = do not wait; polls every 200ms

type Store struct{ Dir string }
type Failure struct { Revision string `json:"revision"`; Attempts int `json:"attempts"`; Stage string `json:"stage"`; At time.Time `json:"at"` }
type Since struct { Since time.Time `json:"since"`; Error string `json:"error"` }

func (s *Store) Cached(build string) string                 // cache/<build>, "" if none
func (s *Store) SetCached(build, rev string) error
func (s *Store) Failure(build string) *Failure               // failed/<build>.json, nil if none or unreadable
func (s *Store) AddFailure(build, rev, stage string, now time.Time) (*Failure, error) // attempts 1 for a new revision, +1 for the same
func (s *Store) ClearFailure(build string) error
func (s *Store) Blocked(build string) *Since                 // blocked/<build>.json
func (s *Store) SetBlocked(build, msg string, now time.Time) (first bool, err error)
func (s *Store) ClearBlocked(build string) (was *Since, err error)
func (s *Store) SourceFailed() *Since                        // failed/_source.json
func (s *Store) SetSourceFailed(msg string, now time.Time) (first bool, err error)
func (s *Store) ClearSourceFailed() (was *Since, err error)
```

Directories are created `0750`, files `0640`, written with `fsutil.WriteFileAtomic`. A corrupt state file reads as "none".

- [ ] **Step 1: Write the failing tests**: `TestLockExcludes` (second `Lock` on the same dir returns `ErrLocked`; after `unlock` it succeeds), `TestLockWaits` (released after 300ms, `wait` 2s → succeeds), `TestCacheRoundTrip`, `TestAddFailureCounts` (same rev: 1,2,3; new rev: back to 1), `TestClearFailure`, `TestBlockedFirstOnce` (`first` true then false; `ClearBlocked` returns the original `Since`, then nil), `TestSourceFailedFirstOnce`, `TestCorruptFileIsNone`.
- [ ] **Step 2:** Run `go test ./internal/state/`. Expected: FAIL.
- [ ] **Step 3:** Implement (`syscall.Flock` with `LOCK_EX|LOCK_NB`).
- [ ] **Step 4:** Run `go test -race ./internal/state/`. Expected: PASS.
- [ ] **Step 5:** Commit `chg: add the lock and the failure memory`.

### Task 8: Notifications

**Files:**
- Create: `internal/notify/text.go`, `internal/notify/send.go`
- Test: `internal/notify/notify_test.go`

**Interfaces:**
- Consumes: `config.Notify`.
- Produces:

```go
type Message struct { Level, Title, Text string }

type BuildInfo struct {
	Config, Build, Module  string
	Revision, Subject      string
	Version, Ref           string        // of the new artifact
	PrevVersion, PrevRevision string
	Took                   time.Duration
	Stage, Error, Output   string
	Attempt, Attempts      int
}
func Built(i BuildInfo) Message
func Failed(i BuildInfo) Message
func GaveUp(i BuildInfo) Message
func Blocked(cfg, build, module, errText string) Message
func Unblocked(cfg, build string, since time.Time, now time.Time) Message
func SourceFailed(cfg, url, ref, errText string) Message
func SourceRecovered(cfg string, since, now time.Time) Message
func Tail(output string, lines, chars int) string // last lines, "…" line on top when cut; ANSI escapes removed
func Took(d time.Duration) string                 // "45s", "2m 41s", "1h 12m"

type Sender struct { Notify config.Notify; Log *slog.Logger; Timeout time.Duration }
func (s *Sender) Send(ctx context.Context, m Message)
```

Titles are the spec's table verbatim (`BUILT myapp/api 13`, `BUILD FAILED myapp/api`, `BUILD GAVE UP myapp/api`, `BUILD BLOCKED myapp/api`, `BUILD UNBLOCKED myapp/api`, `SOURCE FAILED myapp`, `SOURCE RECOVERED myapp`). `Built` text is the spec's five lines (`previous:` omitted when there was none; `revision: <short> <subject>`). `Failed` text: `module:`, `revision:`, `stage:`, `attempt: N of M`, `error:`, then `output:` and `Tail(output, 30, 2000)` when output is non-empty. `GaveUp` is `Failed` plus a last line `not retried until a new commit, --retry or --build`. `Unblocked`/`SourceRecovered` text: `failed for: <Took> (since <UTC time>)`.

`Send` runs `<command> [-c <config>] send --title T --level L --text-file - [--tag t]... [--channel c]...` with the text on stdin and a 30s default timeout. Exit 0 or 1 is success. Anything else, or a program that cannot be started, is logged with `Log.Warn` and nothing more; `Send` never returns an error. It does nothing when `!Notify.Enabled`.

- [ ] **Step 1: Write the failing tests**: golden texts `TestBuiltText`, `TestBuiltTextFirstVersion`, `TestFailedText`, `TestGaveUpText`, `TestTailCuts`, `TestTailStripsANSI`, `TestTook`; with a fake `onenotify` shell script in `PATH` that records argv and stdin: `TestSendArgs` (flags above, tags and channels), `TestSendExitOneIsFine` (no warning), `TestSendExitTwoWarns`, `TestSendMissingProgram` (warning, no panic), `TestSendDisabled` (program not started).
- [ ] **Step 2:** Run `go test ./internal/notify/`. Expected: FAIL.
- [ ] **Step 3:** Implement.
- [ ] **Step 4:** Run `go test -race ./internal/notify/`. Expected: PASS.
- [ ] **Step 5:** Commit `chg: build and send notifications`.

### Task 9: Runner

**Files:**
- Create: `internal/runner/result.go`, `internal/runner/runner.go`, `internal/runner/build.go`
- Test: `internal/runner/runner_test.go`

**Interfaces:**
- Consumes: everything from Tasks 3–8.
- Produces:

```go
const (
	StatusBuilt   = "built"
	StatusSkipped = "skipped"
	StatusFailed  = "failed"
	StatusGaveUp  = "gave_up"
	StatusBlocked = "blocked"
	StatusWould   = "would_build" // --dry-run
)
type BuildResult struct {
	Config   string `json:"config"`
	Build    string `json:"build"`
	Module   string `json:"module"`
	Status   string `json:"status"`
	Version  string `json:"version,omitempty"`   // built: the new one; otherwise the current one
	Revision string `json:"revision,omitempty"`
	Ref      string `json:"ref,omitempty"`
	Reason   string `json:"reason,omitempty"`
	Stage    string `json:"stage,omitempty"`
	Error    string `json:"error,omitempty"`
	Output   string `json:"output,omitempty"`    // tail of the failed stage
	Attempt  int    `json:"attempt,omitempty"`
	Attempts int    `json:"attempts,omitempty"`
	DurationMS int64 `json:"duration_ms"`
	LogFile  string `json:"log_file,omitempty"`
}
type ConfigResult struct {
	Config      string        `json:"config"`
	Locked      bool          `json:"locked,omitempty"`
	Revision    string        `json:"revision,omitempty"`
	SourceError string        `json:"source_error,omitempty"`
	Builds      []BuildResult `json:"builds"`
}
type Options struct {
	Only   []string      // build names; forces them
	Retry  bool
	DryRun bool
	Wait   time.Duration
}
type Runner struct {
	Log    *slog.Logger
	Now    func() time.Time
	Notify func(ctx context.Context, m notify.Message) // nil → build a notify.Sender from the config
}
func (r *Runner) Run(ctx context.Context, cfg *config.Config, o Options) (*ConfigResult, error)
```

`Run` returns an error only for what exit code 2 means (a module that cannot be loaded or is incompatible, params that fail the module's schema, an unknown name in `Only`, state directory not writable, interruption). It follows the spec's "Один запуск" step by step; the points the spec leaves implicit:

- All modules of the enabled builds are loaded and their params validated before the lock is taken.
- A forced build (`Only`) skips the cache, the give-up check and the decision, but still calls `current` for the version; a `current` error still blocks it.
- `Retry` skips the give-up check only.
- A failure of `Checkout` is a failure of stage `checkout`, counted like `test`.
- The test command runs as `sh -c <test>` in its own process group, killed with the group on `test_timeout`; combined stdout+stderr goes to the build log file. Environment per the spec (`ONEBUILDER_CONFIG`, `ONEBUILDER_BUILD`, `ONEBUILDER_VERSION`, `ONEBUILDER_REVISION`, `ONEBUILDER_SOURCE`) plus the build's `env`; the module process gets the build's `env` too.
- After a passing test, `Checkout` again unless `keep_test_files`.
- Conflict loop: at most 10 `build` calls; the next version is `error.next_version` when it is a number greater than the one tried, else `plan.After`. Ten conflicts are a failure of stage `build` with the error `no free version found after 10 tries (last tried N)`.
- The build log file is `<BuildsLogDir>/<UTC YYYYMMDDTHHMMSSZ>-<build>.log`; `Output` is `notify.Tail` of the failed stage's part of it (30 lines, 2000 chars). With `notify_output: false` the notification gets no output; the result still has it.
- Notifications: `Built` on success when `Notifies("success")`. On failure when `Notifies("failure")`: `Failed` when `Attempt == 1`; `GaveUp` when `Attempt == Attempts && Attempts > 1`; nothing in between. A build whose revision already gave up reports `StatusGaveUp` with no notification. Blocked/unblocked and source failed/recovered follow `state`'s `first`/`was`, under `Notifies("failure")`.
- `DryRun`: sync, `current`, decision; no checkout, test, build, state writes or notifications. A build that would run reports `StatusWould` with the next version.
- A source failure sets `SourceError` and leaves `Builds` empty.
- A locked config returns `Locked: true` and nothing else.

- [ ] **Step 1: Write the failing tests.** A helper builds an upstream repo, a config with the `fake` module (params `dir` per build) and a `Runner` whose `Notify` appends to a slice. Tests:
  - `TestRunFirstBuild`: no artifact → `built`, version `1`, `builds.log` has `1 <rev>`, one `BUILT` message.
  - `TestRunSkipsUnchanged`: second run → `skipped`, the module is not called again (cache; assert by deleting `current.json` first and still getting `skipped`).
  - `TestRunBuildsOnWatchedChange` / `TestRunSkipsUnwatchedChange`: two builds watching different dirs; a commit in one → that one `built` version `2`, the other `skipped` with `no changes in watched paths`.
  - `TestRunTestFailure`: `test: exit 3` → `failed`, stage `test`, attempt `1 of 3`, output tail present, module `build` not called, one `BUILD FAILED`.
  - `TestRunGivesUp`: three runs on the same failing commit → messages are exactly `BUILD FAILED`, `BUILD GAVE UP`; a fourth run → `gave_up`, no message, test command not run; a new commit → tried again.
  - `TestRunRetry` / `TestRunOnlyForces`: after giving up, `Retry` runs it; `Only` builds an unchanged build to the next version.
  - `TestRunRecoversAfterFailure`: fix commit → `built`, failure file gone.
  - `TestRunCleansAfterTest`: `test: touch junk` and a fake module param recording whether `junk` exists in `dir` → absent; with `keep_test_files: true` → present.
  - `TestRunConflict`: `conflict_until: "5"` → version `5`; with `build.json` giving `next_version: "57"` once → version `57`.
  - `TestRunConflictLimit`: `conflict_until: "100"` → `failed` with `no free version found after 10 tries`.
  - `TestRunBlockedNotifiesOnce`: `current.json` with an error → `blocked` twice, one `BUILD BLOCKED`; no failure file; then a good `current.json` → one `BUILD UNBLOCKED` and the build proceeds.
  - `TestRunSourceFailure`: bad url → `SourceError`, one `SOURCE FAILED` over two runs, then `SOURCE RECOVERED`.
  - `TestRunLocked`: hold `state.Lock`, run → `Locked`, clone directory untouched.
  - `TestRunDryRun`: `would_build`, nothing in `builds.log`, no messages, no state files.
  - `TestRunUnknownRevision`: artifact revision is a random id → builds.
  - `TestRunModuleBroken`: `fail: "garbage"` → `failed`, stage `build`.
  - `TestRunNotifyFailureDoesNotFailBuild`: `Notify` nil, `notify.command` a script exiting 2 → `built`, a warning in the log.
  - `TestRunNotifyOff`: `notify.on: [failure]` → no `BUILT` message.
  - `TestRunUnknownOnly`, `TestRunMissingModule`, `TestRunBadParams` → error.
- [ ] **Step 2:** Run `go test ./internal/runner/`. Expected: FAIL.
- [ ] **Step 3:** Implement; keep each function under the complexity limit by splitting per stage (`current`, `decide`, `test`, `build`, `finish`).
- [ ] **Step 4:** Run `go test -race ./internal/runner/`. Expected: PASS.
- [ ] **Step 5:** Commit `chg: run the builds of a config`.

### Task 10: Output, CLI and the core binary

**Files:**
- Create: `internal/output/output.go`, `internal/cli/{root,run,validate,paths,status,module,logrotate,version,context}.go`, `internal/rotate/{logs,builds}.go`, `cmd/onebuilder/main.go`
- Test: `internal/output/output_test.go`, `internal/cli/cli_test.go`, `internal/rotate/rotate_test.go`

**Interfaces:**
- Consumes: `runner`, `config`, `modules`.
- Produces: `output.Write(w io.Writer, format string, results []*runner.ConfigResult) error`, `output.ExitCode(results) int`, `cli.Execute(args []string, stdin io.Reader, stdout, stderr io.Writer) int`, `rotate.Logs(file string, r config.Rotate, now time.Time) (bool, error)`, `rotate.Builds(dir string, maxAge time.Duration, now time.Time) (int, error)`.

Text output per the spec's example. Status words: `BUILT`, `SKIP`, `FAILED`, `GAVE UP`, `BLOCKED`, `WOULD BUILD`, `LOCKED` (`LOCKED   myapp  another run is in progress`), `SOURCE` (`FAILED   myapp  source: <error>`). A failed build is followed by up to 5 indented last lines of its output. Summary line: `N builds: A built, B skipped, C failed` (failed counts failed, gave up and blocked). JSON output: `{"configs": [ConfigResult...]}`.

Commands and flags are the spec's two tables. `onebuilder` with no subcommand is `run`. `run` with several configs runs them in file-name order; an error from one config (exit-2 class) is printed and the others still run; the exit code is the highest. `--build` accepts `<build>` when one config is in play and `<config>/<build>` otherwise. `validate` loads every config, loads each build's module, validates params, and warns (stderr, exit still 0) when `notify.enabled` and the program is not in `PATH`. `status` takes the lock, syncs, calls `current` and prints per build: version, artifact revision, head revision, `pending`/`up to date`, failure memory. `logrotate` rotates each config's log and removes build logs older than `log.rotate.max_age`.

- [ ] **Step 1: Write the failing tests**: `TestWriteText` (golden, all statuses), `TestWriteJSON`, `TestExitCode` table; CLI tests with fake modules and a local upstream repo: `TestRunDefaultCommand`, `TestRunExitCodes` (0 built, 1 failed, 2 bad config), `TestRunBuildFlagNeedsConfigName`, `TestRunLockedExitZero`, `TestValidateOK`, `TestValidateBadParams`, `TestValidateWarnsMissingOnenotify`, `TestPaths`, `TestStatus`, `TestModuleList`, `TestVersion`, `TestLogrotateRemovesOldBuildLogs`.
- [ ] **Step 2:** Run `go test ./internal/output/ ./internal/cli/ ./internal/rotate/`. Expected: FAIL.
- [ ] **Step 3:** Implement; copy `rotate/logs.go`, `cli/root.go`, `cli/context.go`, `cli/version.go`, `cli/logrotate.go`, `cli/paths.go` from the sibling as the starting point.
- [ ] **Step 4:** Run `make check && make build && dist/onebuilder version`. Expected: PASS, a version line.
- [ ] **Step 5:** Commit `chg: add the command line`.

### Task 11: Module `command`

**Files:**
- Create: `cmd/onebuilder-command/main.go`, `cmd/onebuilder-command/command.go`
- Test: `cmd/onebuilder-command/command_test.go`

**Interfaces:**
- Consumes: `pkg/module`.
- Params (schema, `additionalProperties: false`): `current` (string, required), `build` (string, required), `exists` (string).

Each command runs as `sh -c` in the request's `dir` (falling back to `source_dir` when `dir` does not exist yet, then to the process directory) with `VERSION`, `REVISION`, `SOURCE_DIR`, `CONFIG`, `BUILD` added to the environment. `current`: stdout `"<version> <revision>"` → artifact; empty stdout → none; non-zero exit → error with the last stderr line. `build`: if `exists` is set and exits 0 → `Conflict`; then run `build`, its stdout and stderr both go to the module log; non-zero → error `build command failed with exit code N`. On success the artifact is `{version, revision}`.

- [ ] **Step 1: Write the failing tests** through `module.Run`: `TestCurrentParses`, `TestCurrentEmptyIsNone`, `TestCurrentFails`, `TestBuildRunsInDirWithEnv` (command writes `$VERSION $REVISION` to a file in `dir`), `TestBuildFails`, `TestBuildConflict`, `TestBuildOutputGoesToLog`, `TestDescribeSchemaRejectsUnknownParam` (validate with `internal/schema`).
- [ ] **Step 2:** Run `go test ./cmd/onebuilder-command/`. Expected: FAIL.
- [ ] **Step 3:** Implement.
- [ ] **Step 4:** Add `TestEndToEndCommandModule` to `internal/cli/cli_test.go`: real `onebuilder-command` built by `testmods.Build("command")`, an "archive" build whose `build` runs `tar czf $OUT/app-$VERSION-$REVISION.tgz .` and whose `current` lists `$OUT`; two commits → `app-1-…` and `app-2-…` exist. Run `make check`. Expected: PASS.
- [ ] **Step 5:** Commit `chg: add the command module`.

### Task 12: Module `docker`

**Files:**
- Create: `cmd/onebuilder-docker/main.go`, `docker.go` (params, running the docker CLI), `current.go`, `build.go`
- Test: `cmd/onebuilder-docker/docker_test.go`, `cmd/onebuilder-docker/testdata/fakedocker.sh`

**Interfaces:**
- Consumes: `pkg/module`.
- Params per the spec's table; `image` must not contain a tag or digest (schema pattern plus a check).

All docker access goes through one `run(ctx, log, args...) (stdout string, err error)` that executes `docker` from `PATH`.

- **Reading labels.** Remote (`push: true`): `docker buildx imagetools inspect <ref> --format '{{json .Image}}'` and take `.config.Labels` (for a multi-platform image the output is a map keyed by platform: take the first entry in sorted key order). If that command is unavailable (`buildx` missing: stderr contains `is not a docker command` or `unknown flag`) fall back to `docker pull -q <ref>` + `docker image inspect --format '{{json .Config.Labels}}'`. Local (`push: false`): `docker image inspect` only. "No such tag" is recognised in stderr by `manifest unknown`, `not found`, `No such image` (case-insensitive) and means "none"; any other failure is an error.
- **Tag exists** (for the conflict check): remote `docker buildx imagetools inspect <ref>` (fallback `docker manifest inspect`), local `docker image inspect`.
- **`current`**: labels of `<image>:<latest_tag>` → `Artifact{Version: labels[version_label], Revision: labels[revision_label], Ref: "<image>:<version>"}`.
- **`build`**:
  1. If `<image>:<version>` exists, probe `version+1, +2, …` (at most 1000) and return `module.Conflict("tag N already exists", "<first free>")`.
  2. Default: `docker build --label … -f <dockerfile> -t <image>:<version> [--build-arg k=v]… [--target t] [--platform p] <context>`, run in `dir`, build args in sorted key order. With `command`: `sh -c <command>` in `dir` with `IMAGE`, `VERSION`, `REVISION`, `TAG`, `PLATFORM`, `LABELS`; afterwards `docker image inspect <tag>` must show both labels with the right values, else the error `the build command left no image <tag>` or `image <tag> lacks label <name>=<value>; pass $LABELS to docker build`.
  3. `push: true`: `docker push <image>:<version>`, digest parsed from the `digest: sha256:…` line; then for `latest_tag` last and `tags` before it: `docker tag`, `docker push`, compare digests, up to 5 tries one second apart (the wait is a package variable the tests set to zero); finally `docker image rm <image>:<version>` (errors ignored).
  4. `push: false`: `docker tag` for `tags` and `latest_tag`; digest is the image id.
  5. Return `Artifact{Version, Revision, Ref, Digest}`.

`fakedocker.sh` emulates the subcommands above against a directory given by `FAKE_DOCKER_DIR`: a file per tag in `local/` and `remote/` holding `<digest>\n<labels json>`, a `calls.log` of every argv, and knobs via files (`fail-push`, `no-buildx`, `registry-down`, `stale-latest-once`).

- [ ] **Step 1: Write the failing tests**: `TestCurrentNoTag` (none), `TestCurrentReadsLabels`, `TestCurrentCustomLabels` (`version_label: infra.version`), `TestCurrentRegistryDown` (error, not none), `TestCurrentFallsBackWithoutBuildx`, `TestCurrentLocal` (`push: false` never touches the remote), `TestBuildDefault` (argv of `docker build` has the three labels, `-f`, `-t`, context; push of the version then of latest; latest's remote digest equals the version's; local version tag removed), `TestBuildArgsTargetPlatform`, `TestBuildExtraTags`, `TestBuildConflictProbesUp` (tags 13..15 exist → `next_version: "16"`, nothing built), `TestBuildPushFails` (error, latest not moved), `TestBuildLatestRetry` (`stale-latest-once` → second try succeeds), `TestBuildNoPush`, `TestBuildCustomCommand`, `TestBuildCustomCommandMissingLabels`, `TestParamsRejectTaggedImage`.
- [ ] **Step 2:** Run `go test ./cmd/onebuilder-docker/`. Expected: FAIL.
- [ ] **Step 3:** Implement.
- [ ] **Step 4:** Run `make check`. Expected: PASS. Then, if a docker daemon is reachable (`docker info`), try by hand with `push: false`: a temp repo with a one-line Dockerfile, two commits, two runs → images `…:1`, `…:2`, `latest` labelled `2`; remove the images afterwards. Record the outcome in the commit body if it was skipped.
- [ ] **Step 5:** Commit `chg: add the docker module`.

### Task 13: Documentation and scheduling examples

**Files:**
- Create: `README.md`, `docs/getting-started.md`, `docs/configuration.md`, `docs/how-it-decides.md`, `docs/notifications.md`, `docs/output-and-exit-codes.md`, `docs/module-protocol.md`, `docs/modules/docker.md`, `docs/modules/command.md`, `docs/development.md`
- Create: `examples/systemd/onebuilder.service`, `examples/systemd/onebuilder.timer`, `examples/systemd/onebuilder-logrotate.{service,timer}`, `examples/cron/onebuilder`
- Test: `internal/cli/examples_test.go`

Docs are plain Markdown in English, written from the spec and from the program's real output (run the built binary to capture the console examples). The service is `Type=oneshot` running `onebuilder`; the timer `OnUnitActiveSec=5min`. `docs/how-it-decides.md` covers the decision, versions in labels, state that may be deleted, failure memory, blocked builds.

- [ ] **Step 1:** Write `TestExampleConfigLoads` (`examples/myapp.yaml` loads and its params pass the docker module's schema) and `TestDocsMentionEveryConfigKey` (every yaml key of the `config` types appears in `docs/configuration.md`).
- [ ] **Step 2:** Run it. Expected: FAIL (docs missing).
- [ ] **Step 3:** Write the docs and examples.
- [ ] **Step 4:** Run `make check`. Expected: PASS.
- [ ] **Step 5:** Commit `docs: describe onebuilder`.
