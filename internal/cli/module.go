package cli

import (
	"fmt"
	"sort"

	"github.com/spf13/cobra"

	"github.com/alekzonder/onebuilder/internal/config"
	"github.com/alekzonder/onebuilder/internal/modules"
)

func (a *app) moduleCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "module",
		Short: "Look at the installed modules",
		Long: `A module is an executable named onebuilder-<name> in the modules directory
(paths.modules). It knows one kind of artifact: what is published now, and
how to build and publish one version. onebuilder looks into the directory on
every run: copy a module there and the next run can use it.`,
	}
	cmd.AddCommand(a.moduleListCmd())
	return cmd
}

// moduleDirs lists the modules directories of the configs, or the default
// one when there are no configs.
func (a *app) moduleDirs() []string {
	seen := map[string]bool{}
	if cfgs, _, err := a.configs(); err == nil {
		for _, cfg := range cfgs {
			seen[cfg.Paths.Modules] = true
		}
	}
	if len(seen) == 0 {
		seen[config.DefaultModulesDir()] = true
	}
	dirs := make([]string, 0, len(seen))
	for dir := range seen {
		dirs = append(dirs, dir)
	}
	sort.Strings(dirs)
	return dirs
}

func (a *app) moduleListCmd() *cobra.Command {
	return &cobra.Command{
		Use:     "list",
		Short:   "List the installed modules",
		Example: "  onebuilder module list\n  onebuilder module list -c ./myapp.yaml",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			for _, dir := range a.moduleDirs() {
				infos, errs := modules.List(cmd.Context(), dir)
				fmt.Fprintf(a.stdout, "%s\n", dir)
				if len(infos) == 0 {
					fmt.Fprintln(a.stdout, "  no modules")
				}
				for _, info := range infos {
					note := ""
					if !info.Compatible() {
						note = "  (incompatible)"
					}
					fmt.Fprintf(a.stdout, "  %-12s %-8s protocol %d  %s%s\n", info.Name, info.Version, info.Protocol, info.Description.Description, note)
				}
				for _, err := range errs {
					a.warn("%v", err)
					a.code = exitError
				}
			}
			return nil
		},
	}
}
