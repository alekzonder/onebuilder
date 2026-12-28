package runner

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const buildsFile = ".onebuilder.yaml"

// newRepoEnv is an env whose builds are in the repository.
func newRepoEnv(t *testing.T, specs ...spec) *env {
	e := newEnv(t, specs...)
	e.inRepo = true
	return e
}

// commitBuilds commits the files and the builds file made of the specs.
func (e *env) commitBuilds(msg string, files map[string]string) string {
	e.t.Helper()
	all := map[string]string{buildsFile: e.buildsYAML()}
	for k, v := range files {
		all[k] = v
	}
	return e.commit(msg, all)
}

func worker() spec {
	return spec{name: "worker", dir: "services/worker", yaml: "watch: [services/worker/]"}
}

func TestRepoBuildsNewBuildAppears(t *testing.T) {
	e := newRepoEnv(t, api())
	e.commitBuilds("first", map[string]string{"services/api/main.go": "1"})
	res := e.run(Options{})
	if len(res.Builds) != 1 || one(t, res, "api").Status != StatusBuilt || res.BuildsError != "" {
		t.Fatalf("%+v", res)
	}
	if b := one(t, e.run(Options{}), "api"); b.Status != StatusSkipped {
		t.Fatalf("nothing changed: %+v", b)
	}

	e.specs = append(e.specs, worker())
	e.commitBuilds("add worker", map[string]string{"services/worker/main.go": "1"})
	res = e.run(Options{})
	w, a := one(t, res, "worker"), one(t, res, "api")
	if w.Status != StatusBuilt || w.Version != "1" || w.Reason != "no artifact yet" {
		t.Fatalf("the new build: %+v", w)
	}
	// The builds file changed: every build runs.
	if a.Status != StatusBuilt || a.Version != "2" || a.Reason != "changed: "+buildsFile {
		t.Fatalf("api: %+v", a)
	}
	res = e.run(Options{})
	if one(t, res, "api").Status != StatusSkipped || one(t, res, "worker").Status != StatusSkipped {
		t.Fatalf("the change of the file builds once: %+v", res)
	}
}

func TestRepoBuildsFileChangeBeatsIgnore(t *testing.T) {
	s := api()
	s.yaml += "\nignore: ['**/*.yaml']"
	e := newRepoEnv(t, s)
	e.commitBuilds("first", map[string]string{"services/api/main.go": "1"})
	e.run(Options{})
	e.specs[0].yaml += "\nenv: { A: b }"
	e.commitBuilds("env", nil)
	if b := one(t, e.run(Options{}), "api"); b.Status != StatusBuilt || b.Reason != "changed: "+buildsFile {
		t.Fatalf("%+v", b)
	}
}

func TestRunWithoutWatchBuildsOnEveryCommit(t *testing.T) {
	s := spec{name: "api", dir: "services/api", yaml: "ignore: ['**/*.txt']"}
	e := newEnv(t, s)
	e.commit("first", map[string]string{"services/api/main.go": "1"})
	e.run(Options{})
	e.commit("docs", map[string]string{"README.md": "x"})
	if b := one(t, e.run(Options{}), "api"); b.Status != StatusBuilt || b.Version != "2" || b.Reason != "changed: README.md" {
		t.Fatalf("a change outside dir: %+v", b)
	}
	if b := one(t, e.run(Options{}), "api"); b.Status != StatusSkipped {
		t.Fatalf("the same commit: %+v", b)
	}
	e.commit("notes", map[string]string{"notes.txt": "x"})
	if b := one(t, e.run(Options{}), "api"); b.Status != StatusSkipped {
		t.Fatalf("only ignored paths changed: %+v", b)
	}
}

func TestRepoBuildsEmptyFile(t *testing.T) {
	for _, body := range []string{"", "# nothing yet\n", "builds: []\n"} {
		e := newRepoEnv(t)
		e.commit("first", map[string]string{buildsFile: body, "a.txt": "1"})
		res := e.run(Options{})
		if res.BuildsError != "" || len(res.Builds) != 0 || res.Revision == "" {
			t.Fatalf("%q: %+v", body, res)
		}
		e.wantTitles()
	}
}

