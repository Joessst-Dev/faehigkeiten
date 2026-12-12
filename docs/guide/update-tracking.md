# Update tracking

Each installed skill gets an entry in a [lockfile](../reference/lockfile): `.faehigkeiten.lock.yaml` in
the project (commit it with your project), or `global.lock.yaml` in the configuration directory for the
global scope. The entry records where the skill came from and how it is checked for updates.

## Tracking modes

| Mode      | When                     | Update check |
|-----------|--------------------------|--------------|
| `version` | skill declares `version` (or `metadata.version`) in its frontmatter | semantic version of upstream is newer |
| `hash`    | opt-in, mainly for skills without a version | SHA-256 over all files (paths + contents) of the upstream skill differs |
| `none`    | untracked                | never checked |

Pick the mode in the install wizard, or with `--track` / `-t`:

```sh
fgk install ./my-skills my-skill --track hash
```

`fgk check` lists the available updates (`--exit-code` makes it exit with status 10 when there are
any, for CI), and `fgk update` applies them, or **Check for updates** in the TUI.

## Creating the lockfile

`fgk init` creates an empty lockfile so it can be committed before any skill is installed (<kbd>i</kbd>
on the TUI's installed skills screen does the same). Once a lockfile exists, it is kept even when its
last skill is removed.

## Changing the tracking mode

`fgk track <version|hash|none> <skill...>` (or `--all`, or <kbd>c</kbd> on the TUI's installed skills
screen) changes how installed skills are tracked **without reinstalling them**:

```sh
fgk track hash pdf          # switch a skill to hash tracking
fgk track version --all     # …or every installed skill that has a version
```

- The recorded hash of the installed content is kept, so local edits are still detected.
- Switching to `hash` keeps the recorded version, so `version` tracking can be restored later; otherwise
  the version is read from the installed `SKILL.md`.
- If the installed copy has no version, the source is fetched: when upstream declares one, the skill is
  tracked from `0.0.0` (as when [adopting](./existing-skills) such a copy), so the upstream version is
  offered as an update.
- Switching an untracked skill to `version` or `hash` takes its current installed content as the
  baseline.
- [Pinned](./versions) skills always use version tracking; unpin them first.
- With named skills, nothing changes unless every one of them can switch. With `--all`, skills that
  cannot switch (for example to `version` when neither the installed copy nor upstream has one) are
  skipped and reported, the others are saved, and the command exits with status 1.

The TUI shows modes a skill cannot switch to greyed out, with the reason.

## Local modifications

The lockfile also stores a hash of the installed content of every tracked skill. If you edit an
installed skill, `check` and the TUI flag it as *locally modified*: `fgk update` skips it with a warning
unless you pass `--force`, and the TUI shows a warning and does not preselect it.
