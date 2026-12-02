// Command onebuilder-command is the onebuilder module for everything that
// has no module of its own: an archive, a package, an upload. Commands of
// the config say what is published and how to build and publish a version.
package main

import (
	"encoding/json"

	"github.com/alekzonder/onebuilder/internal/version"
	"github.com/alekzonder/onebuilder/pkg/module"
)

const paramsSchema = `{
  "type": "object",
  "additionalProperties": false,
  "required": ["current", "build"],
  "properties": {
    "current": {
      "type": "string",
      "minLength": 1,
      "description": "prints \"<version> <revision>\" of the last published artifact; prints nothing when there is none"
    },
    "build": {
      "type": "string",
      "minLength": 1,
      "description": "builds and publishes $VERSION from the commit $REVISION"
    },
    "exists": {
      "type": "string",
      "minLength": 1,
      "description": "exits with 0 when $VERSION is already published"
    }
  }
}`

func mod() module.Module {
	return module.Module{
		Description: module.Description{
			Name:         "command",
			Version:      version.Version,
			Description:  "Build and publish with commands of the config",
			ParamsSchema: json.RawMessage(paramsSchema),
		},
		Current: currentArtifact,
		Build:   buildArtifact,
	}
}

func main() {
	module.Main(mod())
}
