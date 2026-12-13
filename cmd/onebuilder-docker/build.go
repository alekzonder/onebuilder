package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/alekzonder/onebuilder/pkg/module"
)

// maxProbe is how many taken tags in a row the module looks past.
const maxProbe = 1000

// How often and how patiently a tag is moved to the new image.
const moveTries = 5

var retryWait = time.Second

var digestRE = regexp.MustCompile(`digest: (sha256:[0-9a-f]+)`)

// job is one build of one version.
type job struct {
	d   *docker
	p   *params
	req module.BuildRequest
	tag string // <image>:<version>
}

func buildArtifact(ctx context.Context, req module.BuildRequest, log io.Writer) (*module.Artifact, error) {
	p, err := decode(req.Params)
	if err != nil {
		return nil, err
	}
	j := &job{d: &docker{ctx: ctx, log: log, dir: req.Dir}, p: p, req: req, tag: p.ref(req.Version)}
	if err := j.conflict(); err != nil {
		return nil, err
	}
	if err := j.build(); err != nil {
		return nil, err
	}
	digest, err := j.publish()
	if err != nil {
		return nil, err
	}
	return &module.Artifact{Version: req.Version, Revision: req.Revision, Ref: j.tag, Digest: digest, Modified: req.Modified}, nil
}

// conflict answers "taken" when the version's tag exists, with the first
// free number after it: a tag is never overwritten.
func (j *job) conflict() error {
	taken, err := j.d.exists(j.p, j.tag)
	if err != nil || !taken {
		return err
	}
	msg := fmt.Sprintf("tag %s already exists", j.req.Version)
	n, convErr := strconv.ParseInt(j.req.Version, 10, 64)
	if convErr != nil {
		return module.Conflict(msg, "")
	}
	for i := int64(1); i <= maxProbe; i++ {
		next := strconv.FormatInt(n+i, 10)
		taken, err := j.d.exists(j.p, j.p.ref(next))
		if err != nil {
			return err
		}
		if !taken {
			return module.Conflict(msg, next)
		}
	}
	return module.Conflict(msg, "")
}

// labels are what the image must carry, in a fixed order. The modified
// label is always set: an image inherits the labels of its FROM image, and
// a clean build must not inherit "true".
func (j *job) labels() [][2]string {
	labels := [][2]string{
		{j.p.VersionLabel, j.req.Version},
		{j.p.RevisionLabel, j.req.Revision},
		{buildLabel, j.req.Config + "/" + j.req.Build},
		{modifiedLabel, strconv.FormatBool(j.req.Modified)},
	}
	if j.req.VerifyDigest {
		if j.p.VersionLabel != defaultVersionLabel {
			labels = append(labels, [2]string{defaultVersionLabel, j.req.Version})
		}
		if j.p.RevisionLabel != defaultRevisionLabel {
			labels = append(labels, [2]string{defaultRevisionLabel, j.req.Revision})
		}
	}
	if j.req.ReleaseManifest != "" {
		labels = append(labels, [2]string{module.ReleaseManifestLabel, j.req.ReleaseManifest})
	}
	return labels
}

func (j *job) labelArgs() []string {
	var args []string
	for _, l := range j.labels() {
		args = append(args, "--label", l[0]+"="+l[1])
	}
	return args
}

// build leaves the local image <image>:<version> with its labels.
func (j *job) build() error {
	if j.p.Command != "" {
		return j.custom()
	}
	args := append([]string{"build"}, j.labelArgs()...)
	args = append(args, "-f", j.p.Dockerfile, "-t", j.tag)
	keys := make([]string, 0, len(j.p.BuildArgs))
	for k := range j.p.BuildArgs {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		args = append(args, "--build-arg", k+"="+j.p.BuildArgs[k])
	}
	if j.p.Target != "" {
		args = append(args, "--target", j.p.Target)
	}
	if j.p.Platform != "" {
		args = append(args, "--platform", j.p.Platform)
	}
	args = append(args, j.p.Context)
	if _, _, err := j.d.run(true, args...); err != nil {
		// What docker printed is in the log; the error stays short.
		return failure("docker build", "", err)
	}
	return nil
}

// custom runs the config's own build command and checks what it left.
func (j *job) custom() error {
	env := []string{
		"IMAGE=" + j.p.Image, "VERSION=" + j.req.Version, "REVISION=" + j.req.Revision,
		"TAG=" + j.tag, "PLATFORM=" + j.p.Platform, "LABELS=" + strings.Join(j.labelArgs(), " "),
	}
	if err := j.d.sh(j.p.Command, env); err != nil {
		return err
	}
	labels, found, err := j.d.localLabels(j.tag)
	if err != nil {
		return err
	}
	if !found {
		return fmt.Errorf("the build command left no image %s; it must build and tag it", j.tag)
	}
	for _, l := range j.labels() {
		if labels[l[0]] != l[1] {
			return fmt.Errorf("image %s lacks label %s=%s; pass $LABELS to docker build", j.tag, l[0], l[1])
		}
	}
	return nil
}

// pushed pushes a tag and returns the digest the registry has for it.
func (j *job) pushed(ref string) (string, error) {
	out, stderr, err := j.d.run(true, "push", ref)
	if err != nil {
		return "", failure("docker push "+ref, stderr, err)
	}
	m := digestRE.FindAllStringSubmatch(out+stderr, -1)
	if len(m) == 0 {
		return "", fmt.Errorf("docker push %s reported no digest", ref)
	}
	return m[len(m)-1][1], nil
}

// publish pushes the version, then moves the other tags to it, latest last:
// a build that fails half-way leaves a taken number but not a new "current
// version".
func (j *job) publish() (string, error) {
	tags := append(append([]string{}, j.p.Tags...), j.p.LatestTag)
	if !j.p.push() {
		for _, t := range tags {
			if _, stderr, err := j.d.run(true, "tag", j.tag, j.p.ref(t)); err != nil {
				return "", failure("docker tag "+j.p.ref(t), stderr, err)
			}
		}
		id, _, _ := j.d.run(false, "image", "inspect", "--format", "{{.Id}}", j.tag)
		return strings.TrimSpace(id), nil
	}
	digest, err := j.pushed(j.tag)
	if err != nil {
		return "", err
	}
	if j.req.VerifyDigest {
		if err := j.d.verify(j.tag, digest); err != nil {
			return "", err
		}
	}
	for _, t := range tags {
		if err := j.move(j.p.ref(t), digest); err != nil {
			return "", err
		}
	}
	// The other tags keep the image; version tags would pile up locally.
	_, _, _ = j.d.run(false, "image", "rm", j.tag)
	return digest, nil
}

// move makes ref name the image of the version. On a host where something
// else pulls the same tag, the local tag can be moved back between "tag"
// and "push": the pushed digest is compared and the step repeated.
func (j *job) move(ref, want string) error {
	var last error
	for try := 1; try <= moveTries; try++ {
		if try > 1 {
			select {
			case <-j.d.ctx.Done():
				return j.d.ctx.Err()
			case <-time.After(retryWait):
			}
		}
		if _, stderr, err := j.d.run(true, "tag", j.tag, ref); err != nil {
			last = failure("docker tag "+ref, stderr, err)
			continue
		}
		got, err := j.pushed(ref)
		if err != nil {
			return err
		}
		if got == want {
			return nil
		}
		last = fmt.Errorf("%s names %s after the push, not %s", ref, got, want)
	}
	if last == nil {
		last = errors.New("unknown reason")
	}
	return fmt.Errorf("could not move %s to version %s: %w", ref, j.req.Version, last)
}
