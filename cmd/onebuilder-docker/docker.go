package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"regexp"
	"sort"
	"strings"
	"syscall"
	"time"

	"github.com/alekzonder/onebuilder/pkg/module"
)

// The labels an image carries by default.
const (
	defaultVersionLabel  = "org.opencontainers.image.version"
	defaultRevisionLabel = "org.opencontainers.image.revision"
	buildLabel           = "io.onebuilder.build"
	modifiedLabel        = "io.onebuilder.modified"
)

type params struct {
	Image         string            `json:"image"`
	Dockerfile    string            `json:"dockerfile"`
	Context       string            `json:"context"`
	BuildArgs     map[string]string `json:"build_args"`
	Target        string            `json:"target"`
	Platform      string            `json:"platform"`
	Push          *bool             `json:"push"`
	LatestTag     string            `json:"latest_tag"`
	Tags          []string          `json:"tags"`
	VersionLabel  string            `json:"version_label"`
	RevisionLabel string            `json:"revision_label"`
	Command       string            `json:"command"`
}

func decode(raw json.RawMessage) (*params, error) {
	p := &params{
		Dockerfile: "Dockerfile", Context: ".", LatestTag: "latest",
		VersionLabel: defaultVersionLabel, RevisionLabel: defaultRevisionLabel,
	}
	if err := module.DecodeParams(raw, p); err != nil {
		return nil, err
	}
	if p.Image == "" {
		return nil, errors.New(`param "image" is required`)
	}
	if i := strings.LastIndex(p.Image, "/"); strings.ContainsAny(p.Image[i+1:], ":@") {
		return nil, errors.New(`param "image" must not have a tag or a digest: the module adds the version itself`)
	}
	return p, nil
}

func (p *params) push() bool { return p.Push == nil || *p.Push }

func (p *params) ref(tag string) string { return p.Image + ":" + tag }

// docker runs the docker CLI.
type docker struct {
	ctx context.Context
	// log receives what a person would want to read about a build; nil
	// for quiet questions.
	log io.Writer
	// dir is the working directory of builds.
	dir string
}

// run executes "docker args..." and returns its stdout and stderr. With
// show, both also go to the log as they are produced.
func (d *docker) run(show bool, args ...string) (string, string, error) {
	cmd := exec.CommandContext(d.ctx, "docker", args...)
	cmd.Dir = d.dir
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if show && d.log != nil {
		fmt.Fprintf(d.log, "$ docker %s\n", strings.Join(masked(args), " "))
		cmd.Stdout = io.MultiWriter(&stdout, d.log)
		cmd.Stderr = io.MultiWriter(&stderr, d.log)
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = time.Second
	err := cmd.Run()
	if d.ctx.Err() != nil {
		err = fmt.Errorf("stopped: %w", d.ctx.Err())
	}
	return stdout.String(), stderr.String(), err
}

// masked hides the values of build args: they are often tokens, and the
// log ends up in files and notifications.
func masked(args []string) []string {
	out := append([]string{}, args...)
	for i := 1; i < len(out); i++ {
		if name, _, ok := strings.Cut(out[i], "="); ok && out[i-1] == "--build-arg" {
			out[i] = name + "=***"
		}
	}
	return out
}

// failure words an error of a docker command in one line.
func failure(what string, stderr string, err error) error {
	var exit *exec.ExitError
	if !errors.As(err, &exit) {
		return fmt.Errorf("%s: %w", what, err)
	}
	if line := lastLine(stderr); line != "" {
		return fmt.Errorf("%s failed: %s", what, line)
	}
	return fmt.Errorf("%s failed with exit code %d", what, exit.ExitCode())
}

func lastLine(s string) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	return strings.Join(strings.Fields(lines[len(lines)-1]), " ")
}

// A registry that refuses to answer often words it like "not found"
// ("repository does not exist or may require authorization"). A refusal is
// never "there is no such image": that would start the numbering over.
var (
	deniedRE   = regexp.MustCompile(`(?i)denied|unauthori[sz]ed|authentication|authorization|forbidden|insufficient_scope|may require`)
	notFoundRE = regexp.MustCompile(`(?i)manifest unknown|no such manifest|no such image|: not found`)
	noBuildxRE = regexp.MustCompile(`(?i)is not a docker command|unknown command|unknown flag|unknown shorthand flag`)
)

