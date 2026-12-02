# onebuilder

Builds artifacts from a git repository when what they are made of changed.
You describe the builds of a repository in YAML, cron (or a systemd timer)
runs `onebuilder`, and onebuilder fetches the repository, builds what
changed, publishes it under the next version and tells
[onenotify](https://github.com/alekzonder/onenotify) how it went. Nothing
keeps running in between.

```console
$ onebuilder
BUILT    myapp/api     13  a1b2c3d  (docker, 2m 41s)
SKIP     myapp/worker  7   no changes in watched paths
FAILED   myapp/web         test: exit code 1  (attempt 1 of 3)
         ok   pkg/a
         FAIL: TestLogin (0.02s)

3 builds: 1 built, 1 skipped, 1 failed
$ echo $?
1
```

What arrived through onenotify:

```
🟢 [build-01] BUILT myapp/api 13

artifact: registry.example.com/myapp/api:13
module: docker
revision: a1b2c3d fix login redirect
previous: 12 (9f8e7d6)
took: 2m 41s
```

## How it works

- **A build runs when its paths changed.** Every build lists the paths it is
  made of (`watch`, minus `ignore`). onebuilder compares the commit the last
  artifact was built from with the commit of the branch; a build runs only
  when the difference touches its paths; a build without `watch` runs on
  every new commit. Several builds can come from one repository, and their
  list can be kept in the repository itself (`source.builds_file`).
- **The artifact is the state.** The version and the commit are stored in
  the artifact itself (labels of a docker image). The next version is the
  last one plus one. onebuilder's own directory holds a clone, a lock and a
  small memory of failures, and can be deleted at any time.
- **Tests first.** A build can name a `test` command; when it fails nothing
  is built.
- **A broken commit does not nag.** A commit whose build failed is tried
  `fail_attempts` times, then left alone until there is a new commit. You
  hear about the first failure and about giving up, not about every run.
- **Modules build, onebuilder decides.** A kind of artifact is a module, a
  separate executable `onebuilder-<name>`: `docker` for images, `command`
  for everything else (an archive, a package, an upload). A module reports
  what is published and builds the version it is told to build; whether to
  build is decided by onebuilder.
- **One run at a time.** A config is locked while a run works on it; a
  second run skips it.

## Quick start

```sh
# 1. install the latest onebuilder and the bundled modules
curl -fsSL https://raw.githubusercontent.com/alekzonder/onebuilder/main/install.sh | sh

# 2. write a config: one file per repository
mkdir -p /etc/onebuilder && cat > /etc/onebuilder/myapp.yaml <<'YAML'
name: myapp
source:
  url: git@github.com:me/myapp.git
  ref: main
builds:
  - name: api
    module: docker
    dir: services/api
    watch: [services/api/, libs/common/]
    test: make test
    params:
      image: registry.example.com/myapp/api
YAML

# 3. check it, see what a run would do, then run
onebuilder validate
onebuilder --dry-run
onebuilder

# 4. schedule it
cp examples/systemd/onebuilder*.service examples/systemd/onebuilder*.timer /etc/systemd/system/
systemctl enable --now onebuilder.timer onebuilder-logrotate.timer
```

The host needs `git`; for the docker module `docker` with access to the
daemon and a login to the registry (`docker login`); for notifications
`onenotify`.

## Documentation

| | |
|---|---|
| [Getting started](https://alekzonder.github.io/onebuilder/getting-started) | install, first config, cron and systemd |
| [Configuration](https://alekzonder.github.io/onebuilder/configuration) | every config key, defaults, `${VAR}` |
| [How it decides](https://alekzonder.github.io/onebuilder/how-it-decides) | when a build runs, versions, state, failures, blocked builds |
| [Notifications](https://alekzonder.github.io/onebuilder/notifications) | what is sent through onenotify and when |
| [Output and exit codes](https://alekzonder.github.io/onebuilder/output-and-exit-codes) | text and JSON output, exit codes, logs |
| Modules | [docker](https://alekzonder.github.io/onebuilder/modules/docker), [command](https://alekzonder.github.io/onebuilder/modules/command) |
| [Module protocol](https://alekzonder.github.io/onebuilder/module-protocol) | write your own module, in any language |
| [Development](https://alekzonder.github.io/onebuilder/development) | build, test, release |

`onebuilder --help` and `onebuilder <command> --help` describe every command and flag.

## Build from source

```sh
make build     # dist/onebuilder and dist/modules/onebuilder-{docker,command}
make check     # gofmt, go vet, golangci-lint (cyclomatic complexity <= 25), tests
```
