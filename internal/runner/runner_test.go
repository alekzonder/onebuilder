package runner

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/alekzonder/onebuilder/internal/config"
	"github.com/alekzonder/onebuilder/internal/notify"
	"github.com/alekzonder/onebuilder/internal/state"
	"github.com/alekzonder/onebuilder/internal/testmods"
)

var modDir string

func TestMain(m *testing.M) {
	dir, err := testmods.BuildFake()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	modDir = dir
	code := m.Run()
	_ = os.RemoveAll(dir)
	os.Exit(code)
}

// spec describes one build of the test config.
type spec struct {
	name   string
	dir    string            // the build's dir in the repository
	yaml   string            // more keys of the build, one per line
	params map[string]string // more params of the fake module
}

// env is an upstream repository, a config and what a run left behind.
type env struct {
	t      *testing.T
	root   string
	up     string
	specs  []spec
	extra  string // more root keys of the config
	notify string // the notify block; empty: the default
	url    string
	msgs   []notify.Message
	log    bytes.Buffer
	now    time.Time
	direct bool // true: leave Runner.Notify nil, so onenotify is called
	inRepo bool // true: the builds are in buildsFile of the repository
}

func newEnv(t *testing.T, specs ...spec) *env {
	t.Helper()
	e := &env{t: t, root: t.TempDir(), specs: specs, now: time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)}
	e.up = filepath.Join(e.root, "upstream")
	e.url = e.up
	if err := os.MkdirAll(e.up, 0o755); err != nil {
		t.Fatal(err)
	}
	e.git("init", "-q", "-b", "main")
	return e
}

func (e *env) git(args ...string) string {
	e.t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = e.up
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com",
		"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com",
		"GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null")
	out, err := cmd.CombinedOutput()
	if err != nil {
		e.t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func (e *env) commit(msg string, files map[string]string) string {
	e.t.Helper()
	for name, content := range files {
		path := filepath.Join(e.up, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			e.t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o755); err != nil {
			e.t.Fatal(err)
		}
	}
	e.git("add", "-A")
	e.git("commit", "-q", "--allow-empty", "-m", msg)
	return e.git("rev-parse", "HEAD")
}

// fake is the directory that stands for the registry of a build.
func (e *env) fake(build string) string {
	dir := filepath.Join(e.root, "registry", build)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		e.t.Fatal(err)
	}
	return dir
}

func (e *env) fakeFile(build, name string) string {
	data, err := os.ReadFile(filepath.Join(e.fake(build), name))
	if err != nil {
		return ""
	}
	return string(data)
}

func (e *env) setFake(build, name, content string) {
	e.t.Helper()
	if err := os.WriteFile(filepath.Join(e.fake(build), name), []byte(content), 0o644); err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) stateDir() string { return filepath.Join(e.root, "state", "app") }

func (e *env) config() *config.Config {
	e.t.Helper()
	var b strings.Builder
	fmt.Fprintf(&b, "name: app\nsource: { url: %q", e.url)
	if e.inRepo {
		fmt.Fprintf(&b, ", builds_file: %s", buildsFile)
	}
	b.WriteString(" }\n")
	fmt.Fprintf(&b, "paths: { modules: %q, state: %q }\nlog: { dir: %q }\n", modDir, filepath.Join(e.root, "state"), filepath.Join(e.root, "log"))
	b.WriteString(e.notify)
	b.WriteString(e.extra)
	if !e.inRepo {
		b.WriteString(e.buildsYAML())
	}
	file := filepath.Join(e.root, "app.yaml")
	if err := os.WriteFile(file, []byte(b.String()), 0o600); err != nil {
		e.t.Fatal(err)
	}
	cfg, err := config.Load(file)
	if err != nil {
		e.t.Fatalf("%v\n%s", err, b.String())
	}
	return cfg
}

