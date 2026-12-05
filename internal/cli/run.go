package cli

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/alekzonder/onebuilder/internal/config"
	"github.com/alekzonder/onebuilder/internal/output"
	"github.com/alekzonder/onebuilder/internal/runner"
)

type runOptions struct {
	builds  []string
	retry   bool
	rebuild bool
	noTest  bool
	dryRun  bool
	from    string
	wait    time.Duration
	format  string
}

const runLong = `Do one run of every config.

For each config: take its lock, fetch the repository, and for every enabled
build compare the last published artifact with the commit of source.ref. A
build runs when there is no artifact yet or when a path of its "watch" (and
not of its "ignore") changed since the commit the artifact was built from.
A build without "watch" runs on every new commit. A build that runs:
checkout, the "test" command, then the module builds and publishes the next
version.

With source.builds_file the builds are not in the config: they are read from
that file of the fetched commit. When the file changed since an artifact was
built, the build runs whatever its "watch" says. A file that cannot be used
is reported once and nothing of the config is built until it is fixed.

With --from <dir> the builds named by --build are built from a git working
tree on disk, uncommitted changes included, at the commit of its HEAD. The
directory must be the root of the tree; nothing in it is changed and the
clone is not used. Of the state of the config only the lock and the report
file are touched, and after a published build its cache entry and its failure
memory of the commit just built are removed. A build made from a tree with
uncommitted changes is marked "modified tree".

A config that another run is working on is skipped (LOCKED); that is not an
error. A commit whose build failed fail_attempts times is not tried again
until there is a new commit, --retry, --build or --rebuild.`

const runExample = `  onebuilder
  onebuilder run -c /etc/onebuilder/myapp.yaml
  onebuilder --dry-run
  onebuilder -c /etc/onebuilder/myapp.yaml --build api --build worker
  onebuilder --build myapp/api
  onebuilder -c /etc/onebuilder/myapp.yaml --build api --from .
  onebuilder -c /etc/onebuilder/myapp.yaml --rebuild
  onebuilder --retry -o json`

func addRunFlags(cmd *cobra.Command, o *runOptions) {
	cmd.Flags().StringArrayVar(&o.builds, "build", nil, "run only this build, without the checks that would skip it; <build> with one config, <config>/<build> with several; repeatable")
	cmd.Flags().BoolVar(&o.rebuild, "rebuild", false, "run every enabled build, without the checks that would skip it")
	cmd.Flags().BoolVar(&o.noTest, "no-test", false, "skip the tests of the builds named by --build")
	cmd.Flags().StringVar(&o.from, "from", "", "build from this directory as it is on disk, uncommitted changes included; needs --build")
	cmd.Flags().BoolVar(&o.retry, "retry", false, "try again the builds that gave up on their commit")
	cmd.Flags().BoolVar(&o.dryRun, "dry-run", false, "fetch and decide, but run no tests, build nothing and notify nobody")
	cmd.Flags().DurationVar(&o.wait, "wait", 0, "wait this long for a config another run is working on, e.g. 10m (default: skip it)")
	cmd.Flags().StringVarP(&o.format, "output", "o", "text", "output format: text or json")
}

func (a *app) runCmd() *cobra.Command {
	o := &runOptions{}
	cmd := &cobra.Command{
		Use:     "run",
		Short:   "Build what changed (the default command)",
		Long:    runLong,
		Example: runExample,
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return a.run(cmd.Context(), o)
		},
	}
	addRunFlags(cmd, o)
	return cmd
}

func checkFormat(format string) error {
	if format != "text" && format != "json" {
		return fmt.Errorf("unknown output format %q (expected text or json)", format)
	}
	return nil
}

// checkFrom checks the flags that go with --from and makes its path
// absolute.
func checkFrom(o *runOptions) error {
	if o.from == "" {
		return nil
	}
	if len(o.builds) == 0 {
		return errors.New("--from needs --build: name the builds to build from the directory")
	}
	if o.rebuild || o.retry || o.dryRun {
		return errors.New("--from cannot be used with --rebuild, --retry or --dry-run")
	}
	abs, err := filepath.Abs(o.from)
	if err != nil {
		return fmt.Errorf("--from %s: %w", o.from, err)
	}
	o.from = abs
	return nil
}

