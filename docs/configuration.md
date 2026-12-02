---
title: Configuration
---

A config is one YAML file for one repository. Unknown keys are errors, so a
typo never goes unnoticed. Check configs without fetching or building
anything: `onebuilder validate`.

## Which configs are used

| | |
|---|---|
| `--config <file>` | that file |
| `--config <dir>` | every `*.yaml` in that directory, in name order |
| without `--config` | `/etc/onebuilder` for root, `$HOME/.config/onebuilder` for other users |

Every config has its own `name`, lock, clone, state and log. Configs are run
one after another. A config that cannot be loaded is reported, the others
still run, and the exit code is `2`.

## Full reference

```yaml
name: myapp                 # REQUIRED, unique on the host. [a-z0-9][a-z0-9_.-]*

log:
  level: info               # debug | info | warn | error; --log-level overrides
  dir: /var/log/onebuilder  # <dir>/<name>/onebuilder.log and <dir>/<name>/builds/
  format: text              # text | json
  rotate:                   # rules for "onebuilder logrotate"
    max_size: 10MB          # rotate when the log is larger
    keep: 5                 # rotated files to keep
    max_age: 30d            # remove rotated files and build logs older than this
    compress: true          # gzip rotated files

paths:
  modules: /usr/lib/onebuilder/modules   # where onebuilder-<name> executables live
  state: /var/lib/onebuilder             # <state>/<name>/: lock, clone, cache, failure memory

source:
  url: git@github.com:me/myapp.git   # REQUIRED. anything "git clone" takes
  ref: main                          # a branch or a tag
  dir: ""                            # where the clone lives; default <state>/<name>/src
  ssh_key: ""                        # a private key for git over ssh
  timeout: 5m                        # for one git command
  builds_file: ""                    # read "builds" from this file of the repository

notify:
  enabled: true
  command: onenotify        # a name in PATH or a path
  config: ""                # passed to onenotify as -c
  on: [success, failure]    # what to tell about
  channels: []              # onenotify channels; empty: every enabled one
  tags: [build]             # onenotify tags of every message

defaults:                   # for builds that do not set the key themselves
  timeout: 30m              # one "build" call of a module
  test_timeout: 30m
  fail_attempts: 3
  version:
    strategy: increment     # the only strategy: the last version plus one

builds:
  - name: api               # REQUIRED, unique in the config. [a-z0-9][a-z0-9_.-]*
    module: docker          # REQUIRED. module name: [a-z0-9][a-z0-9_-]*
    enabled: true           # false: the build does not run, except with --build
    dir: services/api       # working directory of tests and build; default "."
    watch: [services/api/, libs/common/]
    ignore: ["**/*.md"]
    test: make test         # run by sh -c in dir; unset: no tests
    env:                    # added to the environment of the tests and of the module
      GOFLAGS: -mod=vendor
    timeout: 20m
    test_timeout: 10m
    fail_attempts: 3
    keep_test_files: false
    notify_output: true
    params:                 # input of the module, see the module's page
      image: registry.example.com/myapp/api
```

Only `name`, `source.url` and, for a build, `name` and `module` are
required; the values above are the defaults for root. Sizes accept `B`,
`KB`, `MB`, `GB`, `TB` (1024-based); durations accept `ms`, `s`, `m`, `h`,
`d`, `w` and combinations such as `1h30m`. Timeouts must be positive,
`fail_attempts` at least `1`.

## Default paths

| | root | other users |
|---|---|---|
| configs | `/etc/onebuilder` | `$HOME/.config/onebuilder` |
| `log.dir` | `/var/log/onebuilder` | `$HOME/.local/state/onebuilder/log` |
| `paths.modules` | `/usr/lib/onebuilder/modules` | `$HOME/.local/lib/onebuilder/modules` |
| `paths.state` | `/var/lib/onebuilder` | `$HOME/.local/state/onebuilder` |

Relative paths in the config (`log.dir`, `paths.*`, `source.dir`,
`source.ssh_key`, `notify.config`) are resolved against the directory of
the config file. `onebuilder paths` prints where everything is:

```console
$ onebuilder paths
name     myapp
config   /etc/onebuilder/myapp.yaml
state    /var/lib/onebuilder/myapp
clone    /var/lib/onebuilder/myapp/src
log      /var/log/onebuilder/myapp/onebuilder.log
builds   /var/log/onebuilder/myapp/builds
modules  /usr/lib/onebuilder/modules
```

## `source`

onebuilder keeps its own clone of the repository in `source.dir` and is the
only one working in it: before every build the tree is put to exactly the
commit being built, and everything else in it (local changes, untracked and
ignored files) is removed. Never point `source.dir` at a working copy of
your own. onebuilder marks the clone it makes and refuses any other
directory that is not empty, a git repository included.

With `ssh_key`, git is run with `GIT_SSH_COMMAND="ssh -o IdentitiesOnly=yes
-o StrictHostKeyChecking=accept-new -i <key>"`: the key of a host seen for
the first time is accepted and remembered, a changed one is refused.
`timeout` bounds every git command, the first clone too; raise it for a
large repository.

`ref` is fetched on every run; the commit it names is what a run looks at.

## A build

**`dir`** is where the `test` command and the module work, relative to the
root of the repository. It must stay inside the repository.

**`watch`** and **`ignore`** are paths relative to the root of the
repository. A build runs when a path that changed since the last artifact
is covered by `watch` and not by `ignore`:

| Pattern | Covers |
|---|---|
| `services/api/` | everything below that directory |
| `libs` or `go.mod` (no special characters) | that path and everything below it |
| `*.go` | `main.go` in the root; `*` does not cross a `/` |
| `**/*.md` | every `.md` file at any depth |
| `services/*/Dockerfile` | the Dockerfile of every service |
| `**` | everything |

Without `watch` a build watches its `dir`; with `dir: .` that is the whole
repository. Shared code a build depends on must be listed:
`watch: [services/api/, libs/common/]`. A change of the onebuilder config
itself starts nothing; use `--build`.

**`test`** is run by `sh -c` in `dir` after the checkout. A non-zero exit
code or `test_timeout` fails the build before anything is built. Its
environment is onebuilder's own, the build's `env` and:

| Variable | |
|---|---|
| `ONEBUILDER_CONFIG`, `ONEBUILDER_BUILD` | the names of the config and of the build |
| `ONEBUILDER_VERSION` | the version about to be built |
| `ONEBUILDER_REVISION` | the full id of the commit |
| `ONEBUILDER_SOURCE` | the root of the clone |

After the tests the tree is cleaned again, so that nothing they left
(`node_modules`, coverage files, generated code) gets into the artifact.
With **`keep_test_files: true`** the tree is left as the tests left it; use
it when `test` also prepares files for the build.

**`env`** is added to the environment of the tests and of the module
process, so also of `docker build` and of the commands of the `command`
module.

**`fail_attempts`**, **`notify_output`**: see
[How it decides](/how-it-decides#failures) and
[Notifications](/notifications#output-of-a-failed-stage).

## Environment variables

`${VAR}` in `source.url`, in the values of a build's `env` and in every
string of `params` is replaced by the environment variable. A variable that
is not set is a config error that names the variable. `$${VAR}` gives a
literal `${VAR}`; any other `$` is left alone, so a shell command in a param
can use `$VERSION` as it is.

```yaml
source:
  url: "https://x-access-token:${GIT_TOKEN}@github.com/me/myapp.git"
builds:
  - name: api
    module: docker
    params:
      image: "${REGISTRY}/myapp/api"
      build_args:
        NPM_TOKEN: "${NPM_TOKEN}"
```

A config can hold or point to secrets: keep it readable by its owner only
(`chmod 600`). onebuilder never prints `source.url`, `env` or `params`; the
docker module shows the values of `build_args` as `***` in the build log.
What your own commands and Dockerfiles print is theirs: see `notify_output`.
A token in `source.url` is still passed to git on its command line and kept
in the clone's `.git/config`; an `ssh_key` avoids both.