func TestRepoBuildsBrokenFile(t *testing.T) {
	badParams := api()
	badParams.params = map[string]string{"no_such_param": "x"}
	cases := map[string]struct {
		body func(e *env) string
		want string
	}{
		"yaml":      {func(*env) string { return "builds: [\n" }, "yaml"},
		"two keys":  {func(*env) string { return "name: other\nlog: {}\n" }, "field name not found line 2: field log not found"},
		"documents": {func(e *env) string { return "---\n# header\n---\n" + e.buildsYAML() }, "more than one YAML document"},
		"key":       {func(*env) string { return "name: other\n" }, "field name not found"},
		"module":    {func(*env) string { return "builds:\n  - { name: api, module: absent }\n" }, "module is not installed"},
		"unset": {func(*env) string {
			return "builds:\n  - { name: api, module: fake, env: { A: \"${ONEBUILDER_TEST_UNSET}\" } }\n"
		}, "ONEBUILDER_TEST_UNSET"},
		"params":  {func(e *env) string { e.specs = []spec{badParams}; return e.buildsYAML() }, "no_such_param"},
		"missing": {nil, "there is no such file in the commit"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			e := newRepoEnv(t, api())
			e.commitBuilds("first", map[string]string{"services/api/main.go": "1"})
			e.run(Options{})

			files := map[string]string{"services/api/main.go": "2"}
			if c.body != nil {
				files[buildsFile] = c.body(e)
			} else {
				e.git("rm", "-q", buildsFile)
			}
			rev := e.commit("break", files)
			res := e.run(Options{})
			if len(res.Builds) != 0 || res.Revision != rev || !strings.Contains(res.BuildsError, c.want) {
				t.Fatalf("%+v", res)
			}
			if !strings.HasPrefix(res.BuildsError, buildsFile+" at "+rev[:7]+": ") {
				t.Fatalf("the error names the file and the commit: %q", res.BuildsError)
			}
			e.wantTitles("Build started: app/api", "BUILT app/api 1", "BUILDS FILE FAILED app")
			if e.fakeFile("api", "version") != "1" && e.fakeFile("api", "version") != "" {
				t.Fatal("nothing is built from a commit whose builds file is broken")
			}
		})
	}
}

func TestRepoBuildsBrokenFileNotifiesOnce(t *testing.T) {
	e := newRepoEnv(t, api())
	e.commitBuilds("first", map[string]string{"services/api/main.go": "1"})

	// A dry run of a broken file remembers nothing and tells nobody.
	e.commit("break", map[string]string{buildsFile: "builds: [\n"})
	if res := e.run(Options{DryRun: true}); res.BuildsError == "" {
		t.Fatalf("%+v", res)
	}
	e.wantTitles()
	e.log.Reset()

	e.run(Options{})
	e.run(Options{})
	e.commit("still broken", map[string]string{buildsFile: "builds: {\n"})
	e.run(Options{})
	e.wantTitles("BUILDS FILE FAILED app")
	if n := e.levels("ERROR", "cannot use the builds file"); n != 1 {
		t.Fatalf("loud %d times, want once\n%s", n, e.log.String())
	}

	// Still broken for the dry run: the memory stays.
	if res := e.run(Options{DryRun: true}); res.BuildsError == "" {
		t.Fatalf("%+v", res)
	}

	e.commitBuilds("fix", nil)
	if res := e.run(Options{DryRun: true}); res.BuildsError != "" || one(t, res, "api").Status != StatusWould {
		t.Fatalf("%+v", res)
	}
	e.wantTitles("BUILDS FILE FAILED app")
	res := e.run(Options{})
	if res.BuildsError != "" || one(t, res, "api").Status != StatusBuilt {
		t.Fatalf("%+v", res)
	}
	e.wantTitles("BUILDS FILE FAILED app", "BUILDS FILE RECOVERED app", "Build started: app/api", "BUILT app/api 1")
}

// One broken build keeps the whole file from being used, also for a run
// that names another build: otherwise such a run would report a recovery
// and the next one the same failure again.
func TestRepoBuildsOnlyDoesNotHideBrokenBuild(t *testing.T) {
	e := newRepoEnv(t, api(), worker())
	e.commitBuilds("first", map[string]string{"services/api/main.go": "1", "services/worker/main.go": "1"})
	e.run(Options{})
	broken := strings.Replace(e.buildsYAML(), "name: worker\n    module: fake", "name: worker\n    module: absent", 1)
	e.commit("break worker", map[string]string{buildsFile: broken})
	e.run(Options{})
	res := e.run(Options{Only: []string{"api"}})
	if res.BuildsError == "" || len(res.Builds) != 0 {
		t.Fatalf("%+v", res)
	}
	e.run(Options{})
	e.wantTitles("Build started: app/api", "BUILT app/api 1", "Build started: app/worker", "BUILT app/worker 1", "BUILDS FILE FAILED app")
}

