# Working alongside `npx skills`

faehigkeiten reads and writes the lockfiles of the [skills CLI](https://github.com/vercel-labs/skills)
(`npx skills`), so you can switch to fgk without migrating anything, and a team can use both tools in
the same project:

| Scope   | Lockfile of the skills CLI |
|---------|----------------------------|
| project | `<project>/skills-lock.json` |
| global  | `~/.agents/.skill-lock.json` (`$XDG_STATE_HOME/skills/.skill-lock.json` when `XDG_STATE_HOME` is set) |

## What is shared

When that file exists, it is the shared record of which skills are installed and where they come from:

- Skills installed with `npx skills` are managed by fgk right away: `fgk list`, `check`, `update` and
  `remove` work on them. fgk keeps its own lockfile for what only it knows (tracking mode, pins, agents,
  licenses).
- Whatever fgk installs, updates, adopts or removes is written to the skills lockfile too, in the format
  the skills CLI writes: the source (`owner/repo`, a git URL, or a path relative to the project), ref,
  commit, the path of the `SKILL.md`, and the content hash of the skill (`computedHash`) or, globally,
  the git tree hash of its folder. Fields and entries fgk does not use are kept as they are, and the file
  is written under the skills CLI's own `.lock` mutex.
- Changes made with `npx skills` are picked up the next time fgk runs (each fgk entry records a
  fingerprint of the shared entry as `skills_lock`): an update moves fgk's entry to the new commit (an
  fgk pin is dropped, with a note), and a removal removes the skill from fgk too.
- In a project, fgk also installs every skill into `.agents/skills/<name>`. That is the copy the skills
  CLI checks and links agent directories to, so `npx skills install --frozen-lockfile` accepts what fgk
  installed.
- Skills whose source fgk cannot fetch (`well-known` endpoints, direct downloads, npm packages) are
  listed as *skills CLI only* and never changed by fgk; manage them with `npx skills`.
- If the skills lockfile cannot be written (for example while `npx skills` holds its mutex), fgk still
  saves its own lockfile and lists the skills it could not record under `unshared`; the next change, or
  `fgk install` without a source, records them.

## Restoring missing skills

If the skill directories are not committed (for example `.agents/skills` is in `.gitignore`), the skills
are *missing* after a fresh clone. `fgk install` without a source restores every missing skill from
either lockfile, at the commit it records; `fgk install --frozen` refuses a skill whose content differs
from the recorded hash, like `npx skills install --frozen-lockfile`.

```sh
fgk install            # restore skills missing on disk (fresh clone)
fgk install --frozen   # …only if they match the lockfile (CI)
```

In the TUI, press <kbd>r</kbd> on the installed skills screen.

## Starting to share from the fgk side

Run `fgk init --skills-lock`: it creates an empty `skills-lock.json` (or, with `-g`, the global file) and
records the skills fgk already manages in it. When someone else created the file with `npx skills`,
skills fgk installed before are recorded with fgk's next change, or right away with
`fgk init --skills-lock`.
