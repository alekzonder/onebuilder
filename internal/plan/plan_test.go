package plan

import (
	"errors"
	"testing"

	"github.com/alekzonder/onebuilder/pkg/module"
)

func TestMatch(t *testing.T) {
	cases := []struct {
		watch, ignore []string
		path          string
		want          bool
	}{
		{[]string{"services/api/"}, nil, "services/api/main.go", true},
		{[]string{"services/api/"}, nil, "services/api/sub/deep/x.go", true},
		{[]string{"services/api/"}, nil, "services/apix/a", false},
		{[]string{"services/api/"}, nil, "services/api", false},
		{[]string{"libs"}, nil, "libs/x/y.go", true},
		{[]string{"."}, nil, "services/api/main.go", true},
		{[]string{"./"}, nil, "main.go", true},
		{[]string{"./services/api"}, nil, "services/api/main.go", true},
		{[]string{"./services/api/"}, nil, "services/apix/main.go", false},
		{[]string{"services/api/."}, nil, "services/api/main.go", true},
		{[]string{"services//api"}, nil, "services/api/main.go", true},
		{[]string{"./**/*.go"}, nil, "a/b.go", true},
		{[]string{"**"}, []string{"./docs"}, "docs/a.md", false},
		{[]string{"libs"}, nil, "libs", true},
		{[]string{"libs"}, nil, "libs2/x", false},
		{[]string{"go.mod"}, nil, "go.mod", true},
		{[]string{"go.mod"}, nil, "sub/go.mod", false},
		{[]string{"**"}, nil, "any/thing.txt", true},
		{[]string{"**"}, nil, "top.txt", true},
		{[]string{"*.go"}, nil, "main.go", true},
		{[]string{"*.go"}, nil, "a/b.go", false},
		{[]string{"**/*.go"}, nil, "a/b/c.go", true},
		{[]string{"services/*/Dockerfile"}, nil, "services/api/Dockerfile", true},
		{[]string{"services/api/"}, []string{"**/*.md"}, "services/api/README.md", false},
		{[]string{"services/api/"}, []string{"**/*.md"}, "services/api/main.go", true},
		{[]string{"**"}, []string{"docs/"}, "docs/a/b.txt", false},
		{[]string{"**"}, []string{"docs"}, "docs/a/b.txt", false},
		{[]string{"a/", "b/"}, nil, "b/x", true},
		{nil, nil, "a/b.go", true},
		{nil, []string{"**/*.md"}, "README.md", false},
		{nil, []string{"**/*.md"}, "main.go", true},
	}
	for _, c := range cases {
		if got := Match(c.watch, c.ignore, c.path); got != c.want {
			t.Errorf("Match(%v, %v, %q) = %v, want %v", c.watch, c.ignore, c.path, got, c.want)
		}
	}
}

func TestValidateBadPattern(t *testing.T) {
	if err := Validate([]string{"services/api/", "**/*.md", "libs"}); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"a[", "", "/abs/path", "../up"} {
		if err := Validate([]string{bad}); err == nil {
			t.Errorf("Validate(%q) must fail", bad)
		}
	}
}

func TestNextVersion(t *testing.T) {
	cases := map[string]string{
		"12": "13", "1": "2", "99": "100",
		"": "1", "abc": "1", "0": "1", "-1": "1", "1.2": "1", "v3": "1", "007": "1",
		"99999999999999999999999": "1",
	}
	for in, want := range cases {
		if got := NextVersion(in); got != want {
			t.Errorf("NextVersion(%q) = %q, want %q", in, got, want)
		}
	}
	if After("13") != "14" {
		t.Error(`After("13") must be "14"`)
	}
}

func TestPrefer(t *testing.T) {
	cases := []struct{ tried, hint, want string }{
		{"13", "57", "57"},
		{"13", "", "14"},
		{"13", "13", "14"},
		{"13", "5", "14"},
		{"13", "abc", "14"},
	}
	for _, c := range cases {
		if got := Prefer(c.tried, c.hint); got != c.want {
			t.Errorf("Prefer(%q, %q) = %q, want %q", c.tried, c.hint, got, c.want)
		}
	}
}

const (
	revA = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	revB = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
)

func has(known ...string) func(string) bool {
	return func(rev string) bool {
		for _, k := range known {
			if k == rev {
				return true
			}
		}
		return false
	}
}

func files(list ...string) func(string) ([]string, error) {
	return func(string) ([]string, error) { return list, nil }
}

var watchAPI = []string{"services/api/"}

