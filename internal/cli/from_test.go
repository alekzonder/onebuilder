package cli

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// work clones the upstream into <root>/work and changes a file of the
// build "api" without committing it.
func (s *site) work() string {
	s.t.Helper()
	dir := filepath.Join(s.root, "work")
	if out, err := exec.Command("git", "clone", "-q", s.up, dir).CombinedOutput(); err != nil {
		s.t.Fatalf("git clone: %v\n%s", err, out)
	}
	dir, err := filepath.EvalSymlinks(dir)
	if err != nil {
		s.t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "services", "api", "main.go"), []byte("changed"), 0o644); err != nil {
		s.t.Fatal(err)
	}
	return dir
}

func TestRunFromNeedsBuild(t *testing.T) {
	s := newSite(t)
	file := s.config("app", "", "")
	code, _, errOut := s.exec("-c", file, "--from", s.work())
	if code != 2 || !strings.Contains(errOut, "--from needs --build: name the builds to build from the directory") {
		t.Fatalf("code %d stderr %s", code, errOut)
	}
}

func TestRunFromConflicts(t *testing.T) {
	s := newSite(t)
	file := s.config("app", "", "")
	work := s.work()
	for _, flag := range []string{"--rebuild", "--retry", "--dry-run"} {
		code, _, errOut := s.exec("-c", file, "--build", "api", "--from", work, flag)
		if code != 2 || !strings.Contains(errOut, "--from cannot be used with --rebuild, --retry or --dry-run") {
			t.Fatalf("%s: code %d stderr %s", flag, code, errOut)
		}
	}
}

func TestRunFromOneConfig(t *testing.T) {
	s := newSite(t)
	s.config("a", "", "")
	s.config("b", "", "")
	code, _, errOut := s.exec("-c", s.conf, "--build", "a/api", "--build", "b/api", "--from", ".")
	if code != 2 || !strings.Contains(errOut, "--from builds one config at a time; the --build values name several") {
		t.Fatalf("code %d stderr %s", code, errOut)
	}
}

func TestRunFromSubdirectory(t *testing.T) {
	s := newSite(t)
	file := s.config("app", "", "")
	work := s.work()
	code, _, errOut := s.exec("-c", file, "--build", "api", "--from", filepath.Join(work, "services"))
	if code != 2 || !strings.Contains(errOut, "(the root is "+work+")") {
		t.Fatalf("code %d stderr %s", code, errOut)
	}
}

func TestRunFromText(t *testing.T) {
	s := newSite(t)
	file := s.config("myapp", "", "")
	code, out, errOut := s.exec("-c", file, "--build", "api", "--from", s.work())
	re := regexp.MustCompile(`BUILT\s+myapp/api\s+1\s+[0-9a-f]{7} \(modified tree\)\s+\(fake, `)
	if code != 0 || !re.MatchString(out) {
		t.Fatalf("code %d\nstdout:\n%s\nstderr:\n%s", code, out, errOut)
	}
}

func TestRunFromNoTest(t *testing.T) {
	s := newSite(t)
	file := s.config("app", "test: exit 1", "")
	code, out, errOut := s.exec("-c", file, "--build", "api", "--from", s.work(), "--no-test")
	if code != 0 || !strings.Contains(out, "BUILT  app/api  1") || !strings.Contains(out, "tests skipped") {
		t.Fatalf("code %d\nstdout:\n%s\nstderr:\n%s", code, out, errOut)
	}
}
