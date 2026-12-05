package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/alekzonder/onebuilder/internal/state"
	"github.com/alekzonder/onebuilder/internal/testmods"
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

// site is a temporary host: an upstream repository, a config directory and
// the directories onebuilder writes to.
type site struct {
	t    *testing.T
	root string
	up   string
	conf string
}

func newSite(t *testing.T) *site {
	t.Helper()
	s := &site{t: t, root: t.TempDir()}
	s.up = filepath.Join(s.root, "upstream")
	s.conf = filepath.Join(s.root, "conf")
	for _, dir := range []string{s.up, s.conf} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	s.git("init", "-q", "-b", "main")
	s.commit("first", map[string]string{"services/api/main.go": "1"})
	return s
}

func (s *site) git(args ...string) string {
	s.t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = s.up
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com",
		"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com",
		"GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null")
	out, err := cmd.CombinedOutput()
	if err != nil {
		s.t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func (s *site) commit(msg string, files map[string]string) string {
	s.t.Helper()
	for name, content := range files {
		path := filepath.Join(s.up, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			s.t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			s.t.Fatal(err)
		}
	}
	s.git("add", "-A")
	s.git("commit", "-q", "-m", msg)
	return s.git("rev-parse", "HEAD")
}

func (s *site) registry(name string) string {
	dir := filepath.Join(s.root, "registry", name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		s.t.Fatal(err)
	}
	return dir
}

// config writes <conf>/<name>.yaml with one build "api"; build holds more
// keys of the build, root more keys of the config.
func (s *site) config(name, build, root string) string {
	s.t.Helper()
	var b strings.Builder
	fmt.Fprintf(&b, "name: %s\nsource: { url: %q }\n", name, s.up)
	fmt.Fprintf(&b, "paths: { modules: %q, state: %q }\nlog: { dir: %q }\n", modDir, filepath.Join(s.root, "state"), filepath.Join(s.root, "log"))
	if !strings.Contains(root, "notify:") {
		b.WriteString("notify: { enabled: false }\n")
	}
	b.WriteString(root)
	b.WriteString("builds:\n  - name: api\n    module: fake\n    dir: services/api\n")
	for _, line := range strings.Split(strings.TrimSpace(build), "\n") {
		if line != "" {
			fmt.Fprintf(&b, "    %s\n", line)
		}
	}
	if !strings.Contains(build, "params:") {
		fmt.Fprintf(&b, "    params: { dir: %q }\n", s.registry(name))
	}
	file := filepath.Join(s.conf, name+".yaml")
	if err := os.WriteFile(file, []byte(b.String()), 0o600); err != nil {
		s.t.Fatal(err)
	}
	return file
}

func (s *site) exec(args ...string) (int, string, string) {
	s.t.Helper()
	var out, errOut bytes.Buffer
	code := Execute(args, strings.NewReader(""), &out, &errOut)
	return code, out.String(), errOut.String()
}

func TestRunDefaultCommand(t *testing.T) {
	s := newSite(t)
	file := s.config("app", "", "")
	code, out, errOut := s.exec("-c", file)
	if code != 0 || !strings.Contains(out, "BUILT  app/api  1") || !strings.Contains(out, "1 build: 1 built, 0 skipped, 0 failed") {
		t.Fatalf("code %d\nstdout:\n%s\nstderr:\n%s", code, out, errOut)
	}
	code, out, _ = s.exec("run", "-c", s.conf)
	if code != 0 || !strings.Contains(out, "SKIP  app/api") {
		t.Fatalf("code %d\n%s", code, out)
	}
	log, err := os.ReadFile(filepath.Join(s.root, "log", "app", "onebuilder.log"))
	if err != nil || !strings.Contains(string(log), "build built") {
		t.Fatalf("log: %v\n%s", err, log)
	}
}

func TestRunExitCodes(t *testing.T) {
	s := newSite(t)
	file := s.config("app", "test: exit 1", "")
	code, out, _ := s.exec("-c", file)
	if code != 1 || !strings.Contains(out, "FAILED  app/api") || !strings.Contains(out, "test: exit code 1  (attempt 1 of 3)") {
		t.Fatalf("code %d\n%s", code, out)
	}
	bad := filepath.Join(s.root, "bad.yaml")
	if err := os.WriteFile(bad, []byte("name: app\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	code, _, errOut := s.exec("-c", bad)
	if code != 2 || !strings.Contains(errOut, "onebuilder: ") || !strings.Contains(errOut, "source.url is required") {
		t.Fatalf("code %d stderr %s", code, errOut)
	}
	code, _, errOut = s.exec("-c", file, "-o", "xml")
	if code != 2 || !strings.Contains(errOut, "unknown output format") {
		t.Fatalf("code %d stderr %s", code, errOut)
	}
}

func TestRunNoConfigs(t *testing.T) {
	s := newSite(t)
	code, _, errOut := s.exec("-c", s.conf)
	if code != 2 || !strings.Contains(errOut, "no config files in "+s.conf) {
		t.Fatalf("code %d stderr %s", code, errOut)
	}
}

func TestRunOneBadConfigOthersRun(t *testing.T) {
	s := newSite(t)
	s.config("good", "", "")
	if err := os.WriteFile(filepath.Join(s.conf, "bad.yaml"), []byte("name: bad\nsurce: {}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	code, out, errOut := s.exec("-c", s.conf)
	if code != 2 || !strings.Contains(out, "BUILT  good/api  1") || !strings.Contains(errOut, "bad.yaml") {
		t.Fatalf("code %d\nstdout:\n%s\nstderr:\n%s", code, out, errOut)
	}
}

func TestRunDuplicateConfigName(t *testing.T) {
	s := newSite(t)
	s.config("one", "", "")
	file := s.config("two", "", "")
	data, _ := os.ReadFile(file)
	if err := os.WriteFile(file, bytes.Replace(data, []byte("name: two"), []byte("name: one"), 1), 0o600); err != nil {
		t.Fatal(err)
	}
	code, _, errOut := s.exec("-c", s.conf)
	if code != 2 || !strings.Contains(errOut, `config name "one" is used by`) {
		t.Fatalf("code %d stderr %s", code, errOut)
	}
}

func TestRunBuildFlag(t *testing.T) {
	s := newSite(t)
	s.config("one", "", "")
	s.config("two", "", "")
	if code, out, _ := s.exec("-c", s.conf); code != 0 || strings.Count(out, "BUILT") != 2 {
		t.Fatalf("code %d\n%s", code, out)
	}
	code, _, errOut := s.exec("-c", s.conf, "--build", "api")
	if code != 2 || !strings.Contains(errOut, "<config>/<build>") {
		t.Fatalf("code %d stderr %s", code, errOut)
	}
	code, out, _ := s.exec("-c", s.conf, "--build", "two/api")
	if code != 0 || !strings.Contains(out, "BUILT  two/api  2") || strings.Contains(out, "one/api") {
		t.Fatalf("code %d\n%s", code, out)
	}
	code, out, _ = s.exec("-c", filepath.Join(s.conf, "one.yaml"), "--build", "api")
	if code != 0 || !strings.Contains(out, "BUILT  one/api  2") {
		t.Fatalf("code %d\n%s", code, out)
	}
	code, _, errOut = s.exec("-c", s.conf, "--build", "nope/api")
	if code != 2 || !strings.Contains(errOut, `no config named "nope"`) {
		t.Fatalf("code %d stderr %s", code, errOut)
	}
}

func TestRunLockedExitZero(t *testing.T) {
	s := newSite(t)
	file := s.config("app", "", "")
	unlock, err := state.Lock(context.Background(), filepath.Join(s.root, "state", "app"), 0)
	if err != nil {
		t.Fatal(err)
	}
	code, out, _ := s.exec("-c", file)
	if code != 0 || !strings.Contains(out, "LOCKED  app") {
		t.Fatalf("code %d\n%s", code, out)
	}
	go func() {
		time.Sleep(300 * time.Millisecond)
		unlock()
	}()
	code, out, _ = s.exec("-c", file, "--wait", "10s")
	if code != 0 || !strings.Contains(out, "BUILT  app/api  1") {
		t.Fatalf("--wait waits for the lock: code %d\n%s", code, out)
	}
}

func TestRunDryRunAndJSON(t *testing.T) {
	s := newSite(t)
	file := s.config("app", "", "")
	code, out, _ := s.exec("-c", file, "--dry-run", "-o", "json")
	var got struct {
		Configs []struct {
			Config string
			Builds []struct{ Build, Status, Version string }
		}
	}
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if code != 0 || len(got.Configs) != 1 || got.Configs[0].Builds[0].Status != "would_build" || got.Configs[0].Builds[0].Version != "1" {
		t.Fatalf("code %d %+v", code, got)
	}
	if _, err := os.Stat(filepath.Join(s.registry("app"), "builds.log")); err == nil {
		t.Fatal("a dry run builds nothing")
	}
}

func TestValidateOK(t *testing.T) {
	s := newSite(t)
	s.config("app", "", "")
	code, out, errOut := s.exec("validate", "-c", s.conf)
	if code != 0 || !strings.Contains(out, "app.yaml: ok, 1 build") || errOut != "" {
		t.Fatalf("code %d\nstdout:\n%s\nstderr:\n%s", code, out, errOut)
	}
	if _, err := os.Stat(filepath.Join(s.root, "state")); err == nil {
		t.Fatal("validate must not create anything")
	}
}

func TestValidateBadParams(t *testing.T) {
	s := newSite(t)
	s.config("app", "params: { nonsense: 1 }", "")
	code, _, errOut := s.exec("validate", "-c", s.conf)
	if code != 2 || !strings.Contains(errOut, `build "api"`) || !strings.Contains(errOut, "nonsense") {
		t.Fatalf("code %d stderr %s", code, errOut)
	}
}

func TestValidateMissingModule(t *testing.T) {
	s := newSite(t)
	file := s.config("app", "", "")
	data, _ := os.ReadFile(file)
	if err := os.WriteFile(file, bytes.Replace(data, []byte("module: fake"), []byte("module: absent"), 1), 0o600); err != nil {
		t.Fatal(err)
	}
	code, _, errOut := s.exec("validate", "-c", file)
	if code != 2 || !strings.Contains(errOut, "module is not installed: absent") {
		t.Fatalf("code %d stderr %s", code, errOut)
	}
}

func TestValidateWarnsMissingOnenotify(t *testing.T) {
	s := newSite(t)
	s.config("app", "", "notify: { command: no-such-onenotify-program }\n")
	code, out, errOut := s.exec("validate", "-c", s.conf)
	if code != 0 || !strings.Contains(out, "ok") || !strings.Contains(errOut, "warning") || !strings.Contains(errOut, "no-such-onenotify-program") {
		t.Fatalf("code %d\nstdout:\n%s\nstderr:\n%s", code, out, errOut)
	}
}

func TestValidateWarnsUnreadableReportFiles(t *testing.T) {
	s := newSite(t)
	token := filepath.Join(s.root, "no-such.token")
	ca := filepath.Join(s.root, "no-such-ca.pem")
	url := "https://receiver.example.com/secret-path"
	s.config("app", "", fmt.Sprintf("report: { url: %q, token_file: %q, ca_file: %q }\n", url, token, ca))
	code, out, errOut := s.exec("validate", "-c", s.conf)
	if code != 0 || !strings.Contains(out, "ok") {
		t.Fatalf("code %d\nstdout:\n%s\nstderr:\n%s", code, out, errOut)
	}
	for _, want := range []string{"warning: ", "report.token_file " + token + " cannot be read", "report.ca_file " + ca + " cannot be read"} {
		if !strings.Contains(errOut, want) {
			t.Fatalf("stderr lacks %q:\n%s", want, errOut)
		}
	}
	if strings.Contains(out+errOut, "secret-path") {
		t.Fatalf("the url is printed:\n%s%s", out, errOut)
	}

	// A readable token file: no warning, and its value is never printed.
	if err := os.WriteFile(token, []byte("s3cr3t-token\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	s.config("app", "", fmt.Sprintf("report: { url: %q, token_file: %q }\n", url, token))
	code, out, errOut = s.exec("validate", "-c", s.conf)
	if code != 0 || strings.Contains(errOut, "warning") || strings.Contains(out+errOut, "s3cr3t-token") {
		t.Fatalf("code %d\nstdout:\n%s\nstderr:\n%s", code, out, errOut)
	}
}

func TestPaths(t *testing.T) {
	s := newSite(t)
	file := s.config("app", "", "")
	code, out, _ := s.exec("paths", "-c", file)
	for _, want := range []string{
		"config   " + file,
		"state    " + filepath.Join(s.root, "state", "app"),
		"clone    " + filepath.Join(s.root, "state", "app", "src"),
		"log      " + filepath.Join(s.root, "log", "app", "onebuilder.log"),
		"builds   " + filepath.Join(s.root, "log", "app", "builds"),
		"modules  " + modDir,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("paths lacks %q:\n%s", want, out)
		}
	}
	if code != 0 {
		t.Fatalf("code %d", code)
	}
}

func TestStatus(t *testing.T) {
	s := newSite(t)
	file := s.config("app", "", "")
	rev := s.git("rev-parse", "HEAD")
	code, out, _ := s.exec("status", "-c", file)
	if code != 0 || !strings.Contains(out, "app  main at "+rev[:7]) || !strings.Contains(out, "api  pending, next version 1: no artifact yet") {
		t.Fatalf("code %d\n%s", code, out)
	}
	if _, err := os.Stat(filepath.Join(s.registry("app"), "builds.log")); err == nil {
		t.Fatal("status builds nothing")
	}
	s.exec("-c", file)
	// The cache says "nothing to do"; status still asks the module.
	code, out, _ = s.exec("status", "-c", file)
	if code != 0 || !strings.Contains(out, "api  up to date, version 1: already built from "+rev[:7]) {
		t.Fatalf("code %d\n%s", code, out)
	}
}

func TestStatusShowsFailures(t *testing.T) {
	s := newSite(t)
	file := s.config("app", "test: exit 1\nfail_attempts: 1", "")
	s.exec("-c", file)
	code, out, _ := s.exec("status", "-c", file)
	if code != 1 || !strings.Contains(out, "api  gave up: test failed 1 time at") {
		t.Fatalf("code %d\n%s", code, out)
	}
}

func TestModuleList(t *testing.T) {
	s := newSite(t)
	file := s.config("app", "", "")
	code, out, _ := s.exec("module", "list", "-c", file)
	if code != 0 || !strings.Contains(out, "fake") || !strings.Contains(out, "0.0.1") || !strings.Contains(out, "A module for tests") {
		t.Fatalf("code %d\n%s", code, out)
	}
}

func TestVersion(t *testing.T) {
	s := newSite(t)
	code, out, _ := s.exec("version")
	if code != 0 || !strings.HasPrefix(out, "onebuilder dev (protocol 1)") {
		t.Fatalf("code %d %q", code, out)
	}
}

func TestLogrotateRemovesOldBuildLogs(t *testing.T) {
	s := newSite(t)
	file := s.config("app", "test: echo hi", "log: { rotate: { max_age: 1d, max_size: 1B } }\n")
	// The helper already wrote a log block; keep only the new one.
	data, _ := os.ReadFile(file)
	fixed := strings.Replace(string(data), fmt.Sprintf("log: { dir: %q }\n", filepath.Join(s.root, "log")), "", 1)
	fixed = strings.Replace(fixed, "log: { rotate:", fmt.Sprintf("log: { dir: %q, rotate:", filepath.Join(s.root, "log")), 1)
	if err := os.WriteFile(file, []byte(fixed), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, out, errOut := s.exec("-c", file); code != 0 {
		t.Fatalf("code %d\n%s\n%s", code, out, errOut)
	}
	builds := filepath.Join(s.root, "log", "app", "builds")
	entries, _ := os.ReadDir(builds)
	if len(entries) != 1 {
		t.Fatalf("one build log expected, got %d", len(entries))
	}
	old := time.Now().Add(-48 * time.Hour)
	if err := os.Chtimes(filepath.Join(builds, entries[0].Name()), old, old); err != nil {
		t.Fatal(err)
	}
	code, out, _ := s.exec("logrotate", "-c", file)
	if code != 0 || !strings.Contains(out, "app: rotated") || !strings.Contains(out, "removed 1 old build log") {
		t.Fatalf("code %d\n%s", code, out)
	}
	if entries, _ := os.ReadDir(builds); len(entries) != 0 {
		t.Fatal("the old build log must be gone")
	}
	if _, err := os.Stat(filepath.Join(s.root, "log", "app", "onebuilder.log.1.gz")); err != nil {
		t.Fatalf("the log must be rotated: %v", err)
	}
}

func TestStatusShowsModifiedTree(t *testing.T) {
	s := newSite(t)
	file := s.config("app", "", "")
	rev := s.git("rev-parse", "HEAD")
	data := `{"artifact":{"version":"3","revision":"` + rev + `","modified":true},"error":null}`
	if err := os.WriteFile(filepath.Join(s.registry("app"), "current.json"), []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
	code, out, _ := s.exec("status", "-c", file)
	if code != 0 || !strings.Contains(out, "already built from "+rev[:7]+" (modified tree)") {
		t.Fatalf("code %d\n%s", code, out)
	}
}
