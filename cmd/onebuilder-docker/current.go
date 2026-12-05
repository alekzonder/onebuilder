package main

import (
	"context"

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
	labels, found, err := read(p.ref(p.LatestTag))
	if err != nil || !found {
		return nil, err
	}
	art := &module.Artifact{Version: labels[p.VersionLabel], Revision: labels[p.RevisionLabel], Ref: p.ref(p.LatestTag), Modified: labels[modifiedLabel] == "true"}
	if art.Version != "" {
		art.Ref = p.ref(art.Version)
	}
	return art, nil
}
