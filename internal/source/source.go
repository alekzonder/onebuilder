// Package source keeps onebuilder's own clone of a repository: it fetches,
// checks out and compares commits with the git program. Nobody else works
// in the clone.
package source

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"
)

// Repo is a remote repository and the directory its clone lives in.
type Repo struct {
	// URL may hold a secret; it never appears in an error.
	URL string
	// Ref is a branch or a tag of the remote.
	Ref string
	Dir string
	// SSHKey is an optional private key for git over ssh.
	SSHKey string
	// Timeout bounds one git command.
	Timeout time.Duration
}

var revRE = regexp.MustCompile(`^[0-9a-f]{7,64}$`)

// Short is the short form of a commit id.
func Short(rev string) string {
	if len(rev) > 7 {
		return rev[:7]
	}
	return rev
}

// git runs one git command, in the clone unless dir says otherwise, and
// returns its stdout. An error is one line and carries what git said.
func (r *Repo) git(ctx context.Context, dir string, args ...string) (string, error) {
	if r.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, r.Timeout)
		defer cancel()
	}
	// The clone and a mounted repository may belong to another user.
	cmd := exec.CommandContext(ctx, "git", append([]string{"-c", "safe.directory=*"}, args...)...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
	if r.SSHKey != "" {
		cmd.Env = append(cmd.Env, "GIT_SSH_COMMAND=ssh -o IdentitiesOnly=yes -o StrictHostKeyChecking=accept-new -i "+shellQuote(r.SSHKey))
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	// git starts helpers (ssh, git-remote-https). The whole group is
	// stopped with it, and a helper that keeps the pipes open does not
	// keep the run waiting.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = time.Second
	err := cmd.Run()
	if err == nil {
		return strings.TrimRight(stdout.String(), "\n"), nil
	}
	if ctx.Err() != nil && errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return "", fmt.Errorf("git %s: no answer within %s", args[0], r.Timeout)
	}
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	return "", fmt.Errorf("git %s: %s", args[0], r.oneLine(stderr.String(), err))
}

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// oneLine turns git's stderr into one line without the url.
func (r *Repo) oneLine(stderr string, err error) string {
	text := strings.Join(strings.Fields(stderr), " ")
	if text == "" {
		text = err.Error()
	}
	if r.URL != "" {
		text = strings.ReplaceAll(text, r.URL, "<source.url>")
	}
	return text
}

// cloneMark is the git config key that marks a clone as made by onebuilder.
const cloneMark = "onebuilder.clone"

// prepare makes sure Dir holds a clone of the repository, without touching
// a directory that is something else.
func (r *Repo) prepare(ctx context.Context) error {
	foreign := fmt.Errorf("%s is not empty and is not a clone made by onebuilder; remove it or set another source.dir", r.Dir)
	if _, err := os.Stat(filepath.Join(r.Dir, ".git")); err == nil {
		// Somebody's working copy has a .git too, and a checkout here
		// throws away everything that is not committed.
		if mark, _ := r.git(ctx, r.Dir, "config", "--local", "--get", cloneMark); mark != "true" {
			return foreign
		}
		_, err := r.git(ctx, r.Dir, "remote", "set-url", "origin", r.URL)
		return err
	}
	entries, err := os.ReadDir(r.Dir)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	if len(entries) > 0 {
		return foreign
	}
	if err := os.MkdirAll(filepath.Dir(r.Dir), 0o750); err != nil {
		return err
	}
	// The clone is made beside its place and moved there when it is whole
	// and marked: a clone that was stopped half-way leaves nothing in Dir.
	tmp := r.Dir + ".cloning"
	if err := os.RemoveAll(tmp); err != nil {
		return err
	}
	if _, err := r.git(ctx, filepath.Dir(r.Dir), "clone", "-q", "--no-checkout", "--", r.URL, tmp); err != nil {
		_ = os.RemoveAll(tmp)
		return err
	}
	if _, err := r.git(ctx, tmp, "config", "--local", cloneMark, "true"); err != nil {
		return err
	}
	// Dir may exist and is empty then; os.Remove takes nothing else.
	if err := os.Remove(r.Dir); err != nil && !os.IsNotExist(err) {
		return err
	}
	return os.Rename(tmp, r.Dir)
}

// Sync brings the clone up to date with Ref and returns the commit Ref
// names now.
func (r *Repo) Sync(ctx context.Context) (string, error) {
	if err := r.prepare(ctx); err != nil {
		return "", err
	}
	if _, err := r.git(ctx, r.Dir, "fetch", "-q", "--force", "origin", "--", r.Ref); err != nil {
		return "", err
	}
	return r.git(ctx, r.Dir, "rev-parse", "--verify", "FETCH_HEAD^{commit}")
}

// HasCommit reports whether the clone has the commit.
func (r *Repo) HasCommit(ctx context.Context, rev string) bool {
	if !revRE.MatchString(rev) {
		return false
	}
	_, err := r.git(ctx, r.Dir, "cat-file", "-e", rev+"^{commit}")
	return err == nil
}

// Changed lists the paths that differ between two commits. A rename counts
// as a removal and an addition, so a file moved out of a watched directory
// is noticed.
func (r *Repo) Changed(ctx context.Context, from, to string) ([]string, error) {
	if !revRE.MatchString(from) || !revRE.MatchString(to) {
		return nil, fmt.Errorf("git diff: %q..%q are not commit ids", from, to)
	}
	out, err := r.git(ctx, r.Dir, "diff", "--no-renames", "--name-only", "-z", from, to, "--")
	if err != nil {
		return nil, err
	}
	var files []string
	for _, f := range strings.Split(out, "\x00") {
		if f != "" {
			files = append(files, f)
		}
	}
	return files, nil
}

// ErrNoFile says that a commit has no such file.
var ErrNoFile = errors.New("no such file in the commit")

// File is the content of a file as it is in the commit; path is relative
// to the root of the repository. The working tree is not touched.
func (r *Repo) File(ctx context.Context, rev, path string) ([]byte, error) {
	if !revRE.MatchString(rev) {
		return nil, fmt.Errorf("git show: %q is not a commit id", rev)
	}
	// ls-tree fails only when git itself does: a path the commit does
	// not have gives no entry.
	entry, err := r.git(ctx, r.Dir, "ls-tree", rev, "--", path)
	if err != nil {
		return nil, err
	}
	if fields := strings.Fields(entry); len(fields) < 2 || fields[1] != "blob" {
		return nil, fmt.Errorf("%s: %w", path, ErrNoFile)
	}
	out, err := r.git(ctx, r.Dir, "cat-file", "blob", rev+":"+path)
	if err != nil {
		return nil, err
	}
	return []byte(out), nil
}

// Checkout puts exactly the commit into the working tree: local changes,
// untracked and ignored files are removed.
func (r *Repo) Checkout(ctx context.Context, rev string) error {
	if !revRE.MatchString(rev) {
		return fmt.Errorf("git checkout: %q is not a commit id", rev)
	}
	if _, err := r.git(ctx, r.Dir, "checkout", "-q", "--force", "--detach", rev); err != nil {
		return err
	}
	_, err := r.git(ctx, r.Dir, "clean", "-q", "-ffdx")
	return err
}

// Subject is the first line of the commit's message, or "".
func (r *Repo) Subject(ctx context.Context, rev string) string {
	if !revRE.MatchString(rev) {
		return ""
	}
	out, err := r.git(ctx, r.Dir, "log", "-1", "--format=%s", rev)
	if err != nil {
		return ""
	}
	return out
}
