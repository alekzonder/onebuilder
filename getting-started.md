---
title: Getting started
---

## Install

onebuilder is one static executable plus one executable per module.

### With the install script

```sh
curl -fsSL https://raw.githubusercontent.com/alekzonder/onebuilder/main/install.sh | sh
```

The script detects the system and CPU, asks GitHub for the latest release,
verifies every download against the release's `checksums.txt`, and installs
onebuilder together with the bundled modules (`docker`, `command`) of the
same version.

A specific version:

```sh
curl -fsSL https://raw.githubusercontent.com/alekzonder/onebuilder/main/install.sh | sh -s -- --version 0.1.0
```

Every version gets its own directory, and a symlink in a bin directory points
at the chosen one:

| | Linux | macOS |
|---|---|---|
| versions | `/usr/local/lib/onebuilder/versions/<version>/` | `~/.local/share/onebuilder/versions/<version>/` |
| symlink | `/usr/local/bin/onebuilder` | `~/.local/bin/onebuilder` |
| modules | `/usr/lib/onebuilder/modules` | `~/.local/lib/onebuilder/modules` |

On Linux the install is system-wide, and the script calls `sudo` when it is
not run as root. On macOS everything stays in the home directory; if
`~/.local/bin` is not in `PATH`, the script says how to add it.

| Option | Description |
|---|---|
| `--version <v>` | version to install (`0.1.0` or `v0.1.0`); default: the latest release. Also `ONEBUILDER_VERSION` |
| `--root <dir>` | where versions are kept |
| `--bin-dir <dir>` | where the `onebuilder` symlink is created |
| `--modules-dir <dir>` | where the bundled modules go |
| `--no-modules` | install onebuilder only |

Set `GITHUB_TOKEN` if GitHub's rate limit gets in the way.

To upgrade, downgrade or switch back, run the script again. A version that is
already on disk is not downloaded again: the symlink is switched and the
modules of that version are copied into the modules directory. Old versions
are kept until you delete their directories under `versions/`.

The modules directories above are the defaults of `paths.modules`: the Linux
one for root, the macOS one for a regular user. If you run onebuilder on
Linux as a regular user, set `paths.modules: /usr/lib/onebuilder/modules` in
the config, or install with `--modules-dir ~/.local/lib/onebuilder/modules`.

### By hand

