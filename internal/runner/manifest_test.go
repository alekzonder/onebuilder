package runner

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/alekzonder/onebuilder/internal/config"
	"github.com/alekzonder/onebuilder/internal/testmods"
	"github.com/alekzonder/onebuilder/pkg/module"
)

func TestReleaseManifest(t *testing.T) {
	e := newEnv(t)
	e.inRepo = true
	mods, err := testmods.Build("docker")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(mods)
	script, err := filepath.Abs("../../cmd/onebuilder-docker/testdata/fakedocker.sh")
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Symlink(script, filepath.Join(e.root, "docker")); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", e.root+":"+os.Getenv("PATH"))
	t.Setenv("FAKE_DOCKER_DIR", e.root)
	firstRev := e.commit("first", map[string]string{buildsFile: `builds:
 - name: z
   module: docker
   watch: [z]
   params:
     image: registry.example/p/z
     version_label: crabhub.version
     revision_label: crabhub.revision
     command: docker build $LABELS -t "$TAG" .
 - name: a
   module: docker
   watch: [a]
   test: test ! -f "$FAKE_DOCKER_DIR/fail-test"
   fail_attempts: 1
   params: {image: registry.example/p/a}
 - name: desc
   module: docker
   watch: [desc]
   release_manifest: true
   params: {image: registry.example/p/desc, version_label: crabhub.version, revision_label: crabhub.revision}
`})
	cfg := e.config()
	cfg.Paths.Modules = mods
	run := func(o Options, statuses ...string) {
		t.Helper()
		res, err := e.runner().Run(context.Background(), cfg, o)
		if err != nil || len(res.Builds) != len(statuses) {
			t.Fatalf("%+v %v", res, err)
		}
		for i, s := range statuses {
			if res.Builds[i].Status != s {
				t.Fatalf("want %v, got %+v", statuses, res.Builds)
			}
		}
	}
	read := func(ref string) string {
		t.Helper()
		data, err := os.ReadFile(filepath.Join(e.root, "remote", "registry.example_p_"+ref))
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	set := func(name string) {
		if err := os.WriteFile(filepath.Join(e.root, name), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	remove := func(name string) {
		if err := os.Remove(filepath.Join(e.root, name)); err != nil {
			t.Fatal(err)
		}
	}
	run(Options{DryRun: true}, StatusWould, StatusWould, StatusWould)
	run(Options{}, StatusBuilt, StatusBuilt, StatusBuilt)
	first := read("desc_latest")
	checkReleaseLabels(t, read("z_latest"), firstRev)
	checkReleaseLabels(t, first, firstRev)
	set("upstream/dirty")
	for _, from := range []string{"", e.up} {
		if _, err := e.runner().Run(context.Background(), cfg, Options{Only: []string{"desc"}, From: from}); err == nil || !strings.Contains(err.Error(), "release_manifest") {
			t.Fatalf("partial run: %v", err)
		}
	}
	remove("upstream/dirty")
	run(Options{Only: []string{"a"}}, StatusBuilt)
	if read("desc_latest") != first {
		t.Fatal("filtered run published")
	}
	run(Options{}, StatusSkipped, StatusSkipped, StatusBuilt)
	set("fail-test")
	rev := e.commit("change z", map[string]string{"z": "new"})
	set("fail-push-registry.example_p_desc_latest")
	run(Options{}, StatusBuilt, StatusSkipped, StatusFailed)
	remove("fail-push-registry.example_p_desc_latest")
	if read("desc_latest") != read("desc_2") {
		t.Fatal("failed publication moved latest")
	}
	run(Options{}, StatusSkipped, StatusSkipped, StatusBuilt)
	if read("desc_latest") != read("desc_4") {
		t.Fatal("failed version reused")
	}
	_, raw, _ := strings.Cut(read("desc_latest"), "\n")
	var labels map[string]string
	if err := json.Unmarshal([]byte(raw), &labels); err != nil {
		t.Fatal(err)
	}
	digest := func(ref string) string { return strings.Split(read(ref), "\n")[0] }
	want := fmt.Sprintf(`{"revision":"%s","images":[{"ref":"registry.example/p/a","version":"2","digest":"%s"},{"ref":"registry.example/p/z","version":"2","digest":"%s"}]}`, rev, digest("a_2"), digest("z_2"))
	if got := labels["io.onebuilder.release.v1"]; got != want {
		t.Fatalf("got %s, want %s", got, want)
	}
	run(Options{}, StatusSkipped, StatusSkipped, StatusSkipped)
	e.commit("docs", map[string]string{"readme": "new"})
	run(Options{}, StatusSkipped, StatusSkipped, StatusSkipped)
	e.commit("description", map[string]string{"desc": "new"})
	run(Options{}, StatusSkipped, StatusSkipped, StatusBuilt)
	e.commit("change a", map[string]string{"a": "new"})
	run(Options{}, StatusSkipped, StatusFailed, StatusBlocked)
	run(Options{}, StatusSkipped, StatusGaveUp, StatusBlocked)
	remove("remote/registry.example_p_a_2")
	run(Options{Retry: true}, StatusSkipped, StatusBlocked, StatusBlocked)
	if read("desc_latest") != read("desc_5") {
		t.Fatal("blocked run published")
	}
	checkDisabledPublisher(t, e, cfg)
	if read("desc_latest") != read("desc_5") {
		t.Fatal("disabled build moved release tag")
	}
}

func checkDisabledPublisher(t *testing.T, e *env, cfg *config.Config) {
	t.Helper()
	e.commit("disabled alias", map[string]string{buildsFile: `builds:
 - {name: service, module: docker, params: {image: team/app}}
 - {name: manual, module: docker, enabled: false, params: {image: registry.example/p/desc}}
 - {name: desc, module: docker, release_manifest: true, params: {image: registry.example/p/desc}}
`})
	for _, from := range []string{"", e.up} {
		res, err := e.runner().Run(t.Context(), cfg, Options{Only: []string{"manual"}, From: from})
		if from == "" {
			if err != nil || !strings.Contains(res.BuildsError, "release_manifest") {
				t.Fatalf("disabled selection: %+v %v", res, err)
			}
		} else if err == nil || !strings.Contains(err.Error(), "release_manifest") {
			t.Fatalf("disabled directory selection: %v", err)
		}
	}
}

func TestReleaseRequiresCapableModule(t *testing.T) {
	cfg := newEnv(t).config()
	b := &config.Build{Name: "desc", Module: "fake", ReleaseManifest: true}
	if _, err := LoadModules(t.Context(), cfg, []*config.Build{b}); err == nil || !strings.Contains(err.Error(), "release_manifest") {
		t.Fatalf("unsupported module: %v", err)
	}
}

func TestReleaseImageSet(t *testing.T) {
	for _, status := range []string{StatusBlocked, StatusFailed, StatusGaveUp, StatusBuilt, StatusSkipped} {
		t.Run(status, func(t *testing.T) {
			const ref = "r/p/s"
			a := &module.Artifact{Ref: ref + ":1", Version: "1", Digest: "sha256:" + strings.Repeat("a", 64)}
			x := &run{images: map[string]releaseImage{}}
			j := &job{x: x, b: &config.Build{Name: "s", ReleaseImage: ref}, art: a, res: &BuildResult{Version: "1", Status: status}}
			j.collect()
			if status == StatusBuilt || status == StatusSkipped {
				j.collect()
				if x.incomplete != "" || len(x.images) != 1 {
					t.Fatalf("shared image: %+v", x)
				}
				a.Digest = "sha256:" + strings.Repeat("b", 64)
				j.collect()
			}
			if x.incomplete == "" {
				t.Fatal("accepted incomplete or conflicting images")
			}
		})
	}
}

func checkReleaseLabels(t *testing.T, image, revision string) {
	t.Helper()
	_, raw, _ := strings.Cut(image, "\n")
	var labels map[string]string
	if err := json.Unmarshal([]byte(raw), &labels); err != nil {
		t.Fatal(err)
	}
	for _, prefix := range []string{"crabhub.", "org.opencontainers.image."} {
		if labels[prefix+"version"] != "1" || labels[prefix+"revision"] != revision {
			t.Fatalf("missing release labels: %v", labels)
		}
	}
}
