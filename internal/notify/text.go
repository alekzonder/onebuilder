// Package notify words the notifications of onebuilder and hands them to
// onenotify. The host name in front of a title is added by onenotify.
package notify

import (
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode"
)

// The levels of onenotify.
const (
	LevelInfo  = "info"
	LevelOK    = "ok"
	LevelError = "error"
)

// How much output of a failed stage a notification carries.
const (
	OutputLines = 30
	OutputChars = 2000
)

// Message is one notification.
type Message struct {
	Level string
	Title string
	Text  string
}

// BuildInfo is what a notification about a build can say.
type BuildInfo struct {
	Config, Build, Module string
	// Revision is the full commit id, Subject the first line of its message.
	Revision, Subject string
	// Version and Ref describe the new artifact.
	Version, Ref              string
	PrevVersion, PrevRevision string
	Took                      time.Duration
	// Stage, Error and Output describe a failure.
	Stage, Error, Output string
	Attempt, Attempts    int
	// TestsSkipped tells that --no-test skipped the tests of the build.
	TestsSkipped bool
	// SourceDir is the directory a build from a directory was built from,
	// Modified whether its tree held uncommitted changes.
	SourceDir string
	Modified  bool
}

func short(rev string) string {
	if len(rev) > 7 {
		return rev[:7]
	}
	return rev
}

func (i BuildInfo) name() string { return i.Config + "/" + i.Build }

func (i BuildInfo) revisionLine() string {
	line := "revision: " + short(i.Revision)
	if i.Subject != "" {
		line += " " + oneLine(i.Subject)
	}
	return line
}

func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

// Started tells that the first attempt to build a commit is beginning.
func Started(i BuildInfo) Message {
	return Message{Level: LevelInfo, Title: "Build started: " + i.name(), Text: i.revisionLine()}
}

// Built tells that a new version was published.
func Built(i BuildInfo) Message {
	artifact := i.Ref
	if artifact == "" {
		artifact = i.Version
	}
	lines := []string{"artifact: " + artifact, "module: " + i.Module, i.revisionLine()}
	if i.SourceDir != "" {
		src := "source: " + i.SourceDir
		if i.Modified {
			src += " (modified tree)"
		}
		lines = append(lines, src)
	}
	if i.PrevVersion != "" {
		prev := "previous: " + i.PrevVersion
		if i.PrevRevision != "" {
			prev += " (" + short(i.PrevRevision) + ")"
		}
		lines = append(lines, prev)
	}
	if i.TestsSkipped {
		lines = append(lines, "tests: skipped (--no-test)")
	}
	lines = append(lines, "took: "+Took(i.Took))
	return Message{Level: LevelOK, Title: "BUILT " + i.name() + " " + i.Version, Text: strings.Join(lines, "\n")}
}

// failureLines describe a failure; a failure that is not counted (a build
// from a directory) has no attempt line.
func failureLines(i BuildInfo) []string {
	lines := []string{"module: " + i.Module, i.revisionLine(), "stage: " + i.Stage}
	if i.Attempts > 0 {
		lines = append(lines, fmt.Sprintf("attempt: %d of %d", i.Attempt, i.Attempts))
	}
	return append(lines, "error: "+oneLine(i.Error))
}

func withOutput(lines []string, output string) []string {
	if tail := Tail(output, OutputLines, OutputChars); tail != "" {
		lines = append(lines, "output:", tail)
	}
	return lines
}

// Failed tells that a stage of a build failed.
func Failed(i BuildInfo) Message {
	lines := withOutput(failureLines(i), i.Output)
	return Message{Level: LevelError, Title: "BUILD FAILED " + i.name(), Text: strings.Join(lines, "\n")}
}

// GaveUp tells that a build failed for the last time at this commit.
func GaveUp(i BuildInfo) Message {
	lines := withOutput(failureLines(i), i.Output)
	lines = append(lines, "not retried until a new commit, --retry, --build or --rebuild")
	return Message{Level: LevelError, Title: "BUILD GAVE UP " + i.name(), Text: strings.Join(lines, "\n")}
}

// Blocked tells that the current artifact of a build cannot be read.
func Blocked(cfg, build, module, errText string) Message {
	return Message{
		Level: LevelError,
		Title: "BUILD BLOCKED " + cfg + "/" + build,
		Text:  "module: " + module + "\nerror: " + oneLine(errText) + "\nthe build is tried again on every run",
	}
}

