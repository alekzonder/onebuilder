package source

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Workdir is a git working tree somebody else keeps, as it is right now.
type Workdir struct {
	// Root is absolute, with symlinks resolved.
	Root string
	// Revision is the full id of HEAD; Subject its first line.
	Revision, Subject string
	// Modified is true when the tree differs from HEAD: a changed or staged
	// file, or an untracked file that is not ignored.
	Modified bool
}

// OpenWorkdir looks at the working tree in dir without changing anything in
// it, .git included: git runs with --no-optional-locks and only reads
// (rev-parse, log, status). dir must be the root of the tree.
func OpenWorkdir(ctx context.Context, dir string, timeout time.Duration) (*Workdir, error) {
	root, err := resolveDir(dir)
	if err != nil {
		return nil, err
	}
	r := &Repo{Timeout: timeout}
	git := func(args ...string) (string, error) {
		out, err := r.git(ctx, root, append([]string{"--no-optional-locks"}, args...)...)
		if err != nil && ctx.Err() == nil {
			// The error is named after the first argument: name the
			// command instead.
			err = errors.New(strings.Replace(err.Error(), "git --no-optional-locks:", "git "+args[0]+":", 1))
		}
		return out, err
	}
	top, err := git("rev-parse", "--show-toplevel")
	if err != nil {
		if isStop(ctx, err) {
			return nil, err
		}
		return nil, fmt.Errorf("%s is not in a git working tree", dir)
	}
	if top, err = filepath.EvalSymlinks(top); err != nil {
		return nil, fmt.Errorf("cannot use %s: %w", dir, unwrapOS(err))
	}
	if top != root {
		return nil, fmt.Errorf("%s is not the root of its git working tree (the root is %s)", dir, top)
	}
	w := &Workdir{Root: root}
	if w.Revision, err = git("rev-parse", "--verify", "HEAD^{commit}"); err != nil {
		if isStop(ctx, err) {
			return nil, err
		}
		return nil, fmt.Errorf("%s has no commits", dir)
	}
	if w.Subject, err = git("log", "-1", "--format=%s", "HEAD"); err != nil {
		return nil, err
	}
	status, err := git("status", "--porcelain", "--untracked-files=normal")
	if err != nil {
		return nil, err
	}
	w.Modified = strings.TrimSpace(status) != ""
	return w, nil
}

// isStop tells a cancelled or timed out git command from one that git
// refused.
func isStop(ctx context.Context, err error) bool {
	return ctx.Err() != nil || strings.Contains(err.Error(), "no answer within")
}

// resolveDir makes dir absolute, resolves its symlinks and checks that it is
// a directory.
func resolveDir(dir string) (string, error) {
	abs, err := filepath.Abs(dir)
	if err == nil {
		abs, err = filepath.EvalSymlinks(abs)
	}
	if err != nil {
		return "", fmt.Errorf("cannot use %s: %w", dir, unwrapOS(err))
	}
	fi, err := os.Stat(abs)
	if err != nil {
		return "", fmt.Errorf("cannot use %s: %w", dir, unwrapOS(err))
	}
	if !fi.IsDir() {
		return "", fmt.Errorf("cannot use %s: not a directory", dir)
	}
	return abs, nil
}

// unwrapOS drops the operation and path of a path error, which the message
// already names.
func unwrapOS(err error) error {
	var pe *fs.PathError
	if errors.As(err, &pe) {
		return pe.Err
	}
	return err
}
