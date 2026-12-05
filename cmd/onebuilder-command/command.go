package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"time"

	"github.com/alekzonder/onebuilder/pkg/module"
)

type params struct {
	Current string `json:"current"`
	Build   string `json:"build"`
	Exists  string `json:"exists"`
}

// workDir is where a command runs: the build's dir, the clone when the dir
// is not there yet (nothing is checked out before the first build), or the
// directory of the module's process.
func workDir(dir, sourceDir string) string {
	for _, d := range []string{dir, sourceDir} {
		if info, err := os.Stat(d); d != "" && err == nil && info.IsDir() {
			return d
		}
	}
	return ""
}

// sh runs a command of the config and returns its exit code; -1 with an
// error when it could not run or was stopped.
func sh(ctx context.Context, command, dir string, env []string, stdout, stderr io.Writer) (int, error) {
	cmd := exec.CommandContext(ctx, "sh", "-c", command)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), env...)
	cmd.Stdout, cmd.Stderr = stdout, stderr
	// The whole process group is stopped with the command.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = time.Second
	err := cmd.Run()
	var exit *exec.ExitError
	switch {
	case ctx.Err() != nil:
		return -1, fmt.Errorf("stopped: %w", ctx.Err())
	case err == nil, errors.Is(err, exec.ErrWaitDelay):
		return 0, nil
	case errors.As(err, &exit):
		return exit.ExitCode(), nil
	}
	return -1, err
}

func lastLine(s string) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	return strings.TrimSpace(lines[len(lines)-1])
}

func currentArtifact(ctx context.Context, req module.CurrentRequest) (*module.Artifact, error) {
	var p params
	if err := module.DecodeParams(req.Params, &p); err != nil {
		return nil, err
	}
	env := []string{"CONFIG=" + req.Config, "BUILD=" + req.Build, "SOURCE_DIR=" + req.SourceDir}
	var stdout, stderr bytes.Buffer
	code, err := sh(ctx, p.Current, workDir(req.Dir, req.SourceDir), env, &stdout, &stderr)
	if err != nil {
		return nil, fmt.Errorf("current command: %w", err)
	}
	if code != 0 {
		msg := fmt.Sprintf("current command failed with exit code %d", code)
		if line := lastLine(stderr.String()); line != "" {
			msg += ": " + line
		}
		return nil, errors.New(msg)
	}
	fields := strings.Fields(stdout.String())
	switch len(fields) {
	case 0:
		return nil, nil
	case 1:
		return &module.Artifact{Version: fields[0]}, nil
	case 2:
		return &module.Artifact{Version: fields[0], Revision: fields[1]}, nil
	case 3:
		if fields[2] != "modified" {
			return nil, fmt.Errorf("current command printed %q as the third word, the third word must be \"modified\"", fields[2])
		}
		return &module.Artifact{Version: fields[0], Revision: fields[1], Modified: true}, nil
	}
	return nil, fmt.Errorf("current command printed %d words, expected \"<version> <revision> [modified]\" or nothing", len(fields))
}

func buildArtifact(ctx context.Context, req module.BuildRequest, log io.Writer) (*module.Artifact, error) {
	var p params
	if err := module.DecodeParams(req.Params, &p); err != nil {
		return nil, err
	}
	env := []string{
		"VERSION=" + req.Version, "REVISION=" + req.Revision,
		"CONFIG=" + req.Config, "BUILD=" + req.Build, "SOURCE_DIR=" + req.SourceDir,
		"MODIFIED=" + modifiedEnv(req.Modified),
	}
	if p.Exists != "" {
		code, err := sh(ctx, p.Exists, req.Dir, env, log, log)
		if err != nil {
			return nil, fmt.Errorf("exists command: %w", err)
		}
		if code == 0 {
			return nil, module.Conflict("version "+req.Version+" already exists", "")
		}
	}
	code, err := sh(ctx, p.Build, req.Dir, env, log, log)
	if err != nil {
		return nil, fmt.Errorf("build command: %w", err)
	}
	if code != 0 {
		return nil, fmt.Errorf("build command failed with exit code %d", code)
	}
	return &module.Artifact{Version: req.Version, Revision: req.Revision, Modified: req.Modified}, nil
}

// modifiedEnv is the value of MODIFIED: 1 for a modified tree, empty otherwise.
func modifiedEnv(modified bool) string {
	if modified {
		return "1"
	}
	return ""
}
