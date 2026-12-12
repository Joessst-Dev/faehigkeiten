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
  bundle file, not with `fgk bundle add` or `rm`; the name and description can still be changed locally.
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
