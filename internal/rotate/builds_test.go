package rotate

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestBuildsRemovesOld(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "20261001T000000Z-api.log"), "old", now.Add(-40*24*time.Hour))
	write(t, filepath.Join(dir, "20261201T000000Z-api.log"), "new", now.Add(-24*time.Hour))
	write(t, filepath.Join(dir, "notes.txt"), "not a build log", now.Add(-400*24*time.Hour))
	removed, err := Builds(dir, 30*24*time.Hour, now)
	if err != nil || removed != 1 {
		t.Fatalf("removed %d err %v", removed, err)
	}
	if got := names(t, dir); got != "20261201T000000Z-api.log notes.txt" {
		t.Fatalf("left: %s", got)
	}
}

func TestBuildsMissingDirAndNoAge(t *testing.T) {
	if n, err := Builds(filepath.Join(t.TempDir(), "nope"), time.Hour, now); n != 0 || err != nil {
		t.Fatalf("a missing directory is nothing to do: %d %v", n, err)
	}
	dir := t.TempDir()
	write(t, filepath.Join(dir, "a.log"), "x", now.Add(-1000*24*time.Hour))
	if n, err := Builds(dir, 0, now); n != 0 || err != nil {
		t.Fatalf("max_age 0 keeps everything: %d %v", n, err)
	}
	if _, err := os.Stat(filepath.Join(dir, "a.log")); err != nil {
		t.Fatal(err)
	}
}
