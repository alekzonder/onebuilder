---
title: Development
---

Rules for contributors (commit messages, merges, limits) are in
[AGENTS.md](https://github.com/alekzonder/onebuilder/blob/main/AGENTS.md).
This page is about how to build, test and release.

## Requirements

- Go (the version in `go.mod` or newer), `make`, and `git` for the tests
- network access the first time `make lint` runs: it installs a pinned
  `golangci-lint` into `./bin`
- for the documentation site only: Node.js 22 and npm

## Make targets

| Target | What it does |
|---|---|
| `make build` | builds `dist/onebuilder` and `dist/modules/onebuilder-{docker,command}` |
| `make test` | `go test -race ./...` |
| `make fmt` | formats the code with `gofmt` |
| `make lint` | `golangci-lint`, including cyclomatic complexity (at most 25) |
| `make check` | `fmt-check` + `go vet` + `lint` + `test`; **must pass before a change is done** |
| `make release-assets` | cross-builds release assets and `checksums.txt` into `dist/release/` |
| `make docs-build` | checks documentation links and builds the site into `docs/dist/` |
| `make docs` | builds the site and publishes it to branch `docs` |
| `make clean` | removes `dist/` |

Builds are static (`CGO_ENABLED=0`). The version is injected with
`make build VERSION=1.2.3`; without it the version is `dev`. Every directory
`cmd/onebuilder-<name>` is built as a module.

## Layout

| Path | What lives there |
|---|---|
| `cmd/onebuilder` | the entrypoint of the core |
| `cmd/onebuilder-<name>` | the bundled modules (`docker`, `command`) |
| `pkg/module` | the SDK and the protocol types for module authors |
| `internal/config` | config discovery, loading, defaults, validation, `${VAR}` |
| `internal/source` | the clone: fetch, checkout, diff |
| `internal/plan` | whether to build, `watch`/`ignore`, the next version |
| `internal/state` | the lock, the cache, the failure memory |
| `internal/modules` | finding modules and running them |
| `internal/runner` | one run: the stages of every build of a config |
| `internal/notify` | the texts of notifications, calling onenotify |
| `internal/output` | the report of a run, the exit code |
| `internal/rotate` | `onebuilder logrotate` |
| `internal/cli` | the commands |
| `internal/testmods` | module executables for tests, including a fake one |
| `docs/` | user documentation, built into the site by Blume |
| `install.sh` | the installer |
| `scripts/` | documentation link check and publishing |
| `.github/workflows/` | `check` for every push and pull request, `release` for every tag |

## How things are tested

- **git** on local repositories created in `t.TempDir()`.
- **modules** with `internal/testmods/fakemod`, a real module executable
  whose world is a directory: what is "published", how the next build
  ends, whether a version is taken.
- **docker** with `cmd/onebuilder-docker/testdata/fakedocker.sh`, a `docker`
  put first in `PATH` that keeps a local store and a registry as files.
- **onenotify** with a script first in `PATH` that records how it was
  called.
- The docs: `internal/config/docs_test.go` fails when a config key is
  missing from `docs/configuration.md` or `examples/myapp.yaml`;
  `internal/cli/examples_test.go` loads every example config and checks
  its params against the real modules.

No test touches the network or writes outside `t.TempDir()`.

## Rules the design rests on

- A module never decides whether to build, keeps no state and sends no
  notifications.
- The version and the built commit live only in the artifact. Nothing in
  the state directory is needed to compute the next version.
- A version that is taken is never reused or overwritten.
- State files are written atomically.
- A broken commit does not notify on every run.
- A breaking change of the JSON exchanged with modules needs a new
  `pkg/module.ProtocolVersion`.

## Continuous integration

`.github/workflows/check.yml` runs on every push to `main` and on every pull
request: `make check` and `make build` in one job, `make docs-build` in
another.

## Releasing

Releases are built by GitHub Actions (`.github/workflows/release.yml`) when a
tag `vX.Y.Z` is pushed:

```sh
git tag v1.2.0
git push origin v1.2.0
```

The workflow runs `make check`, then `make release-assets VERSION=1.2.0` and
publishes a GitHub release with:

```
onebuilder_<os>_<arch>
onebuilder-docker_<os>_<arch>
onebuilder-command_<os>_<arch>
checksums.txt
```

for linux and darwin on amd64 and arm64. These names are what `install.sh`
looks for; a module is installed under its name without the suffix.

`install.sh` (POSIX sh) is tested by `internal/installsh` against a local
stand-in for GitHub. Two variables point it at another server:

| Variable | Effect |
|---|---|
| `ONEBUILDER_GITHUB_API` | API base URL instead of `https://api.github.com` |
| `ONEBUILDER_DOWNLOAD_URL` | base URL of release downloads instead of `https://github.com/alekzonder/onebuilder/releases/download` |

A new bundled module is added to `MODULES` in `install.sh`; a test fails
when the list and `cmd/onebuilder-*` differ.

After the release is published, the workflow's `docs` job runs `make docs`,
which publishes the documentation of the tagged commit.

## Documentation site

The pages under `docs/` are published at <https://alekzonder.github.io/onebuilder>
by [Blume](https://useblume.dev). `docs/` is the Blume project and its own
content root:

| Path | What it is |
|---|---|
| `docs/blume.config.ts` | site settings: base `/onebuilder`, excluded folders |
| `docs/package.json`, `docs/package-lock.json` | the pinned Blume version |
| `docs/index.md` | the home page |
| `docs/meta.ts`, `docs/modules/meta.ts` | sidebar order |
| `docs/public/` | static files served at the site root |

Every `.md` page under `docs/` is published, except `docs/superpowers/`
(internal designs and plans) and build folders. To keep a new folder off the
site, add it to `content.exclude` in `docs/blume.config.ts`. A new page is
also listed in `docs/meta.ts` (a module page in `docs/modules/meta.ts`).

**Links between pages use site routes, never `.md` paths:**
`[Configuration](/configuration#default-paths)`, `[docker](/modules/docker)`.
Blume prefixes the base `/onebuilder` itself; it does not rewrite relative
`.md` links, so they would break on the site. `scripts/docs-check-links.sh`
fails the build when one appears. Links from outside the site (README, CLI
messages) use the full URL `https://alekzonder.github.io/onebuilder/<route>`.

**A page's title goes in the front matter, never in a `# ` heading:**

```markdown
---
title: Getting started
---

## Install
```

Blume renders the title above the page itself, so a `# Getting started`
line would show it a second time. Sections start at `##`. The same script
fails the build on a `# ` line outside code blocks.

Preview locally with `cd docs && npm ci && npm run dev`. `make docs-build`
runs the link check, `blume doctor` and `blume build`.

`make docs` (`scripts/publish-docs.sh`) builds the site and commits
`docs/dist` to branch `docs`, creating it on first use. GitHub Pages serves
branch `docs`, path `/`. The release workflow runs it for every tag, so the
site always shows the latest release.
