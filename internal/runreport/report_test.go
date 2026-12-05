package runreport

import (
	"encoding/json"
	"reflect"
	"sort"
	"strings"
	"testing"
)

func keys(t *testing.T, raw []byte) []string {
	t.Helper()
	var m map[string]json.RawMessage
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	var ks []string
	for k := range m {
		ks = append(ks, k)
	}
	sort.Strings(ks)
	return ks
}

func TestReportJSON(t *testing.T) {
	f := false
	r := &Report{
		Format: Format, Config: "myapp", Revision: "a1b2c3", Subject: "fix login",
		Source: SourceRepository, Complete: true,
		Builds: []Build{
			{Config: "myapp", Build: "api", Module: "docker", Status: "built", Version: "15", Revision: "a1b2c3", Ref: "reg/api:15", DurationMS: 5, Modified: &f},
			{Config: "myapp", Build: "web", Module: "docker", Status: "failed", Stage: "test", Error: "exit code 1", Attempt: 1, Attempts: 3},
			{Config: "myapp", Build: "docs", Module: "docker", Status: "skipped", Reason: "no changes"},
		},
	}
	raw, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"builds", "complete", "config", "format", "revision", "source", "subject"}
	if got := keys(t, raw); !reflect.DeepEqual(got, want) {
		t.Fatalf("top-level keys = %v, want %v", got, want)
	}
	var top struct {
		Builds []json.RawMessage `json:"builds"`
	}
	if err := json.Unmarshal(raw, &top); err != nil {
		t.Fatal(err)
	}
	wantBuilds := [][]string{
		{"build", "config", "duration_ms", "modified", "module", "ref", "revision", "status", "version"},
		{"attempt", "attempts", "build", "config", "duration_ms", "error", "module", "stage", "status"},
		{"build", "config", "duration_ms", "module", "reason", "status"},
	}
	for i, b := range top.Builds {
		if got := keys(t, b); !reflect.DeepEqual(got, wantBuilds[i]) {
			t.Errorf("build %d keys = %v, want %v", i, got, wantBuilds[i])
		}
	}
	if !strings.Contains(string(top.Builds[0]), `"modified":false`) {
		t.Errorf("modified false must be written: %s", top.Builds[0])
	}
}

func TestReportJSONBuildsError(t *testing.T) {
	raw, err := json.Marshal(&Report{Format: Format, Source: SourceRepository, BuildsError: "bad file"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"builds":[]`) || !strings.Contains(string(raw), `"builds_error":"bad file"`) {
		t.Fatalf("got %s", raw)
	}
}

func TestReportJSONTestsSkipped(t *testing.T) {
	raw, _ := json.Marshal(Build{Status: "built", Tests: "skipped"})
	if !strings.Contains(string(raw), `"tests":"skipped"`) {
		t.Fatalf("got %s", raw)
	}
}

func TestClass(t *testing.T) {
	for in, want := range map[string]string{
		"built": ClassOK, "skipped": ClassOK, "failed": ClassFailed,
		"gave_up": ClassGaveUp, "blocked": ClassBlocked,
	} {
		if got := Class(in); got != want {
			t.Errorf("Class(%q) = %q, want %q", in, got, want)
		}
	}
}
