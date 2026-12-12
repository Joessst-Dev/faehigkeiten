# faehigkeiten

[![CI](https://github.com/Joessst-Dev/faehigkeiten/actions/workflows/ci.yml/badge.svg)](https://github.com/Joessst-Dev/faehigkeiten/actions/workflows/ci.yml)
[![Docs](https://img.shields.io/badge/docs-joessst--dev.github.io-3451b2)](https://joessst-dev.github.io/faehigkeiten/)

*Fähigkeiten* is German for "skills". `faehigkeiten` (short: `fgk`) is a terminal UI and CLI that installs
**agent skills** (folders containing a `SKILL.md`) from skill repositories into a project or globally,
for many coding agents at once, and keeps them up to date.

**📖 Documentation: <https://joessst-dev.github.io/faehigkeiten/>**

- **Browse and search** the biggest public skill repositories, or all of GitHub via [skills.sh](https://skills.sh).
- **Add any repository**: `owner/repo`, any git URL or a local directory.
- **Install per project or globally** for Claude Code, Codex, GitHub Copilot, Cursor, Gemini CLI, OpenCode,
  Windsurf, Goose, Kiro, Roo Code, Amp and the cross-agent `.agents/skills` convention.
- **Track updates** by version, by content hash, or not at all; pin older versions.
- **Work alongside [`npx skills`](https://github.com/vercel-labs/skills)**: its lockfiles are read and kept up to date.
- **Bundle your skills** and install them into a new project in one step, or share a bundle as a repository.
- **Preview a skill** and read every file it installs before installing it.
- **See licenses** of every skill.

## Install

```sh
brew install Joessst-Dev/tap/faehigkeiten
```

Scoop, Linux packages, an install script and `go install` are described in
[Installation](https://joessst-dev.github.io/faehigkeiten/guide/installation).

## Quick start

```sh
fgk                                       # start the terminal UI
fgk install anthropics/skills --list      # show the skills in a repository
fgk install anthropics/skills pdf docx    # install two of them into the current project
fgk check                                 # look for updates
fgk update                                # apply them
```

## Documentation

- [Getting started](https://joessst-dev.github.io/faehigkeiten/guide/getting-started)
- [Terminal UI](https://joessst-dev.github.io/faehigkeiten/guide/tui)
- [Update tracking](https://joessst-dev.github.io/faehigkeiten/guide/update-tracking) and
  [versions and pinning](https://joessst-dev.github.io/faehigkeiten/guide/versions)
- [Managing existing skills](https://joessst-dev.github.io/faehigkeiten/guide/existing-skills)
- [Working alongside `npx skills`](https://joessst-dev.github.io/faehigkeiten/guide/npx-skills)
- [Bundles](https://joessst-dev.github.io/faehigkeiten/guide/bundles) and
  [bundle repositories](https://joessst-dev.github.io/faehigkeiten/guide/bundle-repositories)
- [Previewing skills](https://joessst-dev.github.io/faehigkeiten/guide/preview)
- [Licenses](https://joessst-dev.github.io/faehigkeiten/guide/licenses)
- Reference: [CLI commands](https://joessst-dev.github.io/faehigkeiten/reference/cli),
  [lockfile](https://joessst-dev.github.io/faehigkeiten/reference/lockfile),
  [configuration](https://joessst-dev.github.io/faehigkeiten/reference/configuration),
  [agents](https://joessst-dev.github.io/faehigkeiten/reference/agents)
- [Development](https://joessst-dev.github.io/faehigkeiten/development)

The documentation is built from [`docs/`](docs) with VitePress.

## License

[MIT](LICENSE) © 2026 Joessst-Dev
