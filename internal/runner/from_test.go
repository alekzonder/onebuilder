package runner

import (
	"bytes"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/alekzonder/onebuilder/internal/source"
	"github.com/alekzonder/onebuilder/internal/state"
)

// gitIn runs git in dir.
func gitIn(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com",
		"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com",
		"GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// work clones the upstream into <root>/work, the working tree somebody
// builds from, and returns its path with symlinks resolved.
func (e *env) work() string {
	e.t.Helper()
	dir := filepath.Join(e.root, "work")
	gitIn(e.t, e.root, "clone", "-q", e.up, dir)
	dir, err := filepath.EvalSymlinks(dir)
	if err != nil {
		e.t.Fatal(err)
	}
	return dir
}

func writeIn(t *testing.T, dir, name, content string) {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// stateFiles lists the files under the state directory, relative to it.
func (e *env) stateFiles() []string {
	e.t.Helper()
	out := []string{}
	err := filepath.WalkDir(e.stateDir(), func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() {
			rel, _ := filepath.Rel(e.stateDir(), path)
			out = append(out, filepath.ToSlash(rel))
		}
		return nil
	})
	if err != nil {
		e.t.Fatal(err)
	}
	return out
}

func TestFromBuildsDirtyTree(t *testing.T) {
	s := api()
	s.params = map[string]string{"probe": "new.txt"}
	e := newEnv(t, s)
	e.commit("first", map[string]string{"services/api/main.go": "1"})
	work := e.work()
	rev := gitIn(t, work, "rev-parse", "HEAD")
	writeIn(t, work, "services/api/main.go", "changed")
	writeIn(t, work, "services/api/new.txt", "new")
	// Nothing is fetched: a broken url does not matter.
	e.url = filepath.Join(e.root, "nowhere")
	res := e.run(Options{Only: []string{"api"}, From: work})
	b := one(t, res, "api")
	if b.Status != StatusBuilt || b.Version != "1" || b.Revision != rev || b.Modified == nil || !*b.Modified {
		t.Fatalf("%+v", b)
	}
	if res.Revision != rev {
		t.Fatalf("revision of the run = %q", res.Revision)
	}
	if got := e.fakeFile("api", "builds.log"); got != "1 "+rev+" modified\n" {
		t.Fatalf("builds.log = %q", got)
	}
	if got := e.fakeFile("api", "probe"); got != "present" {
		t.Fatalf("probe = %q: the module did not get the directory", got)
	}
	e.wantTitles("BUILT app/api 1")
	if !strings.Contains(e.msgs[0].Text, "source: "+work+" (modified tree)") {
		t.Fatalf("text:\n%s", e.msgs[0].Text)
	}
	if dir := e.config().SourceDir(); exists(dir) {
		t.Fatalf("the clone %s was made", dir)
	}
	if got := e.stateFiles(); !reflect.DeepEqual(got, []string{"lock"}) {
		t.Fatalf("state files: %q", got)
	}
}

// snapshot records every file under dir, .git included: its mode, size,
// modification time and content.
func snapshot(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		fi, err := d.Info()
		if err != nil {
			return err
		}
		entry := fi.Mode().String() + " " + fi.ModTime().Format(time.RFC3339Nano)
		if fi.Mode().IsRegular() {
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			entry += " " + string(data)
		}
		out[path] = entry
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestFromLeavesDirectoryUntouched(t *testing.T) {
	s := api()
	s.yaml += "\ntest: 'true'"
	e := newEnv(t, s)
	e.commit("first", map[string]string{"services/api/main.go": "1", ".gitignore": "*.log\n"})
	work := e.work()
	writeIn(t, work, "services/api/untracked.txt", "u")
	writeIn(t, work, "services/api/ignored.log", "i")
	// A tracked file touched after the index was written: a git that
	// refreshes the index would write it.
	later := time.Now().Add(time.Hour)
	if err := os.Chtimes(filepath.Join(work, "services/api/main.go"), later, later); err != nil {
		t.Fatal(err)
	}
	before := snapshot(t, work)
	b := one(t, e.run(Options{Only: []string{"api"}, From: work}), "api")
	if b.Status != StatusBuilt {
		t.Fatalf("%+v", b)
	}
	after := snapshot(t, work)
	if !reflect.DeepEqual(before, after) {
		for k, v := range after {
			if before[k] != v {
				t.Errorf("changed: %s", k)
			}
		}
		for k := range before {
			if _, ok := after[k]; !ok {
				t.Errorf("removed: %s", k)
			}
		}
		t.Fatal("the directory changed")
	}
}

func TestFromNextRunSkipsModifiedArtifact(t *testing.T) {
	e := newEnv(t, api())
	rev := e.commit("first", map[string]string{"services/api/main.go": "1"})
	e.run(Options{})
	work := e.work()
	writeIn(t, work, "services/api/main.go", "changed")
	if b := one(t, e.run(Options{Only: []string{"api"}, From: work}), "api"); b.Status != StatusBuilt || b.Version != "2" {
		t.Fatalf("from: %+v", b)
	}
	b := one(t, e.run(Options{}), "api")
	if b.Status != StatusSkipped || b.Reason != "already built from "+source.Short(rev)+" (modified tree)" {
		t.Fatalf("%+v", b)
	}
}

func TestFromUnpushedCommitRebuilds(t *testing.T) {
	e := newEnv(t, api())
	e.commit("first", map[string]string{"services/api/main.go": "1"})
	work := e.work()
	writeIn(t, work, "services/api/main.go", "local")
	gitIn(t, work, "commit", "-q", "-am", "local")
	local := gitIn(t, work, "rev-parse", "HEAD")
	b := one(t, e.run(Options{Only: []string{"api"}, From: work}), "api")
	if b.Status != StatusBuilt || b.Revision != local || b.Modified == nil || *b.Modified {
		t.Fatalf("from: %+v", b)
	}
	b = one(t, e.run(Options{}), "api")
	if b.Status != StatusBuilt || b.Reason != "revision "+source.Short(local)+" of the artifact is not in the repository" {
		t.Fatalf("%+v", b)
	}
}

func TestFromFailureLeavesNoMemory(t *testing.T) {
	t.Run("test", func(t *testing.T) {
		s := api()
		s.yaml += "\ntest: exit 1"
		e := newEnv(t, s)
		e.commit("first", map[string]string{"services/api/main.go": "1"})
		work := e.work()
		b := one(t, e.run(Options{Only: []string{"api"}, From: work}), "api")
		if b.Status != StatusFailed || b.Stage != StageTest || b.Attempt != 0 || b.Attempts != 0 {
			t.Fatalf("%+v", b)
		}
		e.wantTitles("BUILD FAILED app/api")
		if strings.Contains(e.msgs[0].Text, "attempt:") {
			t.Fatalf("text:\n%s", e.msgs[0].Text)
		}
		if exists(filepath.Join(e.stateDir(), "failed")) {
			t.Fatal("the failure was remembered")
		}
	})
	t.Run("current", func(t *testing.T) {
		e := newEnv(t, api())
		e.commit("first", map[string]string{"services/api/main.go": "1"})
		work := e.work()
		e.setFake("api", "current.json", `{"error":{"message":"registry down"}}`)
		b := one(t, e.run(Options{Only: []string{"api"}, From: work}), "api")
		if b.Status != StatusFailed || b.Stage != "current" || b.Error != "registry down" || b.Attempt != 0 {
			t.Fatalf("%+v", b)
		}
		e.wantTitles("BUILD FAILED app/api")
		if exists(filepath.Join(e.stateDir(), "blocked")) || exists(filepath.Join(e.stateDir(), "failed")) {
			t.Fatal("the failure was remembered")
		}
	})
	t.Run("failure of another commit kept", func(t *testing.T) {
		e := newEnv(t, api())
		e.commit("first", map[string]string{"services/api/main.go": "1"})
		work := e.work()
		st := &state.Store{Dir: e.stateDir()}
		other := strings.Repeat("a", 40)
		for i := 0; i < 3; i++ {
			if _, err := st.AddFailure("api", other, StageTest, e.now); err != nil {
				t.Fatal(err)
			}
		}
		file := filepath.Join(e.stateDir(), "failed", "api.json")
		was, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		if b := one(t, e.run(Options{Only: []string{"api"}, From: work}), "api"); b.Status != StatusBuilt {
			t.Fatalf("%+v", b)
		}
		if now, err := os.ReadFile(file); err != nil || !bytes.Equal(now, was) {
			t.Fatalf("the failure memory changed: %v %s", err, now)
		}
	})
}

// A published build from a directory leaves the next ordinary run a skip,
// also when the run had given up on that commit.
func TestFromClearsGaveUp(t *testing.T) {
	e, rc := reportEnv(t, failing())
	rev := e.commit("broken", map[string]string{"services/api/check.sh": "exit 1"})
	for i := 0; i < 3; i++ {
		e.run(Options{})
	}
	if b := one(t, e.run(Options{}), "api"); b.Status != StatusGaveUp {
		t.Fatalf("%+v", b)
	}
	before := rc.count()
	work := e.work()
	writeIn(t, work, "services/api/check.sh", "exit 0")
	if b := one(t, e.run(Options{Only: []string{"api"}, From: work}), "api"); b.Status != StatusBuilt {
		t.Fatalf("from: %+v", b)
	}
	if exists(filepath.Join(e.stateDir(), "failed", "api.json")) {
		t.Fatal("the failure memory of the built commit is kept")
	}
	e.wantPosts(rc, before+1)
	if m := rc.doc(t, before); m["source"] != "directory" || strings.Join(statuses(m), ",") != "api=built" {
		t.Fatalf("report: %v", m)
	}
	res := e.run(Options{})
	b := one(t, res, "api")
	if b.Status != StatusSkipped || b.Reason != "already built from "+source.Short(rev)+" (modified tree)" {
		t.Fatalf("%+v", b)
	}
	if res.SourceError != "" || res.BuildsError != "" {
		t.Fatalf("%+v", res)
	}
	switch rc.count() {
	case before + 1:
	case before + 2:
		m := rc.doc(t, before+1)
		if m["complete"] != true || strings.Join(statuses(m), ",") == "api=gave_up" {
			t.Fatalf("report: %v", m)
		}
	default:
		t.Fatalf("%d reports", rc.count())
	}
}

func TestFromBuildsFileOnDisk(t *testing.T) {
	e, rc := reportEnv(t, api())
	e.inRepo = true
	e.commitBuilds("first", map[string]string{"services/api/main.go": "1", "services/worker/main.go": "1"})
	work := e.work()
	file := filepath.Join(work, buildsFile)
	writeIn(t, work, buildsFile, "builds: [")
	_, err := e.runErr(Options{Only: []string{"api"}, From: work})
	if err == nil || !strings.Contains(err.Error(), file+": ") {
		t.Fatalf("error = %v", err)
	}
	if exists(filepath.Join(e.stateDir(), "lock")) {
		t.Fatal("the config was locked")
	}
	e.wantPosts(rc, 0)
	e.specs = append(e.specs, worker())
	writeIn(t, work, buildsFile, e.buildsYAML())
	_, err = e.runErr(Options{Only: []string{"nope"}, From: work})
	if err == nil || err.Error() != `there is no build "nope" in `+file {
		t.Fatalf("error = %v", err)
	}
	b := one(t, e.run(Options{Only: []string{"worker"}, From: work}), "worker")
	if b.Status != StatusBuilt || b.Version != "1" || b.Modified == nil || !*b.Modified {
		t.Fatalf("%+v", b)
	}
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	_, err = e.runErr(Options{Only: []string{"worker"}, From: work})
	if err == nil || err.Error() != "there is no "+buildsFile+" in "+work {
		t.Fatalf("error = %v", err)
	}
}

func TestFromReport(t *testing.T) {
	e, rc := reportEnv(t, api())
	e.commit("first", map[string]string{"services/api/main.go": "1"})
	work := e.work()
	rev := gitIn(t, work, "rev-parse", "HEAD")
	writeIn(t, work, "services/api/main.go", "changed")
	e.run(Options{Only: []string{"api"}, From: work})
	e.wantPosts(rc, 1)
	m := rc.doc(t, 0)
	if m["source"] != "directory" || m["complete"] != false || m["revision"] != rev || m["subject"] != "first" {
		t.Fatalf("report: %v", m)
	}
	builds := m["builds"].([]any)
	if len(builds) != 1 || builds[0].(map[string]any)["modified"] != true {
		t.Fatalf("builds: %v", builds)
	}
	if got := e.stateFiles(); !reflect.DeepEqual(got, []string{"lock", "report.json"}) {
		t.Fatalf("state files: %q", got)
	}
}

func TestFromNeedsOnly(t *testing.T) {
	e := newEnv(t, api())
	e.commit("first", map[string]string{"services/api/main.go": "1"})
	work := e.work()
	if _, err := e.runErr(Options{From: work}); err == nil || !strings.Contains(err.Error(), "--from needs --build") {
		t.Fatalf("error = %v", err)
	}
}
