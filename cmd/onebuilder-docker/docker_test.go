package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/alekzonder/onebuilder/internal/schema"
	"github.com/alekzonder/onebuilder/pkg/module"
)

const image = "registry.example.com/myapp/api"

// world is the state of the fake docker.
type world struct {
	t   *testing.T
	dir string
	src string
}

func newWorld(t *testing.T) *world {
	t.Helper()
	w := &world{t: t, dir: t.TempDir(), src: t.TempDir()}
	bin := t.TempDir()
	script, err := filepath.Abs(filepath.Join("testdata", "fakedocker.sh"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(script, filepath.Join(bin, "docker")); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("FAKE_DOCKER_DIR", w.dir)
	old := retryWait
	retryWait = 0
	t.Cleanup(func() { retryWait = old })
	return w
}

func enc(ref string) string { return strings.NewReplacer("/", "_", ":", "_").Replace(ref) }

// put publishes an image in the fake registry ("remote") or daemon ("local").
func (w *world) put(where, ref, digest, labels string) {
	w.t.Helper()
	dir := filepath.Join(w.dir, where)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		w.t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, enc(ref)), []byte(digest+"\n"+labels+"\n"), 0o644); err != nil {
		w.t.Fatal(err)
	}
}

func (w *world) get(where, ref string) (digest, labels string, ok bool) {
	data, err := os.ReadFile(filepath.Join(w.dir, where, enc(ref)))
	if err != nil {
		return "", "", false
	}
	lines := strings.SplitN(strings.TrimSpace(string(data)), "\n", 2)
	if len(lines) == 2 {
		labels = lines[1]
	}
	return lines[0], labels, true
}

func (w *world) knob(name string) {
	w.t.Helper()
	if err := os.WriteFile(filepath.Join(w.dir, name), nil, 0o644); err != nil {
		w.t.Fatal(err)
	}
}

func (w *world) calls() []string {
	data, _ := os.ReadFile(filepath.Join(w.dir, "calls.log"))
	return strings.Split(strings.TrimSpace(string(data)), "\n")
}

// called returns the first recorded command line that starts with prefix.
func (w *world) called(prefix string) string {
	for _, c := range w.calls() {
		if c == prefix || strings.HasPrefix(c, prefix+" ") {
			return c
		}
	}
	return ""
}

func rawParams(extra map[string]any) json.RawMessage {
	p := map[string]any{"image": image}
	for k, v := range extra {
		p[k] = v
	}
	data, _ := json.Marshal(p)
	return data
}

func call(t *testing.T, arg string, req, resp any) string {
	t.Helper()
	in, _ := json.Marshal(req)
	var out, errOut bytes.Buffer
	if code := module.Run(mod(), []string{arg}, bytes.NewReader(in), &out, &errOut); code != 0 {
		t.Fatalf("exit code %d, stderr: %s", code, errOut.String())
	}
	if err := json.Unmarshal(out.Bytes(), resp); err != nil {
		t.Fatalf("%v: %s", err, out.String())
	}
	return errOut.String()
}

func (w *world) current(extra map[string]any) module.CurrentResponse {
	w.t.Helper()
	var resp module.CurrentResponse
	call(w.t, "current", module.CurrentRequest{Protocol: 1, Config: "myapp", Build: "api", Params: rawParams(extra)}, &resp)
	return resp
}

const rev = "a1b2c3d4e5f6a7b8c9d0a1b2c3d4e5f6a7b8c9d0"

func (w *world) build(version string, extra map[string]any) (module.BuildResponse, string) {
	w.t.Helper()
	var resp module.BuildResponse
	req := module.BuildRequest{Protocol: 1, Config: "myapp", Build: "api", Params: rawParams(extra), Version: version, Revision: rev, Dir: w.src, SourceDir: w.src}
	log := call(w.t, "build", req, &resp)
	return resp, log
}

func labels(version, revision string) string {
	return `{"org.opencontainers.image.version":"` + version + `","org.opencontainers.image.revision":"` + revision + `"}`
}

