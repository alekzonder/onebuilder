// Package runreport is the run report: its format, the memory of the
// outcomes already reported and the queue of the reports not yet delivered.
package runreport

import "encoding/json"

// Format is the version of the report format.
const Format = 1

// The values of Report.Source.
const (
	SourceRepository = "repository"
	SourceDirectory  = "directory"
)

// Report is what one run of a config tells the receiver.
type Report struct {
	Format   int    `json:"format"`
	Config   string `json:"config"`
	Revision string `json:"revision"`
	Subject  string `json:"subject"`
	Source   string `json:"source"`
	// Complete is true when the run looked at every enabled build of the
	// config.
	Complete bool `json:"complete"`
	// BuildsError is set when the builds of the commit could not be read.
	BuildsError string  `json:"builds_error,omitempty"`
	Builds      []Build `json:"builds"`
}

// MarshalJSON writes an empty list of builds as [], never as null.
func (r Report) MarshalJSON() ([]byte, error) {
	type plain Report
	p := plain(r)
	if p.Builds == nil {
		p.Builds = []Build{}
	}
	return json.Marshal(p)
}

// Build is the entry of one build in a report. It never carries the output
// of a stage or the path of a log file.
type Build struct {
	Config     string `json:"config"`
	Build      string `json:"build"`
	Module     string `json:"module"`
	Status     string `json:"status"`
	Version    string `json:"version,omitempty"`
	Revision   string `json:"revision,omitempty"`
	Ref        string `json:"ref,omitempty"`
	Reason     string `json:"reason,omitempty"`
	Stage      string `json:"stage,omitempty"`
	Error      string `json:"error,omitempty"`
	Attempt    int    `json:"attempt,omitempty"`
	Attempts   int    `json:"attempts,omitempty"`
	DurationMS int64  `json:"duration_ms"`
	// Modified is set on a built entry: whether the tree was modified.
	Modified *bool  `json:"modified,omitempty"`
	Tests    string `json:"tests,omitempty"`
}

// The classes of outcomes: a report is due when the class of a build changes.
const (
	ClassOK      = "ok"
	ClassFailed  = "failed"
	ClassGaveUp  = "gave_up"
	ClassBlocked = "blocked"
)

// Class maps a build status to its outcome class.
func Class(status string) string {
	switch status {
	case "built", "skipped":
		return ClassOK
	}
	return status
}
