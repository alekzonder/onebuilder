package notify

import (
	"bytes"
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/alekzonder/onebuilder/internal/config"
)

func info() BuildInfo {
	return BuildInfo{
		Config: "myapp", Build: "api", Module: "docker",
		Revision: "a1b2c3d4e5f6a7b8", Subject: "fix login redirect",
		Version: "13", Ref: "registry.example.com/myapp/api:13",
		PrevVersion: "12", PrevRevision: "9f8e7d6c5b4a",
		Took: 2*time.Minute + 41*time.Second,
	}
}

func TestBuiltText(t *testing.T) {
	m := Built(info())
	want := "artifact: registry.example.com/myapp/api:13\n" +
		"module: docker\n" +
		"revision: a1b2c3d fix login redirect\n" +
		"previous: 12 (9f8e7d6)\n" +
		"took: 2m 41s"
	if m.Level != "ok" || m.Title != "BUILT myapp/api 13" || m.Text != want {
		t.Fatalf("level %q title %q text:\n%s", m.Level, m.Title, m.Text)
	}
}

func TestBuiltTextTestsSkipped(t *testing.T) {
	i := info()
	i.TestsSkipped = true
	want := "artifact: registry.example.com/myapp/api:13\n" +
		"module: docker\n" +
		"revision: a1b2c3d fix login redirect\n" +
		"previous: 12 (9f8e7d6)\n" +
		"tests: skipped (--no-test)\n" +
		"took: 2m 41s"
	if m := Built(i); m.Text != want {
		t.Fatalf("text:\n%s", m.Text)
	}
}

func TestBuiltTextFromDirectory(t *testing.T) {
	i := info()
	i.SourceDir = "/home/dev/myapp"
	want := "artifact: registry.example.com/myapp/api:13\n" +
		"module: docker\n" +
		"revision: a1b2c3d fix login redirect\n" +
		"source: /home/dev/myapp\n" +
		"previous: 12 (9f8e7d6)\n" +
		"took: 2m 41s"
	if m := Built(i); m.Text != want {
		t.Fatalf("text:\n%s", m.Text)
	}
	i.Modified = true
	if m := Built(i); !strings.Contains(m.Text, "\nsource: /home/dev/myapp (modified tree)\nprevious:") {
		t.Fatalf("text:\n%s", m.Text)
	}
}

func TestBuiltTextFirstVersion(t *testing.T) {
	i := info()
	i.PrevVersion, i.PrevRevision, i.Version, i.Ref, i.Subject = "", "", "1", "", ""
	m := Built(i)
	want := "artifact: 1\nmodule: docker\nrevision: a1b2c3d\ntook: 2m 41s"
	if m.Title != "BUILT myapp/api 1" || m.Text != want {
		t.Fatalf("title %q text:\n%s", m.Title, m.Text)
	}
}

func failed() BuildInfo {
	i := info()
	i.Stage, i.Error, i.Attempt, i.Attempts = "test", "exit code 1", 1, 3
	i.Output = "ok   pkg/a\nFAIL: TestLogin (0.02s)\n"
	return i
}

func TestFailedText(t *testing.T) {
	m := Failed(failed())
	want := "module: docker\n" +
		"revision: a1b2c3d fix login redirect\n" +
		"stage: test\n" +
		"attempt: 1 of 3\n" +
		"error: exit code 1\n" +
		"output:\n" +
		"ok   pkg/a\nFAIL: TestLogin (0.02s)"
	if m.Level != "error" || m.Title != "BUILD FAILED myapp/api" || m.Text != want {
		t.Fatalf("level %q title %q text:\n%s", m.Level, m.Title, m.Text)
	}
	i := failed()
	i.Output = ""
	if strings.Contains(Failed(i).Text, "output:") {
		t.Fatal("no output, no heading")
	}
}

func TestFailedTextWithoutAttempts(t *testing.T) {
	i := failed()
	i.Attempt, i.Attempts = 0, 0
	want := "module: docker\n" +
		"revision: a1b2c3d fix login redirect\n" +
		"stage: test\n" +
		"error: exit code 1\n" +
		"output:\n" +
		"ok   pkg/a\nFAIL: TestLogin (0.02s)"
	if m := Failed(i); m.Title != "BUILD FAILED myapp/api" || m.Text != want {
		t.Fatalf("title %q text:\n%s", m.Title, m.Text)
	}
}

