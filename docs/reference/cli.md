# CLI commands

`faehigkeiten` (or `fgk`) without arguments starts the [terminal UI](../guide/tui). Everything is
scriptable too; `fgk <command> --help` prints the help of a command.

## Overview

```sh
fgk init                                                   # create an empty lockfile in the project
fgk init --skills-lock                                     # …and a skills-lock.json for npx skills
fgk install                                                # restore skills missing on disk (fresh clone)
fgk install --frozen                                       # …only if they match the lockfile (CI)
fgk install anthropics/skills --list                       # show skills in a repository
fgk preview anthropics/skills pdf --all                    # read a skill and all its files first
fgk install anthropics/skills pdf docx                     # install into the current project
fgk install obra/superpowers --all -g -a claude-code,codex # install globally for two agents
fgk install ./my-skills my-skill --track hash              # hash-track an unversioned skill
fgk install anthropics/skills pdf --versions               # versions in the history of a skill
fgk install anthropics/skills pdf@1.2.0                    # install (and pin) an older version
fgk list                                                   # installed skills
fgk license pdf                                            # license of an installed skill
fgk license anthropics/skills pdf                          # …or of a skill in a repository
fgk check --exit-code                                      # exit 10 if updates are available, 1 on errors (CI)
fgk update                                                 # apply all available updates
fgk update --force                                         # …including skills you edited locally
fgk update pdf --unpin                                     # unpin a skill and update it
fgk remove pdf
fgk track hash pdf                                         # switch a skill to hash tracking
fgk track version --all                                    # …or every installed skill that has a version
fgk adopt golang-cli                                       # manage a skill installed by hand or another tool
fgk adopt my-skill --from my-org/skills --track hash       # …from an explicit source
fgk adopt --all                                            # manage every unmanaged skill in the target
fgk search golang                                          # search known repositories
fgk search --remote terraform                              # search skills.sh
fgk fav add anthropics/skills pdf docx                     # mark skills as favourites
fgk fav ls                                                 # list favourites
fgk fav rm anthropics/skills docx
fgk search --favourites pdf                                # only favourites (also: list, install --list)
fgk bundle add go-starter samber/cc-skills-golang golang-cli golang-testing@1.2.0  # add skills to a bundle
fgk bundle add go-starter --installed                      # …or the skills installed in this project
fgk bundle show go-starter                                 # skills of a bundle (also: bundle ls)
fgk bundle install go-starter -p ~/code/new-service        # install every skill of the bundle
fgk bundle rm go-starter golang-testing                    # remove a skill from the bundle
fgk bundle create go-svc --extends go-starter              # a bundle that inherits the skills of another
fgk bundle exclude go-svc golang-testing                   # …without one of them
fgk bundle export go-starter -o go-starter.yaml            # share a bundle…
fgk bundle import go-starter.yaml --name team-go           # …and import it elsewhere
fgk bundle import my-org/go-bundle                         # link a bundle repository
fgk bundle install my-org/go-bundle -p ~/code/new-service  # …or install one without importing it
fgk bundle import my-org/bundles#web                       # one of the bundles of a repository
fgk bundle repo init team-bundle                           # write a bundle repository of your own
fgk list --bundle go-starter                               # installed skills that came from a bundle
fgk repo add my-org/skills --ref main
fgk agents                                                 # supported agents and their directories
```

## Scope flags

Commands that work on installed skills take the scope flags. Project-scope commands use the git root of
the working directory by default.

| Flag | Meaning |
|------|---------|
| `-p`, `--project <dir>` | project directory (default: git root of the working directory) |
| `-g`, `--global` | use the global (user-wide) scope |

## Sources

