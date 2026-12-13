---
title: Module protocol
---

A module teaches onebuilder one kind of artifact. It is an executable named
`onebuilder-<name>` in the modules directory (`paths.modules`), written in
any language. onebuilder starts it, writes one JSON request to its stdin and
reads one JSON document from its stdout.

This page describes protocol version **1**. `onebuilder version` prints the
versions onebuilder speaks; `onebuilder module list` prints the version of
every installed module.

## What a module does and does not do

A module answers two questions and nothing else:

- **what is published now** (`current`): the version of the last artifact
  and the commit it was built from;
- **build and publish exactly this version** (`build`).

A module never decides whether to build, keeps no state between calls and
sends no notifications. onebuilder fetches the repository, compares
commits, runs the tests, counts failures, picks the version and notifies.

The one hard requirement: **what `build` publishes, `current` must report.**
After a successful `build` of version `13` from commit `a1b2...`, `current`
answers version `13`, revision `a1b2...`. The version and the commit
therefore have to live in the artifact or beside it (a label, a file name,
metadata), because onebuilder stores them nowhere.

## Commands

| Command | stdin | stdout | stderr |
|---|---|---|---|
| `onebuilder-<name> describe` | nothing | the description | ignored |
| `onebuilder-<name> current` | a request | the current artifact | not shown: put what matters into `error.message` |
| `onebuilder-<name> build` | a request | the outcome | the build log: everything a person wants to read about the build |

Exit code `0` means stdout holds a valid answer, also when the answer is an
error. Any other exit code, or output that is not the expected JSON, is a
failure of the module itself.

The environment of `current` and `build` is onebuilder's own plus the
build's `env`.

### `describe`

```json
{
  "protocol": 1,
  "name": "docker",
  "version": "1.0.0",
  "description": "Build docker images, publish them by version and move the latest tag",
  "params_schema": { "type": "object", "required": ["image"], "additionalProperties": false, "properties": { "image": { "type": "string" } } }
}
```

`name` must be the `<name>` of the file. `params_schema` is an optional
JSON Schema (draft 2020-12): onebuilder checks every build's `params`
against it before a run and in `onebuilder validate`, so a module can rely
on its params being valid. Use `"additionalProperties": false` to catch
typos.

### `current`

Request:

```json
{
  "protocol": 1,
  "config": "myapp",
  "build": "api",
  "params": { "image": "registry.example.com/myapp/api" },
  "dir": "/var/lib/onebuilder/myapp/src/services/api",
  "source_dir": "/var/lib/onebuilder/myapp/src",
  "timeout_ms": 1800000
}
```

`dir` and `source_dir` are not checked out for this call: they may hold any
commit, or not exist before the first build. Ask the place the artifact is
published to.

Answer, one of:

```json
{ "artifact": { "version": "12", "revision": "9f8e7d6c5b4a39281706f5e4d3c2b1a098765432", "ref": "registry.example.com/myapp/api:12" }, "error": null }
```

```json
{ "artifact": null, "error": null }
```

```json
{ "artifact": null, "error": { "message": "registry.example.com: connection refused" } }
```

| | onebuilder |
|---|---|
| an artifact with `version` and `revision` | compares commits and decides |
| an artifact with an empty `revision` | builds once |
| an artifact with an empty or non-numeric `version` | starts at version `1` |
| `"artifact": null` without an error | there is none yet: builds version `1` |
| `error` | the build is blocked: nothing is built, nothing is counted, the next run asks again |

An artifact of `current` may carry `"modified": true`. A module that
publishes `modified` in the artifact of `build` must report it from
`current` too, so that onebuilder can tell that the artifact was built from
a modified tree; onebuilder then says so in its status and reasons. A module
that does not know the key ignores it, and an artifact without it is an
artifact of a clean tree.

"I could not find out" must be an `error`, never `"artifact": null`: null
means nothing was ever published, and the numbering would start over.

### `build`

Request:

```json
{
  "protocol": 1,
  "config": "myapp",
  "build": "api",
  "params": { "image": "registry.example.com/myapp/api" },
  "version": "13",
  "revision": "a1b2c3d4e5f6a7b8c9d0a1b2c3d4e5f6a7b8c9d0",
  "source_dir": "/var/lib/onebuilder/myapp/src",
  "dir": "/var/lib/onebuilder/myapp/src/services/api",
  "timeout_ms": 1800000
}
```

`source_dir` holds a clean checkout of `revision`; the build's tests have
passed. Build in `dir` and publish exactly `version`.

