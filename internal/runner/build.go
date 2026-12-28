package runner

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"sync"
	"syscall"
	"time"

	"github.com/alekzonder/onebuilder/internal/config"
	"github.com/alekzonder/onebuilder/internal/modules"
	"github.com/alekzonder/onebuilder/internal/notify"
	"github.com/alekzonder/onebuilder/internal/plan"
	"github.com/alekzonder/onebuilder/internal/source"
	"github.com/alekzonder/onebuilder/pkg/module"
)

// currentTimeout bounds a module's "current".
const currentTimeout = 2 * time.Minute

// maxConflicts is how many taken versions in a row a build survives. It
// guards against a module that always answers "taken", not against long
// version histories: a module can name the next free version itself.
const maxConflicts = 10

// tailLimit is how much of a stage's output is kept in memory.
const tailLimit = 64 << 10

// tailBuffer keeps the last bytes written to it.
type tailBuffer struct {
	mu  sync.Mutex
	buf []byte
}

func (t *tailBuffer) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.buf = append(t.buf, p...)
	if len(t.buf) > tailLimit {
		t.buf = t.buf[len(t.buf)-tailLimit:]
	}
	return len(p), nil
}

func (t *tailBuffer) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return string(t.buf)
}

// job is one build going through its stages.
type job struct {
	x    *run
	b    *config.Build
	info *modules.Info
	res  *BuildResult
	// forced is the flag that makes the build run whatever the checks
	// say, or "".
	forced string
	// art is the current artifact, replaced after a successful publication.
	art      *module.Artifact
	manifest string
	// version is the version this run builds.
	version string
	log     *os.File
	started time.Time
	// testsSkipped tells that --no-test skipped the build's tests.
	testsSkipped bool
}

func (j *job) dir() string { return filepath.Join(j.x.srcDir, filepath.FromSlash(j.b.Dir)) }

