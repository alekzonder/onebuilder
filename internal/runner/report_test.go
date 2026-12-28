package runner

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/alekzonder/onebuilder/internal/notify"
	"github.com/alekzonder/onebuilder/internal/runreport"
	"github.com/alekzonder/onebuilder/internal/state"
)

// receiver is a report receiver: it records the bodies and answers the
// status that is set.
type receiver struct {
	srv    *httptest.Server
	mu     sync.Mutex
	status int
	bodies [][]byte
}

func newReceiver(t *testing.T) *receiver {
	t.Helper()
	rc := &receiver{status: http.StatusOK}
	rc.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		rc.mu.Lock()
		rc.bodies = append(rc.bodies, body)
		status := rc.status
		rc.mu.Unlock()
		w.WriteHeader(status)
	}))
	t.Cleanup(rc.srv.Close)
	return rc
}

func (rc *receiver) setStatus(s int) {
	rc.mu.Lock()
	rc.status = s
	rc.mu.Unlock()
}

func (rc *receiver) count() int {
	rc.mu.Lock()
	defer rc.mu.Unlock()
	return len(rc.bodies)
}

// doc is the i-th body decoded.
func (rc *receiver) doc(t *testing.T, i int) map[string]any {
	t.Helper()
	rc.mu.Lock()
	defer rc.mu.Unlock()
	var m map[string]any
	if err := json.Unmarshal(rc.bodies[i], &m); err != nil {
		t.Fatal(err)
	}
	return m
}

// reportEnv is an env whose config sends reports to a receiver.
func reportEnv(t *testing.T, specs ...spec) (*env, *receiver) {
	t.Helper()
	rc := newReceiver(t)
	e := newEnv(t, specs...)
	e.extra = "report: { url: " + rc.srv.URL + "/r }\n"
	return e, rc
}

// statuses lists build=status of a body.
func statuses(m map[string]any) []string {
	var out []string
	for _, b := range m["builds"].([]any) {
		bm := b.(map[string]any)
		out = append(out, bm["build"].(string)+"="+bm["status"].(string))
	}
	return out
}

func (e *env) wantPosts(rc *receiver, n int) {
	e.t.Helper()
	if got := rc.count(); got != n {
		e.t.Fatalf("%d reports received, want %d", got, n)
	}
}

func jsonKeys(t *testing.T, v any) []string {
	t.Helper()
	var keys []string
	rt := reflect.TypeOf(v)
	for i := 0; i < rt.NumField(); i++ {
		if tag := rt.Field(i).Tag.Get("json"); tag != "" {
			keys = append(keys, strings.Split(tag, ",")[0])
		}
	}
	sort.Strings(keys)
	return keys
}

func TestReportBuildKeysMatchJSONOutput(t *testing.T) {
	var want []string
	for _, k := range jsonKeys(t, BuildResult{}) {
		if k != "output" && k != "log_file" {
			want = append(want, k)
		}
	}
	if got := jsonKeys(t, runreport.Build{}); !reflect.DeepEqual(got, want) {
		t.Fatalf("keys of a report build:\n got %v\nwant %v", got, want)
	}
	for _, s := range []string{StatusBuilt, StatusSkipped, StatusFailed, StatusGaveUp, StatusBlocked} {
		if runreport.Class(s) == "" {
			t.Fatalf("status %q has no class", s)
		}
	}
}

func TestReportFirstRun(t *testing.T) {
	e, rc := reportEnv(t, twoBuilds()...)
	rev := e.commit("first thing", map[string]string{"services/api/main.go": "1", "services/worker/main.go": "1"})
	e.run(Options{})
	e.wantPosts(rc, 1)
	m := rc.doc(t, 0)
	if m["format"] != float64(1) || m["config"] != "app" || m["revision"] != rev || m["subject"] != "first thing" ||
		m["source"] != "repository" || m["complete"] != true {
		t.Fatalf("%v", m)
	}
	if got := strings.Join(statuses(m), ","); got != "api=built,worker=built" {
		t.Fatal(got)
	}
	for _, b := range m["builds"].([]any) {
		if v, ok := b.(map[string]any)["modified"]; !ok || v != false {
			t.Fatalf("modified: %v", b)
		}
	}
	for _, key := range []string{`"output"`, `"log_file"`} {
		if strings.Contains(string(rc.bodies[0]), key) {
			t.Fatalf("the body has %s: %s", key, rc.bodies[0])
		}
	}
}

