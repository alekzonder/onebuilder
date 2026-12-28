---
title: Notifications
---

onebuilder tells [onenotify](https://github.com/alekzonder/onenotify) about
builds, and onenotify delivers to its channels (Telegram, mail, ntfy) with
its own queue and retries. onebuilder calls

```
onenotify [-c <notify.config>] send --title <title> --level <level> --text-file - [--tag <tag>]... [--channel <name>]...
```

with the text on standard input. The host name in front of a title is
added by onenotify.

```yaml
notify:
  enabled: true
  command: onenotify        # a name in PATH or a path
  config: ""                # onenotify's -c
  on: [start, success, failure]
  channels: []              # empty: every enabled channel
  tags: [build]
```

`on: [failure]` sends only failures and recoveries. To receive only build outcomes, set
`on: [success, failure]`. Recoveries
(`BUILD UNBLOCKED`, `SOURCE RECOVERED`, `BUILDS FILE RECOVERED`) belong to `failure`: whoever heard
about the problem hears that it is over.

onebuilder must run as the same user as onenotify, or as one that can write
to its spool.

## What is sent

| When | Level | Title |
|---|---|---|
| the first attempt to build a new commit begins | `info` | `Build started: myapp/api` |
| a version was published | `ok` | `BUILT myapp/api 13` |
| the first failure of a commit | `error` | `BUILD FAILED myapp/api` |
| the last attempt of a commit failed | `error` | `BUILD GAVE UP myapp/api` |
| a module cannot read the current artifact | `error` | `BUILD BLOCKED myapp/api` |
| it can again | `ok` | `BUILD UNBLOCKED myapp/api` |
| the repository cannot be fetched | `error` | `SOURCE FAILED myapp` |
| it can again | `ok` | `SOURCE RECOVERED myapp` |
| the builds file of the repository cannot be used | `error` | `BUILDS FILE FAILED myapp` |
| it can again | `ok` | `BUILDS FILE RECOVERED myapp` |

Attempts between the first failure and giving up are only in the log. With
`fail_attempts: 1` there is one `BUILD FAILED` and no `BUILD GAVE UP`. A
failure of a run asked for with `--retry`, `--build` or `--rebuild` after the build gave
up is told about as `BUILD FAILED`.

Each build selected for a new commit sends its own start message before
checkout. The message includes the short commit ID and its subject. Skipped
builds, forced builds, dry runs, builds from a local directory and retries
after a recorded build failure on the same commit omit the start message.
If the process stops after sending but before recording a result, a later
run can send the start message again. The same can happen if a later
diff failure replaces the recorded build failure for that commit.

### A published version

```
[build-01] BUILT myapp/api 13

artifact: registry.example.com/myapp/api:13
module: docker
revision: a1b2c3d fix login redirect
previous: 12 (9f8e7d6)
took: 2m 41s
```

`revision` is the short commit id and the first line of its message;
`previous` is left out for the first version. A build run with `--no-test`
whose tests were skipped has the line `tests: skipped (--no-test)` right
before `took`.

A [build from a directory](/how-it-decides#builds-from-a-directory) has the
line `source:` with the directory right after `revision`, marked when its
tree held uncommitted changes:

```
revision: a1b2c3d fix login redirect
source: /home/dev/work/myapp (modified tree)
```

### A failure

```
[build-01] BUILD FAILED myapp/api

module: docker
revision: a1b2c3d fix login redirect
stage: test
attempt: 1 of 3
error: exit code 1
output:
ok   pkg/a
FAIL: TestLogin (0.02s)
```

`stage` is `diff`, `checkout`, `test` or `build`; for a build from a
directory also `current`, when the module cannot read the current artifact.
A failure that is not counted, that of a
[build from a directory](/how-it-decides#builds-from-a-directory), has no
`attempt:` line. A `BUILD GAVE UP` message is the
same with the last attempt's number and ends with

```
not retried until a new commit, --retry, --build or --rebuild
```

### Blocked, source

```
[build-01] BUILD BLOCKED myapp/api

module: docker
error: reading registry.example.com/myapp/api:latest failed: ... connection refused
the build is tried again on every run
```

```
[build-01] BUILD UNBLOCKED myapp/api

failed for: 1h 12m (since 2026-12-02 08:11:02 UTC)
```

`SOURCE FAILED` carries `ref:` and `error:`, `SOURCE RECOVERED` the same
`failed for:` line. The url of the repository is never part of a message:
it may carry a token.

### The builds file

With [`source.builds_file`](/configuration#builds-in-the-repository):

```
[build-01] BUILDS FILE FAILED myapp

file: .onebuilder.yaml
revision: a1b2c3d
error: build #2: build "worker": "module" is required
nothing is built until the file is fixed
```

```
[build-01] BUILDS FILE RECOVERED myapp

file: .onebuilder.yaml
failed for: 1h 12m (since 2026-12-02 08:11:02 UTC)
```

The failure is told about once, also when later commits break the file in
another way.

## Output of a failed stage

A failure message ends with the last 30 lines (at most 2000 characters) of
what the failed stage printed: the test command, or the module's build.
Terminal colours are removed. The full output is in the build log, whose
path is in the result (`log_file`) and under `<log.dir>/<name>/builds/`.

Build output can show secrets (a token echoed by a script, a build
argument). A build with

```yaml
    notify_output: false
```

sends failures without the `output:` part.

## When onenotify does not work

A notification never changes the result of a build.

| onenotify | onebuilder |
|---|---|
| exits with `0` | delivered |
| exits with `1` | queued; onenotify delivers with its next run |
| exits with `2`, or cannot be started, or takes longer than 30s | a warning in onebuilder's log; the build result and the exit code stay as they are |

`onebuilder validate` warns when `notify.command` is not installed.