Download `onebuilder_<os>_<arch>`, `onebuilder-docker_<os>_<arch>` and
`onebuilder-command_<os>_<arch>` from the
[releases](https://github.com/alekzonder/onebuilder/releases), verify them
against `checksums.txt`, and install them without the suffix:

```sh
sha256sum -c --ignore-missing checksums.txt
install -D onebuilder_linux_amd64 /usr/local/bin/onebuilder
install -D onebuilder-docker_linux_amd64 /usr/lib/onebuilder/modules/onebuilder-docker
install -D onebuilder-command_linux_amd64 /usr/lib/onebuilder/modules/onebuilder-command
onebuilder version
onebuilder module list
```

Or build everything from source: `make build` puts the executable into
`dist/onebuilder` and the modules into `dist/modules/`.

A user other than root keeps configs in `$HOME/.config/onebuilder`; see
[Configuration](/configuration#default-paths).

What the host needs:

| For | Program |
|---|---|
| every config | `git` |
| the `docker` module | `docker`, access to the daemon, `docker login` to the registry |
| notifications | [`onenotify`](https://github.com/alekzonder/onenotify), run by the same user |

onebuilder runs the commands of the config and of the repository (tests,
Dockerfiles, build commands) with its own privileges. Build only
repositories you trust.

## The first config

One file per repository, in `/etc/onebuilder`:

```yaml
# /etc/onebuilder/myapp.yaml
name: myapp
source:
  url: git@github.com:me/myapp.git
  ref: main
builds:
  - name: api
    module: docker
    dir: services/api                      # where the Dockerfile is
    watch: [services/api/, libs/common/]   # build when these change
    test: make test                        # must pass before the build
    params:
      image: registry.example.com/myapp/api
  - name: worker
    module: docker
    dir: services/worker                   # no "watch": build on every new commit
    params:
      image: registry.example.com/myapp/worker
```

The builds can also live in the repository itself, next to the code they
build: see [Builds in the repository](/configuration#builds-in-the-repository).

Check it. Nothing is fetched or built:

```console
$ onebuilder validate
myapp.yaml: ok, 2 builds
```

See what a run would do. The repository is fetched and the registry is
asked, nothing is built:

```console
$ onebuilder --dry-run
WOULD BUILD  myapp/api     1  no artifact yet
WOULD BUILD  myapp/worker  1  no artifact yet

2 builds: 0 built, 0 skipped, 0 failed, 2 would build
```

Run it:

```console
$ onebuilder
BUILT  myapp/api     1  7fdcfe4  (docker, 48s)
BUILT  myapp/worker  1  7fdcfe4  (docker, 31s)

2 builds: 2 built, 0 skipped, 0 failed
```

The registry now has `myapp/api:1` and `myapp/api:latest`, both the same
image, labelled with its version and commit. Run it again and nothing
happens until there is a new commit: one that touches a watched path for
`api`, any commit for `worker`:

```console
$ onebuilder
SKIP  myapp/api       nothing to do at 7fdcfe4
SKIP  myapp/worker    nothing to do at 7fdcfe4

2 builds: 0 built, 2 skipped, 0 failed
```

## A private repository

`source.url` is anything `git clone` takes. For ssh, name a key readable by
the user that runs onebuilder:

```yaml
source:
  url: git@github.com:me/myapp.git
  ssh_key: /etc/onebuilder/keys/myapp
```

For https with a token, keep the token out of the file:

```yaml
source:
  url: "https://x-access-token:${GIT_TOKEN}@github.com/me/myapp.git"
```

`${GIT_TOKEN}` comes from the environment of onebuilder, see
[Configuration](/configuration#environment-variables).

## Schedule it

### systemd

`examples/systemd/` has a oneshot service with a timer that starts a run
five minutes after the last one finished, and a daily `logrotate`:

```sh
cp examples/systemd/onebuilder*.service examples/systemd/onebuilder*.timer /etc/systemd/system/
systemctl daemon-reload
systemctl enable --now onebuilder.timer onebuilder-logrotate.timer
systemctl list-timers 'onebuilder*'
journalctl -u onebuilder.service
```

Secrets go into `/etc/onebuilder/env` (`chmod 600`), which the service
reads as its environment.

### cron

```sh
cp examples/cron/onebuilder /etc/cron.d/onebuilder
```

A run that is still building when the next one starts is not a problem: the
second run finds the config locked, prints `LOCKED` and exits with `0`.

## When the pipeline is broken

When the build cannot wait for a commit (the repository is unreachable, a
fix is not pushed yet), build it from a working tree on the host that has
the config:

```console
$ cd ~/work/myapp
$ onebuilder -c /etc/onebuilder/myapp.yaml --build api --from .
BUILT  myapp/api  16  a1b2c3d (modified tree)  (docker, 1m 12s)

1 build: 1 built, 0 skipped, 0 failed
```

The tree is built as it is on disk, uncommitted changes included, at the
commit of its `HEAD`. It needs what a normal run needs: the config,
`docker` and `docker login` to the registry for the `docker` module. The
directory must be the root of the git working tree. Nothing in it is
changed: nothing is checked out, cleaned or fetched, and the tests run in it
as they are. `--no-test` skips them. Files git ignores (`.env`, build
output) are in the tree the module gets as well, and they do not make it
modified.

A build from a tree with uncommitted changes is marked `(modified tree)`:
in the output, in the `BUILT` notification (`source: <dir> (modified
tree)`), in `onebuilder status` and in the artifact itself (the docker
module labels the image `io.onebuilder.modified=true`). The version is the
next free one, as always.

The next normal run sees the artifact built from `a1b2c3d` and skips the
build while the branch stays at that commit (`already built from a1b2c3d
(modified tree)`). The next commit that touches the build's paths builds it
from the branch and replaces the manual build. A fix that is committed
locally but not pushed is a commit the repository does not have: the next
scheduled run rebuilds the build from the branch, without the fix. Push the
commit, or leave the fix uncommitted until it can be pushed. See
[Builds from a directory](/how-it-decides#builds-from-a-directory).

## Day to day

```sh
onebuilder status                       # what is published, what is waiting
onebuilder --build myapp/api            # build one build now, whatever changed
onebuilder --build myapp/api --no-test  # the same, without its tests
onebuilder --build myapp/api --from .   # build it from this working tree
onebuilder --rebuild                    # build every enabled build now
onebuilder --retry                      # try again what gave up
onebuilder paths                        # where everything is
tail /var/log/onebuilder/myapp/onebuilder.log
ls /var/log/onebuilder/myapp/builds/    # the full output of every build attempt
```
