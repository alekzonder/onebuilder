package runreport

import (
	"encoding/json"
	"os"
	"path/filepath"
	"time"

	"github.com/alekzonder/onebuilder/internal/fsutil"
)

// FileName is the file of the memory in the state directory of a config.
const FileName = "report.json"

// MaxPending is how many undelivered reports are kept (the newest).
const MaxPending = 20

// Memory is what a config remembers between runs about its reports.
type Memory struct {
	// Outcomes maps a build to the class of its last reported outcome.
	Outcomes     map[string]string `json:"outcomes"`
	BuildsError  bool              `json:"builds_error"`
	FailingSince *time.Time        `json:"failing_since,omitempty"`
	// Pending holds the bodies of the reports not yet delivered, oldest
	// first.
	Pending []json.RawMessage `json:"pending"`
}

func empty() *Memory {
	return &Memory{Outcomes: map[string]string{}, Pending: []json.RawMessage{}}
}

// Load reads the memory of dir; a missing or corrupt file reads as empty.
func Load(dir string) *Memory {
	data, err := os.ReadFile(filepath.Join(dir, FileName))
	if err != nil {
		return empty()
	}
	m := &Memory{}
	if err := json.Unmarshal(data, m); err != nil {
		return empty()
	}
	if m.Outcomes == nil {
		m.Outcomes = map[string]string{}
	}
	if m.Pending == nil {
		m.Pending = []json.RawMessage{}
	}
	return m
}

// Save writes the memory atomically.
func (m *Memory) Save(dir string) error {
	data, err := json.Marshal(m)
	if err != nil {
		return err
	}
	return fsutil.WriteFileAtomic(filepath.Join(dir, FileName), append(data, '\n'), 0o640)
}

// Due says whether the report must be sent: a build was built, the class of
// a build differs from the remembered one, or (for a run of the repository)
// the builds error appeared or went away.
func (m *Memory) Due(r *Report) bool {
	for _, b := range r.Builds {
		if b.Status == "built" {
			return true
		}
		if old, ok := m.Outcomes[b.Build]; !ok || old != Class(b.Status) {
			return true
		}
	}
	return r.Source == SourceRepository && (r.BuildsError != "") != m.BuildsError
}

// Remember records the outcomes of r. A complete report replaces them all,
// a partial one only updates the builds it names.
func (m *Memory) Remember(r *Report) {
	if r.Complete || m.Outcomes == nil {
		m.Outcomes = map[string]string{}
	}
	for _, b := range r.Builds {
		m.Outcomes[b.Build] = Class(b.Status)
	}
	if r.Source == SourceRepository {
		m.BuildsError = r.BuildsError != ""
	}
}

// Queue appends a body and keeps the newest MaxPending; it returns how many
// were dropped.
func (m *Memory) Queue(body []byte) (dropped int) {
	m.Pending = append(m.Pending, json.RawMessage(append([]byte(nil), body...)))
	if n := len(m.Pending) - MaxPending; n > 0 {
		m.Pending = append([]json.RawMessage(nil), m.Pending[n:]...)
		dropped = n
	}
	return dropped
}

// Flush sends the pending bodies oldest first and removes each delivered one.
// It stops at the first error and returns it.
func (m *Memory) Flush(send func(body []byte) error) (delivered int, err error) {
	for len(m.Pending) > 0 {
		if err := send(m.Pending[0]); err != nil {
			return delivered, err
		}
		m.Pending = m.Pending[1:]
		delivered++
	}
	return delivered, nil
}
