// Command onebuilder builds artifacts from a git repository when what they
// are made of changed, and tells onenotify how it went.
package main

import (
	"os"

	"github.com/alekzonder/onebuilder/internal/cli"
)

func main() {
	os.Exit(cli.Execute(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}
