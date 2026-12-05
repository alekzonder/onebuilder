package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// repoConfig writes a config whose builds are in .onebuilder.yaml of the
// repository, and commits that file with one build "api".
func (s *site) repoConfig(name string) string {
	s.t.Helper()
	s.commit("builds", map[string]string{".onebuilder.yaml": s.buildsFile(name, "fake")})
	body := fmt.Sprintf("name: %s\nsource: { url: %q, builds_file: .onebuilder.yaml }\npaths: { modules: %q, state: %q }\nlog: { dir: %q }\nnotify: { enabled: false }\n",
		name, s.up, modDir, filepath.Join(s.root, "state"), filepath.Join(s.root, "log"))
	file := filepath.Join(s.conf, name+".yaml")
	if err := os.WriteFile(file, []byte(body), 0o600); err != nil {
		s.t.Fatal(err)
	}
	return file
}

func (s *site) buildsFile(name, module string) string {
	return fmt.Sprintf("builds:\n  - name: api\n    module: %s\n    dir: services/api\n    watch: [services/api/]\n    params: { dir: %q }\n", module, s.registry(name))
}

func TestRunBuildsFromRepository(t *testing.T) {
	s := newSite(t)
	file := s.repoConfig("app")
	code, out, errOut := s.exec("validate", "-c", file)
	if code != 0 || !strings.Contains(out, `app.yaml: ok, builds are read from .onebuilder.yaml in the repository (checked by "onebuilder status")`) {
		t.Fatalf("validate: code %d\n%s\n%s", code, out, errOut)
	}
	if code, out, _ = s.exec("status", "-c", file); code != 0 || !strings.Contains(out, "api  pending, next version 1: no artifact yet") {
		t.Fatalf("status: code %d\n%s", code, out)
	}
	if code, out, _ = s.exec("-c", file); code != 0 || !strings.Contains(out, "BUILT  app/api  1") {
		t.Fatalf("code %d\n%s", code, out)
	}
	if code, out, _ = s.exec("-c", file, "--build", "api"); code != 0 || !strings.Contains(out, "BUILT  app/api  2") {
		t.Fatalf("--build: code %d\n%s", code, out)
	}
	code, _, errOut = s.exec("-c", file, "--build", "nope")
	if code != 2 || !strings.Contains(errOut, `there is no build "nope"`) || !strings.Contains(errOut, ".onebuilder.yaml at ") {
		t.Fatalf("--build nope: code %d stderr %s", code, errOut)
	}
}

func TestRunBrokenBuildsFile(t *testing.T) {
	s := newSite(t)
	file := s.repoConfig("app")
	rev := s.commit("break", map[string]string{".onebuilder.yaml": s.buildsFile("app", "absent")})
	want := "builds: .onebuilder.yaml at " + rev[:7] + ": build \"api\":"
	code, out, _ := s.exec("-c", file)
	if code != 1 || !strings.Contains(out, "FAILED  app") || !strings.Contains(out, want) {
		t.Fatalf("code %d\n%s", code, out)
	}
	if code, out, _ = s.exec("-c", file, "-o", "json"); code != 1 || !strings.Contains(out, `"builds_error"`) {
		t.Fatalf("json: code %d\n%s", code, out)
	}
	if code, out, _ = s.exec("status", "-c", file); code != 1 || !strings.Contains(out, "app  builds file failed: .onebuilder.yaml at "+rev[:7]) {
		t.Fatalf("status: code %d\n%s", code, out)
	}
}

func TestRunRebuildFlag(t *testing.T) {
	s := newSite(t)
	file := s.config("app", "watch: [services/api/]", "")
	s.exec("-c", file)
	if code, out, _ := s.exec("-c", file); code != 0 || !strings.Contains(out, "SKIP") {
		t.Fatalf("code %d\n%s", code, out)
	}
	code, out, _ := s.exec("-c", file, "--rebuild")
	if code != 0 || !strings.Contains(out, "BUILT  app/api  2") {
		t.Fatalf("--rebuild: code %d\n%s", code, out)
	}
	if code, out, _ = s.exec("run", "-c", file, "--rebuild", "--dry-run"); code != 0 || !strings.Contains(out, "forced by --rebuild") {
		t.Fatalf("--rebuild --dry-run: code %d\n%s", code, out)
	}
	code, _, errOut := s.exec("-c", file, "--rebuild", "--build", "api")
	if code != 2 || !strings.Contains(errOut, "--rebuild cannot be used with --build") {
		t.Fatalf("code %d stderr %s", code, errOut)
	}
}

func TestRunNoTestNeedsBuild(t *testing.T) {
	s := newSite(t)
	file := s.config("app", "test: exit 1", "")
	code, _, errOut := s.exec("-c", file, "--no-test")
	if code != 2 || !strings.Contains(errOut, "--no-test needs --build") {
		t.Fatalf("code %d stderr %s", code, errOut)
	}
	code, out, errOut := s.exec("-c", file, "--build", "api", "--no-test")
	if code != 0 || !strings.Contains(out, "tests skipped") {
		t.Fatalf("code %d\nstdout:\n%s\nstderr:\n%s", code, out, errOut)
	}
}
