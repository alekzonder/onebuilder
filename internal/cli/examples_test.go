package cli

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/alekzonder/onebuilder/internal/config"
	"github.com/alekzonder/onebuilder/internal/runner"
	"github.com/alekzonder/onebuilder/internal/testmods"
)

// The example configs are valid: they load, and the params of their builds
// pass the schema of the real modules.
func TestExampleConfigsLoad(t *testing.T) {
	mods, err := testmods.Build("docker", "command")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(mods)
	files, err := filepath.Glob(filepath.Join("..", "..", "examples", "*.yaml"))
	if err != nil || len(files) < 2 {
		t.Fatalf("examples: %v %v", files, err)
	}
	for _, file := range files {
		cfg, err := config.Load(file)
		if err != nil {
			t.Errorf("%s: %v", file, err)
			continue
		}
		cfg.Paths.Modules = mods
		builds := make([]*config.Build, 0, len(cfg.Builds))
		for i := range cfg.Builds {
			builds = append(builds, &cfg.Builds[i])
		}
		if _, err := runner.LoadModules(context.Background(), cfg, builds); err != nil {
			t.Errorf("%s: %v", file, err)
		}
	}
}
