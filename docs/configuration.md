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
  builds_file: ""                    # read the builds from this file of the repository
                                     # instead of "builds" below; see "Builds in the repository"

notify:
  enabled: true
  command: onenotify        # a name in PATH or a path
  config: ""                # passed to onenotify as -c
  on: [start, success, failure]  # what to tell about
  channels: []              # onenotify channels; empty: every enabled one
  tags: [build]             # onenotify tags of every message

report:                     # where the report of a run is sent; see "report"
  url: ""                   # empty: no report. http:// or https://
  token_file: ""            # a file holding a bearer token
  ca_file: ""               # PEM certificates trusted in addition to the system roots
  timeout: 10s              # for one delivery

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
    watch: [services/api/, libs/common/]   # unset: build on every new commit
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
required; `builds` is written either here or, with `source.builds_file`, in
the repository; the values above are the defaults for root. Sizes accept `B`,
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
`source.ssh_key`, `notify.config`, `report.token_file`, `report.ca_file`) are resolved against the directory of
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

## Builds in the repository

The builds can be kept in the repository they are built from, so that a new
service and the build of it arrive with one commit. The config on the host
names the file and holds everything else:

```yaml
# /etc/onebuilder/myapp.yaml
name: myapp
source:
  url: git@github.com:me/myapp.git
  builds_file: .onebuilder.yaml     # relative to the root of the repository
defaults:
  fail_attempts: 3
```

```yaml
# .onebuilder.yaml in the repository
builds:
  - name: api
    module: docker
    dir: services/api
    test: make test
    params:
      image: "${REGISTRY}/myapp/api"
  - name: worker
    module: docker
    dir: services/worker
    params:
      image: "${REGISTRY}/myapp/worker"
```

- It is one or the other: a config with `source.builds_file` must not have
  `builds` of its own.
- The file has one key, `builds`, with builds written exactly as in a
  config. Any other key is an error. An empty file or `builds: []` means
  there is nothing to build.
- `defaults` of the config apply to these builds, and `${VAR}` is replaced
  from the environment onebuilder runs in.
- On every run the file is read from the commit that was just fetched; it
  is never read from an older commit. A build added to the file is built by
  the next run (`no artifact yet`). A build removed from the file is not
  looked at any more; its artifacts stay where they are.
- When the file changed since a build's artifact was built, the build runs,
  whatever its `watch` and `ignore` say: a change of the file rebuilds
  every build of it once.

Whoever can push to the repository decides what runs on the host: which
module, which `test` command, which environment variables go into `params`.
That was already so for the `test` command and the Dockerfile; give the
build host only what such a build may use.

**A file that cannot be used.** The file is missing in the commit, is not
valid YAML, has an unknown key, names a module that is not installed, uses
a `${VAR}` that is not set, or has `params` the module does not accept
(checked for every enabled build, also when `--build` names one build;
a disabled build is checked only by the run whose `--build` names it, and
what is wrong with it, like a name the file does not have, ends that run
with exit code `2`).
Then nothing of the config is built, the run reports
`FAILED myapp  builds: .onebuilder.yaml at a1b2c3d: ...` and exits with `1`.
You are notified once (`BUILDS FILE FAILED`) and once more when a commit
fixes the file (`BUILDS FILE RECOVERED`).

`onebuilder validate` does not fetch, so for such a config it checks only
the config on the host. `onebuilder status` fetches and checks the builds
too, without building anything.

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

Without `watch` a build runs on every new commit, whatever it changed;
`ignore` still applies, so `ignore: ["**/*.md"]` alone means "every commit
that changes more than documentation". To build only when the build's own
directory changes, say so: `watch: [services/api/]`, and list the shared
code the build depends on: `watch: [services/api/, libs/common/]`. A change
of the onebuilder config on the host starts nothing; use `--build` or
`--rebuild`. A change of the
[builds file in the repository](#builds-in-the-repository) starts every
build of it.

### Release manifest

Set `release_manifest: true` on the last build to publish a description
image that lists the exact service images of a full run. It defaults to
`false`. Install onebuilder and its Docker module together (v0.4.0 or
later) and provide Docker Buildx with registry access.

```yaml
builds:
  - name: api
    module: docker
    watch: [api/]
    params: {image: registry.example/p/api, context: api}
  - name: description
    module: docker
    release_manifest: true
    watch: [.onedeploy.yaml, deploy/config.Dockerfile]
    params: {image: registry.example/p/description, dockerfile: deploy/config.Dockerfile}
```

All enabled builds must publish Docker images. The final build must be
enabled and publish `latest`. Reserve its repository for that build,
including Docker Hub aliases. A disabled build can still run through
`--build`, so it must also use a different repository if it pushes.
Use one spelling for each shared image. Reserve numeric tags for versions
and the label `io.onebuilder.release.v1` for the manifest. Include at least
one enabled service build before the final build. Every full
run checks registry digests even when the local cache matches the commit.
Failed, blocked or exhausted builds, modified artifacts and conflicting
versions of a shared image block publication.

The final build runs on first use, when its watched files change, or when
the [list of images](/modules/docker#release-label) changes. A new commit
alone leaves the version alone. The numbered tag is pushed before `latest`.
If the last push fails, the next full run can finish publication even when
all service builds skip. It skips any occupied numbers. The usual
`fail_attempts` and `--retry` rules apply.

A filtered run (`--build`, including `--from`) can build services only.
A dry run never publishes. Use a full `--rebuild` to force a new set.

### Build tests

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

## `report`

With `report.url` set, a run sends a JSON report of its outcome to that URL
with one `POST`. Without it nothing is sent. The format of the report is
described in [Output and exit codes](/output-and-exit-codes#run-report).

| Key | Meaning |
|---|---|
| `url` | where the report is posted. `http://` or `https://` with a host; `${VAR}` is replaced as in `source.url`. It is never logged or printed |
| `token_file` | a file holding a token, sent as `Authorization: Bearer <token>`. The file is read at every delivery, surrounding whitespace is removed, and what is left must be one line, not empty. Keep it readable by its owner only (`chmod 600`) |
| `ca_file` | PEM certificates trusted in addition to the system roots, for a receiver with a private CA |
| `timeout` | how long one delivery may take; positive, default `10s` |

A token is never sent in clear text: with `token_file`, `url` must be
`https://`, or `http://` to `localhost` or a loopback address. `token_file`
and `ca_file` need `url`. Redirects are not followed; any `2xx` answer is a
delivery, every other answer is a failure. `onebuilder validate` warns when
`token_file` or `ca_file` cannot be read (it prints neither the token nor the
URL).

```yaml
report:
  url: https://deploy.example.internal:8443/api/v1/products/myapp/builds/report
  token_file: /etc/onebuilder/report.token
  timeout: 10s
```

## Environment variables

`${VAR}` in `source.url`, in `report.url`, in the values of a build's `env` and in every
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