// buildsYAML is the "builds" key made of the specs.
func (e *env) buildsYAML() string {
	var b strings.Builder
	b.WriteString("builds:\n")
	for _, s := range e.specs {
		fmt.Fprintf(&b, "  - name: %s\n    module: fake\n", s.name)
		if s.dir != "" {
			fmt.Fprintf(&b, "    dir: %s\n", s.dir)
		}
		for _, line := range strings.Split(strings.TrimSpace(s.yaml), "\n") {
			if line != "" {
				fmt.Fprintf(&b, "    %s\n", line)
			}
		}
		fmt.Fprintf(&b, "    params:\n      dir: %q\n", e.fake(s.name))
		keys := make([]string, 0, len(s.params))
		for k := range s.params {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			fmt.Fprintf(&b, "      %s: %q\n", k, s.params[k])
		}
	}
	return b.String()
}

func (e *env) runner() *Runner {
	r := &Runner{
		Log: slog.New(slog.NewTextHandler(&e.log, nil)),
		Now: func() time.Time { e.now = e.now.Add(time.Second); return e.now },
	}
	if !e.direct {
		r.Notify = func(_ context.Context, m notify.Message) { e.msgs = append(e.msgs, m) }
	}
	return r
}

func (e *env) runErr(o Options) (*ConfigResult, error) {
	return e.runner().Run(context.Background(), e.config(), o)
}

func (e *env) run(o Options) *ConfigResult {
	e.t.Helper()
	res, err := e.runErr(o)
	if err != nil {
		e.t.Fatal(err)
	}
	return res
}

func (e *env) titles() []string {
	out := []string{}
	for _, m := range e.msgs {
		out = append(out, m.Title)
	}
	return out
}

func (e *env) wantTitles(want ...string) {
	e.t.Helper()
	got := e.titles()
	if strings.Join(got, "|") != strings.Join(want, "|") {
		e.t.Fatalf("notifications:\n got %q\nwant %q", got, want)
	}
}

// one returns the result of the named build.
func one(t *testing.T, res *ConfigResult, build string) BuildResult {
	t.Helper()
	for _, b := range res.Builds {
		if b.Build == build {
			return b
		}
	}
	t.Fatalf("no result for build %q in %+v", build, res)
	return BuildResult{}
}

func api() spec { return spec{name: "api", dir: "services/api", yaml: "watch: [services/api/]"} }

func TestRunFirstBuild(t *testing.T) {
	e := newEnv(t, api())
	rev := e.commit("first", map[string]string{"services/api/main.go": "1"})
	r := e.runner()
	record := r.Notify
	r.Notify = func(ctx context.Context, m notify.Message) {
		if m.Title == "Build started: app/api" && e.fakeFile("api", "builds.log") != "" {
			t.Fatal("start must be sent before the module builds")
		}
		record(ctx, m)
	}
	res, err := r.Run(context.Background(), e.config(), Options{})
	if err != nil {
		t.Fatal(err)
	}
	b := one(t, res, "api")
	if b.Status != StatusBuilt || b.Version != "1" || b.Revision != rev || b.Ref != "fake:1" || b.Module != "fake" || b.Config != "app" {
		t.Fatalf("%+v", b)
	}
	if res.Revision != rev {
		t.Fatalf("revision of the run = %q", res.Revision)
	}
	if got := e.fakeFile("api", "builds.log"); got != "1 "+rev+"\n" {
		t.Fatalf("builds.log = %q", got)
	}
	e.wantTitles("Build started: app/api", "BUILT app/api 1")
	if m := e.msgs[0]; m.Level != "info" || m.Text != "revision: "+rev[:7]+" first" {
		t.Fatalf("start: %+v", m)
	}
	if !strings.Contains(e.msgs[1].Text, "revision: "+rev[:7]+" first") || strings.Contains(e.msgs[1].Text, "previous:") {
		t.Fatalf("text:\n%s", e.msgs[1].Text)
	}
}

func TestRunSkipsUnchanged(t *testing.T) {
	e := newEnv(t, api())
	e.commit("first", map[string]string{"services/api/main.go": "1"})
	e.run(Options{})
	// Without current.json the module would say "no artifact": a skip now
	// proves the module was not asked.
	if err := os.Remove(filepath.Join(e.fake("api"), "current.json")); err != nil {
		t.Fatal(err)
	}
	b := one(t, e.run(Options{}), "api")
	if b.Status != StatusSkipped {
		t.Fatalf("%+v", b)
	}
	e.wantTitles("Build started: app/api", "BUILT app/api 1")
}

