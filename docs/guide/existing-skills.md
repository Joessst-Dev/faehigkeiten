# Managing existing skills

Skills that were copied by hand or installed with another tool show up as *not managed* in `fgk list`
and on the TUI's installed skills screen. Adopting one records it in the
[lockfile](../reference/lockfile) **without changing its files**:

```sh
fgk adopt golang-cli                                  # manage a skill installed by hand or another tool
fgk adopt my-skill --from my-org/skills --track hash  # …from an explicit source
fgk adopt my-notes --local                            # …without a source (no update tracking)
fgk adopt --all                                       # manage every unmanaged skill in the target
```

In the TUI, press <kbd>m</kbd> on a *not managed* skill, or select several with <kbd>space</kbd> /
<kbd>a</kbd> and press <kbd>m</kbd>.

## How a source is chosen

- faehigkeiten looks for a skill with the same name in the known repositories and prefers a source whose
  content is identical to your copy; you can also name the repository yourself (`--from`, and `--path`
  when the skill is not found by name).
- The lockfile stores your local version (or `0.0.0` if it has none) or the hash of your local copy, so
  if your copy differs from upstream, the next update check offers the upstream version.
- Skills whose source is unknown can be adopted as *local only* (`--local`): they are managed (listed
  and removable for all agents) but never checked for updates.
- Without `--track`, versioned skills track their version and the others a content hash.

## Adopting several skills

Several skills can be adopted at once (`fgk adopt --all`, or multi-select in the TUI). A source is then
only chosen automatically when its content is identical to your copy, so an unrelated skill with the same
name never overwrites yours on the next update. The TUI lets you pick sources for the rest one by one or
keep them local only; the CLI skips them and prints the command to adopt each.
