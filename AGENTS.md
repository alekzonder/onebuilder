# AGENTS.md

Rules for anyone (human or AI agent) changing this repository.

## Commits and merges

- Never add `Co-Authored-By`, `Co-Author`, `Signed-off-by: <AI>` or any similar
  attribution trailer to commit messages.
- Never create merge commits. Integrate branches with rebase only
  ("Rebase and merge" on GitHub, `git rebase` locally). History stays linear.
- Commit message style: `chg: <what changed>` / `fix: <what was fixed>` /
  `docs: <what was documented>`, lower case, imperative.

## Before you finish

- Run `make check`. It must pass: gofmt, `go vet`, `golangci-lint`, tests with
  the race detector.
- Cyclomatic complexity is limited to 25 (`gocyclo` in `.golangci.yml`).
  Do not raise the limit and do not add `//nolint:gocyclo`; split the function.
- New behaviour comes with a test. Tests must not use the network (loopback is
  fine) or write outside `t.TempDir()`. git is tested on local temporary
  repositories; docker and onenotify with fake executables put first in `PATH`.
- User-visible changes (config keys, module params, CLI flags and output, the
  text of notifications, state file formats, the module protocol) must be
  reflected in `docs/`.
- `docs/` is published as a site (Blume). Pages link to each other by site
  route, `[Configuration](/configuration#anchor)`, never by `.md` path; a page
  sets its title in the front matter (`title: ...`) and has no `# ` heading.
  `make docs-build` must pass when `docs/` changes. See "Documentation site"
  in `docs/development.md`.
- Everything the program prints, logs or sends is English.

## Repository map

| Path | What lives there |
|---|---|
| `cmd/onebuilder` | core CLI entrypoint |
| `cmd/onebuilder-<name>` | bundled build modules (`docker`, `command`) |
| `pkg/module` | public SDK and protocol types for module authors |
| `internal/config` | config discovery, loading, defaults, validation, `${VAR}` |
| `internal/source` | the clone: fetch, checkout, diff |
| `internal/plan` | deciding whether to build, `watch`/`ignore`, the next version |
| `internal/state` | the lock, the cache, the failure memory |
| `internal/modules` | module discovery and process execution |
| `internal/runner` | one run: the stages of every build of a config |
| `internal/notify` | notification texts, calling onenotify |
| `internal/runreport` | the run report: its format, the memory of reported outcomes, the queue of undelivered reports, delivery |
| `internal/output` | rendering a run's report, exit code |
| `internal/rotate` | `onebuilder logrotate` |
| `internal/cli` | cobra commands |
| `internal/testmods` | module executables for tests, including a fake one |
| `docs/` | user documentation (Markdown), the Blume site published to https://alekzonder.github.io/onebuilder |
| `install.sh` | installer script (POSIX sh); tested by `internal/installsh` |
| `internal/installsh` | tests of `install.sh` |
| `scripts/` | documentation link check and publishing |
| `.github/workflows/` | CI: `check`, and `release` for tags `v*` |
| `docs/superpowers/` | the design and the implementation plan |

## Design rules that must hold

- A module never decides whether to build, keeps no state and sends no
  notifications. The core decides; a module reports the current artifact and
  builds the version it is told to build.
- The module protocol is versioned (`pkg/module.ProtocolVersion`). A breaking
  change to the JSON exchanged with modules requires a new protocol version.
- The version and the built revision live only in the artifact. Nothing in
  the state directory is needed to compute the next version: the directory
  can be deleted at any time.
- State files are written atomically (temp file + rename).
- A version that is already taken is never reused or overwritten.
- A broken commit does not notify on every run: failures are counted per
  revision, and a build gives up after `fail_attempts`.
