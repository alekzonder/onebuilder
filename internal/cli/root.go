// Package cli implements the onebuilder command line.
package cli

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"

	"github.com/spf13/cobra"
)

// Exit codes of onebuilder.
const (
	exitOK     = 0
	exitFailed = 1 // a build failed, gave up or is blocked, or a repository cannot be fetched
	exitError  = 2 // onebuilder itself could not do its job
)

const rootLong = `onebuilder builds artifacts from a git repository. A run fetches the
repository, and for every build of the config looks at what changed since the
last published artifact: when a watched path changed it runs the build's
tests, has a module build and publish the next version, and tells onenotify
how it went. It is meant to be started by cron or a systemd timer; nothing
keeps running in between.

A build names a module (docker, command, ...), an executable that knows one
kind of artifact. The version and the commit an artifact was built from are
kept in the artifact itself, so onebuilder needs no state to know what is
built and which version comes next.

Running "onebuilder" without a command is the same as "onebuilder run".

Configs, one file per repository:
  --config <file>   that file
  --config <dir>    every *.yaml in that directory
  without --config  /etc/onebuilder, or $HOME/.config/onebuilder for other users

Exit codes:
  0  everything was built or there was nothing to do; a config that another
     run is working on is skipped
  1  a build failed, gave up or is blocked, or a repository cannot be fetched
  2  onebuilder could not run (bad arguments, a bad config, a missing module)`

const rootExample = `  # build what changed in every config
  onebuilder

  # see what a run would do
  onebuilder --dry-run

  # build one build now, whatever changed
  onebuilder -c /etc/onebuilder/myapp.yaml --build api

  # build it from a working tree, uncommitted changes included
  onebuilder -c /etc/onebuilder/myapp.yaml --build api --from .

  # check the configs without building anything
  onebuilder validate

  # what is published and what is waiting
  onebuilder status`

// app carries the state shared by all commands of one invocation.
type app struct {
	stdin  io.Reader
	stdout io.Writer
	stderr io.Writer

	configPath string
	logLevel   string

	// code is the exit code set by a command that ran successfully.
	code int
}

// Execute runs onebuilder with the given arguments and returns the exit code.
func Execute(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	a := &app{stdin: stdin, stdout: stdout, stderr: stderr}
	root := a.rootCmd()
	root.SetArgs(args)
	root.SetOut(stdout)
	root.SetErr(stderr)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := root.ExecuteContext(ctx); err != nil {
		fmt.Fprintf(stderr, "onebuilder: %v\n", err)
		return exitError
	}
	return a.code
}

func (a *app) rootCmd() *cobra.Command {
	run := &runOptions{}
	root := &cobra.Command{
		Use:           "onebuilder",
		Short:         "Build artifacts from a git repository when what they are made of changed",
		Long:          rootLong,
		Example:       rootExample,
		Args:          cobra.NoArgs,
		SilenceUsage:  true,
		SilenceErrors: true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return a.run(cmd.Context(), run)
		},
	}
	root.SetFlagErrorFunc(func(cmd *cobra.Command, err error) error {
		return fmt.Errorf("%w\nSee '%s --help'", err, cmd.CommandPath())
	})
	root.PersistentFlags().StringVarP(&a.configPath, "config", "c", "", "a config file or a directory of configs (default: see above)")
	root.PersistentFlags().StringVar(&a.logLevel, "log-level", "", "log level: debug, info, warn or error; overrides the config and also prints the log on stderr")
	addRunFlags(root, run)

	root.AddCommand(a.runCmd(), a.validateCmd(), a.statusCmd(), a.pathsCmd(),
		a.moduleCmd(), a.logrotateCmd(), a.versionCmd())
	return root
}

// warn prints a problem that does not stop the command.
func (a *app) warn(format string, args ...any) {
	fmt.Fprintf(a.stderr, "onebuilder: "+format+"\n", args...)
}
