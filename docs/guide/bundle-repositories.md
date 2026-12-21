# Bundle repositories

To share a [bundle](./bundles) with a team, put it in a git repository (or a directory) with a bundle file
in its root: `.bundle.yaml`, `.bundle.yml` or `.bundle.json` (only one of them). It lists skills with the
same fields as an exported bundle, and can include skills of the repository itself:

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

## Creating a bundle repository

`fgk bundle repo` writes the bundle file for you. Its commands work on the bundle file of the current
directory, or of the one given with `-C <dir>`. They keep the comments and layout of the file, and never
write a file that others could not read.

```sh
fgk bundle repo init team-bundle -d "Skills for our Go services"  # .bundle.yaml and skills/
cd team-bundle
fgk bundle repo skill our-conventions -d "How we write Go; use when writing Go"
fgk bundle repo add samber/cc-skills-golang golang-cli golang-testing@1.2.0
fgk bundle repo show                                              # what the bundle file lists
fgk bundle repo check                                             # check it as others will read it
git init && git add -A && git commit -m "Add the team bundle"     # …then push it
```

- `init [<dir>]` creates `.bundle.yaml` with one empty bundle, named after the directory unless
  `--name` is given, and a `skills/` directory.
- `skill <name>` writes `skills/<name>/SKILL.md` (or `--path <dir>`) with its name, description and
  version `0.1.0`, and adds it to the bundle (not with `--no-add`). Write the instructions for the agent
  into it.
- `add <source> <skill[@version]>...` adds skills of another repository, like [`fgk bundle
  add`](./bundles): `@version` installs that version pinned, `--ref` picks a branch or tag.
  `add --local [skill...]` adds skills of the repository itself; without names, all that the bundle does
  not list yet, with a warning for each one skipped because its `SKILL.md` cannot be parsed.
- `remove <skill>...` (alias `rm`) takes skills out of a bundle again.

