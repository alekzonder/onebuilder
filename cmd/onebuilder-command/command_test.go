package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/alekzonder/onebuilder/internal/schema"
	"github.com/alekzonder/onebuilder/pkg/module"
)

func call(t *testing.T, arg string, req any) (string, string) {
	t.Helper()
	in, _ := json.Marshal(req)
	var out, errOut bytes.Buffer
	if code := module.Run(mod(), []string{arg}, bytes.NewReader(in), &out, &errOut); code != 0 {
		t.Fatalf("exit code %d, stderr: %s", code, errOut.String())
	}
	return out.String(), errOut.String()
}

func raw(p map[string]string) json.RawMessage {
	data, _ := json.Marshal(p)
	return data
}

func current(t *testing.T, dir string, p map[string]string) module.CurrentResponse {
	t.Helper()
	out, _ := call(t, "current", module.CurrentRequest{Protocol: 1, Config: "app", Build: "arc", Params: raw(p), Dir: dir, SourceDir: dir})
	var resp module.CurrentResponse
	if err := json.Unmarshal([]byte(out), &resp); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	return resp
}

func build(t *testing.T, dir string, p map[string]string) (module.BuildResponse, string) {
	t.Helper()
	req := module.BuildRequest{Protocol: 1, Config: "app", Build: "arc", Params: raw(p), Version: "7", Revision: "abc123", Dir: dir, SourceDir: filepath.Dir(dir)}
	out, log := call(t, "build", req)
	var resp module.BuildResponse
	if err := json.Unmarshal([]byte(out), &resp); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	return resp, log
}

func TestCurrentParses(t *testing.T) {
	resp := current(t, t.TempDir(), map[string]string{"current": "echo ' 12   9f8e7d6 '", "build": "true"})
	if resp.Error != nil || resp.Artifact == nil || resp.Artifact.Version != "12" || resp.Artifact.Revision != "9f8e7d6" {
		t.Fatalf("%+v", resp)
	}
	resp = current(t, t.TempDir(), map[string]string{"current": "echo 12", "build": "true"})
	if resp.Artifact == nil || resp.Artifact.Version != "12" || resp.Artifact.Revision != "" {
		t.Fatalf("a version without a revision: %+v", resp)
	}
}

func TestCurrentEmptyIsNone(t *testing.T) {
	resp := current(t, t.TempDir(), map[string]string{"current": "true", "build": "true"})
	if resp.Error != nil || resp.Artifact != nil {
		t.Fatalf("%+v", resp)
	}
}

func TestCurrentFails(t *testing.T) {
	resp := current(t, t.TempDir(), map[string]string{"current": "echo 'first line' >&2; echo 'bucket unreachable' >&2; exit 4", "build": "true"})
	if resp.Artifact != nil || resp.Error == nil || resp.Error.Message != "current command failed with exit code 4: bucket unreachable" {
		t.Fatalf("%+v", resp.Error)
	}
	resp = current(t, t.TempDir(), map[string]string{"current": "echo 1 2 modified 4", "build": "true"})
	if resp.Error == nil || !strings.Contains(resp.Error.Message, "expected \"<version> <revision> [modified]\"") {
		t.Fatalf("%+v", resp)
	}
}

func TestCurrentRunsInDirOrSource(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "VERSION"), []byte("3 abc"), 0o644); err != nil {
		t.Fatal(err)
	}
	p := map[string]string{"current": "cat VERSION", "build": "true"}
	if resp := current(t, dir, p); resp.Artifact == nil || resp.Artifact.Version != "3" {
		t.Fatalf("%+v", resp)
	}
	// Before the first checkout the build's dir does not exist yet.
	out, _ := call(t, "current", module.CurrentRequest{Protocol: 1, Params: raw(map[string]string{"current": "echo \"$CONFIG $BUILD\" >&2; pwd >/dev/null", "build": "true"}),
		Dir: filepath.Join(dir, "missing"), SourceDir: filepath.Join(dir, "also-missing")})
	if !strings.Contains(out, `"error":null`) {
		t.Fatalf("a missing dir must not break current: %s", out)
	}
}

