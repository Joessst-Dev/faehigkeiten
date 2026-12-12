# Versions and pinning

## Listing versions

The versions of a skill are the values of `version` in the git history of its `SKILL.md`. Each version
maps to the newest commit that still declared it, so fixes made without a version bump are included.
`fgk install <source> <skill> --versions` lists them:

```sh
fgk install anthropics/skills pdf --versions   # versions in the history of a skill
```

In the TUI, press <kbd>v</kbd> on a skill of a repository.

## Installing a specific version

`<skill>@<version>` installs one:

```sh
fgk install anthropics/skills pdf@1.2.0        # install (and pin) an older version
```

Installs at an explicit version are **pinned** (`pinned: true` in the [lockfile](../reference/lockfile),
with the commit of that version), even when it is the newest one. `fgk check` still shows when a newer
version exists, but does not count it as an update, and `fgk update` skips pinned skills. Installing a
pinned skill again without a version (from the same ref) keeps it at its pinned version.

## Unpinning

Unpin with any of:

- `fgk update <skill> --unpin`,
- installing `<skill>@latest`,
- picking *latest (unpinned)* in the TUI's version list,
- <kbd>u</kbd> on the TUI's update screen.

Local changes are protected as usual: `--unpin` skips modified skills unless you add `--force`, and the
TUI asks before overwriting them.

## How history is fetched

Listing versions needs the full history of the repository, so faehigkeiten keeps a separate full clone
in its cache for it (and falls back to it when offline); normal installs keep using shallow clones. Only
the skill's own directory is extracted for each pinned version.