func TestGaveUpText(t *testing.T) {
	i := failed()
	i.Attempt = 3
	m := GaveUp(i)
	if m.Level != "error" || m.Title != "BUILD GAVE UP myapp/api" {
		t.Fatalf("level %q title %q", m.Level, m.Title)
	}
	if !strings.Contains(m.Text, "attempt: 3 of 3\n") || !strings.HasSuffix(m.Text, "\nnot retried until a new commit, --retry, --build or --rebuild") {
		t.Fatalf("text:\n%s", m.Text)
	}
}

func TestOtherMessages(t *testing.T) {
	since := time.Date(2026, 12, 2, 8, 11, 2, 0, time.UTC)
	later := since.Add(72 * time.Minute)
	cases := []struct {
		m                  Message
		level, title, text string
	}{
		{Blocked("myapp", "api", "docker", "registry is down"), "error", "BUILD BLOCKED myapp/api",
			"module: docker\nerror: registry is down\nthe build is tried again on every run"},
		{Unblocked("myapp", "api", since, later), "ok", "BUILD UNBLOCKED myapp/api",
			"failed for: 1h 12m (since 2026-12-02 08:11:02 UTC)"},
		{SourceFailed("myapp", "main", "git fetch: no route to host"), "error", "SOURCE FAILED myapp",
			"ref: main\nerror: git fetch: no route to host"},
		{SourceRecovered("myapp", since, later), "ok", "SOURCE RECOVERED myapp",
			"failed for: 1h 12m (since 2026-12-02 08:11:02 UTC)"},
		{BuildsFileFailed("myapp", ".onebuilder.yaml", "0123456789abcdef", "yaml: line 3:\n  did not find expected key"), "error", "BUILDS FILE FAILED myapp",
			"file: .onebuilder.yaml\nrevision: 0123456\nerror: yaml: line 3: did not find expected key\nnothing is built until the file is fixed"},
		{BuildsFileRecovered("myapp", ".onebuilder.yaml", since, later), "ok", "BUILDS FILE RECOVERED myapp",
			"file: .onebuilder.yaml\nfailed for: 1h 12m (since 2026-12-02 08:11:02 UTC)"},
	}
	for _, c := range cases {
		if c.m.Level != c.level || c.m.Title != c.title || c.m.Text != c.text {
			t.Errorf("got %+v\nwant level %q title %q text %q", c.m, c.level, c.title, c.text)
		}
	}
}

func TestTailCuts(t *testing.T) {
	var lines []string
	for i := 1; i <= 40; i++ {
		lines = append(lines, "line"+strings.Repeat("x", i%5))
	}
	got := Tail(strings.Join(lines, "\n")+"\n\n", 30, 2000)
	parts := strings.Split(got, "\n")
	if len(parts) != 31 || parts[0] != "…" || parts[30] != lines[39] {
		t.Fatalf("%d lines, first %q last %q", len(parts), parts[0], parts[len(parts)-1])
	}
	if got := Tail("a\nb\n", 30, 2000); got != "a\nb" {
		t.Fatalf("short output is kept whole: %q", got)
	}
	long := Tail(strings.Repeat("y", 50)+"\n"+strings.Repeat("z", 50), 30, 60)
	if long != "…\n"+strings.Repeat("z", 50) {
		t.Fatalf("cut by characters at a line: %q", long)
	}
	one := Tail(strings.Repeat("w", 100), 30, 10)
	if one != "…"+strings.Repeat("w", 10) {
		t.Fatalf("one long line shows its end: %q", one)
	}
	if Tail("  \n\n", 30, 2000) != "" {
		t.Fatal("blank output is empty")
	}
}

func TestTailStripsANSI(t *testing.T) {
	got := Tail("\x1b[31mFAIL\x1b[0m: x\r\nprogress 1\rprogress 2\ttab\x00\n", 30, 2000)
	if got != "FAIL: x\nprogress 1\nprogress 2 tab" {
		t.Fatalf("%q", got)
	}
}

