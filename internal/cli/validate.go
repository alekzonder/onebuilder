package cli

import (
	"fmt"
	"log/slog"
	"os/exec"
	"path/filepath"

	"github.com/spf13/cobra"

	"github.com/alekzonder/onebuilder/internal/config"
	"github.com/alekzonder/onebuilder/internal/runner"
)

const validateLong = `Check the configs without fetching or building anything.

Every config is loaded, the module of every build is looked up and the
build's params are checked against the schema of its module. A notify
command that is not installed is a warning: builds work without it.`

func discardLogger() *slog.Logger { return slog.New(slog.DiscardHandler) }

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
				noun := "builds"
				if len(builds) == 1 {
					noun = "build"
				}
				fmt.Fprintf(a.stdout, "%s: ok, %d %s\n", filepath.Base(cfg.File), len(builds), noun)
			}
			if bad > 0 {
				a.code = exitError
			}
			return nil
		},
	}
}