func TestRunStateDirDeleted(t *testing.T) {
	e := newEnv(t, api())
	e.commit("first", map[string]string{"services/api/main.go": "1"})
	e.run(Options{})
	if err := os.RemoveAll(e.stateDir()); err != nil {
		t.Fatal(err)
	}
	b := one(t, e.run(Options{}), "api")
	if b.Status != StatusSkipped || b.Version != "1" || !strings.Contains(b.Reason, "already built from") {
		t.Fatalf("without state the artifact still says what is built: %+v", b)
	}
	e.commit("second", map[string]string{"services/api/main.go": "2"})
	if b := one(t, e.run(Options{}), "api"); b.Status != StatusBuilt || b.Version != "2" {
		t.Fatalf("%+v", b)
	}
}

func twoBuilds() []spec {
	return []spec{api(), {name: "worker", dir: "services/worker", yaml: "watch: [services/worker/, libs/]\nignore: ['**/*.md']"}}
}

func TestRunBuildsOnWatchedChange(t *testing.T) {
	e := newEnv(t, twoBuilds()...)
	e.commit("first", map[string]string{"services/api/main.go": "1", "services/worker/main.go": "1"})
	e.run(Options{})
	e.msgs = nil
	e.commit("api only", map[string]string{"services/api/main.go": "2"})
	res := e.run(Options{})
	a, w := one(t, res, "api"), one(t, res, "worker")
	if a.Status != StatusBuilt || a.Version != "2" || a.Reason != "changed: services/api/main.go" {
		t.Fatalf("api: %+v", a)
	}
	if w.Status != StatusSkipped || w.Version != "1" || w.Reason != "no changes in watched paths" {
		t.Fatalf("worker: %+v", w)
	}
	e.wantTitles("Build started: app/api", "BUILT app/api 2")
	if !strings.Contains(e.msgs[1].Text, "previous: 1 (") {
		t.Fatalf("text:\n%s", e.msgs[1].Text)
	}
}

func TestRunSkipsUnwatchedChange(t *testing.T) {
	e := newEnv(t, twoBuilds()...)
	e.commit("first", map[string]string{"services/api/main.go": "1", "services/worker/main.go": "1"})
	e.run(Options{})
	e.msgs = nil
	e.commit("docs", map[string]string{"README.md": "x", "services/worker/NOTES.md": "x"})
	res := e.run(Options{})
	for _, name := range []string{"api", "worker"} {
		if b := one(t, res, name); b.Status != StatusSkipped || b.Reason != "no changes in watched paths" {
			t.Fatalf("%s: %+v", name, b)
		}
	}
	e.wantTitles()
	e.commit("lib", map[string]string{"libs/common/x.go": "x"})
	res = e.run(Options{})
	if b := one(t, res, "worker"); b.Status != StatusBuilt || b.Version != "2" {
		t.Fatalf("a watched path outside dir builds: %+v", b)
	}
	if b := one(t, res, "api"); b.Status != StatusSkipped {
		t.Fatalf("api: %+v", b)
	}
}

func failing() spec {
	return spec{name: "api", dir: "services/api", yaml: "test: sh check.sh"}
}

func TestRunTestFailure(t *testing.T) {
	e := newEnv(t, failing())
	rev := e.commit("broken", map[string]string{"services/api/check.sh": "echo compiling; echo 'FAIL: TestLogin' >&2; exit 3"})
	b := one(t, e.run(Options{}), "api")
	if b.Status != StatusFailed || b.Stage != "test" || b.Attempt != 1 || b.Attempts != 3 || b.Error != "exit code 3" {
		t.Fatalf("%+v", b)
	}
	if !strings.Contains(b.Output, "compiling") || !strings.Contains(b.Output, "FAIL: TestLogin") {
		t.Fatalf("output = %q", b.Output)
	}
	if e.fakeFile("api", "builds.log") != "" {
		t.Fatal("a failed test must not reach the module")
	}
	e.wantTitles("Build started: app/api", "BUILD FAILED app/api")
	text := e.msgs[1].Text
	for _, want := range []string{"stage: test", "attempt: 1 of 3", "error: exit code 3", "output:\n", "FAIL: TestLogin", "revision: " + rev[:7] + " broken"} {
		if !strings.Contains(text, want) {
			t.Fatalf("text lacks %q:\n%s", want, text)
		}
	}
	data, err := os.ReadFile(b.LogFile)
	if err != nil || !strings.Contains(string(data), "FAIL: TestLogin") {
		t.Fatalf("build log %q: %v\n%s", b.LogFile, err, data)
	}
}

