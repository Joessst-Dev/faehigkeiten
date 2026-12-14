# Bundles

A bundle is a named collection of skills from any number of repositories, for example the skills you want
in every new Go project. Bundles are stored in your [configuration](../reference/configuration#bundles),
so they are available in every project; `fgk bundle install <bundle>` (or <kbd>enter</kbd> on a bundle in
the TUI) installs all their skills with the usual target, agent and tracking choices.

```sh
fgk bundle add go-starter samber/cc-skills-golang golang-cli golang-testing@1.2.0  # add skills to a bundle
fgk bundle add go-starter --installed                      # …or the skills installed in this project
fgk bundle show go-starter                                 # skills of a bundle (also: bundle ls)
fgk bundle install go-starter -p ~/code/new-service        # install every skill of the bundle
fgk bundle rm go-starter golang-testing                    # remove a skill from the bundle
fgk list --bundle go-starter                               # installed skills that came from a bundle
```

See [Skill bundles](./tui#skill-bundles) for the TUI and [`fgk bundle`](../reference/cli#bundle) for
every subcommand.

## Versions

A skill is installed at the newest version of its branch or tag, unless it was added with a version
(`skill@1.2.0`, or <kbd>b</kbd> on an older version in the TUI): then it is installed
[**pinned**](./versions) at that version. Adding the skill again with `@latest` removes the version.

## Inheriting from other bundles

A bundle can **extend** other bundles and inherit their skills, so a shared base is kept in one place:

```sh
fgk bundle add base samber/cc-skills-golang golang-cli golang-testing
fgk bundle create go-svc --extends base                       # go-svc has every skill of base…
fgk bundle add go-svc samber/cc-skills-golang golang-grpc     # …and skills of its own
fgk bundle add go-svc samber/cc-skills-golang golang-cli@1.2.0  # its own entry wins: pinned here
fgk bundle exclude go-svc golang-testing                      # leave out an inherited skill
fgk bundle show go-svc                                        # FROM says where each skill comes from
```

- A parent is a saved bundle (by name, also a [linked](./bundle-repositories#using-a-bundle-repository)
  one) or a bundle of a [bundle repository](./bundle-repositories), written as `<repository>` or
  `<repository>#<bundle>`; `--ref` picks a branch or tag. `fgk bundle extend <bundle> <parent>...` adds
  parents later, `fgk bundle unextend` removes them, and in the TUI the bundle form has an *extends* field.
- Parents are read whenever the bundle is shown or installed, so changes to them are picked up. A bundle
  can have several parents, which can extend others in turn: their skills come first, in the order of the
  parents, and a skill (the same source and path) listed again by a later parent replaces the earlier one.
  The bundle's **own skills replace inherited ones**, so they can pin another version or branch.
- `fgk bundle exclude <bundle> <skill>...` leaves out inherited skills (by name, or by source and path
  when several have the name), `fgk bundle include` takes them back. `fgk bundle rm` only removes the
  bundle's own skills.
- Bundles cannot extend each other in a circle; `extend` refuses a parent that extends the bundle, and
  showing or installing a bundle whose parents do so reports it.
- Skills installed from a bundle record **only that bundle** in the lockfile, not its parents:
  installing `go-svc` records `bundles: [go-svc]`, so `fgk list --bundle base` does not show them.
- Renaming a bundle also renames it where other bundles extend it. Deleting one that others extend
  leaves them unusable until it is removed from them with `fgk bundle unextend`; `delete` names them.

## Adding installed skills

`fgk bundle add <bundle> --installed` (or <kbd>B</kbd> on the installed skills) adds the skills installed
in a project; pinned skills keep their version. Skills without a source (local only) cannot be part of a
bundle.

## Bundles in the lockfile

Skills installed from a bundle record it in the [lockfile](../reference/lockfile)
(`bundles: [go-starter]`), which `fgk list` shows in its `BUNDLES` column and `fgk list --bundle <bundle>`
filters by. Updating or reinstalling a skill from the same source keeps it; renaming, changing or deleting
a bundle does not change lockfiles or installed skills.

If some skills of a bundle cannot be fetched, the others are installed and the missing ones are reported;
the CLI then exits with status 1.

## Sharing a bundle

`fgk bundle export` writes a bundle as YAML (the same fields as in the configuration) to share it;
`fgk bundle import` reads it back, under another name with `--name`, or replacing a bundle of the same
name with `--force`. Skills from local directories only work on machines where that directory exists,
and parents named by their name are saved bundles of the machine that imports it.

```sh
fgk bundle export go-starter -o go-starter.yaml   # share a bundle…
fgk bundle import go-starter.yaml --name team-go  # …and import it elsewhere
```

To share a bundle with a team and keep it up to date for everyone, put it in a
[bundle repository](./bundle-repositories) instead: `fgk bundle repo publish <bundle> -C <dir>` writes
it into one (see [Publishing a saved bundle](./bundle-repositories#publishing-a-saved-bundle)).