func TestCurrentNoTag(t *testing.T) {
	w := newWorld(t)
	resp := w.current(nil)
	if resp.Error != nil || resp.Artifact != nil {
		t.Fatalf("%+v", resp)
	}
}

func TestCurrentReadsLabels(t *testing.T) {
	w := newWorld(t)
	w.put("remote", image+":latest", "sha256:aaa", labels("12", "9f8e7d6c"))
	resp := w.current(nil)
	a := resp.Artifact
	if resp.Error != nil || a == nil || a.Version != "12" || a.Revision != "9f8e7d6c" || a.Ref != image+":12" {
		t.Fatalf("%+v %+v", resp, a)
	}
	if w.called("pull") != "" {
		t.Fatal("labels are read without pulling the image")
	}
}

func TestCurrentNoLabels(t *testing.T) {
	w := newWorld(t)
	w.put("remote", image+":latest", "sha256:aaa", "null")
	resp := w.current(nil)
	if resp.Error != nil || resp.Artifact == nil || resp.Artifact.Version != "" || resp.Artifact.Revision != "" {
		t.Fatalf("an image without labels is an artifact without a version: %+v", resp)
	}
}

func TestCurrentCustomLabels(t *testing.T) {
	w := newWorld(t)
	w.put("remote", image+":stable", "sha256:aaa", `{"infra.version":"41","infra.rev":"abc"}`)
	resp := w.current(map[string]any{"version_label": "infra.version", "revision_label": "infra.rev", "latest_tag": "stable"})
	if resp.Artifact == nil || resp.Artifact.Version != "41" || resp.Artifact.Revision != "abc" {
		t.Fatalf("%+v", resp)
	}
}

func TestCurrentRegistryDown(t *testing.T) {
	w := newWorld(t)
	w.knob("registry-down")
	resp := w.current(nil)
	if resp.Artifact != nil || resp.Error == nil || !strings.Contains(resp.Error.Message, "connection refused") || strings.Contains(resp.Error.Message, "\n") {
		t.Fatalf("a registry that is down is an error, not \"no artifact\": %+v", resp)
	}
}

func TestCurrentFallsBackWithoutBuildx(t *testing.T) {
	w := newWorld(t)
	w.knob("no-buildx")
	if resp := w.current(nil); resp.Error != nil || resp.Artifact != nil {
		t.Fatalf("no tag: %+v", resp)
	}
	w.put("remote", image+":latest", "sha256:aaa", labels("3", "abc"))
	resp := w.current(nil)
	if resp.Error != nil || resp.Artifact == nil || resp.Artifact.Version != "3" {
		t.Fatalf("%+v", resp)
	}
	if w.called("pull -q "+image+":latest") == "" {
		t.Fatal("without buildx the image is pulled")
	}
}

func TestCurrentLocal(t *testing.T) {
	w := newWorld(t)
	w.put("remote", image+":latest", "sha256:aaa", labels("9", "abc"))
	local := map[string]any{"push": false}
	if resp := w.current(local); resp.Error != nil || resp.Artifact != nil {
		t.Fatalf("push: false looks at the local image only: %+v", resp)
	}
	w.put("local", image+":latest", "sha256:bbb", labels("2", "def"))
	resp := w.current(local)
	if resp.Artifact == nil || resp.Artifact.Version != "2" {
		t.Fatalf("%+v", resp)
	}
	for _, c := range w.calls() {
		if strings.HasPrefix(c, "buildx") || strings.HasPrefix(c, "pull") || strings.HasPrefix(c, "manifest") {
			t.Fatalf("push: false must not touch the registry: %s", c)
		}
	}
}

