// Package runner does one run of a config: it takes the lock, fetches the
// repository and takes every build through its stages.
package runner

import "time"

// What became of a build in a run.
const (
	StatusBuilt   = "built"
	StatusSkipped = "skipped"
	StatusFailed  = "failed"
	StatusGaveUp  = "gave_up"
	StatusBlocked = "blocked"
	StatusWould   = "would_build" // --dry-run
)

// TestsSkipped is the value of BuildResult.Tests when --no-test skipped the
// tests of a build.
const TestsSkipped = "skipped"

// The stages of a build that can fail.
const (
	StageDiff     = "diff"
	StageCheckout = "checkout"
	StageTest     = "test"
	StageBuild    = "build"
)

// BuildResult is what became of one build.
type BuildResult struct {
	// lasting marks a state that began in an earlier run and was reported
	// then: it is logged quietly.
	lasting bool

	Config string `json:"config"`
	Build  string `json:"build"`
	Module string `json:"module"`
	Status string `json:"status"`
	// Version is the new version when built or to be built, otherwise the
	// current one.
	Version string `json:"version,omitempty"`
	// Revision is the commit the run looked at.
	Revision string `json:"revision,omitempty"`
	Ref      string `json:"ref,omitempty"`
	// Reason says why the build ran or did not.
	Reason string `json:"reason,omitempty"`
	// Tests is TestsSkipped when --no-test skipped the tests of the build;
	// a build without tests skipped nothing and has none.
	Tests string `json:"tests,omitempty"`
	// Modified is set on a built build: whether its tree held uncommitted
	// changes.
	Modified *bool  `json:"modified,omitempty"`
	Stage    string `json:"stage,omitempty"`
	Error    string `json:"error,omitempty"`
	// Output is the end of what the failed stage printed.
	Output     string `json:"output,omitempty"`
	Attempt    int    `json:"attempt,omitempty"`
	Attempts   int    `json:"attempts,omitempty"`
	DurationMS int64  `json:"duration_ms"`
	LogFile    string `json:"log_file,omitempty"`
}

// ConfigResult is what became of one config.
type ConfigResult struct {
	Config string `json:"config"`
	// Locked means another run was in progress and nothing was done.
	Locked   bool   `json:"locked,omitempty"`
	Revision string `json:"revision,omitempty"`
	// SourceError means the repository could not be fetched.
	SourceError string `json:"source_error,omitempty"`
	// BuildsError means the builds file of the repository could not be
	// used at Revision: nothing was built.
	BuildsError string        `json:"builds_error,omitempty"`
	Builds      []BuildResult `json:"builds"`
}

// Options are the flags of a run.
type Options struct {
	// Only names the builds to run; they run without the checks that
	// would skip them.
	Only []string
	// Retry runs builds that gave up on their commit.
	Retry bool
	// DryRun decides and reports without building or changing anything.
	DryRun bool
	// NoCache asks the module even when the cache says the build has
	// nothing to do at this commit.
	NoCache bool
	// Wait is how long to wait for the lock.
	Wait time.Duration
	// NoTest skips the tests of the builds named by Only.
	NoTest bool
	// Rebuild runs every enabled build without the checks that would
	// skip it.
	Rebuild bool
	// From is the absolute path of a working tree to build the builds
	// named by Only from, as it is on disk: the clone is not fetched, and
	// of the state of the config only the lock and the report file are
	// touched, and after a published build its cache entry and its failure
	// memory of the commit just built are removed.
	From string
}

// forced says by which flag the build runs without the checks that would
// skip it, or "".
func (o Options) forced(build string) string {
	for _, name := range o.Only {
		if name == build {
			return "--build"
		}
	}
	if o.Rebuild {
		return "--rebuild"
	}
	return ""
}
