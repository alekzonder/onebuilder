package runner

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/alekzonder/onebuilder/internal/config"
	"github.com/alekzonder/onebuilder/internal/notify"
	"github.com/alekzonder/onebuilder/internal/source"
)

// repoBuilds reads the builds from the builds file of the fetched commit
// and picks the builds of the run. A file that cannot be used is in the
// result and nothing is built; an error means the run cannot go on.
func (x *run) repoBuilds(ctx context.Context, res *ConfigResult) ([]*config.Build, error) {
	file := x.cfg.Source.BuildsFile
	cfg, err := x.readBuilds(ctx)
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err != nil {
		return nil, x.buildsFailed(ctx, res, err)
	}
	x.cfg = cfg
	builds, err := targets(cfg, x.opts)
	if err != nil {
		// A build that --build names and the file does not have: the
		// file is not to blame.
		return nil, fmt.Errorf("%w (builds are read from %s at %s)", err, file, source.Short(x.rev))
	}
	if err := x.loadDisabled(ctx, builds); err != nil {
		return nil, fmt.Errorf("%s at %s: %w", file, source.Short(x.rev), err)
	}
	if x.opts.DryRun {
		return builds, nil
	}
	was, err := x.store.ClearBuildsFailed()
	if err != nil {
		return nil, err
	}
	if was != nil {
		x.send(ctx, config.OnFailure, notify.BuildsFileRecovered(cfg.Name, file, was.Since, x.r.now()))
	}
	return builds, nil
}

// loadDisabled finds the modules of the disabled builds that --build asks
// for. What is wrong with such a build stops this run and nothing else:
// the runs without --build do not look at it, so the file is not broken.
func (x *run) loadDisabled(ctx context.Context, builds []*config.Build) error {
	var disabled []*config.Build
	for _, b := range builds {
		if !b.Enabled {
			disabled = append(disabled, b)
		}
	}
	mods, err := LoadModules(ctx, x.cfg, disabled)
	if err != nil {
		return err
	}
	for name, info := range mods {
		x.mods[name] = info
	}
	return nil
}

// readBuilds gives the config with the builds of the fetched commit and
// finds their modules. Every enabled build is checked, whatever this run
// builds: the file is either good or not.
func (x *run) readBuilds(ctx context.Context) (*config.Config, error) {
	data, err := x.repo.File(ctx, x.rev, x.cfg.Source.BuildsFile)
	if errors.Is(err, source.ErrNoFile) {
		return nil, errors.New("there is no such file in the commit")
	}
	if err != nil {
		return nil, err
	}
	return x.useBuilds(ctx, data)
}

// useBuilds gives the config with the builds of a builds file and finds
// the modules of its enabled builds.
func (x *run) useBuilds(ctx context.Context, data []byte) (*config.Config, error) {
	builds, err := x.cfg.ParseBuilds(data)
	if err != nil {
		return nil, err
	}
	cfg := x.cfg.WithBuilds(builds)
	var check []*config.Build
	for i := range cfg.Builds {
		if b := &cfg.Builds[i]; b.Enabled {
			check = append(check, b)
		}
	}
	if x.mods, err = LoadModules(ctx, cfg, check); err != nil {
		return nil, err
	}
	return cfg, nil
}

// buildsFailed reports a builds file that cannot be used. It is told about
// once, and once more when the file can be used again.
func (x *run) buildsFailed(ctx context.Context, res *ConfigResult, cause error) error {
	file := x.cfg.Source.BuildsFile
	// yaml reports in several lines.
	res.BuildsError = fmt.Sprintf("%s at %s: %s", file, source.Short(x.rev), strings.Join(strings.Fields(cause.Error()), " "))
	// Loud on the run the trouble starts, quiet while it lasts.
	logf := x.r.Log.Error
	if x.store.BuildsFailed() != nil {
		logf = x.r.Log.Info
	}
	logf("cannot use the builds file", "config", x.cfg.Name, "file", file, "revision", source.Short(x.rev), "error", cause.Error())
	if x.opts.DryRun {
		return nil
	}
	first, err := x.store.SetBuildsFailed(cause.Error(), x.r.now())
	if err != nil {
		return err
	}
	if first {
		x.send(ctx, config.OnFailure, notify.BuildsFileFailed(x.cfg.Name, file, x.rev, cause.Error()))
	}
	return nil
}
