---
layout: home

hero:
  name: faehigkeiten
  text: Agent skills, installed and kept up to date
  tagline: >-
    A terminal UI and CLI that installs agent skills (folders with a SKILL.md) from skill
    repositories into a project or globally, for many coding agents at once.
  actions:
    - theme: brand
      text: Get started
      link: /guide/getting-started
    - theme: alt
      text: Install
      link: /guide/installation
    - theme: alt
      text: CLI reference
      link: /reference/cli

features:
  - title: Browse and search
    details: >-
      The biggest public skill repositories (Anthropic, OpenAI, Vercel, obra/superpowers, Hugging Face, …)
      are built in, and all of GitHub can be searched via skills.sh.
    link: /guide/tui
    linkText: Terminal UI
  - title: Any repository
    details: >-
      owner/repo, any git URL (GitHub, GitLab, self-hosted, SSH) or a local directory.
    link: /reference/cli#install
    linkText: fgk install
  - title: Many agents at once
    details: >-
      Claude Code, Codex, GitHub Copilot, Cursor, Gemini CLI, OpenCode, Windsurf, Goose, Kiro, Roo Code,
      Amp and the cross-agent .agents/skills convention, per project or globally.
    link: /reference/agents
    linkText: Supported agents
  - title: Track updates
    details: >-
      Per skill, by version (from the SKILL.md frontmatter), by content hash for skills without a
      version, or not at all. Pin older versions; local edits are detected.
    link: /guide/update-tracking
    linkText: Update tracking
  - title: Works alongside npx skills
    details: >-
      The lockfiles of the skills CLI are read and kept up to date, so a team can use either tool.
    link: /guide/npx-skills
    linkText: Sharing lockfiles
  - title: Bundles
    details: >-
      Save skills from any repositories under a name and install them into a new project in one step,
      or share a bundle as a repository with its own skills.
    link: /guide/bundles
    linkText: Bundles
  - title: Licenses
    details: >-
      See the license of every skill, from its SKILL.md, its own license file or its repository's.
    link: /guide/licenses
    linkText: Licenses
---

<div class="vp-doc" style="max-width: 688px; margin: 48px auto 0; padding: 0 24px;">

*Fähigkeiten* is German for "skills". The short name of the command is `fgk`; see [Installation](/guide/installation) for
Windows, Linux packages and more.

```sh
brew install Joessst-Dev/tap/faehigkeiten
fgk                                      # start the terminal UI
fgk install anthropics/skills pdf docx   # …or use the CLI
```

</div>
