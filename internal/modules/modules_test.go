package modules

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/alekzonder/onebuilder/internal/testmods"
	"github.com/alekzonder/onebuilder/pkg/module"
)

var modDir string

func TestMain(m *testing.M) {
	dir, err := testmods.BuildFake()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	modDir = dir
	code := m.Run()
	_ = os.RemoveAll(dir)
	os.Exit(code)
}

func fake(t *testing.T) *Info {
	t.Helper()
	info, err := Load(context.Background(), modDir, "fake")
	if err != nil {
		t.Fatal(err)
	}
	return info
}

func params(t *testing.T, kv map[string]string) (json.RawMessage, string) {
	t.Helper()
	dir := t.TempDir()
	m := map[string]string{"dir": dir}
	for k, v := range kv {
		m[k] = v
	}
	raw, _ := json.Marshal(m)
	return raw, dir
}

func build(t *testing.T, kv map[string]string, timeout time.Duration) (*module.BuildResponse, string, error) {
	t.Helper()
	raw, _ := params(t, kv)
	var stderr bytes.Buffer
	resp, err := Build(context.Background(), fake(t), module.BuildRequest{Params: raw, Version: "3", Revision: "abc"}, Call{Timeout: timeout, Stderr: &stderr})
	return resp, stderr.String(), err
}

func TestListFindsFake(t *testing.T) {
	infos, errs := List(context.Background(), modDir)
	if len(errs) != 0 || len(infos) != 1 || infos[0].Name != "fake" || !infos[0].Compatible() {
		t.Fatalf("infos %+v errs %v", infos, errs)
	}
}

func TestLoadMissing(t *testing.T) {
	_, err := Load(context.Background(), modDir, "nope")
	if !errors.Is(err, ErrNotInstalled) || !strings.Contains(err.Error(), modDir) {
		t.Fatalf("err = %v", err)
	}
}

func TestCurrentRoundTrip(t *testing.T) {
	raw, dir := params(t, nil)
	req := module.CurrentRequest{Params: raw}
	resp, err := Current(context.Background(), fake(t), req, Call{Timeout: 5 * time.Second})
	if err != nil || resp.Artifact != nil || resp.Error != nil {
		t.Fatalf("no artifact expected: %+v %v", resp, err)
	}
	data := `{"artifact":{"version":"12","revision":"9f8e"},"error":null}`
	if err := os.WriteFile(filepath.Join(dir, "current.json"), []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
	resp, err = Current(context.Background(), fake(t), req, Call{Timeout: 5 * time.Second})
	if err != nil || resp.Artifact == nil || resp.Artifact.Version != "12" || resp.Artifact.Revision != "9f8e" {
		t.Fatalf("resp %+v err %v", resp, err)
	}
}

func TestBuildStreamsStderr(t *testing.T) {
	resp, stderr, err := build(t, map[string]string{"log": "step 1/3"}, 5*time.Second)
	if err != nil || !resp.Published || resp.Artifact.Version != "3" {
		t.Fatalf("resp %+v err %v", resp, err)
	}
	if stderr != "step 1/3\n" {
		t.Fatalf("stderr = %q", stderr)
	}
}

func TestBuildExitCode(t *testing.T) {
	_, _, err := build(t, map[string]string{"fail": "exit"}, 5*time.Second)
	if err == nil || err.Error() != `module "fake" failed with exit code 3` {
		t.Fatalf("err = %v", err)
	}
}

func TestBuildGarbage(t *testing.T) {
	_, _, err := build(t, map[string]string{"fail": "garbage"}, 5*time.Second)
	if err == nil || !strings.Contains(err.Error(), "returned invalid JSON") {
		t.Fatalf("err = %v", err)
	}
}

func TestBuildTimeout(t *testing.T) {
	start := time.Now()
	_, _, err := build(t, map[string]string{"fail": "hang"}, 200*time.Millisecond)
	if err == nil || !strings.Contains(err.Error(), "timed out after") {
		t.Fatalf("err = %v", err)
	}
	if time.Since(start) > 5*time.Second {
		t.Fatal("the module was not killed")
	}
}

func TestBuildNotPublishedWithoutReason(t *testing.T) {
	raw, dir := params(t, nil)
	if err := os.WriteFile(filepath.Join(dir, "build.json"), []byte(`{"published":false}`), 0o644); err != nil {
		t.Fatal(err)
	}
	// The SDK itself always gives a reason, so talk to a module that does not.
	script := filepath.Join(t.TempDir(), "onebuilder-mute")
	body := "#!/bin/sh\ncat >/dev/null\necho '{\"published\":false,\"artifact\":null,\"error\":null}'\n"
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	info := &Info{Path: script}
	info.Name, info.Protocol = "mute", 1
	_, err := Build(context.Background(), info, module.BuildRequest{Params: raw}, Call{Timeout: 5 * time.Second})
	if err == nil || !strings.Contains(err.Error(), "published nothing and gave no reason") {
		t.Fatalf("err = %v", err)
	}
}

func TestBuildConflictIsAnAnswer(t *testing.T) {
	resp, _, err := build(t, map[string]string{"conflict_until": "5"}, 5*time.Second)
	if err != nil || resp.Published || resp.Error == nil || !resp.Error.Conflict {
		t.Fatalf("resp %+v err %v", resp, err)
	}
}