func TestBuildDefault(t *testing.T) {
	w := newWorld(t)
	resp, log := w.build("13", nil)
	if !resp.Published || resp.Error != nil {
		t.Fatalf("%+v %+v\n%s", resp, resp.Error, log)
	}
	want := "build --label org.opencontainers.image.version=13 --label org.opencontainers.image.revision=" + rev +
		" --label io.onebuilder.build=myapp/api --label io.onebuilder.modified=false -f Dockerfile -t " + image + ":13 ."
	if got := w.called("build"); got != want {
		t.Fatalf("docker build:\n got %s\nwant %s", got, want)
	}
	vDigest, vLabels, ok := w.get("remote", image+":13")
	lDigest, _, okLatest := w.get("remote", image+":latest")
	if !ok || !okLatest || vDigest != lDigest {
		t.Fatalf("latest must name the image of the version: %q %q", vDigest, lDigest)
	}
	if !strings.Contains(vLabels, `"org.opencontainers.image.version":"13"`) {
		t.Fatalf("labels: %s", vLabels)
	}
	a := resp.Artifact
	if a.Version != "13" || a.Revision != rev || a.Ref != image+":13" || a.Digest != vDigest {
		t.Fatalf("%+v", a)
	}
	if _, _, ok := w.get("local", image+":13"); ok {
		t.Fatal("the local version tag is removed after the push")
	}
	if !strings.Contains(log, "building") {
		t.Fatalf("the build output goes to the log: %q", log)
	}
	// The contract everything rests on: current now reports this build.
	cur := w.current(nil)
	if cur.Artifact == nil || cur.Artifact.Version != "13" || cur.Artifact.Revision != rev {
		t.Fatalf("current after build: %+v", cur)
	}
}

func TestBuildArgsTargetPlatform(t *testing.T) {
	w := newWorld(t)
	resp, _ := w.build("1", map[string]any{
		"dockerfile": "docker/Dockerfile.prod", "context": "..", "target": "runtime", "platform": "linux/arm64",
		"build_args": map[string]string{"B": "2", "A": "1"},
	})
	if !resp.Published {
		t.Fatalf("%+v", resp.Error)
	}
	got := w.called("build")
	want := "-f docker/Dockerfile.prod -t " + image + ":1 --build-arg A=1 --build-arg B=2 --target runtime --platform linux/arm64 .."
	if !strings.HasSuffix(got, want) {
		t.Fatalf("docker build:\n got %s\nwant suffix %s", got, want)
	}
}

func TestBuildExtraTags(t *testing.T) {
	w := newWorld(t)
	resp, _ := w.build("5", map[string]any{"tags": []string{"stable", "v5"}})
	if !resp.Published {
		t.Fatalf("%+v", resp.Error)
	}
	want, _, _ := w.get("remote", image+":5")
	for _, tag := range []string{"stable", "v5", "latest"} {
		if got, _, ok := w.get("remote", image+":"+tag); !ok || got != want {
			t.Fatalf("tag %s: %q, want %q", tag, got, want)
		}
	}
	var pushes []string
	for _, c := range w.calls() {
		if strings.HasPrefix(c, "push ") {
			pushes = append(pushes, strings.TrimPrefix(c, "push "+image+":"))
		}
	}
	if strings.Join(pushes, " ") != "5 stable v5 latest" {
		t.Fatalf("latest moves last: %v", pushes)
	}
}

func TestBuildConflictProbesUp(t *testing.T) {
	w := newWorld(t)
	for _, v := range []string{"13", "14", "15"} {
		w.put("remote", image+":"+v, "sha256:old"+v, "{}")
	}
	resp, _ := w.build("13", nil)
	if resp.Published || resp.Error == nil || !resp.Error.Conflict || resp.Error.NextVersion != "16" || resp.Error.Message != "tag 13 already exists" {
		t.Fatalf("%+v", resp.Error)
	}
	if w.called("build") != "" || w.called("push") != "" {
		t.Fatal("a taken version is neither built nor pushed")
	}
	if d, _, _ := w.get("remote", image+":13"); d != "sha256:old13" {
		t.Fatal("the existing tag must be untouched")
	}
}

func TestBuildFails(t *testing.T) {
	w := newWorld(t)
	w.knob("fail-build")
	resp, log := w.build("1", nil)
	if resp.Published || resp.Error == nil || resp.Error.Conflict || resp.Error.Message != "docker build failed with exit code 1" {
		t.Fatalf("%+v", resp.Error)
	}
	if !strings.Contains(log, "failed to solve") {
		t.Fatalf("log: %q", log)
	}
}