Wherever a `<source>` is expected, give `owner/repo` (GitHub), any git URL (`https://…`, `ssh://…`,
`git@host:path`, `file://…`) or a local directory. Skills are selected by name or by path inside the
source. Git sources are cloned shallowly into the [cache](./configuration#cache-and-environment-variables);
local directories are used in place. HTTPS credentials come from your git credential helpers.

A skill is a directory with a `SKILL.md`. When its frontmatter is not valid YAML, most often because a
`description` contains an unquoted `: `, it is read again with the values YAML rejects quoted, as Claude Code reads it;
installing such a skill prints a warning that other agents may skip it. A `SKILL.md` that cannot be read
even then is reported with its file and the parse error wherever the skill is named, for example
`skipping setup: skills/setup/SKILL.md in owner/repo has invalid frontmatter: yaml: line 2: …`, and
`install --list` and `install --all` name it as skipped on standard error.

## Exit status

| Status | Meaning |
|--------|---------|
| `0` | success |
| `1` | an error, or some skills could not be checked, updated, installed or switched |
| `10` | `fgk check --exit-code` found available updates |

## init

```sh
fgk init [--skills-lock] [-p <dir> | -g]
```

Create an empty [lockfile](./lockfile) in the project (or the global scope with `--global`), so it can be
committed before any skill is installed. Once created, the lockfile is kept even when its last skill is
removed.

| Flag | Meaning |
|------|---------|
| `--skills-lock` | also create the lockfile of the skills CLI (`npx skills`) and keep it in step (see [Working alongside npx skills](../guide/npx-skills)) |

## install

```sh
fgk install [<source> [skill[@version]...]] [flags]
```

Install skills from a source. Select skills by name or path, or use `--all`. Append `@version` to install
an older version from the history of its `SKILL.md`; such installs are [pinned](../guide/versions).
`@latest` installs the newest version and removes the pin. `--all` skips skills whose `SKILL.md` cannot be
parsed (see [Sources](#sources)) with a warning and still succeeds; naming such a skill is an error.

Without a source, `install` restores the skills of the lockfiles that have no copy on disk, e.g. after
cloning a project whose skill directories are not committed: each one is fetched at its recorded commit
for its agents.

| Flag | Meaning |
|------|---------|
| `-a`, `--agent <ids>` | target agents, comma separated (see [Agents](./agents)) |
| `-t`, `--track <mode>` | tracking mode: `version`, `hash` or `none` (see [Update tracking](../guide/update-tracking)) |
| `--ref <ref>` | branch or tag to install from |
| `--all` | install every skill in the source |
| `-f`, `--force` | overwrite existing skill directories |
| `-l`, `--list` | list skills in the source without installing |
| `--favourites` | with `--list`, only show favourite skills |
| `--versions` | list the versions of a skill without installing |
| `--frozen` | without a source, fail instead of restoring skills that differ from the lockfile |

Plus the [scope flags](#scope-flags).

## list

```sh
fgk list [--favourites] [--bundle <bundle>]   # alias: ls
```

List installed skills, including *not managed* ones (see [Managing existing skills](../guide/existing-skills))
and *skills CLI only* ones (see [Working alongside npx skills](../guide/npx-skills)).

| Flag | Meaning |
|------|---------|
| `--favourites` | only show favourite skills |
| `--bundle <bundle>` | only show skills installed from this bundle |

Plus the [scope flags](#scope-flags).

## license

```sh
fgk license [source] <skill> [--ref <ref>]
```

Print the [license](../guide/licenses) of an installed skill, or with a source, of a skill in that
source. Takes the [scope flags](#scope-flags) and `--ref` (branch or tag of the source).

## preview

```sh
fgk preview [source] <skill[@version]> [--all | --file <path>] [--ref <ref>]
```

[Preview](../guide/preview) a skill before installing it: print its name, description, version, license
and origin, the files installing it copies with their sizes, and the text of its `SKILL.md`. Control
characters and escape sequences are replaced; binary files are not printed. Like `install`, it fetches the
source and its history first, so it shows what installing it now copies.

| Flag | Meaning |
|------|---------|
| `--all` | print the text of every file, each under a `==> path <==` header |
| `--file <path>` | print only this file (a path from the file list); fails for binary files |
| `--ref <ref>` | branch or tag of the source |

`skill@version` previews an older version from the history of the skill, `skill@latest` the newest one.
Without a version, a skill the target has pinned is shown at its pinned version, as installing it keeps
the pin, with a note on stderr. Without a source, the installed copy of a skill is shown. Both take the
[scope flags](#scope-flags). File names with control characters are printed quoted and marked
*unprintable name*.

## check

```sh
fgk check [--exit-code]
```

Check tracked skills for updates. Skills whose installed files were edited locally are flagged, because
updating them overwrites those edits. Exits with status 1 if any skill could not be checked.

| Flag | Meaning |
|------|---------|
| `--exit-code` | exit with status 10 when updates are available |

Plus the [scope flags](#scope-flags).

## update

```sh
fgk update [skill...] [--force] [--unpin]
```

Update tracked skills (all with available updates by default). Skills whose installed files were edited
locally are skipped with a warning unless `--force` is given, which overwrites the edits. Pinned skills
are skipped. Exits with status 1 if any skill could not be checked or updated.

| Flag | Meaning |
|------|---------|
| `-f`, `--force` | also update skills with local changes, overwriting them |
| `--unpin` | unpin the named skills and update them to the latest version |

Plus the [scope flags](#scope-flags).

## remove

```sh
fgk remove <skill...>   # aliases: rm, uninstall
```

Remove installed skills from all their agents. Takes the [scope flags](#scope-flags).

## track

```sh
fgk track <version|hash|none> [skill...] [--all]
```

Change the tracking mode of installed skills without reinstalling them. See
[Changing the tracking mode](../guide/update-tracking#changing-the-tracking-mode) for the rules.

| Flag | Meaning |
|------|---------|
| `--all` | change every installed skill |

Plus the [scope flags](#scope-flags).

## adopt

```sh
fgk adopt <skill...> [flags]
fgk adopt --all
```

Record skills found in agent directories (shown as *not managed* by `fgk list`) in the lockfile, so they
can be tracked for updates. The files are left untouched. See
[Managing existing skills](../guide/existing-skills).

| Flag | Meaning |
|------|---------|
| `--from <source>` | source repository (`owner/repo`, git URL or local directory) |
| `--ref <ref>` | branch or tag of the source |
| `--path <path>` | path of the skill inside the source (default: found by name) |
| `-t`, `--track <mode>` | `version`, `hash` or `none` (default: `version` if upstream is versioned, `hash` otherwise) |
| `--local` | manage without a source; no update tracking |
| `--all` | adopt every unmanaged skill in the target |

Plus the [scope flags](#scope-flags).

## search

```sh
fgk search <query> [flags]
```

Search skills in the known repositories by name, description and license, or on
[skills.sh](https://skills.sh) with `--remote`.

| Flag | Meaning |
|------|---------|
| `--remote` | search the skills.sh directory instead of known repositories |
| `--favourites` | only show favourite skills |
| `-n`, `--limit <n>` | maximum number of results (default 30) |
| `--refresh` | re-fetch all repositories before searching |

## repo

Manage your own skill repositories, which appear next to the built-in ones (see
[Configuration](./configuration#repositories)).

```sh
fgk repo add <source> [--name <name>] [--ref <ref>]
fgk repo remove <source>
fgk repo list            # known and user-added repositories
```

## favourite

Mark skills as favourites (aliases: `fav`, `favorite`).

```sh
fgk fav add <source> <skill>... [--ref <ref>]
fgk fav remove <source> <skill>...    # alias: rm; by name or path
fgk fav list                          # alias: ls
```

`--favourites` on `fgk list`, `fgk search` and `fgk install --list` shows only favourites.

## bundle

Manage [bundles](../guide/bundles): named collections of skills installed together (alias: `bundles`).
Wherever a bundle is expected, `show`, `install` and `import` also take a
[bundle repository](../guide/bundle-repositories), optionally as `<repository>#<bundle>`.

| Command | Meaning |
|---------|---------|
| `bundle create <bundle> [-d <description>] [--extends <parent>...] [--ref <ref>]` | create an empty bundle; with `--extends` (comma separated or repeated), one that [inherits](../guide/bundles#inheriting-from-other-bundles) the skills of other bundles, `--ref` being the branch or tag of the repositories among them |
| `bundle add <bundle> <source> <skill[@version]>... [--ref <ref>]` | add skills of a source, creating the bundle if needed; `@version` installs that version pinned, `@latest` removes the version |
| `bundle add <bundle> --installed [skill...]` | add skills installed in the target (all without names; takes the [scope flags](#scope-flags)); pinned skills keep their version |
| `bundle remove <bundle> <skill>... [--from <source>]` | remove skills by name or path (alias: `rm`); `--from` picks one when several share a name. Installed copies are left alone. Inherited skills are left out with `exclude` |
| `bundle extend <bundle> <parent>... [--ref <ref>]` | inherit the skills of other bundles: saved bundles by name, or `<repository>[#<bundle>]` (`--ref` for a branch or tag); parents that cannot be read, or that extend the bundle in turn, are refused |
| `bundle unextend <bundle> <parent>...` | stop inheriting from parents |
| `bundle exclude <bundle> <skill>... [--from <source>]` | leave out inherited skills, by name or path |
| `bundle include <bundle> <skill>...` | take back excluded skills |
| `bundle delete <bundle>` | delete a bundle; skills installed from it stay installed. Bundles that extend it are named in a note |
| `bundle rename <bundle> <new-name>` | rename a bundle, also where other bundles extend it; lockfiles keep the name the skills were installed under |
| `bundle describe <bundle> <description>` | set the description (`""` clears it) |
| `bundle list` | list bundles (alias: `ls`), with an `EXTENDS` column when a bundle extends others; `SKILLS` counts a bundle's own skills |
| `bundle show <bundle> [--ref <ref>]` | list the skills of a bundle, inherited ones too (with a `FROM` column) and the ones it excludes; for a repository with several bundles, without `#<bundle>`, list the bundles |
| `bundle install <bundle> [flags]` | install every skill of a bundle; takes `-a`, `-t`, `-f`, `--ref` and the [scope flags](#scope-flags), like `install` |
| `bundle export <bundle> [-o <file>]` | write a bundle as YAML to standard output or a file; a linked bundle is written with its repository |
| `bundle import <file\|repository\|-> [--name <name>] [--ref <ref>] [-f]` | add an exported bundle, or link a bundle repository; `--force` replaces a bundle of the same name |

### bundle repo

Write a [bundle repository](../guide/bundle-repositories#creating-a-bundle-repository): change the
bundle file of the current directory, or of `-C, --dir <dir>`. Commands that change one bundle take
`-b, --bundle <bundle>` when the file lists several.

| Command | Meaning |
|---------|---------|
| `bundle repo init [<dir>] [--name <name>] [-d <description>]` | create `.bundle.yaml` with an empty bundle (named after the directory) and a `skills/` directory |
| `bundle repo skill <name> [-d <description>] [--path <dir>] [--no-add]` | write `skills/<name>/SKILL.md` and add the skill to the bundle |
| `bundle repo add <source> <skill[@version]>... [--ref <ref>]` | add skills of a source; `@version` installs that version pinned, `@latest` removes the version |
| `bundle repo add --local [skill[@version]...]` | add skills of the repository itself; without names, all that the bundle does not list |
| `bundle repo remove <skill>... [--from <source>]` | remove skills by name or path (alias: `rm`) |
| `bundle repo extend <parent>... [--ref <ref>]` | inherit the skills of other bundles: bundles of the same file by name, or `<repository>[#<bundle>]` |
| `bundle repo unextend <parent>...` | stop inheriting from parents |
| `bundle repo exclude <skill>... [--from <source>]` | leave out inherited skills, by name or path |
| `bundle repo include <skill>...` | take back excluded skills |
| `bundle repo create <bundle> [-d <description>]` | add a bundle; a single-bundle file becomes a list of bundles |
| `bundle repo delete <bundle>` | remove a bundle (not the only one, nor one that another bundle of the file extends) |
| `bundle repo rename <bundle> <new-name>` | rename a bundle, also where bundles of the file extend it |
| `bundle repo describe <bundle> <description>` | set the description (`""` clears it) |
| `bundle repo publish <bundle> [--as <name>] [-f] [--link]` | write a saved bundle into the bundle file (creating it if needed); `--force` replaces a bundle of the same name, `--link` links the saved bundle to the repository's `origin`. Saved parents must be bundles of the file, or linked bundles |
| `bundle repo show` | list the bundles and skills of the bundle file, with what they extend and exclude, without fetching (alias: `ls`) |
| `bundle repo check [--offline]` | check the bundle file as others will read it, also the bundles it extends; exits with status 1 on errors |

## agents

```sh
fgk agents
```

List the supported agents and their skill directories, including overrides from the configuration (see
[Agents](./agents)).
