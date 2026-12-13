package main

import (
	"context"
	"fmt"
	"regexp"

	"github.com/alekzonder/onebuilder/internal/plan"
	"github.com/alekzonder/onebuilder/pkg/module"
)

// currentArtifact reads the version and the commit from the labels of the
// image the latest tag names.
func currentArtifact(ctx context.Context, req module.CurrentRequest) (*module.Artifact, error) {
	p, err := decode(req.Params)
	if err != nil {
		return nil, err
	}
	d := &docker{ctx: ctx}
	read := d.remoteLabels
	if !p.push() {
		read = d.localLabels
	}
	ref := p.ref(p.LatestTag)
	var digest string
	if req.VerifyDigest {
		if !p.push() {
			return nil, fmt.Errorf("digest verification requires push")
		}
		digest, err = d.remoteDigest(ref)
		if err != nil || digest == "" {
			return nil, err
		}
		ref = p.Image + "@" + digest
	}
	labels, found, err := read(ref)
	if req.VerifyDigest && err == nil && !found {
		return nil, fmt.Errorf("image %s disappeared", ref)
	}
	if err != nil || !found {
		return nil, err
	}
	art := &module.Artifact{Version: labels[p.VersionLabel], Revision: labels[p.RevisionLabel], Ref: p.ref(p.LatestTag), Modified: labels[modifiedLabel] == "true"}
	if art.Version != "" {
		art.Ref = p.ref(art.Version)
	}
	if req.VerifyDigest {
		if !plan.ValidVersion(art.Version) {
			return nil, fmt.Errorf("image %s lacks a valid version", ref)
		}
		if err := d.verify(art.Ref, digest); err != nil {
			return nil, err
		}
		// An older custom-label image cannot be reused by an OCI reader.
		// Keep the version for numbering but invalidate the revision for planning.
		if labels[defaultVersionLabel] != art.Version || labels[defaultRevisionLabel] != art.Revision {
			art.Revision = ""
		}
		art.Digest = digest
		art.ReleaseManifest = labels[module.ReleaseManifestLabel]
	}
	return art, nil
}

var registryDigest = regexp.MustCompile(`(?m)^Digest:[ \t]+(sha256:[0-9a-f]{64})[ \t]*$`)

// Read the top-level digest, including the index for a multi-platform image.
func (d *docker) remoteDigest(ref string) (string, error) {
	out, stderr, err := d.run(false, "buildx", "imagetools", "inspect", ref)
	if err != nil {
		if missing(stderr) {
			return "", nil
		}
		return "", failure("reading digest of "+ref, stderr, err)
	}
	match := registryDigest.FindStringSubmatch(out)
	if match == nil {
		return "", fmt.Errorf("no registry digest for %s", ref)
	}
	return match[1], nil
}

func (d *docker) verify(ref, want string) error {
	got, err := d.remoteDigest(ref)
	if err != nil {
		return err
	}
	if got == "" || got != want {
		return fmt.Errorf("version tag %s is missing or has a different digest", ref)
	}
	return nil
}