func (j *job) env() []string {
	keys := make([]string, 0, len(j.b.Env))
	for k := range j.b.Env {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	env := make([]string, 0, len(keys))
	for _, k := range keys {
		env = append(env, k+"="+j.b.Env[k])
	}
	return env
}

// build takes one build through its stages. An error means the run cannot
// go on: it was interrupted, or the state cannot be written.
func (x *run) build(ctx context.Context, b *config.Build) (*BuildResult, error) {
	j := &job{
		x: x, b: b, info: x.mods[b.Module], forced: x.opts.forced(b.Name), started: time.Now(),
		res: &BuildResult{Config: x.cfg.Name, Build: b.Name, Module: b.Module, Revision: x.rev},
	}
	err := j.stages(ctx)
	if err == nil && x.images != nil && !b.ReleaseManifest {
		j.collect()
	}
	if j.log != nil {
		_ = j.log.Close()
	}
	j.res.DurationMS = time.Since(j.started).Milliseconds()
	if err == nil && ctx.Err() != nil {
		err = ctx.Err()
	}
	return j.res, err
}

// stages runs the build up to the stage that settles it.
func (j *job) stages(ctx context.Context) error {
	if done, err := j.precheck(); done || err != nil {
		return err
	}
	if done, err := j.current(ctx); done || err != nil {
		return err
	}
	if done, err := j.decide(ctx); done || err != nil {
		return err
	}
	j.version = plan.NextVersion(j.currentVersion())
	if j.x.opts.DryRun {
		j.res.Status, j.res.Version = StatusWould, j.version
		return nil
	}
	if err := j.openLog(); err != nil {
		return err
	}
	j.notifyStart(ctx)
	if done, err := j.checkout(ctx); done || err != nil {
		return err
	}
	if done, err := j.test(ctx); done || err != nil {
		return err
	}
	return j.publish(ctx)
}

func (j *job) notifyStart(ctx context.Context) {
	x := j.x
	if j.forced != "" || x.opts.From != "" || (j.art != nil && j.art.Revision == x.rev) {
		return
	}
	// shortcut: only the latest failure is known, track starts if retries must never notify twice.
	if f := x.store.Failure(j.b.Name); f != nil && f.Revision == x.rev && f.Stage != StageDiff {
		return
	}
	x.send(ctx, config.OnStart, notify.Started(j.info4notify()))
}

func (j *job) currentVersion() string {
	if j.art == nil {
		return ""
	}
	return j.art.Version
}

// precheck skips a build without asking its module: nothing to do at this
// commit, or the commit failed too often.
func (j *job) precheck() (bool, error) {
	if j.b.ReleaseManifest && j.x.incomplete != "" {
		j.res.Status, j.res.Stage, j.res.Error = StatusBlocked, "release_manifest", j.x.incomplete
		return true, nil
	}
	if j.forced != "" {
		return false, nil
	}
	rev := j.x.rev
	if f := j.x.store.Failure(j.b.Name); f != nil && f.Revision == rev && f.Attempts >= j.b.FailAttempts && !j.x.opts.Retry {
		j.res.Status, j.res.Stage, j.res.lasting = StatusGaveUp, f.Stage, true
		j.res.Attempt, j.res.Attempts = f.Attempts, j.b.FailAttempts
		times := "times"
		if f.Attempts == 1 {
			times = "time"
		}
		j.res.Reason = fmt.Sprintf("%s failed %d %s at %s", f.Stage, f.Attempts, times, source.Short(rev))
		return true, nil
	}
	if j.x.images == nil && !j.x.opts.NoCache && j.x.store.Cached(j.b.Name) == rev {
		j.res.Status, j.res.Reason = StatusSkipped, "nothing to do at "+source.Short(rev)
		return true, nil
	}
	return false, nil
}

// current asks the module what is published. When it cannot tell, the build
// is blocked: that is not a failure of the commit.
func (j *job) current(ctx context.Context) (bool, error) {
	x := j.x
	req := module.CurrentRequest{
		VerifyDigest: j.b.ReleaseImage != "",
		Config:       x.cfg.Name, Build: j.b.Name, Params: j.b.Params,
		Dir: j.dir(), SourceDir: x.srcDir,
	}
	resp, err := modules.Current(ctx, j.info, req, modules.Call{Timeout: currentTimeout, Env: j.env()})
	if ctx.Err() != nil {
		return true, ctx.Err()
	}
	msg := ""
	switch {
	case err != nil:
		msg = err.Error()
	case resp.Error != nil:
		msg = resp.Error.Message
	}
	if msg != "" && x.opts.From != "" {
		// Nothing tells about a lasting block of a build from a
		// directory: this build failed.
		return true, j.fail(ctx, "current", msg, "")
	}
	if msg != "" {
		j.res.Status, j.res.Stage, j.res.Error = StatusBlocked, "current", msg
		j.res.lasting = x.store.Blocked(j.b.Name) != nil
		if x.opts.DryRun {
			return true, nil
		}
		first, err := x.store.SetBlocked(j.b.Name, msg, x.r.now())
		if err != nil {
			return true, err
		}
		if first {
			x.send(ctx, config.OnFailure, notify.Blocked(x.cfg.Name, j.b.Name, j.b.Module, msg))
		}
		return true, nil
	}
	j.art = resp.Artifact
	j.res.Version = j.currentVersion()
	if !x.remembers() {
		return false, nil
	}
	was, err := x.store.ClearBlocked(j.b.Name)
	if err != nil {
		return true, err
	}
	if was != nil {
		x.send(ctx, config.OnFailure, notify.Unblocked(x.cfg.Name, j.b.Name, was.Since, x.r.now()))
	}
	return false, nil
}

// decide compares the artifact with the commit.
func (j *job) decide(ctx context.Context) (bool, error) {
	x := j.x
	if j.b.ReleaseManifest && j.manifestChanged() {
		j.res.Reason = "release images changed"
		return false, nil
	}
	if j.forced != "" {
		j.res.Reason = "forced by " + j.forced
		return false, nil
	}
	d, err := plan.Decide(j.art, x.rev,
		func(rev string) bool { return x.repo.HasCommit(ctx, rev) },
		func(from string) ([]string, error) { return x.repo.Changed(ctx, from, x.rev) },
		j.b.Watch, j.b.Ignore, x.cfg.Source.BuildsFile)
	if ctx.Err() != nil {
		return true, ctx.Err()
	}
	if err != nil {
		if x.opts.DryRun {
			j.res.Status, j.res.Stage, j.res.Error = StatusFailed, StageDiff, err.Error()
			return true, nil
		}
		return true, j.fail(ctx, StageDiff, err.Error(), "")
	}
	j.res.Reason = d.Reason
	if d.Build {
		return false, nil
	}
	j.res.Status = StatusSkipped
	if x.opts.DryRun {
		return true, nil
	}
	return true, x.store.SetCached(j.b.Name, x.rev)
}

func (j *job) openLog() error {
	dir := j.x.cfg.BuildsLogDir()
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return fmt.Errorf("cannot create the build log directory: %w", err)
	}
	name := j.x.r.now().UTC().Format("20060102T150405Z") + "-" + j.b.Name + ".log"
	f, err := os.OpenFile(filepath.Join(dir, name), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o640)
	if err != nil {
		return fmt.Errorf("cannot create the build log: %w", err)
	}
	j.log, j.res.LogFile = f, f.Name()
	fmt.Fprintf(f, "# %s/%s version %s revision %s\n", j.x.cfg.Name, j.b.Name, j.version, j.x.rev)
	return nil
}

