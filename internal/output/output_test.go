package output

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/alekzonder/onebuilder/internal/runner"
)

func report() []*runner.ConfigResult {
	return []*runner.ConfigResult{
		{Config: "myapp", Revision: "a1b2c3d4e5f6", Builds: []runner.BuildResult{
			{Config: "myapp", Build: "api", Module: "docker", Status: runner.StatusBuilt, Version: "13", Revision: "a1b2c3d4e5f6", DurationMS: 161000},
			{Config: "myapp", Build: "worker", Module: "docker", Status: runner.StatusSkipped, Version: "7", Reason: "no changes in watched paths"},
			{Config: "myapp", Build: "web", Module: "docker", Status: runner.StatusFailed, Stage: "test", Error: "exit code 1", Attempt: 1, Attempts: 3,
				Output: "l1\nl2\nl3\nl4\nl5\nok   pkg/a\nFAIL: TestLogin (0.02s)"},
			{Config: "myapp", Build: "cron", Module: "docker", Status: runner.StatusGaveUp, Reason: "build failed 3 times at 9f8e7d6"},
			{Config: "myapp", Build: "img", Module: "docker", Status: runner.StatusBlocked, Version: "", Stage: "current", Error: "registry is down"},
		}},
		{Config: "busy", Locked: true, Builds: []runner.BuildResult{}},
		{Config: "gone", SourceError: "git fetch: no route to host", Builds: []runner.BuildResult{}},
	}
}

func TestWriteText(t *testing.T) {
	var out bytes.Buffer
	if err := Write(&out, "text", report()); err != nil {
		t.Fatal(err)
	}
	want := `BUILT    myapp/api     13  a1b2c3d  (docker, 2m 41s)
SKIP     myapp/worker  7   no changes in watched paths
FAILED   myapp/web         test: exit code 1  (attempt 1 of 3)
         l3
         l4
         l5
         ok   pkg/a
         FAIL: TestLogin (0.02s)
GAVE UP  myapp/cron        build failed 3 times at 9f8e7d6
BLOCKED  myapp/img         current: registry is down
LOCKED   busy              another run is in progress
FAILED   gone              source: git fetch: no route to host

5 builds: 1 built, 1 skipped, 3 failed
`
	if out.String() != want {
		t.Fatalf("got:\n%s\nwant:\n%s", out.String(), want)
	}
}

func TestWriteTextTestsSkipped(t *testing.T) {
	res := []*runner.ConfigResult{{Config: "myapp", Builds: []runner.BuildResult{
		{Config: "myapp", Build: "api", Module: "docker", Status: runner.StatusBuilt, Version: "13", Revision: "a1b2c3d4e5f6", DurationMS: 161000, Tests: runner.TestsSkipped},
	}}}
	var out bytes.Buffer
	if err := Write(&out, "text", res); err != nil {
		t.Fatal(err)
	}
	if want := "a1b2c3d  (docker, 2m 41s, tests skipped)\n"; !strings.Contains(out.String(), want) {
		t.Fatalf("got:\n%s", out.String())
	}
	out.Reset()
	if err := Write(&out, "json", res); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), `"tests": "skipped"`) {
		t.Fatalf("got:\n%s", out.String())
	}
}

func TestWriteTextModifiedTree(t *testing.T) {
	yes, no := true, false
	res := []*runner.ConfigResult{{Config: "myapp", Builds: []runner.BuildResult{
		{Config: "myapp", Build: "api", Module: "docker", Status: runner.StatusBuilt, Version: "16", Revision: "a1b2c3d4e5f6", DurationMS: 72000, Modified: &yes},
		{Config: "myapp", Build: "web", Module: "docker", Status: runner.StatusBuilt, Version: "4", Revision: "a1b2c3d4e5f6", DurationMS: 72000, Modified: &no},
	}}}
	var out bytes.Buffer
	if err := Write(&out, "text", res); err != nil {
		t.Fatal(err)
	}
	want := "BUILT  myapp/api  16  a1b2c3d (modified tree)  (docker, 1m 12s)\n" +
		"BUILT  myapp/web  4   a1b2c3d  (docker, 1m 12s)\n"
	if !strings.HasPrefix(out.String(), want) {
		t.Fatalf("got:\n%s\nwant:\n%s", out.String(), want)
	}
}

func TestWriteTextDryRunAndEmpty(t *testing.T) {
	var out bytes.Buffer
	res := []*runner.ConfigResult{{Config: "app", Builds: []runner.BuildResult{
		{Config: "app", Build: "api", Module: "docker", Status: runner.StatusWould, Version: "2", Reason: "changed: a.go"},
	}}}
	if err := Write(&out, "text", res); err != nil {
		t.Fatal(err)
	}
	want := "WOULD BUILD  app/api  2  changed: a.go\n\n1 build: 0 built, 0 skipped, 0 failed, 1 would build\n"
	if out.String() != want {
		t.Fatalf("got:\n%q\nwant:\n%q", out.String(), want)
	}
	out.Reset()
	if err := Write(&out, "text", nil); err != nil || out.String() != "0 builds\n" {
		t.Fatalf("%q %v", out.String(), err)
	}
}

func TestWriteJSON(t *testing.T) {
	var out bytes.Buffer
	if err := Write(&out, "json", report()); err != nil {
		t.Fatal(err)
	}
	var got struct {
		Configs []runner.ConfigResult `json:"configs"`
	}
	if err := json.Unmarshal(out.Bytes(), &got); err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	if len(got.Configs) != 3 || got.Configs[0].Builds[0].Version != "13" || !got.Configs[1].Locked || got.Configs[2].SourceError == "" {
		t.Fatalf("%+v", got)
	}
}

func TestExitCode(t *testing.T) {
	one := func(status string) []*runner.ConfigResult {
		return []*runner.ConfigResult{{Config: "a", Builds: []runner.BuildResult{{Status: status}}}}
	}
	cases := []struct {
		res  []*runner.ConfigResult
		want int
	}{
		{nil, 0},
		{one(runner.StatusBuilt), 0},
		{one(runner.StatusSkipped), 0},
		{one(runner.StatusWould), 0},
		{one(runner.StatusFailed), 1},
		{one(runner.StatusGaveUp), 1},
		{one(runner.StatusBlocked), 1},
		{[]*runner.ConfigResult{{Config: "a", Locked: true}}, 0},
		{[]*runner.ConfigResult{{Config: "a", SourceError: "x"}}, 1},
		{[]*runner.ConfigResult{{Config: "a", Revision: "0123456", BuildsError: "x"}}, 1},
	}
	for i, c := range cases {
		if got := ExitCode(c.res); got != c.want {
			t.Errorf("case %d: ExitCode = %d, want %d", i, got, c.want)
		}
	}
}

func TestWriteBuildsError(t *testing.T) {
	res := []*runner.ConfigResult{{Config: "app", Revision: "0123456789", BuildsError: ".onebuilder.yaml at 0123456: yaml: line 3: did not find expected key", Builds: []runner.BuildResult{}}}
	var out bytes.Buffer
	if err := Write(&out, "text", res); err != nil {
		t.Fatal(err)
	}
	want := "FAILED  app    builds: .onebuilder.yaml at 0123456: yaml: line 3: did not find expected key\n\n0 builds\n"
	if out.String() != want {
		t.Fatalf("got:\n%q\nwant:\n%q", out.String(), want)
	}
	out.Reset()
	if err := Write(&out, "json", res); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), `"builds_error": ".onebuilder.yaml at 0123456: yaml`) {
		t.Fatalf("json:\n%s", out.String())
	}
}
