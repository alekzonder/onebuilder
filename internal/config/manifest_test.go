package config

import (
	"strings"
	"testing"
)

func TestReleaseManifest(t *testing.T) {
	c := defaultConfig()
	const service = " - {name: s, module: docker, params: {image: r/s}}\n"
	const desc = " - {name: d, module: docker, release_manifest: true, params: {image: r/d}}\n"
	builds, err := c.ParseBuilds([]byte("builds:\n" + service + desc))
	if err != nil {
		t.Fatal(err)
	}
	if builds[0].ReleaseManifest || !builds[1].ReleaseManifest {
		t.Fatal("release_manifest must be opt-in")
	}
	for _, bad := range []string{
		desc,
		desc + service,
		service + desc + strings.Replace(desc, "name: d", "name: other", 1),
		service + strings.Replace(desc, "docker", "command", 1),
		service + strings.Replace(desc, "image:", "push: false, image:", 1),
		service + strings.Replace(desc, "image:", "latest_tag: dev, image:", 1),
		service + strings.Replace(desc, "r/d", "r/s", 1),
		strings.Replace(service, "docker", "command", 1) + desc,
		strings.Replace(service, "image:", "tags: ['1'], image:", 1) + desc,
	} {
		if _, err := c.ParseBuilds([]byte("builds:\n" + bad)); err == nil || !strings.Contains(err.Error(), "release_manifest") {
			t.Errorf("%s: %v", bad, err)
		}
	}
}
