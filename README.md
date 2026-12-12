# faehigkeiten

*Fähigkeiten* is German for "skills". `faehigkeiten` (short: `fgk`) is a terminal UI and CLI that installs
**agent skills** (folders containing a `SKILL.md`) from skill repositories into a project or globally,
for many coding agents at once, and keeps them up to date.

- **Browse and search** the biggest public skill repositories (Anthropic, OpenAI, Vercel, obra/superpowers, Hugging Face, …), or search all of GitHub via [skills.sh](https://skills.sh).
- **Add any repository**: `owner/repo`, any git URL (GitHub, GitLab, self-hosted, SSH) or a local directory.
- **Install per project or globally** for Claude Code, Codex, GitHub Copilot, Cursor, Gemini CLI, OpenCode, Windsurf, Goose, Kiro, Roo Code, Amp and the cross-agent `.agents/skills` convention.
- **See licenses**: the license of every skill, from its `SKILL.md`, its own license file or its repository's.
- **Track updates** per skill, by **version** (from `SKILL.md` frontmatter), by **content hash** (for skills without a version), or not at all.
- **Work alongside [`npx skills`](https://github.com/vercel-labs/skills)**: its lockfiles are read and kept up to date, so a team can use either tool.
- **Bundle your skills**: save skills from any repositories under a name (e.g. `go-starter`) and install them all into a new project in one step, or share a bundle as a repository with its own skills.

## Install

**macOS / Linux (Homebrew)**

```sh
brew install Joessst-Dev/tap/faehigkeiten
```

**Windows (Scoop)**

```powershell
scoop bucket add joessst https://github.com/Joessst-Dev/scoop-bucket
scoop install faehigkeiten
```

**Linux packages**: `.deb`, `.rpm` and `.apk` files are attached to every [release](https://github.com/Joessst-Dev/faehigkeiten/releases).

**Install script (macOS / Linux)**

```sh
curl -fsSL https://raw.githubusercontent.com/Joessst-Dev/faehigkeiten/main/install.sh | sh
```

**From source**: `go install github.com/Joessst-Dev/faehigkeiten/cmd/faehigkeiten@latest`

## Usage

Run `faehigkeiten` (or `fgk`) without arguments to start the TUI:

- **Browse repositories**: pick a repository, select skills with <kbd>space</kbd>, press <kbd>enter</kbd>;
  press <kbd>v</kbd> on a skill to install an older version and <kbd>l</kbd> to read its license
- **Search skills**: type to search the known repositories; <kbd>tab</kbd> switches to skills.sh; <kbd>ctrl+l</kbd> shows the license of a result;
  <kbd>ctrl+f</kbd> marks a result as a favourite and <kbd>ctrl+o</kbd> shows only favourites
- **Add repository**: any source; it is saved and appears in the repository list
- **Installed skills**: see and remove what is installed in the current target (press <kbd>c</kbd> to change how a skill is tracked, <kbd>i</kbd> to create the lockfile if there is none yet, <kbd>r</kbd> to restore skills that are recorded but *missing* on disk), including skills that were copied by hand or installed with another tool (marked *not managed*; press <kbd>l</kbd> to read a skill's license, <kbd>m</kbd> to manage one, or select several with <kbd>space</kbd>/<kbd>a</kbd> and press <kbd>m</kbd> to manage or <kbd>d</kbd> to delete them together)
- **Check for updates**: select and apply available updates; press <kbd>u</kbd> on a pinned skill to unpin and update it
- **Favourite skills**: the skills you marked as favourites, from every repository; <kbd>enter</kbd> opens a skill's
  repository to install it, <kbd>d</kbd> removes it from the favourites. In the skill lists of a repository and of installed
  skills, <kbd>f</kbd> marks a skill as a favourite (★) and <kbd>F</kbd> shows only favourites
- **Skill bundles**: your named collections of skills (see [Bundles](#bundles)). <kbd>enter</kbd> opens a bundle, which lists its
  skills and installs them all with <kbd>enter</kbd> (<kbd>d</kbd> removes a skill from it); on the list of bundles,
  <kbd>n</kbd> creates one, <kbd>e</kbd> renames it or changes its description, <kbd>d</kbd> deletes it, <kbd>x</kbd>
  exports it to a file and <kbd>i</kbd> imports one from a file or links a [bundle repository](#bundle-repositories)
  (whose skills cannot be removed with <kbd>d</kbd>). Add skills to a bundle with <kbd>b</kbd> on the skills of a
  repository (all selected ones), a version in the version list (installed pinned), a favourite or an installed skill,
  and with <kbd>ctrl+b</kbd> on a search result; <kbd>B</kbd> on the installed skills saves all of them as a bundle
- **Change target**: switch between a project directory and the global scope

The install wizard asks for the target (project or global), the agents, and the tracking mode.

### CLI

Everything is scriptable too:

```sh
fgk init                                                   # create an empty lockfile in the project
fgk init --skills-lock                                     # …and a skills-lock.json for npx skills
fgk install                                                # restore skills missing on disk (fresh clone)
fgk install --frozen                                       # …only if they match the lockfile (CI)
fgk install anthropics/skills --list                     # show skills in a repository
fgk install anthropics/skills pdf docx                    # install into the current project
fgk install obra/superpowers --all -g -a claude-code,codex # install globally for two agents
fgk install ./my-skills my-skill --track hash             # hash-track an unversioned skill
fgk install anthropics/skills pdf --versions              # versions in the history of a skill
fgk install anthropics/skills pdf@1.2.0                   # install (and pin) an older version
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
fgk bundle export go-starter -o go-starter.yaml            # share a bundle…
fgk bundle import go-starter.yaml --name team-go           # …and import it elsewhere
fgk bundle import my-org/go-bundle                         # link a bundle repository
fgk bundle install my-org/go-bundle -p ~/code/new-service  # …or install one without importing it
fgk bundle import my-org/bundles#web                       # one of the bundles of a repository
fgk list --bundle go-starter                               # installed skills that came from a bundle
fgk repo add my-org/skills --ref main
fgk agents                                                 # supported agents and their directories
```

Project-scope commands use the git root of the working directory by default; pass `-p <dir>` for another project or `-g` for the global scope.

## Update tracking

Each installed skill gets an entry in a lockfile:

| Scope   | Lockfile |
|---------|----------|
| project | `<project>/.faehigkeiten.lock.yaml` (commit it with your project) |
| global  | `<user config dir>/faehigkeiten/global.lock.yaml` |

```yaml
version: 1
skills:
  - name: pdf
    source: https://github.com/anthropics/skills
    path: skills/pdf
    ref: main
    commit: 683bc88e56f3e09ba94f7055977f3d3aa499f202
    agents: [claude-code]
    tracking: hash
    hash: sha256:6a01b6dc757b8856d7eba5e9985d8550783f946d7afdf86402ba324b93239fc0
    bundles: [docs]          # bundles it was installed from, if any
    license: Apache-2.0
    license_file: LICENSE
    installed_at: 2026-10-08T18:52:16Z
```

| Mode      | When                     | Update check |
|-----------|--------------------------|--------------|
| `version` | skill declares `version` (or `metadata.version`) in its frontmatter | semantic version of upstream is newer |
| `hash`    | opt-in, mainly for skills without a version | SHA-256 over all files (paths + contents) of the upstream skill differs |
| `none`    | untracked                | never checked |

`fgk init` creates an empty lockfile so it can be committed before any skill is installed. Once a
lockfile exists, it is kept even when its last skill is removed.

### Changing the tracking mode

`fgk track <version|hash|none> <skill...>` (or `--all`, or <kbd>c</kbd> on the TUI's installed skills
screen) changes how installed skills are tracked **without reinstalling them**. The recorded hash of
the installed content is kept, so local edits are still detected, and switching to `hash` keeps the
recorded version, so `version` tracking can be restored later; otherwise the version is read from the
installed `SKILL.md`. If the installed copy has no version, the source is fetched: when upstream
declares one, the skill is tracked from `0.0.0` (as when adopting such a copy), so the upstream version
is offered as an update. Switching an untracked skill to `version` or `hash` takes its current installed
content as the baseline. Pinned skills always use version tracking; unpin them first. With named
skills, nothing changes unless every one of them can switch; with `--all`, skills that cannot switch
(for example to `version` when neither the installed copy nor upstream has one) are skipped and
reported, the others are saved, and the command exits with status 1. The TUI shows modes a skill cannot
switch to greyed out, with the reason.

The lockfile also stores a hash of the installed content of every tracked skill. If you edit an
installed skill, `check` and the TUI flag it as *locally modified*: `fgk update` skips it with a
warning unless you pass `--force`, and the TUI shows a warning and does not preselect it.

### Installing a specific version

The versions of a skill are the values of `version` in the git history of its `SKILL.md`. Each
version maps to the newest commit that still declared it, so fixes made without a version bump are
included. `fgk install <source> <skill> --versions` lists them; `<skill>@<version>` installs one.

Installs at an explicit version are **pinned** (`pinned: true` in the lockfile, with the commit of
that version), even when it is the newest one. `fgk check` still shows when a newer version exists,
but does not count it as an update, and `fgk update` skips pinned skills. Installing a pinned skill
again without a version (from the same ref) keeps it at its pinned version.

Unpin with `fgk update <skill> --unpin`, by installing `<skill>@latest`, by picking *latest
(unpinned)* in the TUI's version list, or with <kbd>u</kbd> on the TUI's update screen.
Local changes are protected as usual: `--unpin` skips modified skills unless you add `--force`, and
the TUI asks before overwriting them.

Listing versions needs the full history of the repository, so faehigkeiten keeps a separate full
clone in its cache for it (and falls back to it when offline); normal installs keep using shallow
clones. Only the skill's own directory is extracted for each pinned version.

### Managing existing skills

Skills that were copied by hand or installed with another tool show up as *not managed*. Adopting
one records it in the lockfile **without changing its files**:

- faehigkeiten looks for a skill with the same name in the known repositories and prefers a source
  whose content is identical to your copy; you can also name the repository yourself.
- The lockfile stores your local version (or `0.0.0` if it has none) or the hash of your local copy,
  so if your copy differs from upstream, the next update check offers the upstream version.
- Skills whose source is unknown can be adopted as *local only*: they are managed (listed and removable
  for all agents) but never checked for updates.
- Several skills can be adopted at once (`fgk adopt --all`, or multi-select in the TUI). A source is
  then only chosen automatically when its content is identical to your copy, so an unrelated skill
  with the same name never overwrites yours on the next update. The TUI lets you pick sources for the
  rest one by one or keep them local only; the CLI skips them and prints the command to adopt each.
- Without `--track`, versioned skills track their version and the others a content hash.

### Working alongside `npx skills`

faehigkeiten reads and writes the lockfiles of the [skills CLI](https://github.com/vercel-labs/skills)
(`npx skills`), so you can switch to fgk without migrating anything, and a team can use both tools in
the same project:

| Scope   | Lockfile of the skills CLI |
|---------|----------------------------|
| project | `<project>/skills-lock.json` |
| global  | `~/.agents/.skill-lock.json` (`$XDG_STATE_HOME/skills/.skill-lock.json` when `XDG_STATE_HOME` is set) |

When that file exists, it is the shared record of which skills are installed and where they come from:

- Skills installed with `npx skills` are managed by fgk right away: `fgk list`, `check`, `update` and
  `remove` work on them. fgk keeps its own lockfile for what only it knows (tracking mode, pins,
  agents, licenses).
- Whatever fgk installs, updates, adopts or removes is written to the skills lockfile too, in the format
  the skills CLI writes: the source (`owner/repo`, a git URL, or a path relative to the project), ref,
  commit, the path of the `SKILL.md`, and the content hash of the skill (`computedHash`) or, globally,
  the git tree hash of its folder. Fields and entries fgk does not use are kept as they are, and the
  file is written under the skills CLI's own `.lock` mutex.
- Changes made with `npx skills` are picked up the next time fgk runs (each fgk entry records a
  fingerprint of the shared entry as `skills_lock`): an update moves fgk's entry to the
  new commit (an fgk pin is dropped, with a note), and a removal removes the skill from fgk too.
- In a project, fgk also installs every skill into `.agents/skills/<name>`. That is the copy the skills
  CLI checks and links agent directories to, so `npx skills install --frozen-lockfile` accepts what fgk
  installed.
- Skills whose source fgk cannot fetch (`well-known` endpoints, direct downloads, npm packages) are listed
  as *skills CLI only* and never changed by fgk; manage them with `npx skills`.
- If the skills lockfile cannot be written (for example while `npx skills` holds its mutex), fgk still
  saves its own lockfile and lists the skills it could not record under `unshared`; the next change, or
  `fgk install` without a source, records them.

If the skill directories are not committed (for example `.agents/skills` is in `.gitignore`), the
skills are *missing* after a fresh clone. `fgk install` without a source restores every missing skill
from either lockfile, at the commit it records; `fgk install --frozen` refuses a skill whose content
differs from the recorded hash, like `npx skills install --frozen-lockfile`.

To start sharing from the fgk side, run `fgk init --skills-lock`: it creates an empty `skills-lock.json`
(or, with `-g`, the global file) and records the skills fgk already manages in it. When someone else
created the file with `npx skills`, skills fgk installed before are recorded with fgk's next change, or
right away with `fgk init --skills-lock`.

## Bundles

A bundle is a named collection of skills from any number of repositories, for example the skills you want
in every new Go project. Bundles are stored in your [configuration](#configuration), so they are available in
every project; `fgk bundle install <bundle>` (or <kbd>enter</kbd> on a bundle in the TUI) installs all their
skills with the usual target, agent and tracking choices.

- A skill is installed at the newest version of its branch or tag, unless it was added with a version
  (`skill@1.2.0`, or <kbd>b</kbd> on an older version in the TUI): then it is installed **pinned** at that version.
  Adding the skill again with `@latest` removes the version.
- `fgk bundle add <bundle> --installed` (or <kbd>B</kbd> on the installed skills) adds the skills installed in a
  project; pinned skills keep their version. Skills without a source (local only) cannot be part of a bundle.
- Skills installed from a bundle record it in the lockfile (`bundles: [go-starter]`), which `fgk list` shows in its
  `BUNDLES` column and `fgk list --bundle <bundle>` filters by. Updating or reinstalling a skill from the same
  source keeps it; renaming, changing or deleting a bundle does not change lockfiles or installed skills.
- If some skills of a bundle cannot be fetched, the others are installed and the missing ones are reported;
  the CLI then exits with status 1.
- `fgk bundle export` writes a bundle as YAML (the same fields as in the configuration) to share it; `fgk bundle
  import` reads it back, under another name with `--name`, or replacing a bundle of the same name with `--force`.
  Skills from local directories only work on machines where that directory exists.

### Bundle repositories

To share a bundle with a team, put it in a git repository (or a directory) with a bundle file in its root:
`.bundle.yaml`, `.bundle.yml` or `.bundle.json` (only one of them). It lists skills with the same fields as an
exported bundle, and can include skills of the repository itself:

```text
my-bundle/
├── .bundle.yaml
└── skills/
    └── our-conventions/
        └── SKILL.md
```

```yaml
name: team-go                          # optional: defaults to the repository name, made a valid name (my-bundle)
description: Skills for our Go services
skills:
  - name: our-conventions              # no url: a skill of this repository
    path: skills/our-conventions
  - name: golang-cli
    url: samber/cc-skills-golang       # owner/repo, a git URL or a directory; also accepted as `source`
    path: skills/golang-cli
  - name: golang-testing
    url: https://github.com/samber/cc-skills-golang
    ref: main                          # optional branch or tag
    path: skills/golang-testing
    version: 1.2.0                     # optional: install pinned at this version
```

A bundle file can also define **several bundles**, which share the skills of the repository, in a list under
`bundles` (each with its own `name`, optional `description` and `skills`, and nothing else at the top level):

```yaml
bundles:
  - name: go
    description: Go services
    skills:
      - name: our-conventions
        path: skills/our-conventions
      - name: golang-cli
        url: samber/cc-skills-golang
        path: skills/golang-cli
  - name: web
    skills:
      - name: our-conventions
        path: skills/our-conventions
```

Name one of them as `<repository>#<bundle>`, e.g. `my-org/bundles#web`, wherever a bundle repository is accepted.

- `fgk bundle import <repository>` (or <kbd>i</kbd> on the TUI's bundles screen) **links** the bundle: the
  configuration stores only the repository (and `--ref`), and its skills are read from the bundle file again
  whenever the bundle is shown or installed, so they follow the repository. Change them in the bundle file, not
  with `fgk bundle add` or `rm`; the name and description can still be changed locally. Of a repository with
  several bundles, `import` links all of them under their own names, or only `<repository>#<bundle>` (which
  `--name` can rename); the TUI lets you pick them. The configuration records which one a linked bundle uses
  (`bundle: web`).
- `fgk bundle install <repository>` and `fgk bundle show <repository>` use a bundle repository without importing
  it; with several bundles, name one as `<repository>#<bundle>` (`show` without one lists them). A saved bundle
  of the same name takes precedence; write a directory in the working directory as
  `./my-bundle` unless it has a bundle file.
- Skills of the repository itself come from the same branch or tag as the bundle file, so they have no `ref`.
  Installed, they record the bundle repository as their `source` in the lockfile and are updated like any other
  skill.
- Sources in a bundle file never depend on the working directory. A bundle repository fetched from elsewhere can
  only name `owner/repo` and `https://`, `ssh://` or `git@host:path` URLs, not directories of the machine it is
  installed on. In a bundle directory
  (not a git repository), relative paths are relative to it (`./` or `../` always mean a directory), and absolute
  paths and `file://` URLs are allowed, as they are for a repository given as a `file://` URL.
- `fgk update` updates installed skills as usual; skills added to the bundle file later are installed by
  installing the bundle again. Skills removed from it stay installed.
- `fgk bundle export` writes a linked bundle with its repository (`source`) instead of its skills.

## Licenses

The license of a skill is taken from, in order:

1. the `license` field of its `SKILL.md`, when it names a license (an SPDX identifier such as `MIT`
   or an expression such as `MIT OR Apache-2.0`),
2. a `LICENSE`, `LICENSE.txt`, `LICENSE.md` or `COPYING` file in the skill directory,
3. the same files at the root of its repository.

Well-known license texts (MIT, Apache-2.0, BSD, ISC, MPL, GPL, LGPL, AGPL, Unlicense, CC0, CC-BY) are
recognised and shown by their SPDX identifier; other license files are shown as *custom*. When the
`license` field is a sentence such as `Complete terms in LICENSE.txt` or a file name such as
`LICENSE-MIT`, the file it refers to decides. A license file of another well-known license than the
one the field names is ignored.
Lists show the license in a `LICENSE` column (CLI) or next to the description (TUI); `fgk license`
and <kbd>l</kbd> in the TUI print the full text. The license is recorded in the lockfile at install
time (`no_license: true` for skills without one). Searching for a license name such as `mit` or
`apache` also finds the skills under that license.

## Configuration

`<user config dir>/faehigkeiten/config.yaml` (e.g. `~/.config/faehigkeiten/config.yaml` on Linux,
`~/Library/Application Support/faehigkeiten/config.yaml` on macOS). Edit it by hand or under
**Settings** in the TUI:

```yaml
repos:                       # your own repositories (added via TUI or `fgk repo add`)
  - name: my-org/skills
    url: https://github.com/my-org/skills
    ref: main
default_agents: [claude-code, codex]   # preselected agents (default: detected agents)
agents:                      # override or add agent directories
  my-agent:
    name: My Agent
    project_dir: .my-agent/skills
    global_dir: .my-agent/skills       # relative to your home directory, or absolute
favourites:                  # skills marked with f in the TUI or `fgk fav add`
  - name: pdf
    url: https://github.com/anthropics/skills
    path: skills/pdf
bundles:                     # your skill bundles (`fgk bundle`, or Skill bundles in the TUI)
  - name: go-starter
    description: Skills for new Go projects
    skills:
      - name: golang-cli
        url: https://github.com/samber/cc-skills-golang
        path: skills/golang-cli
      - name: golang-testing
        url: https://github.com/samber/cc-skills-golang
        path: skills/golang-testing
        version: 1.2.0       # optional: install pinned at this version
  - name: team               # linked to a bundle repository (`fgk bundle import`)
    source: https://github.com/my-org/go-bundle
    ref: main                # optional: branch or tag
  - name: frontend
    source: https://github.com/my-org/bundles
    bundle: web              # the bundle it uses, when the bundle file defines several
```

Repositories are cloned shallowly into the user cache directory. `FAEHIGKEITEN_CONFIG_DIR` and
`FAEHIGKEITEN_CACHE_DIR` override these locations.

## Development

```sh
go run ./cmd/faehigkeiten               # start the TUI
go run github.com/onsi/ginkgo/v2/ginkgo -r   # run the Ginkgo test suites
goreleaser release --snapshot --clean   # build all release artifacts locally
```

Releases are built by GoReleaser when a `v*` tag is pushed. The workflow needs a `TAP_GITHUB_TOKEN`
secret with write access to `Joessst-Dev/homebrew-tap` and `Joessst-Dev/scoop-bucket`.

## License

[MIT](LICENSE) © 2026 Joessst-Dev
