# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

`faehigkeiten` (`fgk`) is a Go TUI and CLI that installs agent skills (directories containing a
`SKILL.md`) from git repositories or local directories into the skill directories of many coding
agents, and tracks them for updates in a lockfile.

The user documentation is the VitePress site in `docs/`, published to GitHub Pages by
`.github/workflows/docs.yml`. It documents every command, flag, TUI key and lockfile/config field;
update it together with any behaviour change: `docs/reference/cli.md` (commands and flags),
`docs/guide/tui.md` (screens and keys), `docs/reference/lockfile.md` and `configuration.md` (fields),
and the guide page of the feature. New pages need an entry in the sidebar in `docs/.vitepress/config.mts`.
`README.md` is only a short summary that links to the site; change it only for headline features
or installation.

## Commands

```sh
go run ./cmd/faehigkeiten                      # start the TUI (add CLI args to run a command)
go build ./... && go vet ./...
go run github.com/onsi/ginkgo/v2/ginkgo -r     # all test suites (CI adds --race --randomize-all --cover)
go run github.com/onsi/ginkgo/v2/ginkgo ./internal/install           # one package
go run github.com/onsi/ginkgo/v2/ginkgo --focus "adopt" ./internal/cli  # specs whose description matches
golangci-lint run                              # config in .golangci.yml (CI uses v2.14.0)
make check                                     # build, vet, test (-p --race) and lint: the definition of done
make fmt                                       # gofmt + goimports via golangci-lint fmt
go run golang.org/x/vuln/cmd/govulncheck@v1.8.0 ./...
goreleaser release --snapshot --clean --skip=publish   # what the goreleaser-check CI job runs
cd docs && npm ci && npm run dev               # preview the documentation site
cd docs && npm run build                       # build it, as the docs workflow does (fails on dead links)
```

CI (`.github/workflows/ci.yml`) runs vet and tests on Linux, macOS **and Windows**, so paths must
go through `filepath` and tests must not assume `/`-separated paths (use `testutil.FileURL` for
`file://` URLs). The Go toolchain is pinned by `toolchain` in `go.mod`, which CI and releases read;
govulncheck failures on the standard library are fixed by bumping it.

## Architecture

`cmd/faehigkeiten` only calls `internal/cli`. Layers, from the bottom up:

- **`skill`**: discovers skills (`SKILL.md` frontmatter: name, description, `version` or
  `metadata.version`, license), computes content hashes, detects licenses.
- **`source`**: turns `owner/repo`, git URLs and local paths into checkouts. Git sources are shallow
  clones in the cache (`<cache>/repos/<name>-<hash>`), local directories are used in place.
  `history.go` keeps a separate full clone to list a skill's versions from the git history of its
  `SKILL.md`. `auth.go` gets HTTPS credentials from git credential helpers.
- **`agent`**: the supported agents and their project/global skill directories, plus overrides from
  the config.
- **`lock`**: the lockfile (`.faehigkeiten.lock.yaml` per project, `global.lock.yaml` in the config
  dir) and the tracking modes `version`, `hash` and `none`, plus pinning.
- **`skillslock`**: the lockfiles of the skills CLI (`npx skills`): `skills-lock.json` per project and
  `~/.agents/.skill-lock.json` globally, their content and tree hashes, and the `.lock` mutex they are
  written under. `install/shared.go` keeps them in step with the fgk lockfile when they exist.
- **`install`**: an `Installer` for one `Target` (scope + project root) copies a skill into every
  chosen agent's directory and updates the lockfile. It also finds *unmanaged* skills (copied by
  hand) and adopts them, and switches tracking modes without reinstalling.
- **`registry`**: the built-in list of well-known repositories (`registry.yaml`, embedded with
  `go:embed`), merged with user repositories, and a cached search index built in the background by
  `Indexer`. `remote.go` searches skills.sh.
- **`update`**: compares lockfile entries with upstream (by version or hash), detects local
  modifications, and applies updates.
- **`app`**: wires config, agents, sources and registry into one `App` shared by CLI and TUI.
  `resolve.go` finds the source of an unmanaged skill; `retrack.go`, `license.go` and `bundle.go`
  (fetching the skills of a bundle, stored in the config, from their sources) hold logic the CLI and
  TUI share.
- **`cli`** (cobra, `commands.go`) and **`tui`** (Bubble Tea) are two front ends over the same
  `app`/`install`/`update` calls; a feature normally needs both, with the same rules and messages.

### TUI

`tui.Model` holds a **stack of screens** (`screen` interface in `tui.go`: `Init`, `Update`, `View`,
`Title`, `Help`). Screens navigate with the `push`, `replace` and `pop` commands, and a screen that
implements `resumer` refreshes when it becomes visible again. Slow work runs through `async`, which
wraps the result in a `routed` message so it reaches the screen that started it even if the user has
navigated away. All screens share an `env` (app, context, target, terminal size). Screens are
grouped by feature in `screens_*.go`; `picklist.go` is the shared filterable list.

## Code conventions

All Go code follows the `go-conventions` skill (`.claude/skills/go-conventions/SKILL.md`): descriptive
names (short ones only for `ctx`, `err`, `ok`, loop indices, `t`, receivers, and the framework idioms
`cmd *cobra.Command`, `msg tea.Msg`, `cmd tea.Cmd`), at most 2 levels of nesting, functions under 80
lines, at most 2 return values (return a struct named after what it holds instead of a third), and
every spec split into `// given`, `// when` and `// then` blocks. `.golangci.yml` enforces the shape
rules (funlen, gocognit, nestif, revive `max-control-nesting` and `function-result-limit`).

## Tests

- Every package uses Ginkgo v2 + Gomega with a `*_suite_test.go`. Specs are mostly in the external
  `<pkg>_test` package; `export_test.go` files expose internals to them.
- Tests never touch the network or real user state: they set `config.EnvConfigDir`,
  `config.EnvCacheDir` and `HOME` to `GinkgoT().TempDir()` paths, build skill repositories locally
  with `testutil.InitRepo` / `testutil.Commit` / `testutil.SkillMD`, and seed the search index with
  `testutil.SeedIndex` (which marks the built-in repositories as already indexed so they are never
  cloned). skills.sh is faked with an `httptest` server set as `RemoteSearch.BaseURL`
  (`FAEHIGKEITEN_SKILLS_API` does the same for a running binary).
- TUI tests drive `Model.Update` synchronously with the `driver` in `tui_test.go` instead of running
  a Bubble Tea program.

## Skills in this repository

The skills in `.claude/skills/` were installed with faehigkeiten itself and are recorded in
`.faehigkeiten.lock.yaml`. Don't edit them by hand (that marks them as locally modified); change them
with `fgk install` / `fgk update` / `fgk remove`, for example via `go run ./cmd/faehigkeiten update`.
`.claude/settings.local.json` is gitignored for personal settings.
