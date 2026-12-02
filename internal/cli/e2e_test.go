package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/alekzonder/onebuilder/internal/testmods"
)

// An archive built by the real command module: the version and the commit
// live in the file name, nothing else remembers them.
func TestEndToEndCommandModule(t *testing.T) {
	mods, err := testmods.Build("command")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(mods)

	s := newSite(t)
	out := filepath.Join(s.root, "out")
	if err := os.MkdirAll(out, 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := fmt.Sprintf(`name: arc
source: { url: %q }
paths: { modules: %q, state: %q }
log: { dir: %q }
notify: { enabled: false }
builds:
  - name: app
    module: command
    dir: services/api
    watch: [services/api/]
    test: test -f main.go
    env: { OUT: %q }
    params:
      current: |
        ls "$OUT" | sed -n 's/^app-\([0-9]*\)-\([0-9a-f]*\)\.tgz$/\1 \2/p' | sort -n | tail -n 1
      exists: ls "$OUT"/app-"$VERSION"-*.tgz >/dev/null 2>&1
      build: tar czf "$OUT/app-$VERSION-$REVISION.tgz" .
`, s.up, mods, filepath.Join(s.root, "state"), filepath.Join(s.root, "log"), out)
	file := filepath.Join(s.conf, "arc.yaml")
	if err := os.WriteFile(file, []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	first := s.git("rev-parse", "HEAD")

	if code, _, errOut := s.exec("validate", "-c", file); code != 0 {
		t.Fatalf("validate: code %d: %s", code, errOut)
	}
	code, stdout, errOut := s.exec("-c", file)
	if code != 0 || !strings.Contains(stdout, "BUILT  arc/app  1") {
		t.Fatalf("code %d\n%s\n%s", code, stdout, errOut)
	}
	if _, err := os.Stat(filepath.Join(out, "app-1-"+first+".tgz")); err != nil {
		t.Fatalf("the first archive: %v", err)
	}

	// Nothing changed; even without any state the archive says so.
	if err := os.RemoveAll(filepath.Join(s.root, "state")); err != nil {
		t.Fatal(err)
	}
	code, stdout, _ = s.exec("-c", file)
	if code != 0 || !strings.Contains(stdout, "SKIP  arc/app  1") {
		t.Fatalf("code %d\n%s", code, stdout)
	}

	s.commit("docs only", map[string]string{"README.md": "x"})
	if code, stdout, _ = s.exec("-c", file); code != 0 || !strings.Contains(stdout, "no changes in watched paths") {
		t.Fatalf("code %d\n%s", code, stdout)
	}

	second := s.commit("change", map[string]string{"services/api/main.go": "2"})
	code, stdout, _ = s.exec("-c", file)
	if code != 0 || !strings.Contains(stdout, "BUILT  arc/app  2") {
		t.Fatalf("code %d\n%s", code, stdout)
	}
	if _, err := os.Stat(filepath.Join(out, "app-2-"+second+".tgz")); err != nil {
		t.Fatalf("the second archive: %v", err)
	}

	// A version number that is taken is skipped, never overwritten.
	if err := os.WriteFile(filepath.Join(out, "app-3-manual.tgz"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	code, stdout, _ = s.exec("-c", file, "--build", "app")
	if code != 0 || !strings.Contains(stdout, "BUILT  arc/app  4") {
		t.Fatalf("code %d\n%s", code, stdout)
	}
}
