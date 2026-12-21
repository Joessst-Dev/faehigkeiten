# Terminal UI

Run `faehigkeiten` (or `fgk`) without arguments to start the TUI. The main menu leads to the screens
below; <kbd>esc</kbd> goes back, <kbd>q</kbd> on the main menu or <kbd>ctrl+c</kbd> anywhere quits, and
<kbd>/</kbd> filters most lists. Every screen shows its keys at the bottom.

## Browse repositories

Lists the [built-in repositories](../reference/configuration#repositories) and your own. <kbd>enter</kbd>
opens a repository, <kbd>n</kbd> adds one, <kbd>d</kbd> removes one you added.

In the skills of a repository:

| Key | Action |
|-----|--------|
| <kbd>space</kbd> / <kbd>a</kbd> | select a skill / all skills |
| <kbd>enter</kbd> | install the selected skills (opens the install wizard) |
| <kbd>p</kbd> | [preview](./preview) a skill and read all its files |
| <kbd>v</kbd> | list the versions of a skill, to install an older one ([pinned](./versions)) |
| <kbd>l</kbd> | read the skill's [license](./licenses) |
| <kbd>f</kbd> / <kbd>F</kbd> | mark a skill as a favourite (★) / show only favourites |
| <kbd>b</kbd> | add the selected skills to a [bundle](./bundles) |
| <kbd>r</kbd> | fetch the repository again |

A line above the list names skills that are skipped because their `SKILL.md` frontmatter cannot be parsed
(see [Sources](../reference/cli#sources)).

In the version list, <kbd>enter</kbd> installs a version, <kbd>p</kbd> previews it and <kbd>b</kbd> adds it
to a bundle (installed pinned). *latest (unpinned)* installs the newest version and removes a pin.

## Search skills

Type to search the known repositories by name, description and license.

| Key | Action |
|-----|--------|
| <kbd>enter</kbd> | open the result's repository |
| <kbd>tab</kbd> | switch between the known repositories and [skills.sh](https://skills.sh) |
| <kbd>ctrl+p</kbd> | [preview](./preview) a result and its files |
| <kbd>ctrl+l</kbd> | show the license of a result |
| <kbd>ctrl+f</kbd> / <kbd>ctrl+o</kbd> | mark a result as a favourite / show only favourites |
| <kbd>ctrl+b</kbd> | add a result to a bundle |
| <kbd>ctrl+r</kbd> | rebuild the search index (skills.sh: search again) |

Results from skills.sh cannot be favourites or added to bundles.

## Add repository

Install from any source: `owner/repo`, a git URL or a local directory, optionally with a branch or tag.
The repository is saved and appears in the repository list.

## Installed skills

The skills installed in the current target, including skills that were copied by hand or installed with
another tool (marked *not managed*).

| Key | Action |
|-----|--------|
| <kbd>c</kbd> | change how a skill is [tracked](./update-tracking#changing-the-tracking-mode) |
| <kbd>p</kbd> | [preview](./preview) the installed copy of a skill |
| <kbd>l</kbd> | read a skill's license |
| <kbd>f</kbd> / <kbd>F</kbd> | mark a skill as a favourite / show only favourites |
| <kbd>b</kbd> | add a skill to a bundle |
| <kbd>B</kbd> | save all installed skills as a bundle |
| <kbd>d</kbd> | remove a skill |
| <kbd>u</kbd> | check for updates |
| <kbd>t</kbd> | change the target |
| <kbd>i</kbd> | create the lockfile, if there is none yet |
| <kbd>r</kbd> | restore skills that are recorded but *missing* on disk |

On skills that are *not managed*, <kbd>m</kbd> [manages](./existing-skills) one. Select several with
<kbd>space</kbd> / <kbd>a</kbd> and press <kbd>m</kbd> to manage or <kbd>d</kbd> to delete them together.

## Check for updates

Lists tracked skills with available updates. Select them with <kbd>space</kbd> and apply them with
<kbd>enter</kbd>; <kbd>r</kbd> checks again. <kbd>u</kbd> on a pinned skill unpins and updates it.
Locally modified skills are shown with a warning, are not preselected, and you are asked before they are
overwritten.

## Favourite skills

The skills you marked as favourites, from every repository. <kbd>enter</kbd> opens a skill's repository
to install it, <kbd>d</kbd> removes it from the favourites, <kbd>b</kbd> adds it to a bundle.

## Skill bundles

Your named collections of skills (see [Bundles](./bundles)).

| Key | Action |
|-----|--------|
| <kbd>enter</kbd> | open a bundle |
| <kbd>n</kbd> | create a bundle |
| <kbd>e</kbd> | rename a bundle, change its description or the bundles it [extends](./bundles#inheriting-from-other-bundles) |
| <kbd>d</kbd> | delete a bundle |
| <kbd>x</kbd> | export a bundle to a file |
| <kbd>i</kbd> | import a bundle from a file, or link a [bundle repository](./bundle-repositories) |

An open bundle lists its skills: <kbd>enter</kbd> installs them all, <kbd>d</kbd> removes a skill from the
bundle (not for linked bundle repositories), <kbd>p</kbd> previews a skill, <kbd>l</kbd> shows a license and <kbd>r</kbd> reloads it.

The bundle form (<kbd>n</kbd>, <kbd>e</kbd>) has an *extends* field: the bundles to inherit the skills of,
comma separated, saved ones by name and others as `<repository>#<bundle>` (`<repository>@<ref>#<bundle>`
at a branch or tag). New parents are read before the bundle is saved, so one that cannot be read is
reported on the form, as `fgk bundle extend` does. An open bundle that extends
others also lists their skills, marked *from* the bundle they come from; <kbd>d</kbd> on an inherited
skill excludes it, and the excluded skills stay listed, dimmed, where <kbd>d</kbd> includes them again.

Skills are added to a bundle with <kbd>b</kbd> on the skills of a repository (all selected ones), a
version in the version list (installed pinned), a favourite or an installed skill, and with
<kbd>ctrl+b</kbd> on a search result. <kbd>B</kbd> on the installed skills saves all of them as a bundle.

## Change target

Switch between a project directory (its git root is detected) and the global scope.

## Settings

Edit the [configuration](../reference/configuration): default agents, agent directories and your
repositories.

## The preview

Opened with <kbd>p</kbd> (<kbd>ctrl+p</kbd> in search), it lists the files of a skill next to the text of
the selected one. <kbd>enter</kbd> or <kbd>tab</kbd> moves into the text, <kbd>[</kbd> / <kbd>]</kbd> go
to the previous or next file and <kbd>i</kbd> installs the skill. See [Previewing skills](./preview).

## The install wizard

Installing asks for:

1. the **target**: project or global,
2. the **agents** (<kbd>space</kbd> toggles, <kbd>a</kbd> selects all); agents whose directories already
   exist, or your [default agents](../reference/configuration), are preselected,
3. the **tracking mode** (see [Update tracking](./update-tracking)).

After installing, a skill whose `SKILL.md` frontmatter is not valid YAML but could be read with its values
quoted is marked *read leniently*, and a line below the results warns that Claude Code reads such skills
but other agents may skip them.