func TestBuildRunsInDirWithEnv(t *testing.T) {
	dir := t.TempDir()
	resp, _ := build(t, dir, map[string]string{"current": "true", "build": `echo "$VERSION $REVISION $CONFIG $BUILD $SOURCE_DIR" > out.txt`})
	if !resp.Published || resp.Artifact == nil || resp.Artifact.Version != "7" || resp.Artifact.Revision != "abc123" {
		t.Fatalf("%+v", resp)
	}
	data, err := os.ReadFile(filepath.Join(dir, "out.txt"))
	if err != nil || strings.TrimSpace(string(data)) != "7 abc123 app arc "+filepath.Dir(dir) {
		t.Fatalf("%q %v", data, err)
	}
}

func TestBuildFails(t *testing.T) {
	resp, _ := build(t, t.TempDir(), map[string]string{"current": "true", "build": "exit 9"})
	if resp.Published || resp.Error == nil || resp.Error.Conflict || resp.Error.Message != "build command failed with exit code 9" {
		t.Fatalf("%+v", resp.Error)
	}
}

func TestBuildConflict(t *testing.T) {
	dir := t.TempDir()
	p := map[string]string{"current": "true", "build": "touch built", "exists": `test "$VERSION" = 7`}
	resp, _ := build(t, dir, p)
	if resp.Published || resp.Error == nil || !resp.Error.Conflict {
		t.Fatalf("%+v", resp)
	}
	if _, err := os.Stat(filepath.Join(dir, "built")); err == nil {
		t.Fatal("a taken version must not be built")
	}
	p["exists"] = `test "$VERSION" = 8`
	if resp, _ := build(t, dir, p); !resp.Published {
		t.Fatalf("%+v", resp)
	}
}

func TestBuildOutputGoesToLog(t *testing.T) {
	resp, log := build(t, t.TempDir(), map[string]string{"current": "true", "build": "echo to-stdout; echo to-stderr >&2"})
	if !resp.Published || !strings.Contains(log, "to-stdout") || !strings.Contains(log, "to-stderr") {
		t.Fatalf("published %v log %q", resp.Published, log)
	}
}

func TestDescribeSchemaRejectsUnknownParam(t *testing.T) {
	s, err := schema.Compile(mod().Description.ParamsSchema)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Validate(raw(map[string]string{"current": "a", "build": "b", "exists": "c"})); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []map[string]string{
		{"current": "a", "build": "b", "biuld": "c"},
		{"current": "a"},
		{"build": "b"},
		{"current": "", "build": "b"},
	} {
		if err := s.Validate(raw(bad)); err == nil {
			t.Errorf("params %v must be rejected", bad)
		}
	}
}

func TestBuildModifiedEnv(t *testing.T) {
	t.Setenv("MODIFIED", "x")
	for _, modified := range []bool{true, false} {
		dir := t.TempDir()
		req := module.BuildRequest{Protocol: 1, Config: "app", Build: "arc", Version: "7", Revision: "abc123", Dir: dir, SourceDir: dir, Modified: modified,
			Params: raw(map[string]string{"current": "true", "build": `echo "[$MODIFIED]" > out.txt`})}
		out, _ := call(t, "build", req)
		var resp module.BuildResponse
		if err := json.Unmarshal([]byte(out), &resp); err != nil {
			t.Fatal(err)
		}
		data, _ := os.ReadFile(filepath.Join(dir, "out.txt"))
		want := "[]"
		if modified {
			want = "[1]"
		}
		if strings.TrimSpace(string(data)) != want || resp.Artifact == nil || resp.Artifact.Modified != modified {
			t.Fatalf("modified %v: %q %+v", modified, data, resp)
		}
	}
}

func TestCurrentModifiedWord(t *testing.T) {
	resp := current(t, t.TempDir(), map[string]string{"current": "echo 12 9f8e7d6 modified", "build": "true"})
	a := resp.Artifact
	if resp.Error != nil || a == nil || a.Version != "12" || a.Revision != "9f8e7d6" || !a.Modified {
		t.Fatalf("%+v", resp)
	}
	resp = current(t, t.TempDir(), map[string]string{"current": "echo 12 9f8e7d6 other", "build": "true"})
	if resp.Error == nil || !strings.Contains(resp.Error.Message, `third word must be "modified"`) {
		t.Fatalf("%+v", resp)
	}
	resp = current(t, t.TempDir(), map[string]string{"current": "echo 12 9f8e7d6 modified x", "build": "true"})
	if resp.Error == nil || !strings.Contains(resp.Error.Message, `expected "<version> <revision> [modified]" or nothing`) {
		t.Fatalf("%+v", resp)
	}
}
