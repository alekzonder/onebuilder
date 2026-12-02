package cli

import (
	"fmt"
	"os"

	"github.com/spf13/cobra"

	"github.com/alekzonder/onebuilder/internal/config"
)

const pathsLong = `Print the full path of everything onebuilder reads and writes for each config,
so that the paths do not have to be worked out from the defaults. "(missing)"
marks what does not exist yet.

Everything under "state" may be deleted: the next run clones again and reads
versions from the artifacts.`

// cfgs2refs maps config names to the ref each builds from.
func cfgs2refs(cfgs []*config.Config) map[string]string {
	refs := map[string]string{}
	for _, c := range cfgs {
		refs[c.Name] = c.Source.Ref
	}
	return refs
}

func (a *app) pathsCmd() *cobra.Command {
	return &cobra.Command{
		Use:     "paths",
		Short:   "Show the config, state, clone, log and modules paths",
		Long:    pathsLong,
		Example: "  onebuilder paths\n  onebuilder paths -c ./myapp.yaml",
		Args:    cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			cfgs, errs, err := a.configs()
			if err != nil {
				return err
			}
			for _, e := range errs {
				a.warn("%v", e)
				a.code = exitError
			}
			row := func(label, path string) {
				note := ""
				if _, err := os.Stat(path); err != nil {
					note = "  (missing)"
				}
				fmt.Fprintf(a.stdout, "%-8s %s%s\n", label, path, note)
			}
			for i, cfg := range cfgs {
				if i > 0 {
					fmt.Fprintln(a.stdout)
				}
				fmt.Fprintf(a.stdout, "%-8s %s\n", "name", cfg.Name)
				row("config", cfg.File)
				row("state", cfg.StateDir())
				row("clone", cfg.SourceDir())
				row("log", cfg.LogFile())
				row("builds", cfg.BuildsLogDir())
				row("modules", cfg.Paths.Modules)
			}
			return nil
		},
	}
}
