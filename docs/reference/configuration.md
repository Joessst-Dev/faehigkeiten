# Configuration

The configuration file is `<user config dir>/faehigkeiten/config.yaml`:

| OS | Path |
|----|------|
| Linux | `~/.config/faehigkeiten/config.yaml` (`$XDG_CONFIG_HOME` when set) |
| macOS | `~/Library/Application Support/faehigkeiten/config.yaml` |
| Windows | `%AppData%\faehigkeiten\config.yaml` |

Edit it by hand or under **Settings** in the TUI. The global [lockfile](./lockfile), `global.lock.yaml`,
is in the same directory.

```yaml
repos:                       # your own repositories (added via TUI or `fgk repo add`)
  - name: my-org/skills
    url: https://github.com/my-org/skills
    ref: main
default_agents: [claude-code, codex]   # preselected agents (default: detected agents)
agents:                      # override or add agent directories
  my-agent:
    name: My Agent
    project_dir: .my-agent/skills
    global_dir: .my-agent/skills       # relative to your home directory, or absolute
favourites:                  # skills marked with f in the TUI or `fgk fav add`
  - name: pdf
    url: https://github.com/anthropics/skills
    path: skills/pdf
bundles:                     # your skill bundles (`fgk bundle`, or Skill bundles in the TUI)
  - name: go-starter
    description: Skills for new Go projects
    skills:
      - name: golang-cli
        url: https://github.com/samber/cc-skills-golang
        path: skills/golang-cli
      - name: golang-testing
        url: https://github.com/samber/cc-skills-golang
        path: skills/golang-testing
        version: 1.2.0       # optional: install pinned at this version
  - name: team               # linked to a bundle repository (`fgk bundle import`)
    source: https://github.com/my-org/go-bundle
    ref: main                # optional: branch or tag
  - name: frontend
    source: https://github.com/my-org/bundles
    bundle: web              # the bundle it uses, when the bundle file defines several
```

## Repositories

faehigkeiten comes with a built-in list of well-known skill repositories (Anthropic, OpenAI, Vercel,
obra/superpowers, Hugging Face, GitHub, Microsoft, Cloudflare and more); `fgk repo list` shows them all.
Your own repositories under `repos` are added to them:

```sh
fgk repo add my-org/skills --ref main
fgk repo remove my-org/skills
```

## Agents

`default_agents` are the agents preselected in the install wizard and used by `fgk install` without
`--agent`. Without it, the agents whose directories already exist in the target are used, or Claude Code
when there are none. Under `agents`, override the
directories of a [supported agent](./agents) by its ID, or add your own.

## Bundles

See [Bundles](../guide/bundles) and [Bundle repositories](../guide/bundle-repositories).

## Cache and environment variables

Repositories are cloned shallowly into the user cache directory (`<cache>/faehigkeiten`, e.g.
`~/.cache/faehigkeiten` on Linux), next to the search index and the full clones used to
[list versions](../guide/versions#how-history-is-fetched).

| Variable | Effect |
|----------|--------|
| `FAEHIGKEITEN_CONFIG_DIR` | directory of `config.yaml` and `global.lock.yaml` |
| `FAEHIGKEITEN_CACHE_DIR` | cache directory |