func TestBuildPushFails(t *testing.T) {
	w := newWorld(t)
	w.put("remote", image+":latest", "sha256:before", labels("1", "abc"))
	w.knob("fail-push")
	resp, _ := w.build("2", nil)
	if resp.Published || resp.Error == nil || !strings.Contains(resp.Error.Message, "docker push "+image+":2 failed") {
		t.Fatalf("%+v", resp.Error)
	}
	if d, _, _ := w.get("remote", image+":latest"); d != "sha256:before" {
		t.Fatal("latest must not move when the push failed")
	}
}

func TestBuildLatestRetry(t *testing.T) {
	w := newWorld(t)
	w.knob("stale-latest-once")
	resp, _ := w.build("2", nil)
	if !resp.Published {
		t.Fatalf("%+v", resp.Error)
	}
	want, _, _ := w.get("remote", image+":2")
	if got, _, _ := w.get("remote", image+":latest"); got != want {
		t.Fatalf("latest = %q, want %q", got, want)
	}
}

func TestBuildNoPush(t *testing.T) {
	w := newWorld(t)
	local := map[string]any{"push": false}
	resp, _ := w.build("1", local)
	if !resp.Published || resp.Artifact.Digest == "" {
		t.Fatalf("%+v %+v", resp, resp.Error)
	}
	for _, tag := range []string{"1", "latest"} {
		if _, _, ok := w.get("local", image+":"+tag); !ok {
			t.Fatalf("local tag %s is missing", tag)
		}
	}
	if w.called("push") != "" || w.called("buildx") != "" {
		t.Fatal("push: false must not touch the registry")
	}
	if cur := w.current(local); cur.Artifact == nil || cur.Artifact.Version != "1" {
		t.Fatalf("%+v", cur)
	}
	resp, _ = w.build("1", local)
	if resp.Error == nil || !resp.Error.Conflict || resp.Error.NextVersion != "2" {
		t.Fatalf("a local tag is a conflict too: %+v", resp.Error)
	}
}

func TestBuildCustomCommand(t *testing.T) {
	w := newWorld(t)
	resp, _ := w.build("4", map[string]any{"command": `echo "$IMAGE $VERSION $REVISION $PLATFORM" > env.txt; docker build $LABELS -t "$TAG" .`, "platform": "linux/amd64"})
	if !resp.Published {
		t.Fatalf("%+v", resp.Error)
	}
	data, _ := os.ReadFile(filepath.Join(w.src, "env.txt"))
	if strings.TrimSpace(string(data)) != image+" 4 "+rev+" linux/amd64" {
		t.Fatalf("env of the command: %q", data)
	}
	if _, l, ok := w.get("remote", image+":4"); !ok || !strings.Contains(l, `"io.onebuilder.build":"myapp/api"`) {
		t.Fatalf("pushed labels: %s", l)
	}
	if _, _, ok := w.get("remote", image+":latest"); !ok {
		t.Fatal("the module moves latest itself")
	}
}

func TestBuildCustomCommandMissingLabels(t *testing.T) {
	w := newWorld(t)
	resp, _ := w.build("4", map[string]any{"command": `docker build -t "$TAG" .`})
	if resp.Published || resp.Error == nil || !strings.Contains(resp.Error.Message, "lacks label org.opencontainers.image.version=4") || !strings.Contains(resp.Error.Message, "$LABELS") {
		t.Fatalf("%+v", resp.Error)
	}
	if w.called("push") != "" {
		t.Fatal("an image without the labels must not be pushed")
	}
	resp, _ = w.build("5", map[string]any{"command": "true"})
	if resp.Error == nil || !strings.Contains(resp.Error.Message, "left no image "+image+":5") {
		t.Fatalf("%+v", resp.Error)
	}
}