func TestTook(t *testing.T) {
	cases := map[time.Duration]string{
		0:                                 "0s",
		45 * time.Second:                  "45s",
		2*time.Minute + 41*time.Second:    "2m 41s",
		5 * time.Minute:                   "5m",
		72 * time.Minute:                  "1h 12m",
		51 * time.Hour:                    "2d 3h",
		1500 * time.Millisecond:           "1s",
		time.Hour + 30*time.Second:        "1h",
		24*time.Hour + 5*time.Minute:      "1d 5m",
		3*time.Hour + 59*time.Second:      "3h",
		59*time.Minute + 59*time.Second:   "59m 59s",
		2*time.Hour + 0*time.Minute:       "2h",
		48*time.Hour + 0*time.Minute:      "2d",
		90 * time.Second:                  "1m 30s",
		24*time.Hour + 61*time.Minute + 1: "1d 1h 1m",
	}
	for d, want := range cases {
		if got := Took(d); got != want {
			t.Errorf("Took(%v) = %q, want %q", d, got, want)
		}
	}
}

// fakeNotify writes a script that records how it was called and exits with code.
func fakeNotify(t *testing.T, code string) (script, record string) {
	t.Helper()
	dir := t.TempDir()
	record = filepath.Join(dir, "record")
	script = filepath.Join(dir, "onenotify")
	body := "#!/bin/sh\n{ for a in \"$@\"; do echo \"arg:$a\"; done; echo 'stdin:'; cat; } > " + record + "\nexit " + code + "\n"
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	return script, record
}

func sender(n config.Notify) (*Sender, *bytes.Buffer) {
	var log bytes.Buffer
	return &Sender{Notify: n, Log: slog.New(slog.NewTextHandler(&log, nil))}, &log
}

var msg = Message{Level: "ok", Title: "BUILT myapp/api 13", Text: "artifact: x\ntook: 1s"}

func TestSendArgs(t *testing.T) {
	script, record := fakeNotify(t, "0")
	s, log := sender(config.Notify{Enabled: true, Command: script, Config: "/etc/onenotify/config.yaml", Tags: []string{"build", "ci"}, Channels: []string{"ops"}})
	s.Send(context.Background(), msg)
	data, err := os.ReadFile(record)
	if err != nil {
		t.Fatal(err)
	}
	want := "arg:-c\narg:/etc/onenotify/config.yaml\narg:send\narg:--title\narg:BUILT myapp/api 13\narg:--level\narg:ok\narg:--text-file\narg:-\n" +
		"arg:--tag\narg:build\narg:--tag\narg:ci\narg:--channel\narg:ops\nstdin:\nartifact: x\ntook: 1s"
	if string(data) != want {
		t.Fatalf("got:\n%s\nwant:\n%s", data, want)
	}
	if log.Len() != 0 {
		t.Fatalf("no warning expected: %s", log)
	}
}

func TestSendExitOneIsFine(t *testing.T) {
	script, record := fakeNotify(t, "1")
	s, log := sender(config.Notify{Enabled: true, Command: script})
	s.Send(context.Background(), msg)
	if _, err := os.Stat(record); err != nil {
		t.Fatal("onenotify was not started")
	}
	if log.Len() != 0 {
		t.Fatalf("exit 1 means queued, not a problem: %s", log)
	}
}

func TestSendExitTwoWarns(t *testing.T) {
	script, _ := fakeNotify(t, "2")
	s, log := sender(config.Notify{Enabled: true, Command: script})
	s.Send(context.Background(), msg)
	if !strings.Contains(log.String(), "level=WARN") || !strings.Contains(log.String(), "exit code 2") {
		t.Fatalf("log: %s", log)
	}
}

func TestSendMissingProgram(t *testing.T) {
	s, log := sender(config.Notify{Enabled: true, Command: filepath.Join(t.TempDir(), "no-such-onenotify")})
	s.Send(context.Background(), msg)
	if !strings.Contains(log.String(), "level=WARN") || !strings.Contains(log.String(), "BUILT myapp/api 13") {
		t.Fatalf("log: %s", log)
	}
}

func TestSendDisabled(t *testing.T) {
	script, record := fakeNotify(t, "0")
	s, _ := sender(config.Notify{Enabled: false, Command: script})
	s.Send(context.Background(), msg)
	if _, err := os.Stat(record); err == nil {
		t.Fatal("a disabled notify must not start onenotify")
	}
}