func TestRepoBuildsUnknownOnly(t *testing.T) {
	e := newRepoEnv(t, api())
	rev := e.commitBuilds("first", map[string]string{"services/api/main.go": "1"})
	_, err := e.runErr(Options{Only: []string{"nope"}})
	if err == nil || !strings.Contains(err.Error(), `no build "nope"`) || !strings.Contains(err.Error(), buildsFile+" at "+rev[:7]) {
		t.Fatalf("err = %v", err)
	}
	e.wantTitles()
	if _, statErr := os.Stat(filepath.Join(e.stateDir(), "failed", "_builds.json")); statErr == nil {
		t.Fatal("a wrong --build is not a broken builds file")
	}
}

// A disabled build is checked only when --build names it.
func TestRepoBuildsDisabledBuild(t *testing.T) {
	e := newRepoEnv(t, api())
	body := e.buildsYAML() + "  - { name: old, module: absent, enabled: false }\n"
	e.commit("first", map[string]string{buildsFile: body, "services/api/main.go": "1"})
	res := e.run(Options{})
	if res.BuildsError != "" || len(res.Builds) != 1 {
		t.Fatalf("%+v", res)
	}
	// Its trouble is the trouble of the run that asks for it, not of the
	// file: the runs without --build go on, and nobody is told twice.
	_, err := e.runErr(Options{Only: []string{"old"}})
	if err == nil || !strings.Contains(err.Error(), "module is not installed") || !strings.Contains(err.Error(), buildsFile+" at ") {
		t.Fatalf("err = %v", err)
	}
	if res = e.run(Options{}); res.BuildsError != "" {
		t.Fatalf("%+v", res)
	}
	e.wantTitles("Build started: app/api", "BUILT app/api 1")
}

// What a removed build left in the state directory harms nobody.
func TestRepoBuildsRemovedBuild(t *testing.T) {
	bad := worker()
	bad.yaml += "\ntest: exit 1\nfail_attempts: 1"
	e := newRepoEnv(t, api(), bad)
	e.commitBuilds("first", map[string]string{"services/api/main.go": "1", "services/worker/main.go": "1"})
	e.run(Options{})
	if _, err := os.Stat(filepath.Join(e.stateDir(), "failed", "worker.json")); err != nil {
		t.Fatalf("the failure of worker is remembered: %v", err)
	}
	e.specs = e.specs[:1]
	e.commitBuilds("drop worker", nil)
	res := e.run(Options{})
	if res.BuildsError != "" || len(res.Builds) != 1 || one(t, res, "api").Status != StatusBuilt {
		t.Fatalf("%+v", res)
	}
}

func TestRunRebuild(t *testing.T) {
	for _, inRepo := range []bool{false, true} {
		off := worker()
		off.yaml += "\nenabled: false"
		e := newEnv(t, api(), off)
		e.inRepo = inRepo
		e.commitBuilds("first", map[string]string{"services/api/main.go": "1", "services/worker/main.go": "1"})
		e.run(Options{})
		res := e.run(Options{Rebuild: true})
		if len(res.Builds) != 1 {
			t.Fatalf("a disabled build is not rebuilt: %+v", res)
		}
		if b := one(t, res, "api"); b.Status != StatusBuilt || b.Version != "2" || b.Reason != "forced by --rebuild" {
			t.Fatalf("inRepo %v: %+v", inRepo, b)
		}
		if b := one(t, e.run(Options{Rebuild: true, DryRun: true}), "api"); b.Status != StatusWould || b.Version != "3" {
			t.Fatalf("dry run: %+v", b)
		}
	}
}

// --rebuild tries again a build that gave up on its commit.
func TestRunRebuildAfterGaveUp(t *testing.T) {
	s := api()
	s.yaml += "\ntest: test -f ok\nfail_attempts: 1"
	e := newEnv(t, s)
	e.commit("first", map[string]string{"services/api/main.go": "1"})
	e.run(Options{})
	if b := one(t, e.run(Options{}), "api"); b.Status != StatusGaveUp {
		t.Fatalf("%+v", b)
	}
	if b := one(t, e.run(Options{Rebuild: true}), "api"); b.Status != StatusFailed || b.Stage != StageTest {
		t.Fatalf("the build is tried again: %+v", b)
	}
}
