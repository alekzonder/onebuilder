package cli

import (
	"errors"
	"fmt"
	"time"

	"github.com/spf13/cobra"

	"github.com/alekzonder/onebuilder/internal/config"
	"github.com/alekzonder/onebuilder/internal/rotate"
	"github.com/alekzonder/onebuilder/internal/state"
)

const logrotateLong = `Rotate the logs and remove old build logs of every config.

Log: when <log.dir>/<name>/onebuilder.log is larger than log.rotate.max_size
it becomes onebuilder.log.1 (.gz with compress) and older files move up.
Rotated files beyond log.rotate.keep or older than log.rotate.max_age are
removed.

Build logs: every build attempt writes the output of its tests and of its
module to <log.dir>/<name>/builds/. Files older than log.rotate.max_age are
removed.

A config that a run is working on is skipped. Run it from cron, e.g. once a
day.`

func (a *app) logrotateCmd() *cobra.Command {
	return &cobra.Command{
		Use:     "logrotate",
		Short:   "Rotate logs and remove old build logs",
		Long:    logrotateLong,
		Example: "  onebuilder logrotate\n\n  # crontab\n  29 3 * * *  root  onebuilder logrotate >/dev/null",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			cfgs, errs, err := a.configs()
			if err != nil {
				return err
			}
			for _, e := range errs {
				a.warn("%v", e)
				a.code = exitError
			}
			for _, cfg := range cfgs {
				if err := a.rotate(cmd, cfg); err != nil {
					a.warn("%s: %v", cfg.Name, err)
					a.code = exitError
				}
			}
			return nil
		},
	}
}

// rotate works under the config's lock, so that a log is never compressed
// while a run is still writing to it.
func (a *app) rotate(cmd *cobra.Command, cfg *config.Config) error {
	unlock, err := state.Lock(cmd.Context(), cfg.StateDir(), 0)
	if errors.Is(err, state.ErrLocked) {
		fmt.Fprintf(a.stdout, "%s: skipped, a run is in progress\n", cfg.Name)
		return nil
	}
	if err != nil {
		return err
	}
	defer unlock()
	now := time.Now()
	rotated, err := rotate.Logs(cfg.LogFile(), cfg.Log.Rotate, now)
	if err != nil {
		return err
	}
	if rotated {
		fmt.Fprintf(a.stdout, "%s: rotated %s\n", cfg.Name, cfg.LogFile())
	} else {
		fmt.Fprintf(a.stdout, "%s: nothing to rotate (%s)\n", cfg.Name, cfg.LogFile())
	}
	removed, err := rotate.Builds(cfg.BuildsLogDir(), time.Duration(cfg.Log.Rotate.MaxAge), now)
	if err != nil {
		return fmt.Errorf("cannot clean the build logs: %w", err)
	}
	noun := "build logs"
	if removed == 1 {
		noun = "build log"
	}
	fmt.Fprintf(a.stdout, "%s: removed %d old %s from %s\n", cfg.Name, removed, noun, cfg.BuildsLogDir())
	return nil
}