func decide(t *testing.T, art *module.Artifact, hasCommit func(string) bool, changed func(string) ([]string, error), ignore []string) Decision {
	t.Helper()
	d, err := Decide(art, revB, hasCommit, changed, watchAPI, ignore, "")
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func TestDecideNoArtifact(t *testing.T) {
	d := decide(t, nil, has(), files(), nil)
	if !d.Build || d.Reason != "no artifact yet" {
		t.Fatalf("%+v", d)
	}
}

func TestDecideNoRevision(t *testing.T) {
	d := decide(t, &module.Artifact{Version: "3"}, has(), files(), nil)
	if !d.Build || d.Reason != "the artifact has no revision" {
		t.Fatalf("%+v", d)
	}
}

func TestDecideUnknownRevision(t *testing.T) {
	called := false
	changed := func(string) ([]string, error) { called = true; return nil, errors.New("bad object") }
	d := decide(t, &module.Artifact{Version: "3", Revision: revA}, has(revB), changed, nil)
	if !d.Build || d.Reason != "revision aaaaaaa of the artifact is not in the repository" {
		t.Fatalf("%+v", d)
	}
	if called {
		t.Fatal("no diff from a commit that is not there")
	}
}

func TestDecideSameRevision(t *testing.T) {
	d := decide(t, &module.Artifact{Version: "3", Revision: revB}, has(revB), files("services/api/x"), nil)
	if d.Build || d.Reason != "already built from bbbbbbb" {
		t.Fatalf("%+v", d)
	}
}

func TestDecideChanged(t *testing.T) {
	art := &module.Artifact{Version: "3", Revision: revA}
	d := decide(t, art, has(revA), files("README.md", "services/api/main.go"), nil)
	if !d.Build || d.Reason != "changed: services/api/main.go" {
		t.Fatalf("%+v", d)
	}
	d = decide(t, art, has(revA), files("services/api/a", "services/api/b", "services/api/c", "other"), nil)
	if !d.Build || d.Reason != "changed: services/api/a and 2 more" {
		t.Fatalf("%+v", d)
	}
}

func TestDecideOnlyIgnoredChanged(t *testing.T) {
	art := &module.Artifact{Version: "3", Revision: revA}
	d := decide(t, art, has(revA), files("services/api/README.md", "docs/x"), []string{"**/*.md"})
	if d.Build || d.Reason != "no changes in watched paths" {
		t.Fatalf("%+v", d)
	}
}

func TestDecideDiffError(t *testing.T) {
	art := &module.Artifact{Version: "3", Revision: revA}
	changed := func(string) ([]string, error) { return nil, errors.New("git diff: boom") }
	if _, err := Decide(art, revB, has(revA), changed, watchAPI, nil, ""); err == nil {
		t.Fatal("a failed diff must not pass for \"nothing changed\"")
	}
}

func TestDecideAlwaysPath(t *testing.T) {
	art := &module.Artifact{Version: "3", Revision: revA}
	ignore := []string{"**/*.yaml"}
	d, err := Decide(art, revB, has(revA), files("docs/x", ".onebuilder.yaml"), watchAPI, ignore, ".onebuilder.yaml")
	if err != nil || !d.Build || d.Reason != "changed: .onebuilder.yaml" {
		t.Fatalf("%+v, %v", d, err)
	}
	d, err = Decide(art, revB, has(revA), files("docs/x", ".onebuilder.yaml"), watchAPI, ignore, "")
	if err != nil || d.Build {
		t.Fatalf("without the path: %+v, %v", d, err)
	}
	d, err = Decide(art, revB, has(revA), files("docs/x"), watchAPI, ignore, ".onebuilder.yaml")
	if err != nil || d.Build {
		t.Fatalf("the path did not change: %+v, %v", d, err)
	}
}

func TestDecideWithoutWatch(t *testing.T) {
	art := &module.Artifact{Version: "3", Revision: revA}
	d, err := Decide(art, revB, has(revA), files("README.md"), nil, nil, "")
	if err != nil || !d.Build {
		t.Fatalf("%+v, %v", d, err)
	}
	d, err = Decide(art, revB, has(revA), files("README.md"), nil, []string{"**/*.md"}, "")
	if err != nil || d.Build {
		t.Fatalf("only ignored paths changed: %+v, %v", d, err)
	}
}

func TestDecideModifiedReason(t *testing.T) {
	art := &module.Artifact{Revision: revB, Modified: true}
	d := decide(t, art, has(revB), files(), nil)
	if d.Build || d.Reason != "already built from "+short(revB)+" (modified tree)" {
		t.Fatalf("%+v", d)
	}
	art = &module.Artifact{Revision: revA, Modified: true}
	d = decide(t, art, has(revA), files("docs/x"), nil)
	if d.Build || d.Reason != "no changes in watched paths (modified tree)" {
		t.Fatalf("%+v", d)
	}
	d = decide(t, art, has(revA), files("services/api/main.go"), nil)
	if !d.Build || d.Reason != "changed: services/api/main.go" {
		t.Fatalf("%+v", d)
	}
}