// test runs the build's test command and puts the tree back.
func (j *job) test(ctx context.Context) (bool, error) {
	if j.b.Test == "" {
		return false, nil
	}
	if j.x.opts.NoTest && j.forced == "--build" {
		fmt.Fprintln(j.log, "# test: skipped (--no-test)")
		j.testsSkipped = true
		return false, nil
	}
	fmt.Fprintf(j.log, "# test: %s\n", j.b.Test)
	var tail tailBuffer
	errText := j.runTest(ctx, io.MultiWriter(j.log, &tail))
	if ctx.Err() != nil {
		return true, ctx.Err()
	}
	if errText != "" {
		return true, j.fail(ctx, StageTest, errText, tail.String())
	}
	if j.b.KeepTestFiles {
		return false, nil
	}
	// What the tests left must not get into the artifact: it carries the
	// commit it was built from.
	return j.checkout(ctx)
}

// checkout puts the clone at the commit of the run. A directory is built
// as it is: nothing in it is changed.
func (j *job) checkout(ctx context.Context) (bool, error) {
	if j.x.opts.From != "" {
		return false, nil
	}
	if err := j.x.repo.Checkout(ctx, j.x.rev); err != nil {
		return true, j.fail(ctx, StageCheckout, err.Error(), "")
	}
	return false, nil
}

// runTest runs the test command in its own process group and returns why
// it failed, or "".
func (j *job) runTest(ctx context.Context, out io.Writer) string {
	x := j.x
	runCtx, cancel := context.WithTimeout(ctx, j.b.TestTimeout)
	defer cancel()
	cmd := exec.CommandContext(runCtx, "sh", "-c", j.b.Test)
	cmd.Dir = j.dir()
	cmd.Stdout, cmd.Stderr = out, out
	cmd.Env = append(os.Environ(), j.env()...)
	cmd.Env = append(cmd.Env,
		"ONEBUILDER_CONFIG="+x.cfg.Name,
		"ONEBUILDER_BUILD="+j.b.Name,
		"ONEBUILDER_VERSION="+j.version,
		"ONEBUILDER_REVISION="+x.rev,
		"ONEBUILDER_SOURCE="+x.srcDir,
	)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = time.Second
	err := cmd.Run()
	var exit *exec.ExitError
	switch {
	case err == nil, errors.Is(err, exec.ErrWaitDelay):
		return ""
	case runCtx.Err() != nil:
		return fmt.Sprintf("timed out after %s", j.b.TestTimeout)
	case errors.As(err, &exit):
		return fmt.Sprintf("exit code %d", exit.ExitCode())
	}
	return "cannot run the test command: " + err.Error()
}

