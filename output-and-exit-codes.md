---
title: Output and exit codes
---

## Exit codes

| Code | Meaning |
|---|---|
| `0` | everything was built, or there was nothing to do. A config another run is working on (`LOCKED`) is not an error |
| `1` | at least one build failed, gave up or is blocked, a repository cannot be fetched, or the builds file of a repository cannot be used |
| `2` | onebuilder could not do its job: bad arguments, a config that cannot be loaded, a missing or incompatible module, params a module does not accept, an interrupted run, a directory of `--from` that is not the root of a git working tree or whose builds file cannot be used. The reason is on stderr. With `source.builds_file` a module or params problem of an enabled build is a problem of the builds file: code `1` |

When one config of several cannot be used, the others still run and the
exit code is `2`.

## Text output

One line per build, then a summary:

```console
$ onebuilder
BUILT    myapp/api     13  a1b2c3d  (docker, 2m 41s)
SKIP     myapp/worker  7   no changes in watched paths
FAILED   myapp/web         test: exit code 1  (attempt 1 of 3)
         ok   pkg/a
         FAIL: TestLogin (0.02s)
GAVE UP  myapp/cron        build failed 3 times at 9f8e7d6
BLOCKED  myapp/img         current: registry is down
LOCKED   other             another run is in progress
FAILED   gone              source: git fetch: ... Could not resolve host

5 builds: 1 built, 1 skipped, 3 failed
```

