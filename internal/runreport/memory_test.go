package runreport

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

func rep(source string, complete bool, builds ...Build) *Report {
	return &Report{Format: Format, Source: source, Complete: complete, Builds: builds}
}

func b(name, status string) Build { return Build{Build: name, Status: status} }

func TestDue(t *testing.T) {
	tests := []struct {
		name string
		mem  Memory
		r    *Report
		want bool
	}{
		{"empty memory, skipped", Memory{}, rep(SourceRepository, true, b("api", "skipped")), true},
		{"ok, skipped", Memory{Outcomes: map[string]string{"api": ClassOK}}, rep(SourceRepository, true, b("api", "skipped")), false},
		{"ok, built", Memory{Outcomes: map[string]string{"api": ClassOK}}, rep(SourceRepository, true, b("api", "built")), true},
		{"failed, failed again", Memory{Outcomes: map[string]string{"api": ClassFailed}}, rep(SourceRepository, true, Build{Build: "api", Status: "failed", Attempt: 2}), false},
		{"failed, gave up", Memory{Outcomes: map[string]string{"api": ClassFailed}}, rep(SourceRepository, true, b("api", "gave_up")), true},
		{"ok, blocked", Memory{Outcomes: map[string]string{"api": ClassOK}}, rep(SourceRepository, true, b("api", "blocked")), true},
		{"builds error appears", Memory{}, &Report{Source: SourceRepository, BuildsError: "x"}, true},
		{"builds error in directory", Memory{}, &Report{Source: SourceDirectory, BuildsError: "x"}, false},
		{"builds error goes away", Memory{BuildsError: true}, rep(SourceRepository, true), true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.mem.Due(tc.r); got != tc.want {
				t.Fatalf("Due = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestRemember(t *testing.T) {
	m := &Memory{Outcomes: map[string]string{"api": ClassFailed, "web": ClassOK}}
	m.Remember(rep(SourceRepository, true, b("api", "skipped")))
	if want := map[string]string{"api": ClassOK}; !reflect.DeepEqual(m.Outcomes, want) {
		t.Fatalf("complete: %v, want %v", m.Outcomes, want)
	}

	m = &Memory{Outcomes: map[string]string{"api": ClassFailed, "web": ClassFailed}}
	m.Remember(rep(SourceRepository, false, b("api", "built")))
	if want := map[string]string{"api": ClassOK, "web": ClassFailed}; !reflect.DeepEqual(m.Outcomes, want) {
		t.Fatalf("partial: %v, want %v", m.Outcomes, want)
	}

	m = &Memory{Outcomes: map[string]string{"api": ClassOK}}
	m.Remember(&Report{Source: SourceRepository, Complete: true, BuildsError: "x"})
	if len(m.Outcomes) != 0 || !m.BuildsError {
		t.Fatalf("builds error: %+v", m)
	}

	m = &Memory{BuildsError: true}
	m.Remember(&Report{Source: SourceDirectory, Complete: true, Builds: []Build{b("api", "built")}})
	if !m.BuildsError {
		t.Fatal("a directory report must leave BuildsError alone")
	}
	m.Remember(rep(SourceRepository, true, b("api", "built")))
	if m.BuildsError {
		t.Fatal("a repository report without builds_error clears it")
	}
}

func TestQueueKeepsNewest(t *testing.T) {
	m := Load(t.TempDir())
	dropped := 0
	for i := 0; i < MaxPending+3; i++ {
		dropped += m.Queue([]byte(fmt.Sprintf(`{"n":%d}`, i)))
	}
	if dropped != 3 || len(m.Pending) != MaxPending {
		t.Fatalf("dropped %d, kept %d", dropped, len(m.Pending))
	}
	if string(m.Pending[0]) != `{"n":3}` || string(m.Pending[MaxPending-1]) != `{"n":22}` {
		t.Fatalf("kept %s .. %s", m.Pending[0], m.Pending[MaxPending-1])
	}
}

func TestFlush(t *testing.T) {
	m := Load(t.TempDir())
	for _, s := range []string{`{"a":1}`, `{ "b": 2 }`, `{"c":3}`} {
		m.Queue([]byte(s))
	}
	calls := 0
	n, err := m.Flush(func([]byte) error {
		calls++
		if calls == 2 {
			return errors.New("down")
		}
		return nil
	})
	if n != 1 || err == nil || len(m.Pending) != 2 || string(m.Pending[0]) != `{ "b": 2 }` {
		t.Fatalf("n=%d err=%v pending=%s", n, err, m.Pending)
	}

	var sent []string
	n, err = m.Flush(func(body []byte) error { sent = append(sent, string(body)); return nil })
	if n != 2 || err != nil || len(m.Pending) != 0 {
		t.Fatalf("n=%d err=%v pending=%s", n, err, m.Pending)
	}
	if want := []string{`{ "b": 2 }`, `{"c":3}`}; !reflect.DeepEqual(sent, want) {
		t.Fatalf("sent %q, want %q", sent, want)
	}
}

func TestLoadSave(t *testing.T) {
	dir := t.TempDir()
	since := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)
	m := Load(dir)
	m.Outcomes["api"] = ClassFailed
	m.BuildsError = true
	m.FailingSince = &since
	m.Queue([]byte(`{"x":1}`))
	if err := m.Save(dir); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(filepath.Join(dir, FileName))
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o640 {
		t.Fatalf("mode %v", fi.Mode().Perm())
	}
	got := Load(dir)
	if !reflect.DeepEqual(got.Outcomes, m.Outcomes) || !got.BuildsError || !got.FailingSince.Equal(since) ||
		len(got.Pending) != 1 || string(got.Pending[0]) != `{"x":1}` {
		t.Fatalf("round trip: %+v", got)
	}

	if err := os.WriteFile(filepath.Join(dir, FileName), []byte("garbage{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if g := Load(dir); g == nil || g.Outcomes == nil || len(g.Outcomes) != 0 || len(g.Pending) != 0 {
		t.Fatalf("garbage: %+v", g)
	}
	if g := Load(filepath.Join(dir, "missing")); g == nil || g.Outcomes == nil || len(g.Pending) != 0 {
		t.Fatalf("missing: %+v", g)
	}
}
