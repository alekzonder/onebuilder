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
		service + strings.Replace(desc, "r/d", "docker.io/r/s", 1),
		strings.Replace(service, "r/s", "app", 1) + strings.Replace(desc, "r/d", "index.docker.io/library/app", 1),
		service + strings.Replace(desc, "image:", "version_label: io.onebuilder.release.v1, image:", 1),
		service + strings.Replace(desc, "image:", "version_label: org.opencontainers.image.revision, image:", 1),
		strings.Replace(service, "image:", "revision_label: org.opencontainers.image.version, image:", 1) + desc,
		service + strings.Replace(desc, "image:", "version_label: same, revision_label: same, image:", 1),
		service + strings.Replace(desc, "image:", "revision_label: io.onebuilder.release.v1, image:", 1),
		service + " - {name: manual, enabled: false, module: docker, params: {image: docker.io/r/d}}\n" + desc,
		strings.Replace(service, "docker", "command", 1) + desc,
		strings.Replace(service, "image:", "tags: ['1'], image:", 1) + desc,
	} {
		if _, err := c.ParseBuilds([]byte("builds:\n" + bad)); err == nil || !strings.Contains(err.Error(), "release_manifest") {
			t.Errorf("%s: %v", bad, err)
		}
	}
}