func TestRunTestEnvironment(t *testing.T) {
	s := spec{name: "api", dir: "services/api", yaml: "test: sh check.sh\nenv: { MY_FLAG: on }"}
	e := newEnv(t, s)
	script := `echo "$ONEBUILDER_CONFIG $ONEBUILDER_BUILD $ONEBUILDER_VERSION $ONEBUILDER_REVISION $MY_FLAG $(basename "$PWD")" > "$ONEBUILDER_SOURCE/../env.txt"`
	rev := e.commit("first", map[string]string{"services/api/check.sh": script})
	if b := one(t, e.run(Options{}), "api"); b.Status != StatusBuilt {
		t.Fatalf("%+v", b)
	}
	data, _ := os.ReadFile(filepath.Join(e.stateDir(), "env.txt"))
	if got, want := strings.TrimSpace(string(data)), "app api 1 "+rev+" on api"; got != want {
		t.Fatalf("env of the test: %q, want %q", got, want)
	}
}

func TestRunTestTimeout(t *testing.T) {
	s := spec{name: "api", dir: "services/api", yaml: "test: sleep 30\ntest_timeout: 300ms"}
	e := newEnv(t, s)
	e.commit("first", map[string]string{"services/api/a": "1"})
	start := time.Now()
	b := one(t, e.run(Options{}), "api")
	if b.Status != StatusFailed || b.Stage != "test" || !strings.Contains(b.Error, "timed out after 300ms") {
		t.Fatalf("%+v", b)
	}
	if time.Since(start) > 10*time.Second {
		t.Fatal("the test command was not killed")
	}
}

func TestRunGivesUp(t *testing.T) {
	e := newEnv(t, failing())
	e.commit("broken", map[string]string{"services/api/check.sh": "echo run >> \"$ONEBUILDER_SOURCE/../runs.txt\"; exit 1"})
	for attempt := 1; attempt <= 3; attempt++ {
		b := one(t, e.run(Options{}), "api")
		if b.Status != StatusFailed || b.Attempt != attempt {
			t.Fatalf("run %d: %+v", attempt, b)
		}
	}
	e.wantTitles("Build started: app/api", "BUILD FAILED app/api", "BUILD GAVE UP app/api")
	b := one(t, e.run(Options{}), "api")
	if b.Status != StatusGaveUp || b.Attempt != 3 || b.Attempts != 3 || !strings.Contains(b.Reason, "test failed 3 times at") {
		t.Fatalf("fourth run: %+v", b)
	}
	e.wantTitles("Build started: app/api", "BUILD FAILED app/api", "BUILD GAVE UP app/api")
	runs, _ := os.ReadFile(filepath.Join(e.stateDir(), "runs.txt"))
	if strings.Count(string(runs), "run") != 3 {
		t.Fatalf("the test command ran %d times, want 3", strings.Count(string(runs), "run"))
	}
	e.commit("still broken", map[string]string{"services/api/x": "1"})
	if b := one(t, e.run(Options{}), "api"); b.Status != StatusFailed || b.Attempt != 1 {
		t.Fatalf("a new commit is tried again: %+v", b)
	}
}

func TestRunRetry(t *testing.T) {
	e := newEnv(t, failing())
	e.commit("broken", map[string]string{"services/api/check.sh": "exit 1"})
	for i := 0; i < 3; i++ {
		e.run(Options{})
	}
	if b := one(t, e.run(Options{}), "api"); b.Status != StatusGaveUp {
		t.Fatalf("%+v", b)
	}
	if b := one(t, e.run(Options{Retry: true}), "api"); b.Status != StatusFailed || b.Attempt != 4 {
		t.Fatalf("--retry runs it again: %+v", b)
	}
}