func TestReportOnlyWhenSomethingChanged(t *testing.T) {
	s := spec{name: "api", dir: "services/api", yaml: "watch: [services/api/]\ntest: sh check.sh"}
	e, rc := reportEnv(t, s)
	e.commit("first", map[string]string{"services/api/check.sh": "exit 0"})
	e.run(Options{})
	e.wantPosts(rc, 1)

	e.run(Options{})
	e.wantPosts(rc, 1)

	e.commit("docs", map[string]string{"README.md": "x"})
	if b := one(t, e.run(Options{}), "api"); b.Status != StatusSkipped {
		t.Fatalf("%+v", b)
	}
	e.wantPosts(rc, 1)

	e.commit("break", map[string]string{"services/api/check.sh": "exit 1"})
	e.run(Options{})
	e.wantPosts(rc, 2)
	if got := statuses(rc.doc(t, 1)); got[0] != "api=failed" {
		t.Fatal(got)
	}
	for attempt := 2; attempt <= 3; attempt++ {
		if b := one(t, e.run(Options{}), "api"); b.Status != StatusFailed || b.Attempt != attempt {
			t.Fatalf("%+v", b)
		}
		e.wantPosts(rc, 2)
	}
	if b := one(t, e.run(Options{}), "api"); b.Status != StatusGaveUp {
		t.Fatalf("%+v", b)
	}
	e.wantPosts(rc, 3)
	if got := statuses(rc.doc(t, 2)); got[0] != "api=gave_up" {
		t.Fatal(got)
	}
	e.commit("fix", map[string]string{"services/api/check.sh": "exit 0 # fixed"})
	e.run(Options{})
	e.wantPosts(rc, 4)
	if got := statuses(rc.doc(t, 3)); got[0] != "api=built" {
		t.Fatal(got)
	}
}

func TestReportPartial(t *testing.T) {
	e, rc := reportEnv(t, twoBuilds()...)
	e.commit("first", map[string]string{"services/api/main.go": "1", "services/worker/main.go": "1"})
	e.run(Options{})
	e.commit("api", map[string]string{"services/api/main.go": "2"})
	e.run(Options{Only: []string{"api"}})
	e.wantPosts(rc, 2)
	m := rc.doc(t, 1)
	if m["complete"] != false || strings.Join(statuses(m), ",") != "api=built" {
		t.Fatalf("%v", m)
	}
	res := e.run(Options{})
	if one(t, res, "api").Status != StatusSkipped || one(t, res, "worker").Status != StatusSkipped {
		t.Fatalf("%+v", res)
	}
	e.wantPosts(rc, 2)
}

func TestReportBuildsError(t *testing.T) {
	e, rc := reportEnv(t, api())
	e.inRepo = true
	e.commitBuilds("first", map[string]string{"services/api/main.go": "1"})
	e.run(Options{})
	e.wantPosts(rc, 1)

	e.commit("break", map[string]string{buildsFile: "builds: [\n"})
	e.run(Options{})
	e.wantPosts(rc, 2)
	m := rc.doc(t, 1)
	if s, _ := m["builds_error"].(string); s == "" || !strings.Contains(string(rc.bodies[1]), `"builds":[]`) {
		t.Fatalf("%s", rc.bodies[1])
	}
	e.commit("still broken", map[string]string{"x": "1"})
	e.run(Options{})
	e.wantPosts(rc, 2)

	e.commitBuilds("fixed", nil)
	e.run(Options{})
	e.wantPosts(rc, 3)
	if _, ok := rc.doc(t, 2)["builds_error"]; ok {
		t.Fatalf("%s", rc.bodies[2])
	}
}

func TestReportReceiverDown(t *testing.T) {
	e, rc := reportEnv(t, api())
	rc.setStatus(http.StatusServiceUnavailable)
	var revs []string
	next := func(i int) {
		revs = append(revs, e.commit("c"+strconv.Itoa(i), map[string]string{"services/api/main.go": strconv.Itoa(i)}))
		res, err := e.runErr(Options{})
		if err != nil || one(t, res, "api").Status != StatusBuilt {
			t.Fatalf("%v %+v", err, res)
		}
	}
	const warn = `level=WARN msg="run report not delivered"`
	next(1)
	e.wantPosts(rc, 1)
	if strings.Count(e.log.String(), warn) != 1 {
		t.Fatalf("log:\n%s", e.log.String())
	}
	if strings.Contains(e.log.String(), rc.srv.URL) {
		t.Fatalf("the url is logged:\n%s", e.log.String())
	}
	next(2)
	e.wantPosts(rc, 2)
	if strings.Count(e.log.String(), warn) != 1 || !strings.Contains(e.log.String(), `level=INFO msg="run report not delivered"`) {
		t.Fatalf("log:\n%s", e.log.String())
	}
	rc.setStatus(http.StatusOK)
	next(3)
	e.wantPosts(rc, 5)
	for i := 0; i < 3; i++ {
		if got := rc.doc(t, 2+i)["revision"]; got != revs[i] {
			t.Fatalf("report %d is of %v, want %s", i, got, revs[i])
		}
	}
	mem := runreport.Load(e.stateDir())
	if len(mem.Pending) != 0 || mem.FailingSince != nil {
		t.Fatalf("%+v", mem)
	}
	if !strings.Contains(e.log.String(), `msg="run reports delivered again" config=app delivered=3`) {
		t.Fatalf("log:\n%s", e.log.String())
	}
}

