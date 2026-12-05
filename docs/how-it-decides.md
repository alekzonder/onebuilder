---
title: How it decides
---

## One run

For every config, in the order of the file names:

1. **Lock.** The config's lock is taken. If another run holds it, the config
   is skipped (`LOCKED`); `--wait 10m` waits instead.
2. **Fetch.** `source.ref` is fetched into onebuilder's clone. The commit it
   names is the revision of this run.
3. **Builds.** With `source.builds_file` the builds are read from that file
   of the fetched commit; see
   [Builds in the repository](/configuration#builds-in-the-repository).
4. For every enabled build, in the order of the config:
   1. **Gave up?** If this revision already failed `fail_attempts` times,
      the build is skipped (`GAVE UP`).
   2. **Nothing to do?** If an earlier run found nothing to do at this
      revision, the build is skipped without asking its module.
   3. **Current artifact.** The module is asked for the last published
      artifact: its version and the commit it was built from.
   4. **Decision.** See below.
   5. **Checkout** of exactly the revision, into a clean tree.
   6. **Test**, if the build has a `test` command. Then the tree is cleaned
      again.
   7. **Build.** The module builds and publishes the next version.
   8. **Notification** of the outcome.

A build that fails does not stop the others.

## When a build runs

| The last artifact | |
|---|---|
| does not exist | build: `no artifact yet` |
| has no commit recorded | build: `the artifact has no revision` |
| was built from this very commit | skip: `already built from a1b2c3d`; `already built from a1b2c3d (modified tree)` when that artifact was built from a tree with uncommitted changes |
| was built from a commit that is not in the repository any more (history was rewritten) | build |
| was built from an older commit, and a path covered by `watch` and not by `ignore` changed since | build: `changed: services/api/main.go and 2 more` |
| was built from an older commit, and the builds file of the repository (`source.builds_file`) changed since | build: `changed: .onebuilder.yaml` |
| was built from an older commit, and nothing watched changed | skip: `no changes in watched paths`; `no changes in watched paths (modified tree)` when that artifact was built from a modified tree |

A build without `watch` watches everything: it runs on every new commit
that changes a path its `ignore` does not cover.

A file that was moved counts as removed in one place and added in another,
so moving a file out of a watched directory is a change.

`onebuilder --dry-run` shows the decisions without building. `onebuilder
status` does the same and always asks the modules.

`--build <name>` runs a build without these checks: whatever changed,
whatever failed before. `--rebuild` does that for every enabled build of the
configs of the run; a build with `enabled: false` runs only when `--build`
names it. The two flags cannot be combined.

`--no-test` skips the `test` command of the builds named by `--build`; it
needs `--build` and is an error without it. The build log says `# test:
skipped (--no-test)`, the result of the build has `"tests": "skipped"`, and
the notification has the line `tests: skipped (--no-test)`. A build without a
`test` command skipped nothing and carries no mark.

## Builds from a directory

`--from <dir>` builds the builds named by `--build` from a git working tree
on disk instead of onebuilder's clone. It needs `--build`, works on one
config at a time and cannot be combined with `--rebuild`, `--retry` or
`--dry-run`; `--no-test` is allowed.

- `<dir>` must be the root of a git working tree; anything else is an error
  that names the root (exit code `2`).
- The revision of the run is the `HEAD` of the directory, with the subject
  of that commit. The tree is `modified` when `git status --porcelain
  --untracked-files=normal` is not empty: a changed or staged file, or an
  untracked file that is not ignored (whatever `status.showUntrackedFiles`
  says). `source.ref` is not used: the branch of the directory is not
  checked.
- With `source.builds_file` the builds are read from that file in the
  directory as it is on disk. A file that is missing or cannot be used is an
  error of the run (exit code `2`): nothing is locked, built or reported.
- The module gets the directory as its source directory. Nothing in the
  directory is changed: git only reads (`rev-parse`, `log`, `status`, with
  `--no-optional-locks`), nothing is checked out or cleaned, before or after
  the tests. The clone is not used.
- The version is the next free one, as always.
- The run takes the same lock as any run of the config; `--wait` works as
  usual.
- The run goes by no state and keeps none: no failure count, no blocked
  mark, no "nothing to do" cache. It touches the lock and `report.json`;
  after each build it published it also removes that build's cache entry
  and its failure memory of the commit just built, so that the next run asks
  the module, also when the runs had given up on that commit. A failure
  remembered for another commit stays.
- Notifications are about the build alone: `BUILT`, or `BUILD FAILED`
  (also when the module cannot read the current artifact). A failure is not
  counted, so its message has no `attempt:` line. `BUILD GAVE UP`, `BLOCKED`,
  `UNBLOCKED` and `BUILDS FILE ...` are not sent.

The next normal run looks at the artifact as usual. While the branch is at
the commit it was built from, the build is skipped: `already built from
a1b2c3d (modified tree)`. A commit that touches the build's paths builds it
from the branch and replaces the manual build. An artifact built from a
commit that is not in the repository (one that was never pushed) is
rebuilt: `revision a1b2c3d of the artifact is not in the repository`.

## Versions

A version is a positive number. The next version is the version of the last
artifact plus one; `1` when there is no artifact or its version is not a
number. onebuilder stores the version nowhere: the module reads it from the
artifact (the docker module from a label of the image the `latest` tag
names).

A version that already exists is never overwritten. When the module finds
the number taken (a build that failed after publishing its tag but before
moving `latest`, or a tag pushed by hand), onebuilder moves on to the next
free number.

## State

Everything onebuilder keeps for a config is in `<paths.state>/<name>/`, and
all of it can be deleted:

| What | For | If it is deleted |
|---|---|---|
| `lock` | one run at a time | created again |
| `src/` (or `source.dir`) | the clone | cloned again |
| `cache/<build>` | the revision at which the build had nothing to do; removed by a build from a directory | the module is asked once more |
| `failed/<build>.json` | the revision that failed, how often, at which stage | a broken commit is tried `fail_attempts` more times |
| `blocked/<build>.json`, `failed/_source.json`, `failed/_builds.json` | since when something is unreachable or the builds file is broken | one more notification about it |
| `report.json` | the outcomes last reported, the reports not delivered yet | one extra or one lost report |

What was built and which version comes next is not there: after `rm -rf
/var/lib/onebuilder/myapp` the next run clones, asks the registry and goes
on where it was.

## Failures

A failed stage (`diff`, `checkout`, `test`, `build`) is counted against the
commit; `diff` is the comparison of the two commits in the clone.
While the count is below `fail_attempts` (3 by default) every run tries the
commit again, because a push can fail for a passing reason. After that the
build gives up on the commit:

```console
$ onebuilder
GAVE UP  myapp/api    test failed 3 times at 9f8e7d6
```

It runs again when there is a new commit, with `onebuilder --retry`, with
`--build` or with `--rebuild`. You are notified about the first failure of a commit and
when the build gives up, not about the attempts in between; a success
clears the count.

## Blocked builds

When a module cannot find out what is published (the registry is down, the
login expired), that says nothing about the commit. The build is `BLOCKED`:
it is not counted as a failure, it never gives up, and every run tries
again. You get one notification when it starts and one when it is over.

```console
$ onebuilder
BLOCKED  myapp/api    current: reading registry.example.com/myapp/api:latest failed: ... connection refused
```

The same goes for a repository that cannot be fetched: `SOURCE FAILED` once,
`SOURCE RECOVERED` once, and no build of that config runs in between. And
for a [builds file in the repository](/configuration#builds-in-the-repository)
that cannot be used: `BUILDS FILE FAILED` once, however many commits keep it
broken, `BUILDS FILE RECOVERED` once.

## The run report

With `report.url` set, a run ends by sending a report to that URL when
something was built or the outcome of a build changed since the last report.
Delivery problems are logged and never change the exit code. See
[Run report](/output-and-exit-codes#run-report).

## The lock

Only one run works on a config at a time: its builds share one clone. A run
that finds the config locked skips it and reports `LOCKED`; its exit code is
still `0`, so a timer that fires during a long build causes no alarm.
`--wait <duration>` waits for the lock instead, which is what you want when
you start a build by hand while the timer's run is in progress.
`onebuilder logrotate` takes the same lock.