// publish has the module build the version, moving on to another number
// while the module says the number is taken.
func (j *job) publish(ctx context.Context) error {
	x := j.x
	var tail tailBuffer
	out := io.MultiWriter(j.log, &tail)
	for try := 1; ; try++ {
		fmt.Fprintf(j.log, "# build: module %s, version %s\n", j.b.Module, j.version)
		req := module.BuildRequest{
			VerifyDigest: j.b.ReleaseImage != "", ReleaseManifest: j.manifest,
			Config: x.cfg.Name, Build: j.b.Name, Params: j.b.Params,
			Version: j.version, Revision: x.rev, Modified: x.modified,
			SourceDir: x.srcDir, Dir: j.dir(),
		}
		resp, err := modules.Build(ctx, j.info, req, modules.Call{Timeout: j.b.Timeout, Env: j.env(), Stderr: out})
		switch {
		case ctx.Err() != nil:
			return ctx.Err()
		case err != nil:
			return j.fail(ctx, StageBuild, err.Error(), tail.String())
		case resp.Published:
			return j.built(ctx, resp.Artifact)
		case !resp.Error.Conflict:
			return j.fail(ctx, StageBuild, resp.Error.Message, tail.String())
		case try >= maxConflicts:
			msg := fmt.Sprintf("no free version found after %d tries (last tried %s)", maxConflicts, j.version)
			return j.fail(ctx, StageBuild, msg, tail.String())
		}
		fmt.Fprintf(j.log, "# version %s is taken: %s\n", j.version, resp.Error.Message)
		j.version = plan.Prefer(j.version, resp.Error.NextVersion)
	}
}

func (j *job) info4notify() notify.BuildInfo {
	x := j.x
	i := notify.BuildInfo{
		Config: x.cfg.Name, Build: j.b.Name, Module: j.b.Module,
		Revision: x.rev, Subject: x.subject,
		Version: j.version, Took: time.Since(j.started),
	}
	if j.art != nil {
		i.PrevVersion, i.PrevRevision = j.art.Version, j.art.Revision
	}
	if x.opts.From != "" {
		i.SourceDir, i.Modified = x.srcDir, x.modified
	}
	return i
}

// built records a published artifact.
func (j *job) built(ctx context.Context, art *module.Artifact) error {
	x := j.x
	x.published = true
	j.res.Status, j.res.Version, j.res.Ref = StatusBuilt, j.version, art.Ref
	modified := x.modified
	j.res.Modified = &modified
	if err := j.rememberBuilt(); err != nil {
		return err
	}
	i := j.info4notify()
	i.Ref = art.Ref
	if j.testsSkipped {
		j.res.Tests = TestsSkipped
		i.TestsSkipped = true
	}
	x.send(ctx, config.OnSuccess, notify.Built(i))
	j.art = art
	return nil
}

// rememberBuilt forgets the failures of the build and caches the commit. A
// build from a directory drops the cache, so the next run asks the module
// what is published, and forgets only the failures of the commit it built:
// a run that gave up on that commit would not ask.
func (j *job) rememberBuilt() error {
	st := j.x.store
	if j.x.opts.From != "" {
		if err := st.ClearCached(j.b.Name); err != nil {
			return err
		}
		if f := st.Failure(j.b.Name); f != nil && f.Revision == j.x.rev {
			return st.ClearFailure(j.b.Name)
		}
		return nil
	}
	if err := st.ClearFailure(j.b.Name); err != nil {
		return err
	}
	return st.SetCached(j.b.Name, j.x.rev)
}

// fail records a failed stage and counts it against the commit. The first
// failure of a commit and the last attempt are told about; the attempts in
// between are only in the log.
func (j *job) fail(ctx context.Context, stage, errText, output string) error {
	x := j.x
	j.res.Status, j.res.Stage, j.res.Error = StatusFailed, stage, errText
	// The version in a result is one that exists; this build made none.
	j.res.Version = ""
	j.res.Output = notify.Tail(output, notify.OutputLines, notify.OutputChars)
	i := j.info4notify()
	i.Stage, i.Error = stage, errText
	if j.b.NotifyOutput {
		i.Output = output
	}
	if x.opts.From != "" {
		// A build from a directory is not counted against a commit:
		// every failure is told about.
		x.send(ctx, config.OnFailure, notify.Failed(i))
		return nil
	}
	f, err := x.store.AddFailure(j.b.Name, x.rev, stage, x.r.now())
	if err != nil {
		return err
	}
	j.res.Attempt, j.res.Attempts = f.Attempts, j.b.FailAttempts
	i.Attempt, i.Attempts = f.Attempts, j.b.FailAttempts
	switch {
	case f.Attempts == j.b.FailAttempts && j.b.FailAttempts > 1:
		x.send(ctx, config.OnFailure, notify.GaveUp(i))
	case f.Attempts == 1, f.Attempts > j.b.FailAttempts:
		x.send(ctx, config.OnFailure, notify.Failed(i))
	}
	return nil
}
