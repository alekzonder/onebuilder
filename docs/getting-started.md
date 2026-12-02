---
title: Getting started
---

## Install

onebuilder is one executable and one executable per module. Every
[release](https://github.com/alekzonder/onebuilder/releases) has them for
linux and macOS on amd64 and arm64, with a `checksums.txt`:

```sh
V=1.0.0 P=linux_amd64        # the version to install; linux_arm64, darwin_amd64, darwin_arm64
URL=https://github.com/alekzonder/onebuilder/releases/download/v$V
cd "$(mktemp -d)"
curl -fsSLO "$URL/checksums.txt"
for f in onebuilder onebuilder-docker onebuilder-command; do curl -fsSLO "$URL/${f}_$P"; done
sha256sum -c --ignore-missing checksums.txt
install -D onebuilder_$P /usr/local/bin/onebuilder
install -D onebuilder-docker_$P /usr/lib/onebuilder/modules/onebuilder-docker
install -D onebuilder-command_$P /usr/lib/onebuilder/modules/onebuilder-command
onebuilder version
onebuilder module list
```

Or build it from the source:

```sh
make build
install -D dist/onebuilder /usr/local/bin/onebuilder
install -D -t /usr/lib/onebuilder/modules dist/modules/*
```

A user other than root keeps modules in `$HOME/.local/lib/onebuilder/modules`
and configs in `$HOME/.config/onebuilder`; see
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
    dir: services/worker
    params:
      image: registry.example.com/myapp/worker
```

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
happens until a commit touches a watched path:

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

## Day to day

```sh
onebuilder status                       # what is published, what is waiting
onebuilder --build myapp/api            # build one build now, whatever changed
onebuilder --retry                      # try again what gave up
onebuilder paths                        # where everything is
tail /var/log/onebuilder/myapp/onebuilder.log
ls /var/log/onebuilder/myapp/builds/    # the full output of every build attempt
```
