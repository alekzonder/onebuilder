package state

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/alekzonder/onebuilder/internal/fsutil"
)

// Store reads and writes the state files of one config.
type Store struct {
	// Dir is the state directory of the config.
	Dir string
}

// Failure remembers that a build failed at a revision, and how often.
type Failure struct {
	Revision string    `json:"revision"`
	Attempts int       `json:"attempts"`
	Stage    string    `json:"stage"`
	At       time.Time `json:"at"`
}

// Since remembers when something stopped working and why, so that it is
// told about once.
type Since struct {
	Since time.Time `json:"since"`
	Error string    `json:"error"`
}

// sourceFile is not a valid build name, so it cannot collide with one.
const sourceFile = "_source.json"

// buildsFile is not a valid build name either.
const buildsFile = "_builds.json"

func (s *Store) path(kind, name string) string { return filepath.Join(s.Dir, kind, name) }

func (s *Store) write(kind, name string, data []byte) error {
	if err := os.MkdirAll(filepath.Join(s.Dir, kind), 0o750); err != nil {
		return err
	}
	return fsutil.WriteFileAtomic(s.path(kind, name), data, 0o640)
}

func (s *Store) writeJSON(kind, name string, v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return s.write(kind, name, append(data, '\n'))
}

// readJSON decodes a state file; a missing or corrupt one reads as "none".
func (s *Store) readJSON(kind, name string, v any) bool {
	data, err := os.ReadFile(s.path(kind, name))
	if err != nil {
		return false
	}
	return json.Unmarshal(data, v) == nil
}

func (s *Store) remove(kind, name string) error {
	err := os.Remove(s.path(kind, name))
	if os.IsNotExist(err) {
		return nil
	}
	return err
}

// Cached returns the revision at which the build was last found to have
// nothing to do, or "".
func (s *Store) Cached(build string) string {
	data, err := os.ReadFile(s.path("cache", build))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(data))
}

// SetCached remembers that the build has nothing to do at rev.
func (s *Store) SetCached(build, rev string) error {
	return s.write("cache", build, []byte(rev+"\n"))
}

// ClearCached forgets that the build had nothing to do: the next run asks
// its module.
func (s *Store) ClearCached(build string) error { return s.remove("cache", build) }

// Failure returns the failure memory of the build, or nil.
func (s *Store) Failure(build string) *Failure {
	var f Failure
	if !s.readJSON("failed", build+".json", &f) || f.Revision == "" {
		return nil
	}
	return &f
}

// AddFailure counts one more failure of the build at rev: the first for a
// new revision, one more for the same.
func (s *Store) AddFailure(build, rev, stage string, now time.Time) (*Failure, error) {
	f := &Failure{Revision: rev, Attempts: 1, Stage: stage, At: now}
	if prev := s.Failure(build); prev != nil && prev.Revision == rev {
		f.Attempts = prev.Attempts + 1
	}
	return f, s.writeJSON("failed", build+".json", f)
}

// ClearFailure forgets the failures of the build.
func (s *Store) ClearFailure(build string) error { return s.remove("failed", build+".json") }

func (s *Store) since(kind, name string) *Since {
	var v Since
	if !s.readJSON(kind, name, &v) || v.Since.IsZero() {
		return nil
	}
	return &v
}

// setSince remembers the first time; first tells whether this was it.
func (s *Store) setSince(kind, name, msg string, now time.Time) (bool, error) {
	if s.since(kind, name) != nil {
		return false, nil
	}
	return true, s.writeJSON(kind, name, Since{Since: now, Error: msg})
}

func (s *Store) clearSince(kind, name string) (*Since, error) {
	was := s.since(kind, name)
	return was, s.remove(kind, name)
}

// Blocked says since when the build's current artifact cannot be read.
func (s *Store) Blocked(build string) *Since { return s.since("blocked", build+".json") }

// SetBlocked remembers that the build is blocked; first is true the first time.
func (s *Store) SetBlocked(build, msg string, now time.Time) (first bool, err error) {
	return s.setSince("blocked", build+".json", msg, now)
}

// ClearBlocked forgets the block and returns what was remembered, or nil.
func (s *Store) ClearBlocked(build string) (*Since, error) {
	return s.clearSince("blocked", build+".json")
}

// SourceFailed says since when the repository cannot be fetched.
func (s *Store) SourceFailed() *Since { return s.since("failed", sourceFile) }

// SetSourceFailed remembers that the fetch failed; first is true the first time.
func (s *Store) SetSourceFailed(msg string, now time.Time) (first bool, err error) {
	return s.setSince("failed", sourceFile, msg, now)
}

// ClearSourceFailed forgets the failure and returns what was remembered, or nil.
func (s *Store) ClearSourceFailed() (*Since, error) { return s.clearSince("failed", sourceFile) }

// BuildsFailed says since when the builds file of the repository cannot be
// used.
func (s *Store) BuildsFailed() *Since { return s.since("failed", buildsFile) }

// SetBuildsFailed remembers that the builds file cannot be used; first is
// true the first time.
func (s *Store) SetBuildsFailed(msg string, now time.Time) (first bool, err error) {
	return s.setSince("failed", buildsFile, msg, now)
}

// ClearBuildsFailed forgets the failure and returns what was remembered, or nil.
func (s *Store) ClearBuildsFailed() (*Since, error) { return s.clearSince("failed", buildsFile) }
