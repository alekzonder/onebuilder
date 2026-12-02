package cli

import (
	"context"
	"fmt"

	"github.com/spf13/cobra"

	"github.com/alekzonder/onebuilder/internal/output"
	"github.com/alekzonder/onebuilder/internal/runner"
	"github.com/alekzonder/onebuilder/internal/source"
)

const statusLong = `Show what is published and what is waiting to be built.

For every config the repository is fetched and every build's module is asked
for the last published artifact, as a run would do, but nothing is built,
no state is changed and nobody is notified. A build is one of:

  up to date   the artifact was built from the current commit, or nothing it
               watches changed since
  pending      the next run builds it
  gave up      its commit failed fail_attempts times; see --retry of "run"
  blocked      its module cannot read the current artifact

The exit code is 1 when a build gave up or is blocked, a repository cannot
be fetched or its builds file (source.builds_file) cannot be used.`

func (a *app) statusCmd() *cobra.Command {
	format := "text"
	cmd := &cobra.Command{
		Use:     "status",
		Short:   "Show what is published and what is waiting to be built",
		Long:    statusLong,
		Example: "  onebuilder status\n  onebuilder status -c /etc/onebuilder/myapp.yaml -o json",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return a.status(cmd.Context(), format)
		},
	}
	cmd.Flags().StringVarP(&format, "output", "o", "text", "output format: text or json")
	return cmd
}

func (a *app) status(ctx context.Context, format string) error {
	if err := checkFormat(format); err != nil {
		return err
	}
	cfgs, errs, err := a.configs()
	if err != nil {
		return err
	}
	for _, e := range errs {
		a.warn("%v", e)
	}
	results, failed := a.runConfigs(ctx, cfgs, nil, runner.Options{DryRun: true, NoCache: true}, true)
	if format == "json" {
		if err := output.Write(a.stdout, format, results); err != nil {
			return err
		}
	} else {
		a.printStatus(cfgs2refs(cfgs), results)
	}
	a.code = output.ExitCode(results)
	if failed || len(errs) > 0 {
		a.code = exitError
	}
	return nil
}

func buildStatus(b runner.BuildResult) string {
	switch b.Status {
	case runner.StatusWould:
		return fmt.Sprintf("pending, next version %s: %s", b.Version, b.Reason)
	case runner.StatusSkipped:
		if b.Version == "" {
			return "up to date: " + b.Reason
		}
		return fmt.Sprintf("up to date, version %s: %s", b.Version, b.Reason)
	case runner.StatusGaveUp:
		return "gave up: " + b.Reason
	case runner.StatusBlocked:
		return "blocked: " + b.Error
	}
	return b.Status + ": " + b.Stage + ": " + b.Error
}

func (a *app) printStatus(refs map[string]string, results []*runner.ConfigResult) {
	for i, c := range results {
		if i > 0 {
			fmt.Fprintln(a.stdout)
		}
		switch {
		case c.Locked:
			fmt.Fprintf(a.stdout, "%s  locked: another run is in progress\n", c.Config)
			continue
		case c.SourceError != "":
			fmt.Fprintf(a.stdout, "%s  source failed: %s\n", c.Config, output.Printable(c.SourceError))
			continue
		case c.BuildsError != "":
			fmt.Fprintf(a.stdout, "%s  builds file failed: %s\n", c.Config, output.Printable(c.BuildsError))
			continue
		}
		fmt.Fprintf(a.stdout, "%s  %s at %s\n", c.Config, refs[c.Config], source.Short(c.Revision))
		width := 0
		for _, b := range c.Builds {
			width = max(width, len(b.Build))
		}
		for _, b := range c.Builds {
			fmt.Fprintf(a.stdout, "  %-*s  %s\n", width, b.Build, buildStatus(b))
		}
	}
}