The request may also carry `"modified": true`: the tree in `source_dir`
holds uncommitted changes on top of `revision`. Build it as it is and put
`"modified": true` in the artifact you answer with. Without the key, or
with `false`, the tree is the clean checkout of `revision`.

Answer, one of:

```json
{ "published": true, "artifact": { "version": "13", "revision": "a1b2c3d4e5f6a7b8c9d0a1b2c3d4e5f6a7b8c9d0", "ref": "registry.example.com/myapp/api:13", "digest": "sha256:..." }, "error": null }
```

```json
{ "published": false, "artifact": null, "error": { "message": "docker build failed with exit code 1" } }
```

```json
{ "published": false, "artifact": null, "error": { "message": "tag 13 already exists", "conflict": true, "next_version": "16" } }
```

| Key | |
|---|---|
| `artifact.ref` | how a person names the artifact; shown in the notification |
| `artifact.digest` | optional |
| `artifact.modified` | optional, `true` when the artifact was built from a tree with uncommitted changes (the `modified` of the request). Leave it out otherwise |
| `error.message` | one line, without secrets; shown in the output and the notification |
| `error.conflict` | `version` is taken and nothing was published. onebuilder calls `build` again with another version |
| `error.next_version` | optional with a conflict: the first version the module found free. Without it onebuilder tries `version + 1` |

**Never overwrite a version that exists**: answer with a conflict. After
10 conflicts in a row in one run onebuilder fails the build.

## Optional release manifest support

Protocol 1 modules can omit all these fields. A Docker module that supports
[release manifests](/configuration#release-manifest) advertises
`"release_manifest": true` in `describe`. Without it onebuilder rejects
a configured release build before the run starts.

For enabled builds in a release configuration, including individually
selected services, both `current` and `build` receive
`"verify_digest": true`. Return `artifact.ref` as `<image>:<version>` and
`artifact.digest` as the verified registry digest of that numbered tag.
Report an error if verification fails. `current` also returns the existing
[release label](/modules/docker#release-label), when present, as a string
in `artifact.release_manifest`. The final `build` request supplies the new
label value as a string in `release_manifest`. Apply it verbatim.

## Timeouts and signals

`timeout_ms` is the time the module has; stop what you started and answer
with an error before it runs out. When it has run out, or when onebuilder
is interrupted, onebuilder kills the module's whole process group
(`SIGKILL`), so nothing a module started outlives it.

## Compatibility

onebuilder refuses a module whose `protocol` it does not speak, with a
message that says which side to update. A change of the JSON that an
existing module or onebuilder could not understand gets a new protocol
version; added optional keys do not (`modified` is one of them: the
protocol stays `1`). Ignore keys you do not know.

## A module in Go

`pkg/module` does the reading, writing, timeouts and exit codes:

```go
package main

import (
	"context"
	"encoding/json"
	"io"

	"github.com/alekzonder/onebuilder/pkg/module"
)

type params struct {
	Bucket string `json:"bucket"`
}

func main() {
	module.Main(module.Module{
		Description: module.Description{
			Name:         "s3",
			Version:      "0.1.0",
			Description:  "Publish archives to an S3 bucket",
			ParamsSchema: json.RawMessage(`{"type":"object","required":["bucket"],"additionalProperties":false,"properties":{"bucket":{"type":"string"}}}`),
		},
		Current: func(ctx context.Context, req module.CurrentRequest) (*module.Artifact, error) {
			var p params
			if err := module.DecodeParams(req.Params, &p); err != nil {
				return nil, err
			}
			// nil, nil: nothing published yet. An error: could not find out.
			return latest(ctx, p.Bucket)
		},
		Build: func(ctx context.Context, req module.BuildRequest, log io.Writer) (*module.Artifact, error) {
			var p params
			if err := module.DecodeParams(req.Params, &p); err != nil {
				return nil, err
			}
			if taken(ctx, p.Bucket, req.Version) {
				return nil, module.Conflict("version "+req.Version+" already exists", "")
			}
			// Write what a person wants to read to log; publish; return the artifact.
			return upload(ctx, p.Bucket, req, log)
		},
	})
}
```

Build it as `onebuilder-s3`, copy it into the modules directory, and
`onebuilder module list` shows it. The bundled modules in
`cmd/onebuilder-command` and `cmd/onebuilder-docker` are complete examples.

## A module in any other language

Read the first argument, for `current` and `build` read JSON from stdin,
print JSON to stdout, exit with `0`. Check a module by hand:

```sh
onebuilder-s3 describe
echo '{"protocol":1,"config":"c","build":"b","params":{"bucket":"x"},"dir":".","source_dir":"."}' | onebuilder-s3 current
```
