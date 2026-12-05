package source

import (
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestOpenWorkdirClean(t *testing.T) {
	u := newUpstream(t)
	rev := u.commit("first line\n\nbody", map[string]string{"a.txt": "a"})
	w, err := OpenWorkdir(ctx, u.dir, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if w.Revision != rev || w.Subject != "first line" || w.Modified {
		t.Fatalf("got %+v, want revision %s, subject %q, not modified", w, rev, "first line")
	}
}

func TestOpenWorkdirTimeoutNamesCommand(t *testing.T) {
	u := newUpstream(t)
	u.commit("one", map[string]string{"a.txt": "a"})
	_, err := OpenWorkdir(ctx, u.dir, time.Nanosecond)
	if err == nil || !strings.HasPrefix(err.Error(), "git rev-parse: no answer within") {
		t.Fatalf("error = %v", err)
	}
}

func TestOpenWorkdirModified(t *testing.T) {
	u := newUpstream(t)
	u.commit("one", map[string]string{"a.txt": "a", "b.txt": "b", ".gitignore": "*.log\n"})
	open := func() bool {
		t.Helper()
		w, err := OpenWorkdir(ctx, u.dir, time.Minute)
		if err != nil {
			t.Fatal(err)
		}
		return w.Modified
	}
	writeFile(t, filepath.Join(u.dir, "ignored.log"), "x")
	if open() {
		t.Fatal("an ignored file made the tree modified")
	}
	writeFile(t, filepath.Join(u.dir, "a.txt"), "changed")
	if !open() {
		t.Fatal("a changed tracked file did not make the tree modified")
	}
	u.git("checkout", "-q", "a.txt")
	if open() {
		t.Fatal("the tree is clean again")
	}
	writeFile(t, filepath.Join(u.dir, "b.txt"), "staged")
	u.git("add", "b.txt")
	if !open() {
		t.Fatal("a staged change did not make the tree modified")
	}
	u.git("reset", "-q", "--hard")
	writeFile(t, filepath.Join(u.dir, "new.txt"), "n")
	if !open() {
		t.Fatal("an untracked file did not make the tree modified")
	}
}

func TestOpenWorkdirUntrackedShownAlways(t *testing.T) {
	u := newUpstream(t)
	u.commit("one", map[string]string{"a.txt": "a"})
	u.git("config", "status.showUntrackedFiles", "no")
	writeFile(t, filepath.Join(u.dir, "new.txt"), "n")
	w, err := OpenWorkdir(ctx, u.dir, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if !w.Modified {
		t.Fatal("status.showUntrackedFiles=no hid an untracked file")
	}
}

func TestOpenWorkdirPaths(t *testing.T) {
	u := newUpstream(t)
	u.commit("one", map[string]string{"sub/a.txt": "a"})
	want, err := filepath.EvalSymlinks(u.dir)
	if err != nil {
		t.Fatal(err)
	}

	t.Run("relative", func(t *testing.T) {
		t.Chdir(filepath.Dir(u.dir))
		w, err := OpenWorkdir(ctx, filepath.Base(u.dir), time.Minute)
		if err != nil {
			t.Fatal(err)
		}
		if w.Root != want {
			t.Fatalf("root %q, want %q", w.Root, want)
		}
	})
	t.Run("symlink", func(t *testing.T) {
		link := filepath.Join(t.TempDir(), "link")
		if err := os.Symlink(u.dir, link); err != nil {
			t.Fatal(err)
		}
		w, err := OpenWorkdir(ctx, link, time.Minute)
		if err != nil {
			t.Fatal(err)
		}
		if w.Root != want {
			t.Fatalf("root %q, want %q", w.Root, want)
		}
	})
	t.Run("subdirectory", func(t *testing.T) {
		_, err := OpenWorkdir(ctx, filepath.Join(u.dir, "sub"), time.Minute)
		if err == nil || !strings.Contains(err.Error(), "is not the root") || !strings.Contains(err.Error(), want) {
			t.Fatalf("got %v", err)
		}
	})
	t.Run("not a tree", func(t *testing.T) {
		_, err := OpenWorkdir(ctx, t.TempDir(), time.Minute)
		if err == nil || !strings.Contains(err.Error(), "is not in a git working tree") {
			t.Fatalf("got %v", err)
		}
	})
	t.Run("no commits", func(t *testing.T) {
		empty := newUpstream(t)
		_, err := OpenWorkdir(ctx, empty.dir, time.Minute)
		if err == nil || !strings.Contains(err.Error(), "has no commits") {
			t.Fatalf("got %v", err)
		}
	})
	t.Run("missing", func(t *testing.T) {
		_, err := OpenWorkdir(ctx, filepath.Join(t.TempDir(), "nope"), time.Minute)
		if err == nil || !strings.Contains(err.Error(), "cannot use") {
			t.Fatalf("got %v", err)
		}
	})
	t.Run("a file", func(t *testing.T) {
		_, err := OpenWorkdir(ctx, filepath.Join(u.dir, "sub", "a.txt"), time.Minute)
		if err == nil || !strings.Contains(err.Error(), "cannot use") {
			t.Fatalf("got %v", err)
		}
	})
}

type fileSnap struct {
	mode fs.FileMode
	data []byte
}

func snapshot(t *testing.T, root string) map[string]fileSnap {
	t.Helper()
	snap := map[string]fileSnap{}
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		fi, err := os.Lstat(path)
		if err != nil {
			return err
		}
		s := fileSnap{mode: fi.Mode()}
		if fi.Mode().IsRegular() {
			if s.data, err = os.ReadFile(path); err != nil {
				return err
			}
		}
		snap[path] = s
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return snap
}

func TestOpenWorkdirLeavesTreeUntouched(t *testing.T) {
	u := newUpstream(t)
	u.commit("one", map[string]string{"a.txt": "a", "b.txt": "b"})
	// A stale index: git status would normally refresh and rewrite it.
	old := time.Now().Add(-time.Hour)
	if err := os.Chtimes(filepath.Join(u.dir, "a.txt"), old, old); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(u.dir, "untracked.txt"), "u")

	before := snapshot(t, u.dir)
	w, err := OpenWorkdir(ctx, u.dir, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if !w.Modified {
		t.Fatal("the untracked file should make the tree modified")
	}
	after := snapshot(t, u.dir)
	for path, b := range before {
		a, ok := after[path]
		if !ok || a.mode != b.mode || !bytes.Equal(a.data, b.data) {
			t.Fatalf("%s changed", path)
		}
	}
	if !reflect.DeepEqual(before, after) {
		t.Fatal("the tree changed")
	}
}
