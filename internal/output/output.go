// Package output renders the report of a run and derives the exit code.
package output

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"time"
	"unicode"

	"github.com/alekzonder/onebuilder/internal/notify"
	"github.com/alekzonder/onebuilder/internal/runner"
)

// Exit codes that follow from a report.
const (
	ExitOK     = 0
	ExitFailed = 1 // a build failed, gave up or is blocked, a repository cannot be fetched or its builds file cannot be used
)

// outputLines is how many last lines of a failed stage the text output shows.
const outputLines = 5

func failed(status string) bool {
	return status == runner.StatusFailed || status == runner.StatusGaveUp || status == runner.StatusBlocked
}

// ExitCode is 0 when nothing failed.
func ExitCode(results []*runner.ConfigResult) int {
	for _, c := range results {
		if c.SourceError != "" || c.BuildsError != "" {
			return ExitFailed
		}
		for _, b := range c.Builds {
			if failed(b.Status) {
				return ExitFailed
			}
		}
	}
	return ExitOK
}

// Summary is the last line of the text output.
func Summary(results []*runner.ConfigResult) string {
	var total, built, skipped, bad, would int
	for _, c := range results {
		for _, b := range c.Builds {
			total++
			switch {
			case b.Status == runner.StatusBuilt:
				built++
			case b.Status == runner.StatusSkipped:
				skipped++
			case b.Status == runner.StatusWould:
				would++
			case failed(b.Status):
				bad++
			}
		}
	}
	if total == 0 {
		return "0 builds"
	}
	noun := "builds"
	if total == 1 {
		noun = "build"
	}
	s := fmt.Sprintf("%d %s: %d built, %d skipped, %d failed", total, noun, built, skipped, bad)
	if would > 0 {
		s += fmt.Sprintf(", %d would build", would)
	}
	return s
}

var labels = map[string]string{
	runner.StatusBuilt:   "BUILT",
	runner.StatusSkipped: "SKIP",
	runner.StatusFailed:  "FAILED",
	runner.StatusGaveUp:  "GAVE UP",
	runner.StatusBlocked: "BLOCKED",
	runner.StatusWould:   "WOULD BUILD",
}

// row is one line of the text output with the lines printed under it.
type row struct {
	label, name, version, detail string
	under                        []string
}

func short(rev string) string {
	if len(rev) > 7 {
		return rev[:7]
	}
	return rev
}

func buildRow(b runner.BuildResult) row {
	r := row{label: labels[b.Status], name: b.Config + "/" + b.Build, version: b.Version}
	switch b.Status {
	case runner.StatusBuilt:
		extra := ""
		if b.Tests == runner.TestsSkipped {
			extra = ", tests skipped"
		}
		rev := short(b.Revision)
		if b.Modified != nil && *b.Modified {
			rev += " (modified tree)"
		}
		r.detail = fmt.Sprintf("%s  (%s, %s%s)", rev, b.Module, notify.Took(time.Duration(b.DurationMS)*time.Millisecond), extra)
	case runner.StatusFailed:
		r.detail = b.Stage + ": " + b.Error
		if b.Attempts > 0 {
			r.detail += fmt.Sprintf("  (attempt %d of %d)", b.Attempt, b.Attempts)
		}
		if tail := notify.Tail(b.Output, outputLines, notify.OutputChars); tail != "" {
			r.under = strings.Split(strings.TrimPrefix(tail, "…\n"), "\n")
		}
	case runner.StatusBlocked:
		r.detail = b.Stage + ": " + b.Error
	default:
		r.detail = b.Reason
	}
	return r
}

func rows(results []*runner.ConfigResult) []row {
	var out []row
	for _, c := range results {
		switch {
		case c.Locked:
			out = append(out, row{label: "LOCKED", name: c.Config, detail: "another run is in progress"})
		case c.SourceError != "":
			out = append(out, row{label: "FAILED", name: c.Config, detail: "source: " + c.SourceError})
		case c.BuildsError != "":
			out = append(out, row{label: "FAILED", name: c.Config, detail: "builds: " + c.BuildsError})
		}
		for _, b := range c.Builds {
			out = append(out, buildRow(b))
		}
	}
	return out
}

// Write prints the report as "text" or "json".
func Write(w io.Writer, format string, results []*runner.ConfigResult) error {
	if format == "json" {
		if results == nil {
			results = []*runner.ConfigResult{}
		}
		enc := json.NewEncoder(w)
		enc.SetIndent("", "  ")
		return enc.Encode(struct {
			Configs []*runner.ConfigResult `json:"configs"`
		}{results})
	}
	all := rows(results)
	var wl, wn, wv int
	for _, r := range all {
		wl, wn, wv = max(wl, len(r.label)), max(wn, len(r.name)), max(wv, len(r.version))
	}
	for _, r := range all {
		line := fmt.Sprintf("%-*s  %-*s  %-*s  %s", wl, r.label, wn, r.name, wv, r.version, Printable(r.detail))
		if _, err := fmt.Fprintln(w, strings.TrimRight(line, " ")); err != nil {
			return err
		}
		for _, u := range r.under {
			if _, err := fmt.Fprintf(w, "%s%s\n", strings.Repeat(" ", wl+2), Printable(u)); err != nil {
				return err
			}
		}
	}
	if len(all) > 0 {
		fmt.Fprintln(w)
	}
	_, err := fmt.Fprintln(w, Summary(results))
	return err
}

// Printable keeps text that came from outside (a module, a command) from
// breaking the line it is printed on or driving the terminal.
func Printable(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, strings.ToValidUTF8(s, "?"))
}