func TestRunNoTest(t *testing.T) {
	e := newEnv(t, spec{name: "api", dir: "services/api", yaml: "test: exit 1"})
	e.commit("first", map[string]string{"services/api/main.go": "1"})
	b := one(t, e.run(Options{Only: []string{"api"}, NoTest: true}), "api")
	if b.Status != StatusBuilt || b.Tests != TestsSkipped {
		t.Fatalf("%+v", b)
	}
	e.wantTitles("BUILT app/api 1")
	if !strings.Contains(e.msgs[0].Text, "tests: skipped (--no-test)") {
		t.Fatalf("text:\n%s", e.msgs[0].Text)
	}
	data, err := os.ReadFile(b.LogFile)
	if err != nil || !strings.Contains(string(data), "# test: skipped (--no-test)") {
		t.Fatalf("build log %q: %v\n%s", b.LogFile, err, data)
	}

	// A build without tests skipped nothing.
	e = newEnv(t, api())
	e.commit("first", map[string]string{"services/api/main.go": "1"})
	b = one(t, e.run(Options{Only: []string{"api"}, NoTest: true}), "api")
	if b.Status != StatusBuilt || b.Tests != "" {
		t.Fatalf("%+v", b)
	}
	if strings.Contains(e.msgs[0].Text, "tests:") {
		t.Fatalf("text:\n%s", e.msgs[0].Text)
	}
}

func TestRunOnlyForces(t *testing.T) {
	e := newEnv(t, twoBuilds()...)
	e.commit("first", map[string]string{"services/api/main.go": "1", "services/worker/main.go": "1"})
	e.run(Options{})
	e.msgs = nil
	e.commit("unwatched", map[string]string{"README.md": "docs"})
	res := e.run(Options{Only: []string{"api"}})
	e.wantTitles("BUILT app/api 2")
	if len(res.Builds) != 1 {
		t.Fatalf("only the named build runs: %+v", res.Builds)
	}
	if b := one(t, res, "api"); b.Status != StatusBuilt || b.Version != "2" || b.Reason != "forced by --build" {
		t.Fatalf("%+v", b)
	}
}

func TestRunRecoversAfterFailure(t *testing.T) {
	e := newEnv(t, failing())
	e.commit("broken", map[string]string{"services/api/check.sh": "exit 1"})
	e.run(Options{})
	e.commit("fixed", map[string]string{"services/api/check.sh": "exit 0"})
	if b := one(t, e.run(Options{}), "api"); b.Status != StatusBuilt || b.Version != "1" {
		t.Fatalf("%+v", b)
	}
	if f := (&state.Store{Dir: e.stateDir()}).Failure("api"); f != nil {
		t.Fatalf("the failure memory must be cleared: %+v", f)
	}
	e.wantTitles("Build started: app/api", "BUILD FAILED app/api", "Build started: app/api", "BUILT app/api 1")
}

func TestRunCleansAfterTest(t *testing.T) {
	s := spec{name: "api", dir: "services/api", yaml: "test: touch junk", params: map[string]string{"probe": "junk"}}
	e := newEnv(t, s)
	e.commit("first", map[string]string{"services/api/main.go": "1"})
	e.run(Options{})
	if got := e.fakeFile("api", "probe"); got != "absent" {
		t.Fatalf("what the test left must not reach the build: probe = %q", got)
	}
	e.specs[0].yaml += "\nkeep_test_files: true"
	e.run(Options{Only: []string{"api"}})
	if got := e.fakeFile("api", "probe"); got != "present" {
		t.Fatalf("keep_test_files keeps them: probe = %q", got)
	}
}

func TestRunConflict(t *testing.T) {
	s := api()
	s.params = map[string]string{"conflict_until": "5"}
	e := newEnv(t, s)
	e.commit("first", map[string]string{"services/api/main.go": "1"})
	if b := one(t, e.run(Options{}), "api"); b.Status != StatusBuilt || b.Version != "5" {
		t.Fatalf("%+v", b)
	}
	e.setFake("api", "build.json", `{"published":false,"error":{"message":"tag 6 already exists","conflict":true,"next_version":"57"}}`)
	e.specs[0].params = nil
	e.commit("second", map[string]string{"services/api/main.go": "2"})
	if b := one(t, e.run(Options{}), "api"); b.Status != StatusBuilt || b.Version != "57" {
		t.Fatalf("the hint of the module is used: %+v", b)
	}
}