In a git repository, which others clone, skills can only come from `owner/repo` and git URLs (see
[Sources in a bundle file](#sources-in-a-bundle-file)), besides the skills of the repository itself:
adding skills from a directory on your machine is refused. GitHub repositories are written as
`owner/repo`; in a plain directory, other directories are written relative to it.

### Several bundles

`fgk bundle repo create <bundle>` adds another bundle. A file with the skills of a single bundle becomes
a [list of bundles](#several-bundles-in-one-repository) first; bundles linked to the repository without
naming one then have to name one (`<repository>#<bundle>`). With several bundles, the commands that
change one take `-b <bundle>`:

```sh
fgk bundle repo create web -d "Frontend"
fgk bundle repo add -b web --local our-conventions
fgk bundle repo rename web frontend      # links to <repository>#web no longer find it
fgk bundle repo describe frontend ""     # clear the description
fgk bundle repo delete frontend
```

### Bundles that extend others

A bundle of a bundle file can **extend** other bundles, as [saved bundles can](./bundles#inheriting-from-other-bundles):
it inherits their skills, its own skills replace inherited ones with the same source and path, and
`exclude` leaves out inherited skills. Parents are bundles of the same file, by name, or bundles of other
bundle repositories:

```yaml
bundles:
  - name: base
    skills:
      - name: our-conventions
        path: skills/our-conventions
  - name: go
    extends:
      - base                                  # a bundle of this file
      - my-org/shared#go                      # a bundle of another bundle repository
      - {source: my-org/shared, ref: v2, bundle: lint}   # …at a branch or tag
    exclude:
      - golang-testing                        # by name…
      - {name: pdf, url: anthropics/skills, path: skills/pdf}   # …or by source and path
    skills:
      - name: golang-cli
        url: samber/cc-skills-golang
        path: skills/golang-cli
```

Other repositories follow the [rules for sources](#sources-in-a-bundle-file), and are read at their
default branch unless a `ref` is given (not at the branch of the bundle file); name bundles of the same
file by their name. A file whose bundles extend each other in a circle, or name a bundle the file does not
define, is not valid.

An exclusion by name alone leaves out every inherited skill of that name. One with a `path` follows the
rule for skills: without a `url` it means a skill of this repository, so give the `url` to exclude a skill
of another repository by its path.

```sh
fgk bundle repo extend -b go base my-org/shared#go   # add parents
fgk bundle repo exclude -b go golang-testing         # leave out an inherited skill
fgk bundle repo include -b go golang-testing         # …and take it back
fgk bundle repo unextend -b go my-org/shared#go
```

`rename` also renames a bundle where others of the file extend it, and `delete` refuses to delete one
that others extend.

### Publishing a saved bundle

`fgk bundle repo publish <bundle>` writes one of your saved [bundles](./bundles) into the bundle file,
as a new bundle (`--as` names it differently, `--force` replaces the skills of one with the same name).
A directory without a bundle file gets one, so this turns a bundle into a bundle repository in one step:

```sh
fgk bundle repo publish go-starter -C ~/code/team-bundle
fgk bundle repo publish go-starter --link   # …and link the saved bundle to the repository
```

With `--link`, the saved bundle is linked to the repository through its `origin` remote afterwards, so
it follows the bundle file from then on; push the bundle file before installing it.

A saved bundle that extends others is published with its parents: a saved parent must be a bundle of the
file by then (publish it first), or a linked bundle, which is written as its bundle repository.

### Checking a bundle repository

`fgk bundle repo check` reads the bundle file as others will, fetches every source and reports skills
that are not found, pinned versions that are not in their history, and bundles that bundles extend that
cannot be read. It also warns about skills of the repository that no bundle lists, about exclusions that
leave out no inherited skill and, in a git repository, about changes that are not committed, which others
do not get.

A skill whose `SKILL.md` frontmatter cannot be parsed is an error when a bundle lists it and a warning
otherwise. A skill whose frontmatter is not valid YAML but could be read with its values quoted (usually a
`description` with an unquoted `: `) gets a warning: Claude Code reads it, but other agents may skip it, so
quote the value. `--offline` checks only the bundle file, the repository's own skills and the bundles of its
own that its bundles extend. It exits with
status 1 if there are errors, so it can run in CI: [install faehigkeiten](./installation) there and run
`faehigkeiten bundle repo check` in the repository.

## Several bundles in one repository

A bundle file can also define **several bundles**, which share the skills of the repository, in a list
under `bundles` (each with its own `name`, optional `description` and `skills`, and nothing else at the
top level):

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

Name one of them as `<repository>#<bundle>`, e.g. `my-org/bundles#web`, wherever a bundle repository is
accepted.

## Using a bundle repository

```sh
fgk bundle import my-org/go-bundle                         # link a bundle repository
fgk bundle install my-org/go-bundle -p ~/code/new-service  # …or install one without importing it
fgk bundle import my-org/bundles#web                       # one of the bundles of a repository
```

- `fgk bundle import <repository>` (or <kbd>i</kbd> on the TUI's bundles screen) **links** the bundle:
  the configuration stores only the repository (and `--ref`), and its skills are read from the bundle file
  again whenever the bundle is shown or installed, so they follow the repository. Change them in the
  bundle file, not with `fgk bundle add`, `rm`, `extend` or `exclude`; the name and description can still
  be changed locally.
  Of a repository with several bundles, `import` links all of them under their own names, or only
  `<repository>#<bundle>` (which `--name` can rename); the TUI lets you pick them. The configuration
  records which one a linked bundle uses (`bundle: web`).
- `fgk bundle install <repository>` and `fgk bundle show <repository>` use a bundle repository without
  importing it; with several bundles, name one as `<repository>#<bundle>` (`show` without one lists
  them). A saved bundle of the same name takes precedence; write a directory in the working directory as
  `./my-bundle` unless it has a bundle file.
- `fgk bundle export` writes a linked bundle with its repository (`source`) instead of its skills.

## Skills and updates

- Skills of the repository itself come from the same branch or tag as the bundle file, so they have no
  `ref`. Installed, they record the bundle repository as their `source` in the lockfile and are updated
  like any other skill.
- `fgk update` updates installed skills as usual; skills added to the bundle file later are installed by
  installing the bundle again. Skills removed from it stay installed.

## Sources in a bundle file

Sources in a bundle file never depend on the working directory:

- A bundle repository fetched from elsewhere can only name `owner/repo` and `https://`, `ssh://` or
  `git@host:path` URLs, not directories of the machine it is installed on.
- In a bundle directory (not a git repository), relative paths are relative to it (`./` or `../` always
  mean a directory), and absolute paths and `file://` URLs are allowed, as they are for a repository given
  as a `file://` URL.