func TestParamsRejectTaggedImage(t *testing.T) {
	s, err := schema.Compile(mod().Description.ParamsSchema)
	if err != nil {
		t.Fatal(err)
	}
	good := []map[string]any{
		{"image": "registry.example.com/myapp/api"},
		{"image": "localhost:5000/api"},
		{"image": "api", "push": false, "tags": []string{"stable"}, "build_args": map[string]string{"A": "1"}},
	}
	for _, p := range good {
		data, _ := json.Marshal(p)
		if err := s.Validate(data); err != nil {
			t.Errorf("params %v: %v", p, err)
		}
	}
	bad := []map[string]any{
		{},
		{"image": "registry.example.com/myapp/api:1.2"},
		{"image": "api@sha256:abc"},
		{"image": "api", "imgae": "x"},
		{"image": "api", "tags": []string{"bad tag"}},
		{"image": "api", "latest_tag": ""},
	}
	for _, p := range bad {
		data, _ := json.Marshal(p)
		if err := s.Validate(data); err == nil {
			t.Errorf("params %v must be rejected", p)
		}
	}
}

// An expired login is worded "repository does not exist or may require
// authorization". It must never read as "no artifact yet": that would
// start the numbering over.
func TestCurrentAccessDeniedIsAnError(t *testing.T) {
	for _, buildx := range []bool{true, false} {
		w := newWorld(t)
		w.put("remote", image+":latest", "sha256:aaa", labels("12", "abc"))
		w.knob("registry-denied")
		if !buildx {
			w.knob("no-buildx")
		}
		resp := w.current(nil)
		if resp.Artifact != nil || resp.Error == nil || !strings.Contains(resp.Error.Message, "denied") {
			t.Fatalf("buildx %v: %+v %+v", buildx, resp, resp.Error)
		}
	}
}

func TestBuildAccessDeniedIsNotAFreeTag(t *testing.T) {
	w := newWorld(t)
	w.put("remote", image+":1", "sha256:old", "{}")
	w.knob("registry-denied")
	resp, _ := w.build("1", nil)
	if resp.Published || resp.Error == nil || resp.Error.Conflict {
		t.Fatalf("%+v %+v", resp, resp.Error)
	}
	if w.called("build") != "" || w.called("push") != "" {
		t.Fatal("nothing is built while the registry cannot be asked")
	}
}

func TestBuildArgValuesStayOutOfTheLog(t *testing.T) {
	w := newWorld(t)
	resp, log := w.build("1", map[string]any{"build_args": map[string]string{"NPM_TOKEN": "s3cr3t-value"}})
	if !resp.Published {
		t.Fatalf("%+v", resp.Error)
	}
	if strings.Contains(log, "s3cr3t-value") || !strings.Contains(log, "--build-arg NPM_TOKEN=***") {
		t.Fatalf("log: %q", log)
	}
	if !strings.Contains(w.called("build"), "--build-arg NPM_TOKEN=s3cr3t-value") {
		t.Fatal("docker itself gets the value")
	}
}

func (w *world) buildModified(version string, extra map[string]any) module.BuildResponse {
	w.t.Helper()
	var resp module.BuildResponse
	req := module.BuildRequest{Protocol: 1, Config: "myapp", Build: "api", Params: rawParams(extra), Version: version, Revision: rev, Dir: w.src, SourceDir: w.src, Modified: true}
	call(w.t, "build", req, &resp)
	return resp
}

func TestBuildModifiedLabel(t *testing.T) {
	w := newWorld(t)
	resp := w.buildModified("5", nil)
	if !resp.Published || resp.Artifact == nil || !resp.Artifact.Modified {
		t.Fatalf("%+v %+v", resp, resp.Error)
	}
	if got := w.called("build"); !strings.Contains(got, "--label io.onebuilder.modified=true") {
		t.Fatalf("docker build: %s", got)
	}
	plain, _ := w.build("6", nil)
	if !plain.Published || plain.Artifact.Modified {
		t.Fatalf("%+v", plain)
	}
	// An image inherits the labels of its FROM image: a clean build says
	// false, so it cannot inherit true.
	found := false
	for _, c := range w.calls() {
		if strings.HasPrefix(c, "build") && strings.Contains(c, ":6 ") {
			found = true
			if !strings.Contains(c, "--label io.onebuilder.modified=false") {
				t.Fatalf("a clean build lacks io.onebuilder.modified=false: %s", c)
			}
		}
	}
	if !found {
		t.Fatalf("no docker build of :6 in %q", w.calls())
	}
}

