package runner

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/alekzonder/onebuilder/internal/config"
	"github.com/alekzonder/onebuilder/internal/source"
)

// fromDir reads the working tree of a build from a directory and picks the
// builds of the run: from the config, or from the builds file in the
// directory as it is on disk. What is wrong with the directory or the file
// is an error of the run: nothing is locked and nothing is reported.
func (x *run) fromDir(ctx context.Context) ([]*config.Build, error) {
	if len(x.opts.Only) == 0 {
		return nil, errors.New("--from needs --build: name the builds to build from the directory")
	}
	w, err := source.OpenWorkdir(ctx, x.opts.From, time.Duration(x.cfg.Source.Timeout))
	if err != nil {
		return nil, err
	}
	x.rev, x.subject, x.modified, x.srcDir = w.Revision, w.Subject, w.Modified, w.Root
	if x.cfg.Source.BuildsFile == "" {
		return x.prepare(ctx)
	}
	return x.diskBuilds(ctx, w.Root)
}

// diskBuilds reads the builds from the builds file in root. Every enabled
// build is checked, as when the file is read from a commit.
func (x *run) diskBuilds(ctx context.Context, root string) ([]*config.Build, error) {
	name := x.cfg.Source.BuildsFile
	file := filepath.Join(root, filepath.FromSlash(name))
	data, err := os.ReadFile(file)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("there is no %s in %s", name, root)
	}
	if err != nil {
		var pe *fs.PathError
		if errors.As(err, &pe) {
			err = pe.Err
		}
		return nil, fmt.Errorf("%s: %w", file, err)
	}
	cfg, err := x.useBuilds(ctx, data)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		// yaml reports in several lines.
		return nil, fmt.Errorf("%s: %s", file, strings.Join(strings.Fields(err.Error()), " "))
	}
	x.cfg = cfg
	for _, b := range x.opts.Only {
		if cfg.Build(b) == nil {
			return nil, fmt.Errorf("there is no build %q in %s", b, file)
		}
	}
	builds, err := targets(cfg, x.opts)
	if err != nil {
		return nil, err
	}
	if err := x.loadDisabled(ctx, builds); err != nil {
		return nil, fmt.Errorf("%s: %w", file, err)
	}
	return builds, nil
}