| Word | Meaning | Then |
|---|---|---|
| `BUILT` | a version was published | the new version, the commit (`(modified tree)` after it when the tree held uncommitted changes), the module, how long it took; `tests skipped` when `--no-test` skipped the tests |
| `SKIP` | nothing to do | the current version, why |
| `FAILED` | a stage failed | the stage and the error, the attempt, the last 5 lines of its output |
| `GAVE UP` | the commit failed `fail_attempts` times and is not tried | which stage, at which commit |
| `BLOCKED` | the module cannot read the current artifact | the error |
| `WOULD BUILD` | with `--dry-run`: the next run builds it | the version it would get, why |
| `LOCKED` | the config is being worked on by another run | |
| `FAILED <config>` with `source:` | the repository cannot be fetched | the error of git |
| `FAILED <config>` with `builds:` | the [builds file of the repository](/configuration#builds-in-the-repository) cannot be used; nothing of the config is built | the file, the commit and the error |

A [build from a directory](/how-it-decides#builds-from-a-directory) with
uncommitted changes is marked after its commit:

```console
$ onebuilder -c /etc/onebuilder/myapp.yaml --build api --from .
BUILT  myapp/api  16  a1b2c3d (modified tree)  (docker, 1m 12s)
```

A build skipped because an earlier run already found nothing to do at this
commit shows no version (`nothing to do at a1b2c3d`): its module is not
asked. `onebuilder status` always asks.

## JSON output

`-o json` prints one document:

```json
{
  "configs": [
    {
      "config": "myapp",
      "revision": "a1b2c3d4e5f6a7b8c9d0a1b2c3d4e5f6a7b8c9d0",
      "builds": [
        {
          "config": "myapp",
          "build": "api",
          "module": "docker",
          "status": "built",
          "version": "13",
          "revision": "a1b2c3d4e5f6a7b8c9d0a1b2c3d4e5f6a7b8c9d0",
          "ref": "registry.example.com/myapp/api:13",
          "reason": "changed: services/api/main.go",
          "duration_ms": 161000,
          "log_file": "/var/log/onebuilder/myapp/builds/20261202T101502Z-api.log"
        }
      ]
    }
  ]
}
```

| Key of a config | |
|---|---|
| `config` | its name |
| `locked` | `true` when another run was in progress; nothing else is set then |
| `revision` | the commit of `source.ref` |
| `source_error` | why the repository could not be fetched; `builds` is empty then |
| `builds_error` | why the builds file of the repository (`source.builds_file`) could not be used at `revision`; `builds` is empty then |
| `builds` | one object per build that was looked at |

| Key of a build | |
|---|---|
| `status` | `built`, `skipped`, `failed`, `gave_up`, `blocked`, `would_build` |
| `version` | `built` and `would_build`: the new version; `skipped`: the current one; otherwise absent |
| `revision` | the commit the run looked at |
| `ref` | `built`: what the module calls the artifact |
| `modified` | `built`: `true` when the tree the build was made from held uncommitted changes, `false` otherwise (always `false` for a build from the repository) |
| `tests` | `built`: `skipped` when [`--no-test`](/how-it-decides#when-a-build-runs) skipped the tests of the build; absent otherwise, also for a build without tests |
| `reason` | why the build ran or did not |
| `stage`, `error` | `failed`, `gave_up`, `blocked`: where and why |
| `output` | `failed`: the last 30 lines of the failed stage |
| `attempt`, `attempts` | `failed`, `gave_up`: which attempt of how many |
| `duration_ms` | how long the build took in this run |
| `log_file` | the full output of the tests and of the module |

## `onebuilder status`

```console
$ onebuilder status
myapp  main at b2c3d4e
  api     pending, next version 14: changed: services/api/main.go
  worker  up to date, version 7: no changes in watched paths
  web     gave up: test failed 3 times at b2c3d4e
  img     blocked: registry is down
```

It fetches and asks the modules like a run, but builds nothing, changes no
state and notifies nobody. `-o json` gives the document above with the
statuses `would_build`, `skipped`, `gave_up`, `blocked`. The exit code is
`1` when a build gave up or is blocked, a repository cannot be fetched or
its builds file cannot be used (`myapp  builds file failed: ...`).

## Run report

With `report.url` set (see [Configuration](/configuration#report)), a run
tells a receiver what became of its builds. The request is one `POST` to the
URL, as written in the config, with these headers:

| Header | Value |
|---|---|
| `Content-Type` | `application/json` |
| `User-Agent` | `onebuilder/<version>` |
| `Authorization` | `Bearer <token>`, only with `report.token_file` |

```json
{
  "format": 1,
  "config": "myapp",
  "revision": "a1b2c3d4e5f60718293a4b5c6d7e8f9012345678",
  "subject": "fix login redirect",
  "source": "repository",
  "complete": true,
  "builds": [
    { "config": "myapp", "build": "api", "module": "docker", "status": "built",
      "version": "15", "revision": "a1b2c3d4e5f60718293a4b5c6d7e8f9012345678",
      "ref": "registry.example.com/myapp/api:15", "duration_ms": 161000,
      "modified": false },
    { "config": "myapp", "build": "web", "module": "docker", "status": "failed",
      "stage": "test", "error": "exit code 1", "attempt": 1, "attempts": 3,
      "duration_ms": 4200 },
    { "config": "myapp", "build": "docs", "module": "docker", "status": "skipped",
      "reason": "no changes in watched paths", "duration_ms": 0 }
  ]
}
```

| Key | |
|---|---|
| `format` | the version of the report format, `1` |
| `config` | the name of the config |
| `revision`, `subject` | the commit the run looked at and the first line of its message |
| `source` | `repository` for a run of the repository, `directory` for a [build from a directory](/how-it-decides#builds-from-a-directory) (`--from`); `revision` and `subject` are then those of the directory's `HEAD` |
| `complete` | `true` when the run looked at every enabled build of the config, `false` with `--build` (and so with `--from`) |
| `builds_error` | only when set: why the builds file of the repository cannot be used at `revision`; `builds` is `[]` then |
| `builds` | one entry per build the run looked at |

An entry of `builds` has the keys of a build in the
[JSON output](#json-output) except `output` and `log_file`: the report never
carries the output of a stage or a path of the machine. Its `status` is
`built`, `skipped`, `failed`, `gave_up` or `blocked`. `modified` is on every
`built` entry, and `"tests": "skipped"` on a build that `--no-test` made
without its tests.

**When a report is made.** After a run of a config, when something was built,
or when the outcome of a build or whether the builds file can be used differs
from the last report that was made. An outcome is one of `ok` (`built` or
`skipped`), `failed`, `gave_up` and `blocked`: a build that goes from `built`
to `skipped`, or from attempt 1 to attempt 2, changes nothing. The last report
counts whether it was delivered or is still waiting, so a receiver that is
down does not cause a new report on every run. A run with `--build` or `--from` compares
and updates only its builds; a run with `--from` sends its report by the same
rules. No report is made with `--dry-run`, by
`onebuilder status`, when the config is locked, and when the repository cannot
be fetched. A run that published a build but ended in an error or was
interrupted makes no report and forgets the outcomes of the last one, so the
next run reports every build again.

**Delivery.** Any `2xx` answer delivers a report; redirects are not followed.
A report that cannot be delivered is kept (at most the 20 newest) and sent
with the next run, oldest first, before the new one; sending stops at the
first failure. Delivery happens at the end of the run, under the lock, and
also in a run that cannot fetch the repository, so a receiver that comes back
gets what it missed. The first failure is logged as a warning
(`run report not delivered`), the following ones at info level, and the
recovery as `run reports delivered again`. The URL and the token are never
logged. A report that cannot be delivered never changes the exit code. The
state is kept in `report.json` (see [How it decides](/how-it-decides#state)).

## Logs

| File | What |
|---|---|
| `<log.dir>/<name>/onebuilder.log` | one line per build and per problem, at `log.level` |
| `<log.dir>/<name>/builds/<UTC time>-<build>.log` | everything the test command and the module printed in one attempt |

Warnings and errors are also printed on stderr, so cron mails them and
systemd puts them into the journal. A state that lasts (a build that gave
up or is blocked, a repository that cannot be fetched, a builds file that
cannot be used) is an error on the
run it starts and an `info` line on the runs after it. `--log-level debug` prints the whole
log on stderr as well.

`onebuilder logrotate` rotates `onebuilder.log` by `log.rotate` and removes
build logs older than `log.rotate.max_age`. Run it once a day.
