package source

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"
)

// upstream is a repository in a temporary directory that tests commit to.
type upstream struct {
	t   *testing.T
	dir string
}

func newUpstream(t *testing.T) *upstream {
	t.Helper()
	u := &upstream{t: t, dir: filepath.Join(t.TempDir(), "upstream")}
	if err := os.MkdirAll(u.dir, 0o755); err != nil {
		t.Fatal(err)
	}
	u.git("init", "-q", "-b", "main")
	return u
}

func (u *upstream) git(args ...string) string {
	u.t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = u.dir
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com",
		"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com",
		"GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null")
	out, err := cmd.CombinedOutput()
	if err != nil {
		u.t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// commit writes the files (path -> content) and commits them.
func (u *upstream) commit(msg string, files map[string]string) string {
	u.t.Helper()
	for name, content := range files {
		path := filepath.Join(u.dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			u.t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			u.t.Fatal(err)
		}
	}
	u.git("add", "-A")
	u.git("commit", "-q", "--allow-empty", "-m", msg)
	return u.git("rev-parse", "HEAD")
}

func (u *upstream) repo() *Repo {
	return &Repo{URL: u.dir, Ref: "main", Dir: filepath.Join(u.t.TempDir(), "src"), Timeout: time.Minute}
}

var ctx = context.Background()

func TestSyncClonesThenFetches(t *testing.T) {
	u := newUpstream(t)
	first := u.commit("one", map[string]string{"a.txt": "1"})
	r := u.repo()
	rev, err := r.Sync(ctx)
	if err != nil || rev != first {
		t.Fatalf("rev %q err %v, want %q", rev, err, first)
	}
	second := u.commit("two", map[string]string{"a.txt": "2"})
	rev, err = r.Sync(ctx)
	if err != nil || rev != second {
		t.Fatalf("rev %q err %v, want %q", rev, err, second)
	}
}

func TestSyncAfterForcePush(t *testing.T) {
	u := newUpstream(t)
	u.commit("one", map[string]string{"a.txt": "1"})
	old := u.commit("two", map[string]string{"a.txt": "2"})
	r := u.repo()
	if _, err := r.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	u.git("reset", "-q", "--hard", "HEAD~1")
	rewritten := u.commit("two again", map[string]string{"a.txt": "3"})
	rev, err := r.Sync(ctx)
	if err != nil || rev != rewritten || rev == old {
		t.Fatalf("rev %q err %v, want %q", rev, err, rewritten)
	}
}

func TestSyncTag(t *testing.T) {
	u := newUpstream(t)
	tagged := u.commit("one", map[string]string{"a.txt": "1"})
	u.git("tag", "-a", "v1", "-m", "v1")
	u.commit("two", map[string]string{"a.txt": "2"})
	r := u.repo()
	r.Ref = "v1"
	rev, err := r.Sync(ctx)
	if err != nil || rev != tagged {
		t.Fatalf("rev %q err %v, want the tagged commit %q", rev, err, tagged)
	}
}

func TestSyncRefusesForeignDir(t *testing.T) {
	u := newUpstream(t)
	u.commit("one", map[string]string{"a.txt": "1"})
	r := u.repo()
	if err := os.MkdirAll(r.Dir, 0o755); err != nil {
		t.Fatal(err)
	}
	precious := filepath.Join(r.Dir, "precious.txt")
	if err := os.WriteFile(precious, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := r.Sync(ctx)
	if err == nil || !strings.Contains(err.Error(), "is not a clone") {
		t.Fatalf("err = %v", err)
	}
	if _, statErr := os.Stat(precious); statErr != nil {
		t.Fatal("a directory that is not a clone must be left alone")
	}
}

func TestSyncIntoEmptyDir(t *testing.T) {
	u := newUpstream(t)
	first := u.commit("one", map[string]string{"a.txt": "1"})
	r := u.repo()
	if err := os.MkdirAll(r.Dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if rev, err := r.Sync(ctx); err != nil || rev != first {
		t.Fatalf("rev %q err %v", rev, err)
	}
}

func TestSyncUnknownRef(t *testing.T) {
	u := newUpstream(t)
	u.commit("one", map[string]string{"a.txt": "1"})
	r := u.repo()
	r.Ref = "no-such-branch"
	if _, err := r.Sync(ctx); err == nil || strings.Contains(err.Error(), "\n") {
		t.Fatalf("want a one-line error, got %v", err)
	}
}

func TestSyncErrorHidesURL(t *testing.T) {
	r := &Repo{URL: filepath.Join(t.TempDir(), "s3cr3t-token", "nope.git"), Ref: "main", Dir: filepath.Join(t.TempDir(), "src"), Timeout: time.Minute}
	_, err := r.Sync(ctx)
	if err == nil || strings.Contains(err.Error(), "s3cr3t-token") {
		t.Fatalf("the url must not be in the error: %v", err)
	}
}

func TestHasCommit(t *testing.T) {
	u := newUpstream(t)
	first := u.commit("one", map[string]string{"a.txt": "1"})
	r := u.repo()
	if _, err := r.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	if !r.HasCommit(ctx, first) {
		t.Error("the fetched commit is there")
	}
	for _, rev := range []string{"0123456789abcdef0123456789abcdef01234567", "", "not a revision", "--help"} {
		if r.HasCommit(ctx, rev) {
			t.Errorf("HasCommit(%q) must be false", rev)
		}
	}
}

func TestChangedListsRenameAsBoth(t *testing.T) {
	u := newUpstream(t)
	first := u.commit("one", map[string]string{"services/api/main.go": "package main\n// a long enough file to be a rename\n", "README.md": "x"})
	if err := os.MkdirAll(filepath.Join(u.dir, "libs"), 0o755); err != nil {
		t.Fatal(err)
	}
	u.git("mv", "services/api/main.go", "libs/main.go")
	second := u.commit("move", map[string]string{"README.md": "y"})
	r := u.repo()
	if _, err := r.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	files, err := r.Changed(ctx, first, second)
	sort.Strings(files)
	want := []string{"README.md", "libs/main.go", "services/api/main.go"}
	if err != nil || !reflect.DeepEqual(files, want) {
		t.Fatalf("files %v err %v", files, err)
	}
	if _, err := r.Changed(ctx, "0123456789abcdef0123456789abcdef01234567", second); err == nil {
		t.Fatal("a diff from an unknown commit must be an error")
	}
}

func TestCheckoutCleansUntracked(t *testing.T) {
	u := newUpstream(t)
	first := u.commit("one", map[string]string{"a.txt": "1", ".gitignore": "ignored/\n"})
	second := u.commit("two", map[string]string{"a.txt": "2"})
	r := u.repo()
	if _, err := r.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	if err := r.Checkout(ctx, second); err != nil {
		t.Fatal(err)
	}
	for _, junk := range []string{"junk.txt", "ignored/cache.bin"} {
		path := filepath.Join(r.Dir, junk)
		_ = os.MkdirAll(filepath.Dir(path), 0o755)
		if err := os.WriteFile(path, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(r.Dir, "a.txt"), []byte("edited"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := r.Checkout(ctx, first); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(filepath.Join(r.Dir, "a.txt"))
	if string(data) != "1" {
		t.Errorf("a.txt = %q, want the content of the first commit", data)
	}
	for _, junk := range []string{"junk.txt", "ignored"} {
		if _, err := os.Stat(filepath.Join(r.Dir, junk)); err == nil {
			t.Errorf("%s must be removed", junk)
		}
	}
}

func TestSubject(t *testing.T) {
	u := newUpstream(t)
	first := u.commit("fix login redirect\n\nlong body", map[string]string{"a.txt": "1"})
	r := u.repo()
	if _, err := r.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	if got := r.Subject(ctx, first); got != "fix login redirect" {
		t.Errorf("Subject = %q", got)
	}
	if got := r.Subject(ctx, "nope"); got != "" {
		t.Errorf("Subject of an unknown commit = %q", got)
	}
}

func TestShort(t *testing.T) {
	if Short("a1b2c3d4e5f6") != "a1b2c3d" || Short("abc") != "abc" {
		t.Error("Short keeps the first 7 characters")
	}
}

// A working copy somebody pointed source.dir at has a .git too. It is not
// onebuilder's clone and must survive.
func TestSyncRefusesForeignRepository(t *testing.T) {
	u := newUpstream(t)
	u.commit("one", map[string]string{"a.txt": "1"})
	r := u.repo()
	mine := exec.Command("git", "clone", "-q", u.dir, r.Dir)
	if out, err := mine.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	work := filepath.Join(r.Dir, "work.txt")
	if err := os.WriteFile(work, []byte("unsaved"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(r.Dir, "a.txt"), []byte("edited"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Sync(ctx); err == nil || !strings.Contains(err.Error(), "is not a clone made by onebuilder") {
		t.Fatalf("err = %v", err)
	}
	if data, _ := os.ReadFile(work); string(data) != "unsaved" {
		t.Fatal("untracked work was removed")
	}
	if data, _ := os.ReadFile(filepath.Join(r.Dir, "a.txt")); string(data) != "edited" {
		t.Fatal("a local change was removed")
	}
}

// A clone that was killed half-way is not mistaken for a foreign directory.
func TestSyncAfterInterruptedClone(t *testing.T) {
	u := newUpstream(t)
	first := u.commit("one", map[string]string{"a.txt": "1"})
	r := u.repo()
	if err := os.MkdirAll(filepath.Join(r.Dir+".cloning", ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	if rev, err := r.Sync(ctx); err != nil || rev != first {
		t.Fatalf("rev %q err %v", rev, err)
	}
	if rev, err := r.Sync(ctx); err != nil || rev != first {
		t.Fatalf("second sync: rev %q err %v", rev, err)
	}
}

// A git whose helper (ssh, git-remote-https) hangs and keeps the pipes open
// is still bounded by the timeout.
func TestGitTimeoutWithHangingChild(t *testing.T) {
	bin := t.TempDir()
	script := "#!/bin/sh\nsleep 20 &\nsleep 20\n"
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	r := &Repo{URL: "x", Ref: "main", Dir: filepath.Join(t.TempDir(), "src"), Timeout: 300 * time.Millisecond}
	start := time.Now()
	_, err := r.Sync(ctx)
	if err == nil || !strings.Contains(err.Error(), "no answer within") {
		t.Fatalf("err = %v", err)
	}
	if took := time.Since(start); took > 5*time.Second {
		t.Fatalf("the timeout did not bound git: %s", took)
	}
}

func TestFileOfCommit(t *testing.T) {
	u := newUpstream(t)
	first := u.commit("one", map[string]string{".onebuilder.yaml": "builds: []\n", "services/api/main.go": "1"})
	second := u.commit("two", map[string]string{".onebuilder.yaml": "builds:\n  - name: api\n"})
	r := u.repo()
	if _, err := r.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	for rev, want := range map[string]string{first: "builds: []", second: "builds:\n  - name: api"} {
		got, err := r.File(ctx, rev, ".onebuilder.yaml")
		if err != nil || string(got) != want {
			t.Fatalf("%s: %q, %v", rev, got, err)
		}
	}
	for _, path := range []string{"nope.yaml", "services/api", "services"} {
		if _, err := r.File(ctx, second, path); !errors.Is(err, ErrNoFile) {
			t.Errorf("%s: error = %v, want ErrNoFile", path, err)
		}
	}
	if _, err := r.File(ctx, "HEAD", ".onebuilder.yaml"); err == nil {
		t.Error("a revision that is not a commit id must be refused")
	}
	if _, err := os.Stat(filepath.Join(r.Dir, ".onebuilder.yaml")); err == nil {
		t.Error("reading a file must not check anything out")
	}
}