// missing reports whether docker said that the image does not exist.
func missing(stderr string) bool {
	return notFoundRE.MatchString(stderr) && !deniedRE.MatchString(stderr)
}

// labelsOf extracts the labels from "docker buildx imagetools inspect
// --format {{json .Image}}": the image config, or for an image of several
// platforms a map of them, of which the first by name is taken.
func labelsOf(out string) (map[string]string, error) {
	type imageConfig struct {
		Config *struct {
			Labels map[string]string `json:"Labels"`
		} `json:"config"`
	}
	var single imageConfig
	if err := json.Unmarshal([]byte(out), &single); err != nil {
		return nil, fmt.Errorf("cannot read the image config: %w", err)
	}
	if single.Config != nil {
		return single.Config.Labels, nil
	}
	var multi map[string]imageConfig
	if err := json.Unmarshal([]byte(out), &multi); err != nil || len(multi) == 0 {
		return nil, nil
	}
	platforms := make([]string, 0, len(multi))
	for p := range multi {
		platforms = append(platforms, p)
	}
	sort.Strings(platforms)
	if c := multi[platforms[0]].Config; c != nil {
		return c.Labels, nil
	}
	return nil, nil
}

// localLabels reads the labels of an image in the local docker.
func (d *docker) localLabels(ref string) (map[string]string, bool, error) {
	out, stderr, err := d.run(false, "image", "inspect", "--format", "{{json .Config.Labels}}", ref)
	if err != nil {
		if missing(stderr) {
			return nil, false, nil
		}
		return nil, false, failure("docker image inspect "+ref, stderr, err)
	}
	labels := map[string]string{}
	if err := json.Unmarshal([]byte(out), &labels); err != nil {
		return nil, false, fmt.Errorf("cannot read the labels of %s: %w", ref, err)
	}
	return labels, true, nil
}

// remoteLabels reads the labels of an image in the registry, without
// pulling it when buildx is there.
func (d *docker) remoteLabels(ref string) (map[string]string, bool, error) {
	out, stderr, err := d.run(false, "buildx", "imagetools", "inspect", ref, "--format", "{{json .Image}}")
	switch {
	case err == nil:
		labels, err := labelsOf(out)
		return labels, err == nil, err
	case noBuildxRE.MatchString(stderr):
		return d.pulledLabels(ref)
	case missing(stderr):
		return nil, false, nil
	}
	return nil, false, failure("reading "+ref, stderr, err)
}

// pulledLabels is the way without buildx: pull the image, then look at it.
func (d *docker) pulledLabels(ref string) (map[string]string, bool, error) {
	if _, stderr, err := d.run(false, "pull", "-q", ref); err != nil {
		if missing(stderr) {
			return nil, false, nil
		}
		return nil, false, failure("docker pull "+ref, stderr, err)
	}
	return d.localLabels(ref)
}

// exists reports whether the tag is taken: in the registry, or with
// push: false in the local docker.
func (d *docker) exists(p *params, ref string) (bool, error) {
	if !p.push() {
		_, found, err := d.localLabels(ref)
		return found, err
	}
	_, stderr, err := d.run(false, "buildx", "imagetools", "inspect", ref)
	if err != nil && noBuildxRE.MatchString(stderr) {
		_, stderr, err = d.run(false, "manifest", "inspect", ref)
	}
	switch {
	case err == nil:
		return true, nil
	case missing(stderr):
		return false, nil
	}
	return false, failure("looking for "+ref, stderr, err)
}

// sh runs a command of the config in the build's directory.
func (d *docker) sh(command string, env []string) error {
	cmd := exec.CommandContext(d.ctx, "sh", "-c", command)
	cmd.Dir = d.dir
	cmd.Env = append(os.Environ(), env...)
	cmd.Stdout, cmd.Stderr = d.log, d.log
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = time.Second
	err := cmd.Run()
	var exit *exec.ExitError
	switch {
	case d.ctx.Err() != nil:
		return fmt.Errorf("the build command was stopped: %w", d.ctx.Err())
	case err == nil, errors.Is(err, exec.ErrWaitDelay):
		return nil
	case errors.As(err, &exit):
		return fmt.Errorf("the build command failed with exit code %d", exit.ExitCode())
	}
	return fmt.Errorf("the build command: %w", err)
}