func TestBuildCustomCommandModified(t *testing.T) {
	w := newWorld(t)
	resp := w.buildModified("4", map[string]any{"command": `docker build $LABELS -t "$TAG" .`})
	if !resp.Published || !resp.Artifact.Modified {
		t.Fatalf("%+v", resp.Error)
	}
	if _, l, ok := w.get("remote", image+":4"); !ok || !strings.Contains(l, `"io.onebuilder.modified":"true"`) {
		t.Fatalf("pushed labels: %s", l)
	}
	resp = w.buildModified("5", map[string]any{"command": `docker build --label org.opencontainers.image.version=5 --label org.opencontainers.image.revision=` + rev + ` --label io.onebuilder.build=myapp/api -t "$TAG" .`})
	if resp.Published || resp.Error == nil || !strings.Contains(resp.Error.Message, "lacks label io.onebuilder.modified=true") {
		t.Fatalf("%+v", resp.Error)
	}
}

func TestCurrentReadsModified(t *testing.T) {
	w := newWorld(t)
	w.put("remote", image+":latest", "sha256:aaa", `{"org.opencontainers.image.version":"12","org.opencontainers.image.revision":"9f8e7d6c","io.onebuilder.modified":"true"}`)
	if a := w.current(nil).Artifact; a == nil || !a.Modified {
		t.Fatalf("%+v", a)
	}
	w.put("remote", image+":latest", "sha256:aaa", labels("12", "9f8e7d6c"))
	if a := w.current(nil).Artifact; a == nil || a.Modified {
		t.Fatalf("%+v", a)
	}
}

func TestReleaseDigest(t *testing.T) {
	w := newWorld(t)
	digest := "sha256:" + strings.Repeat("a", 64)
	labels := `{"org.opencontainers.image.version":"1","io.onebuilder.release.v1":"previous"}`
	w.put("remote", image+":latest", digest, labels)
	w.put("remote", image+"@"+digest, digest, labels)
	current := func() module.CurrentResponse {
		var resp module.CurrentResponse
		call(t, "current", module.CurrentRequest{Protocol: 1, VerifyDigest: true, Params: rawParams(nil)}, &resp)
		return resp
	}
	for _, v := range []string{"sha256:" + strings.Repeat("b", 64), "sha256:abc"} {
		w.put("remote", image+":1", v, labels)
		if r := current(); r.Error == nil || r.Artifact != nil {
			t.Fatalf("accepted %s", v)
		}
	}
	w.put("remote", image+":1", digest, labels)
	if r := current(); r.Error != nil || r.Artifact == nil || r.Artifact.Digest != digest || r.Artifact.ReleaseManifest != "previous" {
		t.Fatalf("current: %+v", r)
	}
	w.knob("no-buildx")
	if current().Error == nil {
		t.Fatal("cannot verify the digest without buildx")
	}
}

func TestReleaseRebuildsCustomOnlyImage(t *testing.T) {
	w := newWorld(t)
	digest := "sha256:" + strings.Repeat("a", 64)
	labels := `{"my.version":"7","my.revision":"` + rev + `"}`
	for _, ref := range []string{image + ":latest", image + ":7", image + "@" + digest} {
		w.put("remote", ref, digest, labels)
	}
	params := map[string]any{"version_label": "my.version", "revision_label": "my.revision"}
	if got := w.current(params); got.Artifact == nil || got.Artifact.Revision != rev {
		t.Fatal("ordinary build lost its revision")
	}
	var got module.CurrentResponse
	call(t, "current", module.CurrentRequest{Protocol: 1, VerifyDigest: true, Params: rawParams(params)}, &got)
	if got.Artifact == nil || got.Artifact.Revision != "" || got.Artifact.Version != "7" {
		t.Fatalf("expected a rebuild after version 7: %+v", got.Artifact)
	}
}
