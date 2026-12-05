package state

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

var now = time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)

func TestLockExcludes(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "app")
	unlock, err := Lock(context.Background(), dir, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Lock(context.Background(), dir, 0); !errors.Is(err, ErrLocked) {
		t.Fatalf("second lock: err = %v, want ErrLocked", err)
	}
	unlock()
	unlock2, err := Lock(context.Background(), dir, 0)
	if err != nil {
		t.Fatalf("after unlock: %v", err)
	}
	unlock2()
}

func TestLockWaits(t *testing.T) {
	dir := t.TempDir()
	unlock, err := Lock(context.Background(), dir, 0)
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		time.Sleep(300 * time.Millisecond)
		unlock()
	}()
	unlock2, err := Lock(context.Background(), dir, 5*time.Second)
	if err != nil {
		t.Fatalf("a waiting lock must succeed: %v", err)
	}
	unlock2()
}

func TestLockWaitGivesUp(t *testing.T) {
	dir := t.TempDir()
	unlock, err := Lock(context.Background(), dir, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	start := time.Now()
	if _, err := Lock(context.Background(), dir, 300*time.Millisecond); !errors.Is(err, ErrLocked) {
		t.Fatalf("err = %v", err)
	}
	if time.Since(start) < 250*time.Millisecond {
		t.Fatal("it did not wait")
	}
}

func TestCacheRoundTrip(t *testing.T) {
	s := &Store{Dir: t.TempDir()}
	if got := s.Cached("api"); got != "" {
		t.Fatalf("empty cache = %q", got)
	}
	if err := s.SetCached("api", "abc123"); err != nil {
		t.Fatal(err)
	}
	if got := s.Cached("api"); got != "abc123" {
		t.Fatalf("Cached = %q", got)
	}
	if got := s.Cached("worker"); got != "" {
		t.Fatalf("another build's cache = %q", got)
	}
}

func TestClearCached(t *testing.T) {
	s := &Store{Dir: t.TempDir()}
	if err := s.ClearCached("api"); err != nil {
		t.Fatalf("clearing nothing: %v", err)
	}
	for _, b := range []string{"api", "worker"} {
		if err := s.SetCached(b, "abc123"); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.ClearCached("api"); err != nil || s.Cached("api") != "" {
		t.Fatalf("err %v, cached %q", err, s.Cached("api"))
	}
	if got := s.Cached("worker"); got != "abc123" {
		t.Fatalf("another build's cache = %q", got)
	}
}

func TestAddFailureCounts(t *testing.T) {
	s := &Store{Dir: t.TempDir()}
	if s.Failure("api") != nil {
		t.Fatal("no failure yet")
	}
	for want := 1; want <= 3; want++ {
		f, err := s.AddFailure("api", "rev1", "test", now)
		if err != nil || f.Attempts != want || f.Revision != "rev1" || f.Stage != "test" {
			t.Fatalf("attempt %d: %+v %v", want, f, err)
		}
	}
	f, err := s.AddFailure("api", "rev2", "build", now)
	if err != nil || f.Attempts != 1 || f.Stage != "build" {
		t.Fatalf("a new revision starts over: %+v %v", f, err)
	}
	if got := s.Failure("api"); got == nil || got.Revision != "rev2" || got.Attempts != 1 || !got.At.Equal(now) {
		t.Fatalf("stored failure: %+v", got)
	}
}

func TestClearFailure(t *testing.T) {
	s := &Store{Dir: t.TempDir()}
	if err := s.ClearFailure("api"); err != nil {
		t.Fatalf("clearing nothing: %v", err)
	}
	if _, err := s.AddFailure("api", "rev1", "test", now); err != nil {
		t.Fatal(err)
	}
	if err := s.ClearFailure("api"); err != nil || s.Failure("api") != nil {
		t.Fatalf("err %v, failure %+v", err, s.Failure("api"))
	}
}

func TestBlockedFirstOnce(t *testing.T) {
	s := &Store{Dir: t.TempDir()}
	first, err := s.SetBlocked("api", "registry is down", now)
	if err != nil || !first {
		t.Fatalf("first %v err %v", first, err)
	}
	first, err = s.SetBlocked("api", "still down", now.Add(time.Hour))
	if err != nil || first {
		t.Fatalf("second: first %v err %v", first, err)
	}
	if b := s.Blocked("api"); b == nil || !b.Since.Equal(now) {
		t.Fatalf("Blocked = %+v, the first time is kept", b)
	}
	was, err := s.ClearBlocked("api")
	if err != nil || was == nil || !was.Since.Equal(now) || was.Error != "registry is down" {
		t.Fatalf("was %+v err %v", was, err)
	}
	was, err = s.ClearBlocked("api")
	if err != nil || was != nil {
		t.Fatalf("second clear: was %+v err %v", was, err)
	}
}

func TestSourceFailedFirstOnce(t *testing.T) {
	s := &Store{Dir: t.TempDir()}
	if s.SourceFailed() != nil {
		t.Fatal("not failed yet")
	}
	first, _ := s.SetSourceFailed("no route", now)
	again, _ := s.SetSourceFailed("no route", now.Add(time.Minute))
	if !first || again {
		t.Fatalf("first %v again %v", first, again)
	}
	was, err := s.ClearSourceFailed()
	if err != nil || was == nil || !was.Since.Equal(now) {
		t.Fatalf("was %+v err %v", was, err)
	}
	if s.SourceFailed() != nil {
		t.Fatal("cleared")
	}
}

func TestCorruptFileIsNone(t *testing.T) {
	s := &Store{Dir: t.TempDir()}
	if _, err := s.AddFailure("api", "rev1", "test", now); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(s.Dir, "failed", "api.json"), []byte("{not json"), 0o640); err != nil {
		t.Fatal(err)
	}
	if s.Failure("api") != nil {
		t.Fatal("a corrupt file reads as none")
	}
	f, err := s.AddFailure("api", "rev1", "test", now)
	if err != nil || f.Attempts != 1 {
		t.Fatalf("%+v %v", f, err)
	}
}

func TestBuildNamedLikeSourceDoesNotCollide(t *testing.T) {
	s := &Store{Dir: t.TempDir()}
	if _, err := s.SetSourceFailed("x", now); err != nil {
		t.Fatal(err)
	}
	if s.Failure("_source") != nil {
		t.Fatal("the source file is not a build's failure")
	}
}

func TestBuildsFailedFirstOnce(t *testing.T) {
	s := &Store{Dir: t.TempDir()}
	if _, err := s.SetSourceFailed("no route", now); err != nil {
		t.Fatal(err)
	}
	if s.BuildsFailed() != nil {
		t.Fatal("not failed yet: the source failure is another thing")
	}
	first, _ := s.SetBuildsFailed("bad yaml", now)
	again, _ := s.SetBuildsFailed("worse yaml", now.Add(time.Minute))
	if !first || again {
		t.Fatalf("first %v again %v", first, again)
	}
	was, err := s.ClearBuildsFailed()
	if err != nil || was == nil || !was.Since.Equal(now) || was.Error != "bad yaml" {
		t.Fatalf("was %+v err %v", was, err)
	}
	if s.BuildsFailed() != nil || s.SourceFailed() == nil || s.Failure("_builds") != nil {
		t.Fatal("cleared, and only that")
	}
}