// selectBuilds sorts the --build values by config. A plain <build> needs
// exactly one config; <config>/<build> names the config.
func selectBuilds(cfgs []*config.Config, builds []string) (map[string][]string, error) {
	only := map[string][]string{}
	for _, b := range builds {
		cfgName, build, qualified := strings.Cut(b, "/")
		if !qualified {
			if len(cfgs) != 1 {
				return nil, fmt.Errorf("--build %s: with several configs write it as <config>/<build>, or name one config with --config", b)
			}
			cfgName, build = cfgs[0].Name, b
		}
		var cfg *config.Config
		for _, c := range cfgs {
			if c.Name == cfgName {
				cfg = c
			}
		}
		if cfg == nil {
			return nil, fmt.Errorf("--build %s: there is no config named %q", b, cfgName)
		}
		// Builds kept in the repository are known after the fetch: the
		// run itself tells when there is no such build.
		if cfg.Source.BuildsFile == "" && cfg.Build(build) == nil {
			return nil, fmt.Errorf("--build %s: there is no build %q in %s", b, build, cfg.File)
		}
		only[cfgName] = append(only[cfgName], build)
	}
	return only, nil
}

// runConfigs runs every config and collects the results. A config that
// cannot be run is reported and does not stop the others.
func (a *app) runConfigs(ctx context.Context, cfgs []*config.Config, only map[string][]string, opts runner.Options, quiet bool) ([]*runner.ConfigResult, bool) {
	var results []*runner.ConfigResult
	failed := false
	for _, cfg := range cfgs {
		if len(only) > 0 && len(only[cfg.Name]) == 0 {
			continue
		}
		o := opts
		o.Only = only[cfg.Name]
		res, err := a.runConfig(ctx, cfg, o, quiet)
		if res != nil {
			results = append(results, res)
		}
		if err != nil {
			failed = true
			a.warn("%s: %v", cfg.Name, err)
		}
		if ctx.Err() != nil {
			break
		}
	}
	return results, failed
}

func (a *app) runConfig(ctx context.Context, cfg *config.Config, o runner.Options, quiet bool) (*runner.ConfigResult, error) {
	r := &runner.Runner{Log: discardLogger()}
	if !quiet {
		log, closer, err := a.logger(cfg)
		if err != nil {
			return nil, err
		}
		defer closer.Close()
		r.Log = log
	}
	return r.Run(ctx, cfg, o)
}

func (a *app) run(ctx context.Context, o *runOptions) error {
	if err := checkFormat(o.format); err != nil {
		return err
	}
	cfgs, errs, err := a.configs()
	if err != nil {
		return err
	}
	for _, e := range errs {
		a.warn("%v", e)
	}
	if err := checkFrom(o); err != nil {
		return err
	}
	if o.rebuild && len(o.builds) > 0 {
		return errors.New("--rebuild cannot be used with --build: --rebuild runs every enabled build, --build only the named ones")
	}
	if o.noTest && len(o.builds) == 0 {
		return errors.New("--no-test needs --build: tests are skipped only for builds named on the command line")
	}
	only, err := selectBuilds(cfgs, o.builds)
	if err != nil {
		return err
	}
	if o.from != "" && len(only) > 1 {
		return errors.New("--from builds one config at a time; the --build values name several")
	}
	opts := runner.Options{Retry: o.retry, DryRun: o.dryRun, Wait: o.wait, Rebuild: o.rebuild, NoTest: o.noTest, From: o.from}
	results, failed := a.runConfigs(ctx, cfgs, only, opts, false)
	if err := output.Write(a.stdout, o.format, results); err != nil {
		return err
	}
	a.code = output.ExitCode(results)
	if failed || len(errs) > 0 {
		a.code = exitError
	}
	return nil
}