func TestRunConflictLimit(t *testing.T) {
	s := api()
	s.params = map[string]string{"conflict_until": "100"}
	e := newEnv(t, s)
	e.commit("first", map[string]string{"services/api/main.go": "1"})
	b := one(t, e.run(Options{}), "api")
	if b.Status != StatusFailed || b.Stage != "build" || b.Error != "no free version found after 10 tries (last tried 10)" {
		t.Fatalf("%+v", b)
	}
}

func TestRunBlockedNotifiesOnce(t *testing.T) {
	e := newEnv(t, api())
	e.commit("first", map[string]string{"services/api/main.go": "1"})
	e.setFake("api", "current.json", `{"artifact":null,"error":{"message":"registry is down"}}`)
	for i := 0; i < 4; i++ {
		b := one(t, e.run(Options{}), "api")
		if b.Status != StatusBlocked || b.Error != "registry is down" {
			t.Fatalf("run %d: %+v", i, b)
		}
	}
	e.wantTitles("BUILD BLOCKED app/api")
	store := &state.Store{Dir: e.stateDir()}
	if store.Failure("api") != nil {
		t.Fatal("a blocked build does not count as a failure")
	}
	if err := os.Remove(filepath.Join(e.fake("api"), "current.json")); err != nil {
		t.Fatal(err)
	}
	if b := one(t, e.run(Options{}), "api"); b.Status != StatusBuilt || b.Version != "1" {
		t.Fatalf("%+v", b)
	}
	e.wantTitles("BUILD BLOCKED app/api", "BUILD UNBLOCKED app/api", "Build started: app/api", "BUILT app/api 1")
	if store.Blocked("api") != nil {
		t.Fatal("the block must be cleared")
	}
}

func TestRunSourceFailure(t *testing.T) {
	e := newEnv(t, api())
	e.commit("first", map[string]string{"services/api/main.go": "1"})
	good := e.url
	e.url = filepath.Join(e.root, "no-such-repo")
	for i := 0; i < 2; i++ {
		res := e.run(Options{})
		if res.SourceError == "" || len(res.Builds) != 0 {
			t.Fatalf("run %d: %+v", i, res)
		}
	}
	e.wantTitles("SOURCE FAILED app")
	e.url = good
	res := e.run(Options{})
	if res.SourceError != "" || one(t, res, "api").Status != StatusBuilt {
		t.Fatalf("%+v", res)
	}
	e.wantTitles("SOURCE FAILED app", "SOURCE RECOVERED app", "Build started: app/api", "BUILT app/api 1")
}

func TestRunLocked(t *testing.T) {
	e := newEnv(t, api())
	e.commit("first", map[string]string{"services/api/main.go": "1"})
	unlock, err := state.Lock(context.Background(), e.stateDir(), 0)
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	res := e.run(Options{})
	if !res.Locked || len(res.Builds) != 0 {
		t.Fatalf("%+v", res)
	}
	if _, err := os.Stat(filepath.Join(e.stateDir(), "src")); err == nil {
		t.Fatal("a locked run must not touch the clone")
	}
	e.wantTitles()
}

func TestRunDryRun(t *testing.T) {
	e := newEnv(t, failing())
	e.commit("first", map[string]string{"services/api/check.sh": "exit 1"})
	b := one(t, e.run(Options{DryRun: true}), "api")
	if b.Status != StatusWould || b.Version != "1" || b.Reason != "no artifact yet" {
		t.Fatalf("%+v", b)
	}
	e.wantTitles()
	if e.fakeFile("api", "builds.log") != "" {
		t.Fatal("a dry run builds nothing")
	}
	for _, kind := range []string{"cache", "failed", "blocked"} {
		if entries, _ := os.ReadDir(filepath.Join(e.stateDir(), kind)); len(entries) != 0 {
			t.Fatalf("a dry run writes no state: %s has %d files", kind, len(entries))
		}
	}
}

func TestRunUnknownRevision(t *testing.T) {
	e := newEnv(t, api())
	e.commit("first", map[string]string{"services/api/main.go": "1"})
	e.setFake("api", "current.json", `{"artifact":{"version":"41","revision":"0123456789abcdef0123456789abcdef01234567"},"error":null}`)
	b := one(t, e.run(Options{}), "api")
	if b.Status != StatusBuilt || b.Version != "42" || !strings.Contains(b.Reason, "is not in the repository") {
		t.Fatalf("%+v", b)
	}
}

