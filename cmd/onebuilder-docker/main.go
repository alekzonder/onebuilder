// Command onebuilder-docker is the onebuilder module for docker images: it
// reads the version and the commit of the last image from its labels, builds
// an image, publishes it under its version and moves the "latest" tag.
package main

import (
	"encoding/json"

	"github.com/alekzonder/onebuilder/internal/version"
	"github.com/alekzonder/onebuilder/pkg/module"
)

const paramsSchema = `{
  "type": "object",
  "additionalProperties": false,
  "required": ["image"],
  "properties": {
    "image": {
      "type": "string",
      "pattern": "^([a-z0-9.-]+(:[0-9]+)?/)?[a-z0-9._-]+(/[a-z0-9._-]+)*$",
      "description": "the image without a tag: registry.example.com/myapp/api"
    },
    "dockerfile": {"type": "string", "minLength": 1},
    "context": {"type": "string", "minLength": 1},
    "build_args": {"type": "object", "additionalProperties": {"type": "string"}},
    "target": {"type": "string"},
    "platform": {"type": "string"},
    "push": {"type": "boolean"},
    "latest_tag": {"type": "string", "pattern": "^[A-Za-z0-9_][A-Za-z0-9._-]{0,127}$"},
    "tags": {"type": "array", "items": {"type": "string", "pattern": "^[A-Za-z0-9_][A-Za-z0-9._-]{0,127}$"}},
    "version_label": {"type": "string", "minLength": 1},
    "revision_label": {"type": "string", "minLength": 1},
    "command": {"type": "string", "minLength": 1}
  }
}`

func mod() module.Module {
	return module.Module{
		Description: module.Description{
			Name:            "docker",
			ReleaseManifest: true,
			Version:         version.Version,
			Description:     "Build docker images, publish them by version and move the latest tag",
			ParamsSchema:    json.RawMessage(paramsSchema),
		},
		Current: currentArtifact,
		Build:   buildArtifact,
	}
}

func main() {
	module.Main(mod())
}
