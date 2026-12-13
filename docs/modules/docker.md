---
title: docker module
sidebar:
  label: docker
---

Builds a docker image, publishes it under its version and moves the
`latest` tag to it. The version and the commit are labels of the image, and
that is where onebuilder reads them from before the next build.

```yaml
builds:
  - name: api
    module: docker
    dir: services/api
    params:
      image: registry.example.com/myapp/api
```

The host needs the `docker` CLI, access to the daemon for the user that
runs onebuilder, and a login to the registry (`docker login`). `docker
buildx` is used when it is there; without it the module still works, see
below.

## Params

```yaml
    params:
      image: registry.example.com/myapp/api   # REQUIRED, without a tag
      dockerfile: Dockerfile     # relative to the build's dir
      context: .                 # relative to the build's dir
      build_args:                # --build-arg, in name order
        NPM_TOKEN: "${NPM_TOKEN}"
      target: ""                 # --target
      platform: ""               # --platform, e.g. linux/amd64
      push: true                 # false: keep the image in the local docker only
      latest_tag: latest         # the tag that names the current version
      tags: []                   # more tags moved to every new version, e.g. [stable]
      version_label: org.opencontainers.image.version
      revision_label: org.opencontainers.image.revision
      command: ""                # your own build command, see below
```

Unknown params are errors; `onebuilder validate` checks them.

## What a build does

For version `13` of the image above:

1. **Is `:13` taken?** If the tag exists, nothing is built: the module
   looks for the first free number above it and onebuilder builds that one.
   A tag is never overwritten.
2. **Build:**

   ```
   docker build --label org.opencontainers.image.version=13 \
     --label org.opencontainers.image.revision=<commit> \
     --label io.onebuilder.build=myapp/api \
     --label io.onebuilder.modified=false \
     -f Dockerfile -t registry.example.com/myapp/api:13 .
   ```

   in the build's `dir`, with the build's `env` in its environment. When
   the tree holds uncommitted changes (a modified tree), the image gets
   `--label io.onebuilder.modified=true`. A clean build always gets
   `io.onebuilder.modified=false`: an image inherits the labels of its
   `FROM` image, and must not inherit `true` from it.
3. **Push `:13`.**
4. **Move the other tags** to the same image and push them: `tags` first,
   `latest_tag` last. After each push the digest the registry reports is
   compared with the digest of `:13`; when something else on the host moved
   the local tag in between, the step is repeated, up to 5 times.
5. The local `:13` tag is removed; the image stays under `latest`.

`latest` moves last, so a build that fails half-way leaves a taken number
but never a wrong "current version". The next run skips that number.

## The current version

Before deciding, onebuilder asks the module what is published. The module
reads the labels of `<image>:<latest_tag>` in the registry:

| | |
|---|---|
| the tag does not exist | no artifact yet: version `1` is built |
| the labels are there | that version and commit; the label `io.onebuilder.modified=true` marks an image built from a modified tree (any other value, or no such label, is a clean build) |
| the image has no version label | an artifact without a version: version `1` is built next, or the first free number |
| the registry cannot be reached, or refuses to answer (the login expired, no access) | the build is [blocked](/how-it-decides#blocked-builds), nothing is built |

A refusal is never taken for "the tag does not exist", because that would
start the numbering over. Some registries (Docker Hub among them) answer
"access denied" for a repository that does not exist yet: there the first
build stays blocked until the repository is created in the registry.

With `docker buildx` the labels are read without pulling the image
(`docker buildx imagetools inspect`). Without buildx the module pulls
`<image>:<latest_tag>` and inspects it. For an image of several platforms
the labels of the first platform by name are used.

## Taking over images built by something else

If the images already carry their version and commit in other labels, name
them, and onebuilder continues the numbering:

```yaml
    params:
      image: registry.example.com/myapp/api
      version_label: com.example.build.version
      revision_label: com.example.build.commit
```

New images get the same labels. If the existing images carry no commit, the
first run builds once (`the artifact has no revision`) and goes on from
there.

## Release label

With [release_manifest](/configuration#release-manifest), every enabled
build writes `org.opencontainers.image.version` and
`org.opencontainers.image.revision` alongside any custom version and
revision labels. Custom commands receive both sets through `$LABELS`.
The next full run rebuilds older images whose custom values lack matching
OCI labels. Choose distinct keys that do not conflict with onebuilder's
own labels.

The final
image carries `io.onebuilder.release.v1`. Its value is compact JSON.

```json
{"revision":"a1b2c3d4e5f6a7b8c9d0a1b2c3d4e5f6a7b8c9d0","images":[{"ref":"registry.example/p/api","version":"2","digest":"sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"}]}
```

`revision` is the full Git commit of the run. Each untagged service
reference appears once, sorted by `ref`. The final image itself is
excluded. `version` is a string and `digest` identifies the top-level
registry manifest or index of that numbered tag. For existing images the
module resolves the moving tag with `docker buildx imagetools inspect`,
reads labels by digest and checks that the numbered tag resolves to the
same digest. For new images it checks the numbered tag against the push
digest before moving any other tags.

## Without a registry

```yaml
    params:
      image: myapp/api
      push: false
```

The image is built and tagged `myapp/api:<version>` and `myapp/api:latest`
in the local docker; nothing is pushed and the registry is never asked. The
current version is read from the local `latest`, and "taken" means a local
tag. Version tags are kept, because they are the only copies.

## Your own build command

When `docker build` with the params above is not enough (bake, a wrapper
script, secrets, extra flags), give a command. It is run by `sh -c` in the
build's `dir` and must leave a local image tagged `$TAG` that carries the
labels:

```yaml
    params:
      image: registry.example.com/myapp/api
      command: docker buildx build --load --secret id=npm,env=NPM_TOKEN $LABELS -t "$TAG" .
```

| Variable | |
|---|---|
| `IMAGE` | the `image` param |
| `VERSION`, `REVISION` | the version to build and the full commit id |
| `TAG` | `<image>:<version>`, the tag the command must produce |
| `LABELS` | the `--label ...` arguments, to pass unquoted; they include `--label io.onebuilder.modified=true`, or `=false` for a clean tree |
| `PLATFORM` | the `platform` param |

`dockerfile`, `context`, `build_args` and `target` are not used then.
After the command the module checks the image and its labels, and refuses
to push an image without them (`... lacks label ...; pass $LABELS to docker
build`). Pushing and moving the tags stay with the module.

## Errors

| Message | Meaning |
|---|---|
| `docker build failed with exit code 1` | the build itself; its output is in the notification and in the build log |
| `docker push <ref> failed: <last line of docker>` | usually the login or the network; the attempt is counted and tried again on the next run |
| `could not move <ref> to version <n>: ...` | the tag kept pointing at another image after 5 tries |
| `reading <ref> failed: ...` | the registry could not be asked; the build is blocked |
