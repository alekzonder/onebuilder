package modules

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"syscall"
	"time"

	"github.com/alekzonder/onebuilder/pkg/module"
)

// killGrace is how long a module may overrun its timeout to report the
// timeout itself before onebuilder kills it.
const killGrace = 500 * time.Millisecond

// answerLimit caps the size of anything a module prints on stdout.
const answerLimit = 1 << 20

var errTooLarge = errors.New("output too large")

// limitedBuffer keeps at most max bytes and remembers an overflow.
type limitedBuffer struct {
	buf      bytes.Buffer // not embedded: its ReadFrom would bypass the limit
	max      int64
	overflow bool
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	if int64(b.buf.Len()+len(p)) > b.max {
		b.overflow = true
		return 0, errTooLarge
	}
	return b.buf.Write(p)
}

// outcome says how a module process ended.
type outcome int

const (
	finished    outcome = iota // the process exited by itself; err holds its exit status
	timedOut                   // killed because it exceeded its time limit
	interrupted                // killed because onebuilder itself is stopping
)

// run starts one module process and waits for it. The process gets its own
// process group, and on timeout or interruption the whole group is killed,
// so that nothing the module started survives or keeps a pipe open.
func run(ctx context.Context, path, arg string, env []string, stdin []byte, stdout, stderr io.Writer, limit time.Duration) (outcome, error) {
	runCtx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()

	cmd := exec.CommandContext(runCtx, path, arg)
	cmd.Stdin = bytes.NewReader(stdin)
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	if len(env) > 0 {
		cmd.Env = append(os.Environ(), env...)
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = time.Second

	err := cmd.Run()
	switch {
	case ctx.Err() != nil:
		return interrupted, ctx.Err()
	case runCtx.Err() != nil:
		return timedOut, runCtx.Err()
	}
	if errors.Is(err, exec.ErrWaitDelay) {
		// The module exited with 0 but something it started still holds
		// its stdout. Its answer is complete: use it.
		err = nil
	}
	return finished, err
}

// ErrInterrupted means onebuilder was told to stop while a module was running.
var ErrInterrupted = errors.New("interrupted")

// Call is what a request to a module needs besides the request itself.
type Call struct {
	Timeout time.Duration
	// Env is added to the module's environment, "KEY=value".
	Env []string
	// Stderr receives the module's stderr as it is produced.
	Stderr io.Writer
}

// call sends one request and decodes the answer into resp. An error means
// the module itself misbehaved: timeout, crash, invalid output.
func call(ctx context.Context, info *Info, arg string, req, resp any, c Call) error {
	input, err := json.Marshal(req)
	if err != nil {
		return fmt.Errorf("cannot encode request: %w", err)
	}
	stderr := c.Stderr
	if stderr == nil {
		stderr = io.Discard
	}
	stdout := &limitedBuffer{max: answerLimit}
	how, err := run(ctx, info.Path, arg, c.Env, input, stdout, stderr, c.Timeout+killGrace)
	switch {
	case how == interrupted:
		return fmt.Errorf("module %q: %w", info.Name, ErrInterrupted)
	case how == timedOut:
		return fmt.Errorf("module %q timed out after %s", info.Name, c.Timeout)
	case stdout.overflow:
		return fmt.Errorf("module %q: output too large (limit %d bytes)", info.Name, stdout.max)
	case err != nil:
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			return fmt.Errorf("module %q failed with exit code %d", info.Name, exitErr.ExitCode())
		}
		return fmt.Errorf("module %q could not be started: %w", info.Name, err)
	}
	if err := json.Unmarshal(stdout.buf.Bytes(), resp); err != nil {
		return fmt.Errorf("module %q returned invalid JSON: %w", info.Name, err)
	}
	return nil
}

// Current asks the module for the last published artifact. An error means
// the module itself misbehaved; "could not find out" is in the response.
func Current(ctx context.Context, info *Info, req module.CurrentRequest, c Call) (*module.CurrentResponse, error) {
	req.Protocol = info.Protocol
	req.TimeoutMS = c.Timeout.Milliseconds()
	var resp module.CurrentResponse
	if err := call(ctx, info, "current", req, &resp, c); err != nil {
		return nil, err
	}
	if resp.Error != nil && resp.Error.Message == "" {
		return nil, fmt.Errorf("module %q reported an error and gave no reason", info.Name)
	}
	return &resp, nil
}

// Build asks the module to build and publish one version. An error means
// the module itself misbehaved; a failed build or a conflict is in the
// response.
func Build(ctx context.Context, info *Info, req module.BuildRequest, c Call) (*module.BuildResponse, error) {
	req.Protocol = info.Protocol
	req.TimeoutMS = c.Timeout.Milliseconds()
	var resp module.BuildResponse
	if err := call(ctx, info, "build", req, &resp, c); err != nil {
		return nil, err
	}
	if !resp.Published && (resp.Error == nil || resp.Error.Message == "") {
		return nil, fmt.Errorf("module %q published nothing and gave no reason", info.Name)
	}
	if resp.Published && resp.Artifact == nil {
		return nil, fmt.Errorf("module %q says it published but named no artifact", info.Name)
	}
	return &resp, nil
}

// Describe runs "<path> describe" and returns the module's description.
func Describe(ctx context.Context, path string) (*Info, error) {
	stdout := &limitedBuffer{max: answerLimit}
	how, err := run(ctx, path, "describe", nil, nil, stdout, io.Discard, describeTimeout)
	switch {
	case how == interrupted:
		return nil, fmt.Errorf("%s describe: %w", path, ErrInterrupted)
	case how == timedOut:
		return nil, fmt.Errorf("%s describe: no answer within %s", path, describeTimeout)
	case stdout.overflow:
		return nil, fmt.Errorf("%s describe: output too large", path)
	case err != nil:
		return nil, fmt.Errorf("%s describe: %w", path, err)
	}
	info := &Info{Path: path}
	if err := json.Unmarshal(stdout.buf.Bytes(), &info.Description); err != nil {
		return nil, fmt.Errorf("%s describe: invalid JSON: %w", path, err)
	}
	if info.Name == "" || info.Protocol == 0 {
		return nil, fmt.Errorf("%s describe: name and protocol are required", path)
	}
	return info, nil
}
