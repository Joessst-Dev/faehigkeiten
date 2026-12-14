# Lockfile

Every installed skill gets an entry in a lockfile:

| Scope   | Lockfile |
|---------|----------|
| project | `<project>/.faehigkeiten.lock.yaml` (commit it with your project) |
| global  | `<user config dir>/faehigkeiten/global.lock.yaml` (see [Configuration](./configuration)) |

`fgk init` creates an empty lockfile so it can be committed before any skill is installed. Once a lockfile
exists, it is kept even when its last skill is removed.

## Example

```yaml
version: 1
skills:
  - name: pdf
    source: https://github.com/anthropics/skills
    path: skills/pdf
    ref: main
    commit: 683bc88e56f3e09ba94f7055977f3d3aa499f202
    agents: [claude-code]
    tracking: hash
    hash: sha256:6a01b6dc757b8856d7eba5e9985d8550783f946d7afdf86402ba324b93239fc0
    bundles: [docs]          # bundles it was installed from, if any
    license: Apache-2.0
    license_file: LICENSE
    installed_at: 2026-10-08T18:52:16Z
```

## Fields

### File

| Field | Meaning |
|-------|---------|
| `version` | format version of the lockfile (`1`) |
| `skills` | one entry per installed skill |
| `unshared` | skills whose last change could not be written to the [skills CLI lockfile](../guide/npx-skills); the next change, or `fgk install` without a source, records them |

### Skill entry

| Field | Meaning |
|-------|---------|
| `name` | name of the skill and of its directory in the agents' skill directories |
| `source` | repository URL or local directory it was installed from |
| `path` | path of the skill inside the source |
| `ref` | branch or tag it follows, if one was given |
| `commit` | commit the installed copy came from |
| `agents` | agents it is installed for (see [Agents](./agents)) |
| `tracking` | `version`, `hash` or `none` (see [Update tracking](../guide/update-tracking)) |
| `version` | installed version; kept when a skill is switched to `hash` tracking |
| `hash` | SHA-256 of the installed content, used to detect updates and [local modifications](../guide/update-tracking#local-modifications) |
| `pinned` | `true` for skills installed at an explicit version, which `fgk update` skips (see [Versions and pinning](../guide/versions)) |
| `bundles` | [bundles](../guide/bundles) the skill was installed from (the bundle installed, not the bundles it extends) |
| `license` | SPDX identifier (or expression) of its [license](../guide/licenses); left out for an unrecognised license file |
| `license_file` | license file, relative to the root of the source |
| `no_license` | `true` for skills without a license |
| `installed_at` | time of installation |
| `skills_lock` | fingerprint of the skill's entry in the [skills CLI lockfile](../guide/npx-skills), to notice changes made with `npx skills` |
