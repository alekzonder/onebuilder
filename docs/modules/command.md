---
title: command module
sidebar:
  label: command
---

For everything that has no module of its own: an archive, a package, a
binary uploaded somewhere. Commands of the config say what is published and
how to build and publish one version.

```yaml
builds:
  - name: static
    module: command
    dir: web
    env:
      OUT: /srv/artifacts/site
    params:
      current: |
        ls "$OUT" 2>/dev/null | sed -n 's/^site-\([0-9]*\)-\([0-9a-f]*\)\.tgz$/\1 \2/p' | sort -n | tail -n 1
      exists: ls "$OUT"/site-"$VERSION"-*.tgz >/dev/null 2>&1
      build: |
        npm ci && npm run build &&
        mkdir -p "$OUT" &&
        tar czf "$OUT/site-$VERSION-$REVISION.tgz" -C dist .
```

The complete config is `examples/archive.yaml`.

## Params

| Param | | |
|---|---|---|
| `current` | required | prints the version and the commit of the last published artifact |
| `build` | required | builds and publishes `$VERSION` from the commit `$REVISION` |
| `exists` | optional | exit code `0` when `$VERSION` is already published |

Every command is run by `sh -c`. Its environment is onebuilder's own, the
build's `env` and:

| Variable | In | |
|---|---|---|
| `VERSION` | `exists`, `build` | the version to build |
| `REVISION` | `exists`, `build` | the full id of the commit |
| `SOURCE_DIR` | all | the root of the clone |
| `CONFIG`, `BUILD` | all | the names of the config and of the build |
| `MODIFIED` | `exists`, `build` | `1` when the tree holds uncommitted changes, empty otherwise (a `MODIFIED` of the environment is overwritten) |

`${VAR}` in a param is replaced from onebuilder's environment when the
config is loaded; `$VAR` without braces is left for the shell. See
[Configuration](/configuration#environment-variables).

## `current`

It is how onebuilder knows what is published, so it is the command that
makes the build stateless: the artifact, or the place it is published to,
must be able to tell its version and its commit.

| It prints | Meaning |
|---|---|
| nothing, exit code `0` | no artifact yet: version `1` is built |
| `12 9f8e7d6c...` | version `12`, built from that commit |
| `12 9f8e7d6c... modified` | the same, built from a tree with uncommitted changes (a third word, exactly `modified`) |
| `12` | version `12`, commit unknown: the next run builds once |
| anything, exit code not `0` | it could not find out: the build is [blocked](/how-it-decides#blocked-builds). The last line of its stderr is the error |

Any other third word, or more than three words, is an error of the
command. Print the full commit id as it was given in `$REVISION`. A failure to
reach the place must be an exit code other than `0`, not empty output:
empty output means "nothing was ever built", and version `1` would be built
again.

`current` runs in the build's `dir` when that exists (before the first
checkout it does not), in the root of the clone otherwise. The tree may hold any commit at that moment: ask the place the artifact is
published to, not the working tree.

## `exists`

Without `exists` the module trusts `current`. With it, a version number
that is taken is never overwritten: when `exists` exits with `0` nothing is
built and onebuilder tries the next number. Give it whenever a number can
be taken without `current` knowing, for example when a build can publish
its file and then fail.

## `build`

Runs in the build's `dir`, on a clean checkout of the commit, after the
tests. Exit code `0` means `$VERSION` is published. Anything it prints goes
to the build log, and its last lines into the failure notification.

When `$MODIFIED` is `1` the build is of a modified tree: publish it as
usual, and let `current` print `modified` as the third word for it, for
example by recording it next to the version.

The command must publish in a way `current` can read back. Publish as the
last step, so that a build that fails leaves nothing `current` would
report.

## Examples

A version file next to the artifact:

```yaml
    params:
      current: cat /srv/artifacts/tool/CURRENT 2>/dev/null || true
      build: |
        make dist &&
        cp dist/tool "/srv/artifacts/tool/tool-$VERSION" &&
        echo "$VERSION $REVISION" > /srv/artifacts/tool/CURRENT
```

An object store, where a failure to list must block instead of starting
over from `1`:

```yaml
    params:
      current: |
        set -e
        aws s3 cp "s3://my-bucket/tool/CURRENT" - 2>/dev/null || {
          aws s3 ls "s3://my-bucket/tool/" >/dev/null   # fails when unreachable
        }
      exists: aws s3 ls "s3://my-bucket/tool/tool-$VERSION" >/dev/null
      build: |
        make dist &&
        aws s3 cp dist/tool "s3://my-bucket/tool/tool-$VERSION" &&
        echo "$VERSION $REVISION" | aws s3 cp - "s3://my-bucket/tool/CURRENT"
```
