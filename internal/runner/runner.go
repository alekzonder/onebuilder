package runner

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/alekzonder/onebuilder/internal/config"
	"github.com/alekzonder/onebuilder/internal/modules"
	"github.com/alekzonder/onebuilder/internal/notify"
	"github.com/alekzonder/onebuilder/internal/schema"
	"github.com/alekzonder/onebuilder/internal/source"
	"github.com/alekzonder/onebuilder/internal/state"
)

// Runner runs configs.
type Runner struct {
	Log *slog.Logger
	// Now is the clock; nil means time.Now.
	Now func() time.Time
	// Notify receives the notifications; nil hands them to onenotify as
	// the config says.
	Notify func(ctx context.Context, m notify.Message)
}

func (r *Runner) now() time.Time {
	if r.Now != nil {
		return r.Now()
	}
	return time.Now()
}

// run is one run of one config.
type run struct {
	r     *Runner
	cfg   *config.Config
	opts  Options
	store *state.Store
	repo  *source.Repo
	mods  map[string]*modules.Info
	rev   string
	// subject is the first line of the message of rev; empty until the
	// repository is fetched.
	subject string
	// modified: the tree of the build holds uncommitted changes.
	modified bool
	// srcDir is the tree the builds are made from: the clone, or the
	// directory of a build from a directory.
	srcDir string
	// published: a build of this run published an artifact.
	published bool
	// images is non-nil only in a full run with a release build.
	images     map[string]releaseImage
	incomplete string
}

// remembers tells whether the run reads and writes the memory of failures,
// blocked builds and the cache: a dry run and a build from a directory do
// not.
func (x *run) remembers() bool { return !x.opts.DryRun && x.opts.From == "" }

// send notifies about an event of the kind (config.OnSuccess or
// config.OnFailure) unless the config or a dry run says not to.
func (x *run) send(ctx context.Context, kind string, m notify.Message) {
	if x.opts.DryRun || !x.cfg.Notifies(kind) {
		return
	}
	if x.r.Notify != nil {
		x.r.Notify(ctx, m)
		return
	}
	(&notify.Sender{Notify: x.cfg.Notify, Log: x.r.Log}).Send(ctx, m)
}

// targets lists the builds of this run: the enabled ones, or the named ones.
func targets(cfg *config.Config, o Options) ([]*config.Build, error) {
	var out []*config.Build
	if len(o.Only) == 0 {
		for i := range cfg.Builds {
			if cfg.Builds[i].Enabled {
				out = append(out, &cfg.Builds[i])
			}
		}
		return out, nil
	}
	for _, name := range o.Only {
		b := cfg.Build(name)
		if b == nil {
			return nil, fmt.Errorf("there is no build %q in %s", name, cfg.File)
		}
		if b.ReleaseManifest {
			return nil, fmt.Errorf("release_manifest build %q requires a full run", name)
		}
		out = append(out, b)
	}
	return out, nil
}

// LoadModules finds the module of every build and checks the build's
// params against the module's schema.
func LoadModules(ctx context.Context, cfg *config.Config, builds []*config.Build) (map[string]*modules.Info, error) {
	mods := map[string]*modules.Info{}
	schemas := map[string]*schema.Schema{}
	for _, b := range builds {
		if _, ok := mods[b.Module]; !ok {
			info, err := modules.Load(ctx, cfg.Paths.Modules, b.Module)
			if err != nil {
				return nil, fmt.Errorf("build %q: %w", b.Name, err)
			}
			mods[b.Module] = info
			if len(info.ParamsSchema) > 0 {
				s, err := schema.Compile(info.ParamsSchema)
				if err != nil {
					return nil, fmt.Errorf("module %q has an invalid params schema: %w", b.Module, err)
				}
				schemas[b.Module] = s
			}
		}
		if (b.ReleaseManifest || b.ReleaseImage != "") && !mods[b.Module].ReleaseManifest {
			return nil, errors.New("release_manifest requires an updated docker module")
		}
		if s := schemas[b.Module]; s != nil {
			if err := s.Validate(b.Params); err != nil {
				return nil, fmt.Errorf("build %q: params: %w", b.Name, err)
			}
		}
	}
	return mods, nil
}

