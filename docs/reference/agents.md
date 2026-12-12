# Agents

A skill is copied into the skill directory of every agent you choose. Project directories are relative to
the project root, global directories to your home directory. `fgk agents` lists them, including your
overrides.

| ID | Agent | Project directory | Global directory |
|----|-------|-------------------|------------------|
| `claude-code` | Claude Code | `.claude/skills` | `~/.claude/skills` |
| `agents` | Universal (`.agents`) | `.agents/skills` | `~/.agents/skills` |
| `codex` | OpenAI Codex | `.agents/skills` | `~/.agents/skills` |
| `github-copilot` | GitHub Copilot | `.github/skills` | `~/.copilot/skills` |
| `cursor` | Cursor | `.cursor/skills` | `~/.cursor/skills` |
| `gemini-cli` | Gemini CLI | `.gemini/skills` | `~/.gemini/skills` |
| `opencode` | OpenCode | `.opencode/skills` | `~/.config/opencode/skills` |
| `windsurf` | Windsurf | `.windsurf/skills` | `~/.codeium/windsurf/skills` |
| `goose` | Goose | `.goose/skills` | `~/.config/goose/skills` |
| `kiro` | Kiro CLI | `.kiro/skills` | `~/.kiro/skills` |
| `roo` | Roo Code | `.roo/skills` | `~/.roo/skills` |
| `amp` | Amp | `.agents/skills` | `~/.config/agents/skills` |

## Choosing agents

Pass agent IDs with `-a` / `--agent` (comma separated), or pick them in the install wizard:

```sh
fgk install obra/superpowers --all -g -a claude-code,codex
```

Without `--agent`, the `default_agents` of the [configuration](./configuration#agents) are used, else
the agents whose directories already exist in the target, else Claude Code.

## Custom agents and directories

Override the directories of an agent, or add one, under `agents` in the
[configuration](./configuration) or under **Settings → Agents** in the TUI:

```yaml
agents:
  my-agent:
    name: My Agent
    project_dir: .my-agent/skills
    global_dir: .my-agent/skills       # relative to your home directory, or absolute
```