func TestRunVersionNotANumber(t *testing.T) {
	e := newEnv(t, api())
	e.commit("first", map[string]string{"services/api/main.go": "1"})
	e.setFake("api", "current.json", `{"artifact":{"version":"","revision":""},"error":null}`)
	if b := one(t, e.run(Options{}), "api"); b.Status != StatusBuilt || b.Version != "1" || b.Reason != "the artifact has no revision" {
		t.Fatalf("%+v", b)
	}
}

func TestRunModuleBroken(t *testing.T) {
	s := api()
	s.params = map[string]string{"fail": "garbage", "log": "step 2/5 failed"}
	e := newEnv(t, s)
	e.commit("first", map[string]string{"services/api/main.go": "1"})
	b := one(t, e.run(Options{}), "api")
	if b.Status != StatusFailed || b.Stage != "build" || !strings.Contains(b.Error, "returned invalid JSON") || !strings.Contains(b.Output, "step 2/5 failed") {
		t.Fatalf("%+v", b)
	}
}

func TestRunBuildErrorFromModule(t *testing.T) {
	e := newEnv(t, api())
	e.commit("first", map[string]string{"services/api/main.go": "1"})
	e.setFake("api", "build.json", `{"published":false,"error":{"message":"docker build failed with exit code 1"}}`)
	b := one(t, e.run(Options{}), "api")
	if b.Status != StatusFailed || b.Stage != "build" || b.Error != "docker build failed with exit code 1" {
		t.Fatalf("%+v", b)
	}
}

func TestRunOneFailureDoesNotStopOthers(t *testing.T) {
	bad := spec{name: "bad", dir: "services/api", yaml: "test: exit 1"}
	e := newEnv(t, bad, spec{name: "good", dir: "services/api"})
	e.commit("first", map[string]string{"services/api/main.go": "1"})
	res := e.run(Options{})
	if one(t, res, "bad").Status != StatusFailed || one(t, res, "good").Status != StatusBuilt {
		t.Fatalf("%+v", res.Builds)
	}
}

func TestRunDisabledBuild(t *testing.T) {
	s := api()
	s.yaml = "enabled: false"
	e := newEnv(t, s)
	e.commit("first", map[string]string{"services/api/main.go": "1"})
	if res := e.run(Options{}); len(res.Builds) != 0 {
		t.Fatalf("a disabled build does not run: %+v", res.Builds)
	}
}

func TestRunNotifyOutputOff(t *testing.T) {
	s := failing()
	s.yaml += "\nnotify_output: false"
	e := newEnv(t, s)
	e.commit("broken", map[string]string{"services/api/check.sh": "echo SECRET-TOKEN; exit 1"})
	b := one(t, e.run(Options{}), "api")
	if !strings.Contains(b.Output, "SECRET-TOKEN") {
		t.Fatalf("the result keeps the output: %+v", b)
	}
	if strings.Contains(e.msgs[1].Text, "SECRET-TOKEN") || strings.Contains(e.msgs[1].Text, "output:") {
		t.Fatalf("the notification must not carry output:\n%s", e.msgs[1].Text)
	}
}

