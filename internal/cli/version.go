package cli

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/alekzonder/onebuilder/internal/modules"
	"github.com/alekzonder/onebuilder/internal/version"
)

func (a *app) versionCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "version",
		Short: "Print the onebuilder version and the module protocol it supports",
		Args:  cobra.NoArgs,
		Run: func(*cobra.Command, []string) {
			fmt.Fprintf(a.stdout, "onebuilder %s (%s)\n", version.Version, protocolRange())
		},
	}
}

func protocolRange() string {
	if modules.MinProtocol == modules.MaxProtocol {
		return fmt.Sprintf("protocol %d", modules.MinProtocol)
	}
	return fmt.Sprintf("protocol %d..%d", modules.MinProtocol, modules.MaxProtocol)
}
