package cli

import (
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"

	"github.com/spf13/cobra"

	"github.com/alekzonder/onebuilder/internal/config"
	"github.com/alekzonder/onebuilder/internal/runner"
)

const validateLong = `Check the configs without fetching or building anything.

Every config is loaded, the module of every build is looked up and the
build's params are checked against the schema of its module. A notify
command that is not installed is a warning: builds work without it. So is a
report.token_file or report.ca_file that cannot be read.

The builds of a config with source.builds_file are in the repository, which
validate does not fetch: only the config itself is checked. "onebuilder
status" fetches the repository and checks the builds too.`

func discardLogger() *slog.Logger { return slog.New(slog.DiscardHandler) }

// buildsNote says how many builds a valid config has, or where they are.
func buildsNote(cfg *config.Config) string {
	if file := cfg.Source.BuildsFile; file != "" {
		return fmt.Sprintf("builds are read from %s in the repository (checked by \"onebuilder status\")", file)
	}
	if len(cfg.Builds) == 1 {
		return "1 build"
	}
	return fmt.Sprintf("%d builds", len(cfg.Builds))
}

// warnReportFiles warns about a report.token_file or report.ca_file that
// cannot be read. Neither the token nor the URL is printed.
func (a *app) warnReportFiles(cfg *config.Config) {
	for _, f := range []struct{ key, path string }{
		{"report.token_file", cfg.Report.TokenFile},
		{"report.ca_file", cfg.Report.CAFile},
	} {
		if f.path == "" {
			continue
		}
		if _, err := os.ReadFile(f.path); err != nil {
			var pe *fs.PathError
			if errors.As(err, &pe) {
				err = pe.Err
			}
			a.warn("warning: %s: %s %s cannot be read: %v; reports will not be delivered", cfg.File, f.key, f.path, err)
		}
	}
}

func (a *app) validateCmd() *cobra.Command {
	return &cobra.Command{
		Use:     "validate",
		Short:   "Check the configs without building anything",
		Long:    validateLong,
		Example: "  onebuilder validate\n  onebuilder validate -c ./myapp.yaml",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			cfgs, errs, err := a.configs()
			if err != nil {
				return err
			}
			for _, e := range errs {
				a.warn("%v", e)
			}
			bad := len(errs)
			for _, cfg := range cfgs {
				builds := make([]*config.Build, 0, len(cfg.Builds))
				for i := range cfg.Builds {
					builds = append(builds, &cfg.Builds[i])
				}
				if _, err := runner.LoadModules(cmd.Context(), cfg, builds); err != nil {
					a.warn("%s: %v", cfg.File, err)
					bad++
					continue
				}
				if cfg.Notify.Enabled {
					if _, err := exec.LookPath(cfg.Notify.Command); err != nil {
						a.warn("warning: %s: notify.command %q is not installed; builds will run without notifications", cfg.File, cfg.Notify.Command)
					}
				}
				a.warnReportFiles(cfg)
				fmt.Fprintf(a.stdout, "%s: ok, %s\n", filepath.Base(cfg.File), buildsNote(cfg))
			}
			if bad > 0 {
				a.code = exitError
			}
			return nil
		},
	}
}