func failedFor(since, now time.Time) string {
	return fmt.Sprintf("failed for: %s (since %s)", Took(now.Sub(since)), since.UTC().Format("2006-01-02 15:04:05 UTC"))
}

// Unblocked tells that a blocked build can go on.
func Unblocked(cfg, build string, since, now time.Time) Message {
	return Message{Level: LevelOK, Title: "BUILD UNBLOCKED " + cfg + "/" + build, Text: failedFor(since, now)}
}

// SourceFailed tells that the repository cannot be fetched. The url is left
// out: it may carry a token.
func SourceFailed(cfg, ref, errText string) Message {
	return Message{Level: LevelError, Title: "SOURCE FAILED " + cfg, Text: "ref: " + ref + "\nerror: " + oneLine(errText)}
}

// SourceRecovered tells that the repository can be fetched again.
func SourceRecovered(cfg string, since, now time.Time) Message {
	return Message{Level: LevelOK, Title: "SOURCE RECOVERED " + cfg, Text: failedFor(since, now)}
}

// BuildsFileFailed tells that the builds file of the repository cannot be
// used, so nothing of the config is built.
func BuildsFileFailed(cfg, file, rev, errText string) Message {
	return Message{
		Level: LevelError,
		Title: "BUILDS FILE FAILED " + cfg,
		Text:  "file: " + file + "\nrevision: " + short(rev) + "\nerror: " + oneLine(errText) + "\nnothing is built until the file is fixed",
	}
}

// BuildsFileRecovered tells that the builds file can be used again.
func BuildsFileRecovered(cfg, file string, since, now time.Time) Message {
	return Message{Level: LevelOK, Title: "BUILDS FILE RECOVERED " + cfg, Text: "file: " + file + "\n" + failedFor(since, now)}
}

// Took prints a duration for a person: seconds under a minute, minutes and
// seconds under an hour, otherwise the days, hours and minutes that are not
// zero.
func Took(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	total := int64(d / time.Second)
	if total < 60 {
		return fmt.Sprintf("%ds", total)
	}
	days, hours, minutes, seconds := total/86400, total%86400/3600, total%3600/60, total%60
	var parts []string
	if days > 0 {
		parts = append(parts, fmt.Sprintf("%dd", days))
	}
	if hours > 0 {
		parts = append(parts, fmt.Sprintf("%dh", hours))
	}
	if minutes > 0 {
		parts = append(parts, fmt.Sprintf("%dm", minutes))
	}
	if total < 3600 && seconds > 0 {
		parts = append(parts, fmt.Sprintf("%ds", seconds))
	}
	return strings.Join(parts, " ")
}

var ansiRE = regexp.MustCompile(`\x1b\[[0-9;?]*[ -/]*[@-~]|\x1b[@-Z\\-_]`)

// clean makes output readable in a chat: no terminal escapes, a carriage
// return starts a new line, other control characters become spaces, no
// spaces at line ends, no empty lines at the start and the end.
func clean(output string) []string {
	output = ansiRE.ReplaceAllString(output, "")
	output = strings.ReplaceAll(output, "\r\n", "\n")
	output = strings.ReplaceAll(output, "\r", "\n")
	output = strings.ToValidUTF8(output, "")
	lines := strings.Split(output, "\n")
	for i, line := range lines {
		line = strings.Map(func(r rune) rune {
			if unicode.IsControl(r) {
				return ' '
			}
			return r
		}, line)
		lines[i] = strings.TrimRight(line, " ")
	}
	for len(lines) > 0 && lines[0] == "" {
		lines = lines[1:]
	}
	for len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	return lines
}

const cutMark = "…"

// Tail returns the end of output: at most the last maxLines lines and
// maxChars characters, because what went wrong is printed last. What was
// left out is marked by a line "…" on top.
func Tail(output string, maxLines, maxChars int) string {
	lines := clean(output)
	if len(lines) == 0 {
		return ""
	}
	cut := false
	if len(lines) > maxLines {
		lines, cut = lines[len(lines)-maxLines:], true
	}
	size := func() int {
		n := len(lines) - 1
		for _, l := range lines {
			n += len([]rune(l))
		}
		return n
	}
	for len(lines) > 1 && size() > maxChars {
		lines, cut = lines[1:], true
	}
	if last := []rune(lines[0]); len(lines) == 1 && len(last) > maxChars {
		return cutMark + string(last[len(last)-maxChars:])
	}
	if cut {
		return cutMark + "\n" + strings.Join(lines, "\n")
	}
	return strings.Join(lines, "\n")
}