func TestReportNotComposed(t *testing.T) {
	e, rc := reportEnv(t, api())
	e.commit("first", map[string]string{"services/api/main.go": "1"})
	e.run(Options{DryRun: true})
	e.wantPosts(rc, 0)
	if _, err := os.Stat(filepath.Join(e.stateDir(), runreport.FileName)); err == nil {
		t.Fatal("a dry run leaves no report state")
	}

	unlock, err := state.Lock(context.Background(), e.stateDir(), 0)
	if err != nil {
		t.Fatal(err)
	}
	if !e.run(Options{}).Locked {
		t.Fatal("not locked")
	}
	unlock()
	e.wantPosts(rc, 0)
	if _, err := os.Stat(filepath.Join(e.stateDir(), runreport.FileName)); err == nil {
		t.Fatal("a locked run leaves no report state")
	}

	// A queued report is delivered by a run that cannot fetch; no new one
	// is made.
	rc.setStatus(http.StatusServiceUnavailable)
	e.run(Options{})
	e.wantPosts(rc, 1)
	rc.setStatus(http.StatusOK)
	good := e.url
	e.url = filepath.Join(e.root, "no-such-repo")
	if res := e.run(Options{}); res.SourceError == "" {
		t.Fatalf("%+v", res)
	}
	e.wantPosts(rc, 2)
	if got := string(rc.bodies[0]); got != string(rc.bodies[1]) {
		t.Fatalf("not the queued report:\n%s\n%s", rc.bodies[0], rc.bodies[1])
	}
	e.url = good

	// Without report.url nothing is kept.
	e2 := newEnv(t, api())
	e2.commit("first", map[string]string{"services/api/main.go": "1"})
	e2.run(Options{})
	if _, err := os.Stat(filepath.Join(e2.stateDir(), runreport.FileName)); err == nil {
		t.Fatal("no report.url, no report state")
	}
}

func TestReportNoTest(t *testing.T) {
	e, rc := reportEnv(t, spec{name: "api", dir: "services/api", yaml: "test: exit 1"})
	e.commit("first", map[string]string{"services/api/main.go": "1"})
	e.run(Options{Only: []string{"api"}, NoTest: true})
	e.wantPosts(rc, 1)
	b := rc.doc(t, 0)["builds"].([]any)[0].(map[string]any)
	if b["tests"] != "skipped" {
		t.Fatalf("%v", b)
	}
}

// A run that published a build but made no report leaves the next run a
// complete report, though nothing is built then: its outcomes are unknown.
func TestReportAfterRunError(t *testing.T) {
	for _, tc := range []struct {
		name string
		// broke makes the rest of the run fail once api is built.
		broke func(e *env, cancel context.CancelFunc)
	}{
		{"state cannot be written", func(e *env, _ context.CancelFunc) {
			cache := filepath.Join(e.stateDir(), "cache")
			if err := os.RemoveAll(cache); err != nil {
				e.t.Fatal(err)
			}
			if err := os.WriteFile(cache, nil, 0o644); err != nil {
				e.t.Fatal(err)
			}
		}},
		{"interrupted", func(_ *env, cancel context.CancelFunc) { cancel() }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e, rc := reportEnv(t, twoBuilds()...)
			e.commit("first", map[string]string{"services/api/main.go": "1", "services/worker/main.go": "1"})
			e.run(Options{})
			e.wantPosts(rc, 1)
			e.commit("api", map[string]string{"services/api/main.go": "2"})
			e.msgs = nil
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			r := e.runner()
			r.Notify = func(_ context.Context, m notify.Message) {
				e.msgs = append(e.msgs, m)
				if m.Title == "BUILT app/api 2" {
					tc.broke(e, cancel)
				}
			}
			if _, err := r.Run(ctx, e.config(), Options{}); err == nil {
				t.Fatal("the run did not fail")
			}
			e.wantTitles("Build started: app/api", "BUILT app/api 2")
			e.wantPosts(rc, 1)
			_ = os.Remove(filepath.Join(e.stateDir(), "cache"))

			res := e.run(Options{})
			if one(t, res, "api").Status != StatusSkipped || one(t, res, "worker").Status != StatusSkipped {
				t.Fatalf("%+v", res)
			}
			e.wantPosts(rc, 2)
			m := rc.doc(t, 1)
			if m["complete"] != true || strings.Join(statuses(m), ",") != "api=skipped,worker=skipped" {
				t.Fatalf("%v", m)
			}
		})
	}
}

// A run that built nothing and made no report changes no outcome.
func TestReportRunErrorWithoutBuild(t *testing.T) {
	e, rc := reportEnv(t, twoBuilds()...)
	e.commit("first", map[string]string{"services/api/main.go": "1", "services/worker/main.go": "1"})
	e.run(Options{})
	was, err := os.ReadFile(filepath.Join(e.stateDir(), runreport.FileName))
	if err != nil {
		t.Fatal(err)
	}
	good := e.url
	e.url = filepath.Join(e.root, "no-such-repo")
	if res := e.run(Options{}); res.SourceError == "" {
		t.Fatalf("%+v", res)
	}
	e.url = good
	now, err := os.ReadFile(filepath.Join(e.stateDir(), runreport.FileName))
	if err != nil || string(now) != string(was) {
		t.Fatalf("the report state changed: %v\n%s\n%s", err, was, now)
	}
	e.run(Options{})
	e.wantPosts(rc, 1)
}
