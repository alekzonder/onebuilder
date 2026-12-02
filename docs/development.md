# Development

```sh
make build     # dist/onebuilder, dist/modules/onebuilder-{docker,command}
make check     # gofmt, go vet, golangci-lint, tests with the race detector
make test      # only the tests
make help
```

Go 1.26 or newer, and `git` for the tests. `make check` must pass before a
change is finished; `AGENTS.md` has the rules of the repository (commit
style, linear history, no network in tests, cyclomatic complexity at most
25).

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
