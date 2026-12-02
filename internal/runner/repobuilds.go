package runner

import (
	"context"
	"errors"
	"fmt"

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

// readBuilds gives the config with the builds of the fetched commit and
// finds their modules. Every enabled build and every build named by --build
// is checked, whatever this run builds: the file is either good or not.
func (x *run) readBuilds(ctx context.Context) (*config.Config, error) {
	data, err := x.repo.File(ctx, x.rev, x.cfg.Source.BuildsFile)
	if errors.Is(err, source.ErrNoFile) {
		return nil, errors.New("there is no such file in the commit")
	}
	if err != nil {
		return nil, err
	}
	builds, err := x.cfg.ParseBuilds(data)
	if err != nil {
		return nil, err
	}
	cfg := x.cfg.WithBuilds(builds)
	var check []*config.Build
	for i := range cfg.Builds {
		if b := &cfg.Builds[i]; b.Enabled || x.opts.forced(b.Name) == "--build" {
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
	res.BuildsError = fmt.Sprintf("%s at %s: %s", file, source.Short(x.rev), cause.Error())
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
