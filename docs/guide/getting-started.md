# Getting started

*Fähigkeiten* is German for "skills". `faehigkeiten` (short: `fgk`) is a terminal UI and CLI that
installs **agent skills** (folders containing a `SKILL.md`) from skill repositories into a project or
globally, for many coding agents at once, and keeps them up to date.

- **Browse and search** the biggest public skill repositories (Anthropic, OpenAI, Vercel,
  obra/superpowers, Hugging Face, …), or search all of GitHub via [skills.sh](https://skills.sh).
- **Add any repository**: `owner/repo`, any git URL (GitHub, GitLab, self-hosted, SSH) or a local
  directory.
- **Install per project or globally** for Claude Code, Codex, GitHub Copilot, Cursor, Gemini CLI,
  OpenCode, Windsurf, Goose, Kiro, Roo Code, Amp and the cross-agent `.agents/skills` convention
  (see [Agents](../reference/agents)).
- **See licenses**: the license of every skill, from its `SKILL.md`, its own license file or its
  repository's (see [Licenses](./licenses)).
- **Track updates** per skill, by **version** (from `SKILL.md` frontmatter), by **content hash** (for
  skills without a version), or not at all (see [Update tracking](./update-tracking)).
- **Work alongside [`npx skills`](https://github.com/vercel-labs/skills)**: its lockfiles are read and
  kept up to date, so a team can use either tool (see [Working alongside npx skills](./npx-skills)).
- **Bundle your skills**: save skills from any repositories under a name (e.g. `go-starter`) and install
  them all into a new project in one step, or share a bundle as a repository with its own skills (see
  [Bundles](./bundles)).

## Install

```sh
brew install Joessst-Dev/tap/faehigkeiten
```

See [Installation](./installation) for Windows, Linux packages, the install script and building from
source.

## The terminal UI

Run `faehigkeiten` (or `fgk`) without arguments to start the TUI. Pick **Browse repositories**, open a
repository, select skills with <kbd>space</kbd> and press <kbd>enter</kbd>. The install wizard asks for
the target (project or global), the agents, and the tracking mode. The [Terminal UI](./tui) page
describes every screen and key.

## The command line

Everything the TUI does is scriptable too:

```sh
fgk install anthropics/skills --list      # show the skills in a repository
fgk install anthropics/skills pdf docx    # install two of them into the current project
fgk list                                  # what is installed
fgk check                                 # are there updates?
fgk update                                # apply them
```

See the [CLI reference](../reference/cli) for every command and flag.

## Project or global

Skills are installed into a **target**:

- **project** (the default): the skill directories of the agents inside a project, for example
  `.claude/skills`. Project-scope commands use the git root of the working directory; pass
  `-p <dir>` for another project. The project's lockfile, `.faehigkeiten.lock.yaml`, is meant to be
  committed.
- **global**: the agents' skill directories in your home directory, for example `~/.claude/skills`.
  Pass `-g` to any command, or use **Change target** in the TUI.

Every installed skill is recorded in a [lockfile](../reference/lockfile), which is what makes updates,
pinning and restoring after a fresh clone possible.

## Restoring after a fresh clone

If the skill directories of a project are not committed, run `fgk install` without arguments after
cloning: it restores every skill recorded in the lockfile at its recorded commit. `fgk install --frozen`
does the same but refuses skills whose content differs from the lockfile, which is useful in CI. See
[Working alongside npx skills](./npx-skills#restoring-missing-skills).
