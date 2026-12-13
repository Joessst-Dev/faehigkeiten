# Previewing skills

A skill is a set of instructions, and often scripts, that an agent follows. Before installing one you can
read all of it: its details, every file that installing it copies, and the text of each file.

## What is shown

- The skill's name, description, version and [license](./licenses), and where the files come from: the
  repository with its branch and commit, or the directory of an installed copy.
- Every file the install copies, with its size. That is every regular file in the skill directory except
  `.git`; symbolic links are not copied and not listed. `SKILL.md` comes first. A file whose name contains
  control characters is listed too, its name quoted with escapes (for example `"scripts/\x01run.sh"`) and
  marked as an *unprintable name*, with a warning above the list.
- The text of the files. Control characters and terminal escape sequences, which a file could use to
  change what your terminal shows, are replaced, and tabs are expanded. Binary files (images, archives)
  are listed but not shown, and only the first 1 MiB of a file is shown.

## Which version is shown

The preview shows what installing the skill into the current target gives. When the target has the skill
[pinned](./versions) to an older version from the same source and branch, installing it keeps that pin, so
the preview shows the files of the pinned version and says so. A version chosen in the version list, or a
bundle skill with a version, is shown at that version.

## In the terminal UI

Press <kbd>p</kbd> on a skill of a repository, a version in the version list, a skill of a bundle or an
installed skill, and <kbd>ctrl+p</kbd> on a search result. The preview lists the files on the left and
shows the selected one on the right (on narrow terminals one at a time).

| Key | Action |
|-----|--------|
| <kbd>↑</kbd> / <kbd>↓</kbd> | choose a file (in the file list) or scroll (in the text) |
| <kbd>enter</kbd> / <kbd>tab</kbd> | read the selected file; <kbd>tab</kbd> or <kbd>esc</kbd> goes back to the list |
| <kbd>pgup</kbd> / <kbd>pgdown</kbd> | scroll the text by a page |
| <kbd>[</kbd> / <kbd>]</kbd> | previous / next file while reading |
| <kbd>/</kbd> | filter the files |
| <kbd>i</kbd> | install the skill (opens the install wizard; not for installed skills or bundles) |

From a version in the version list, <kbd>i</kbd> installs that version, as <kbd>enter</kbd> does there.
Elsewhere <kbd>i</kbd> installs as <kbd>enter</kbd> on the skills of a repository does: the target you
pick in the wizard decides whether a pin is kept, even when the preview showed a pinned version of
another target.
A skill of a bundle is shown at the version the bundle installs.

## On the command line

```sh
fgk preview anthropics/skills pdf                          # details, file list and SKILL.md
fgk preview anthropics/skills pdf --all                    # …and every other file
fgk preview anthropics/skills pdf --file scripts/fill.py   # one file only
fgk preview anthropics/skills pdf@1.2.0                    # an older version
fgk preview anthropics/skills pdf@latest                   # the newest version, even if pinned here
fgk preview pdf                                            # the installed copy
```

With a source, the [scope flags](../reference/cli#scope-flags) choose the target whose pin is kept, and
the source is fetched first, as `fgk install` does. The terminal UI shows the checkout of the repository
screen it was opened from; <kbd>r</kbd> there fetches it again.

If the lockfile of the target cannot be read, `fgk preview` fails as `fgk install` would, and the terminal
UI shows a warning that pins are not taken into account.

See [`fgk preview`](../reference/cli#preview) for all flags.