func TestRunNotifyFailureDoesNotFailBuild(t *testing.T) {
	e := newEnv(t, api())
	e.direct = true
	script := filepath.Join(e.root, "onenotify")
	if err := os.WriteFile(script, []byte("#!/bin/sh\ncat >/dev/null\nexit 2\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	e.notify = fmt.Sprintf("notify: { command: %q }\n", script)
	e.commit("first", map[string]string{"services/api/main.go": "1"})
	if b := one(t, e.run(Options{}), "api"); b.Status != StatusBuilt {
		t.Fatalf("%+v", b)
	}
	if !strings.Contains(e.log.String(), "level=WARN") || !strings.Contains(e.log.String(), "notification not sent") {
		t.Fatalf("log:\n%s", e.log.String())
	}
}

func TestRunNotifyOff(t *testing.T) {
	e := newEnv(t, api())
	e.notify = "notify: { on: [failure] }\n"
	e.commit("first", map[string]string{"services/api/main.go": "1"})
	if b := one(t, e.run(Options{}), "api"); b.Status != StatusBuilt {
		t.Fatalf("%+v", b)
	}
	e.wantTitles()
}

func TestRunUnknownOnly(t *testing.T) {
	e := newEnv(t, api())
	e.commit("first", map[string]string{"services/api/main.go": "1"})
	if _, err := e.runErr(Options{Only: []string{"nope"}}); err == nil || !strings.Contains(err.Error(), `no build "nope"`) {
		t.Fatalf("err = %v", err)
	}
}

func TestRunMissingModule(t *testing.T) {
	e := newEnv(t, api())
	e.commit("first", map[string]string{"services/api/main.go": "1"})
	cfg := e.config()
	cfg.Builds[0].Module = "absent"
	_, err := e.runner().Run(context.Background(), cfg, Options{})
	if err == nil || !strings.Contains(err.Error(), "module is not installed") {
		t.Fatalf("err = %v", err)
	}
}

func TestRunBadParams(t *testing.T) {
	s := api()
	s.params = map[string]string{"no_such_param": "x"}
	e := newEnv(t, s)
	e.commit("first", map[string]string{"services/api/main.go": "1"})
	_, err := e.runErr(Options{})
	if err == nil || !strings.Contains(err.Error(), `build "api"`) || !strings.Contains(err.Error(), "no_such_param") {
		t.Fatalf("err = %v", err)
	}
	if _, statErr := os.Stat(filepath.Join(e.stateDir(), "src")); statErr == nil {
		t.Fatal("bad params are found before anything is fetched")
	}
}

func TestRunFailureShowsNoVersion(t *testing.T) {
	e := newEnv(t, failing())
	e.commit("good", map[string]string{"services/api/check.sh": "exit 0"})
	e.run(Options{})
	e.commit("broken", map[string]string{"services/api/check.sh": "exit 1"})
	b := one(t, e.run(Options{}), "api")
	if b.Status != StatusFailed || b.Version != "" {
		t.Fatalf("a failed build published no version and must not show the old one as its own: %+v", b)
	}
}

// levels counts the log lines of a level that mention the text.
func (e *env) levels(level, text string) int {
	n := 0
	for _, line := range strings.Split(e.log.String(), "\n") {
		if strings.Contains(line, "level="+level) && strings.Contains(line, text) {
			n++
		}
	}
	return n
}

// Warnings and errors go to stderr, which cron mails. A state that lasts
// is loud on the run it starts and quiet afterwards.
func TestRunLastingStatesAreLoudOnce(t *testing.T) {
	e := newEnv(t, failing())
	e.commit("broken", map[string]string{"services/api/check.sh": "exit 1"})
	for i := 0; i < 6; i++ {
		e.run(Options{})
	}
	if got := e.levels("ERROR", "build failed"); got != 3 {
		t.Fatalf("failed attempts logged as errors: %d, want 3", got)
	}
	if got := e.levels("WARN", "gave up") + e.levels("ERROR", "gave up"); got != 0 {
		t.Fatalf("a build that already gave up was loud %d times", got)
	}
	if got := e.levels("INFO", "build gave up"); got != 3 {
		t.Fatalf("gave up at info: %d, want 3", got)
	}

	b := newEnv(t, api())
	b.commit("first", map[string]string{"services/api/main.go": "1"})
	b.setFake("api", "current.json", `{"artifact":null,"error":{"message":"registry is down"}}`)
	for i := 0; i < 4; i++ {
		b.run(Options{})
	}
	if loud, quiet := b.levels("ERROR", "build blocked"), b.levels("INFO", "build blocked"); loud != 1 || quiet != 3 {
		t.Fatalf("blocked: %d errors and %d infos, want 1 and 3", loud, quiet)
	}

	s := newEnv(t, api())
	s.commit("first", map[string]string{"services/api/main.go": "1"})
	s.url = filepath.Join(s.root, "gone")
	for i := 0; i < 3; i++ {
		s.run(Options{})
	}
	if loud, quiet := s.levels("ERROR", "cannot fetch"), s.levels("INFO", "cannot fetch"); loud != 1 || quiet != 2 {
		t.Fatalf("source: %d errors and %d infos, want 1 and 2", loud, quiet)
	}
}
