# Previewing skills

A skill is a set of instructions, and often scripts, that an agent follows. Before installing one you can
read all of it: its details, every file that installing it copies, and the text of each file.

## What is shown

- The skill's name, description, version and [license](./licenses), and where the files come from: the
  repository with its branch and commit, or the directory of an installed copy.
- Every file the install copies, with its size. That is every regular file in the skill directory except
  `.git`; symbolic links are not copied and not listed. `SKILL.md` comes first.
- The text of the files. Control characters and terminal escape sequences, which a file could use to
  change what your terminal shows, are replaced, and tabs are expanded. Binary files (images, archives)
  are listed but not shown, and only the first 1 MiB of a file is shown.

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
A skill of a bundle is shown at the version the bundle installs.

## On the command line

```sh
fgk preview anthropics/skills pdf                          # details, file list and SKILL.md
fgk preview anthropics/skills pdf --all                    # …and every other file
fgk preview anthropics/skills pdf --file scripts/fill.py   # one file only
fgk preview anthropics/skills pdf@1.2.0                    # an older version
fgk preview pdf                                            # the installed copy
```

See [`fgk preview`](../reference/cli#preview) for all flags.