// Run does one run of the config. An error means onebuilder could not do
// its job; failed builds, an unreachable repository and a builds file that
// cannot be used are in the result.
func (r *Runner) Run(ctx context.Context, cfg *config.Config, o Options) (_ *ConfigResult, retErr error) {
	res := &ConfigResult{Config: cfg.Name, Builds: []BuildResult{}}
	x := &run{r: r, cfg: cfg, opts: o, srcDir: cfg.SourceDir()}
	// What is wrong with the builds known before the fetch is told before
	// anything is locked.
	builds, err := x.early(ctx)
	if err != nil {
		return nil, err
	}
	unlock, err := state.Lock(ctx, cfg.StateDir(), o.Wait)
	if errors.Is(err, state.ErrLocked) {
		res.Locked = true
		r.Log.Info("another run is in progress", "config", cfg.Name)
		return res, nil
	}
	if err != nil {
		return nil, fmt.Errorf("cannot lock %s: %w", cfg.StateDir(), err)
	}
	defer unlock()
	// Deferred after unlock, so it runs under the lock.
	defer func() { x.finish(ctx, res, retErr) }()

	x.store = &state.Store{Dir: cfg.StateDir()}
	if o.From != "" {
		res.Revision = x.rev
	} else {
		x.repo = &source.Repo{
			URL: cfg.Source.URL, Ref: cfg.Source.Ref, Dir: cfg.SourceDir(),
			SSHKey: cfg.Source.SSHKey, Timeout: time.Duration(cfg.Source.Timeout),
		}
		if err := x.sync(ctx, res); err != nil || res.SourceError != "" {
			return res, err
		}
		if cfg.Source.BuildsFile != "" {
			if builds, err = x.repoBuilds(ctx, res); err != nil || res.BuildsError != "" {
				return res, err
			}
		}
	}
	if len(builds) > 0 && builds[len(builds)-1].ReleaseManifest {
		x.images = make(map[string]releaseImage)
	}
	for _, b := range builds {
		result, err := x.build(ctx, b)
		if err != nil {
			return res, err
		}
		r.logResult(result)
		res.Builds = append(res.Builds, *result)
	}
	return res, nil
}

// early gives the builds that are known before the repository is fetched:
// those of a directory, or those of the config. Builds kept in the
// repository are not known yet (nil).
func (x *run) early(ctx context.Context) ([]*config.Build, error) {
	switch {
	case x.opts.From != "":
		return x.fromDir(ctx)
	case x.cfg.Source.BuildsFile == "":
		return x.prepare(ctx)
	}
	return nil, nil
}

// prepare picks the builds of the run among the builds of x.cfg and finds
// their modules.
func (x *run) prepare(ctx context.Context) ([]*config.Build, error) {
	builds, err := targets(x.cfg, x.opts)
	if err != nil {
		return nil, err
	}
	x.mods, err = LoadModules(ctx, x.cfg, builds)
	return builds, err
}

// sync fetches the repository. A failure is told about once, and once more
// when the repository can be fetched again.
func (x *run) sync(ctx context.Context, res *ConfigResult) error {
	rev, err := x.repo.Sync(ctx)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		res.SourceError = err.Error()
		// Loud on the run the trouble starts, quiet while it lasts:
		// stderr is what cron mails.
		logf := x.r.Log.Error
		if x.store.SourceFailed() != nil {
			logf = x.r.Log.Info
		}
		logf("cannot fetch the repository", "config", x.cfg.Name, "error", err.Error())
		if x.opts.DryRun {
			return nil
		}
		first, serr := x.store.SetSourceFailed(err.Error(), x.r.now())
		if serr != nil {
			return serr
		}
		if first {
			x.send(ctx, config.OnFailure, notify.SourceFailed(x.cfg.Name, x.cfg.Source.Ref, err.Error()))
		}
		return nil
	}
	x.rev, res.Revision = rev, rev
	x.subject = x.repo.Subject(ctx, rev)
	if x.opts.DryRun {
		return nil
	}
	was, err := x.store.ClearSourceFailed()
	if err != nil {
		return err
	}
	if was != nil {
		x.send(ctx, config.OnFailure, notify.SourceRecovered(x.cfg.Name, was.Since, x.r.now()))
	}
	return nil
}

func (r *Runner) logResult(b *BuildResult) {
	attrs := []any{"config", b.Config, "build", b.Build, "status", b.Status, "revision", source.Short(b.Revision)}
	if b.Version != "" {
		attrs = append(attrs, "version", b.Version)
	}
	if b.Reason != "" {
		attrs = append(attrs, "reason", b.Reason)
	}
	switch {
	case b.Status == StatusGaveUp:
		// Told about when the last attempt failed; a reminder since.
		r.Log.Info("build gave up", attrs...)
	case b.Status == StatusBlocked && b.lasting:
		r.Log.Info("build blocked", append(attrs, "stage", b.Stage, "error", b.Error)...)
	case b.Status == StatusFailed, b.Status == StatusBlocked:
		r.Log.Error("build "+b.Status, append(attrs, "stage", b.Stage, "error", b.Error)...)
	default:
		r.Log.Info("build "+b.Status, attrs...)
	}
}
