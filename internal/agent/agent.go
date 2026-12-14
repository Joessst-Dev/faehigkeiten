// Package agent knows where coding agents look for skills.
package agent

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sync"

	"github.com/Joessst-Dev/faehigkeiten/internal/config"
)

// Scope selects between a project-local and a user-global installation.
type Scope string

const (
	ScopeProject Scope = "project"
	ScopeGlobal  Scope = "global"
)

// Agent is a coding agent that loads skills from a directory.
type Agent struct {
	ID   string
	Name string
	// ProjectDir is relative to the project root, slash-separated.
	ProjectDir string
	// GlobalDir is relative to the user's home directory, slash-separated.
	GlobalDir string
}

// Dir returns the skills directory of a for the given scope. projectRoot is
// required for ScopeProject, home for ScopeGlobal.
func (a Agent) Dir(scope Scope, projectRoot, home string) (string, error) {
	switch scope {
	case ScopeProject:
		if projectRoot == "" {
			return "", fmt.Errorf("agent %s: project root required", a.ID)
		}
		if a.ProjectDir == "" {
			return "", fmt.Errorf("agent %s does not support project skills", a.ID)
		}
		return filepath.Join(projectRoot, filepath.FromSlash(a.ProjectDir)), nil
	case ScopeGlobal:
		if a.GlobalDir == "" {
			return "", fmt.Errorf("agent %s does not support global skills", a.ID)
		}
		if filepath.IsAbs(a.GlobalDir) {
			return a.GlobalDir, nil
		}
		return filepath.Join(home, filepath.FromSlash(a.GlobalDir)), nil
	}
	return "", fmt.Errorf("unknown scope %q", scope)
}

// Builtin returns the agents faehigkeiten knows about out of the box.
// Several agents share the cross-agent .agents/skills convention; installs
// into the same directory are deduplicated.
func Builtin() []Agent {
	return []Agent{
		{ID: "claude-code", Name: "Claude Code", ProjectDir: ".claude/skills", GlobalDir: ".claude/skills"},
		{ID: "agents", Name: "Universal (.agents)", ProjectDir: ".agents/skills", GlobalDir: ".agents/skills"},
		{ID: "codex", Name: "OpenAI Codex", ProjectDir: ".agents/skills", GlobalDir: ".agents/skills"},
		{ID: "github-copilot", Name: "GitHub Copilot", ProjectDir: ".github/skills", GlobalDir: ".copilot/skills"},
		{ID: "cursor", Name: "Cursor", ProjectDir: ".cursor/skills", GlobalDir: ".cursor/skills"},
		{ID: "gemini-cli", Name: "Gemini CLI", ProjectDir: ".gemini/skills", GlobalDir: ".gemini/skills"},
		{ID: "opencode", Name: "OpenCode", ProjectDir: ".opencode/skills", GlobalDir: ".config/opencode/skills"},
		{ID: "windsurf", Name: "Windsurf", ProjectDir: ".windsurf/skills", GlobalDir: ".codeium/windsurf/skills"},
		{ID: "goose", Name: "Goose", ProjectDir: ".goose/skills", GlobalDir: ".config/goose/skills"},
		{ID: "kiro", Name: "Kiro CLI", ProjectDir: ".kiro/skills", GlobalDir: ".kiro/skills"},
		{ID: "roo", Name: "Roo Code", ProjectDir: ".roo/skills", GlobalDir: ".roo/skills"},
		{ID: "amp", Name: "Amp", ProjectDir: ".agents/skills", GlobalDir: ".config/agents/skills"},
	}
}

// Registry is the set of agents after applying user overrides. It may be
// reloaded while other goroutines read it.
type Registry struct {
	mu     sync.RWMutex
	agents []Agent
}

// NewRegistry merges the builtin agents with overrides from appConfig.
// Unknown override IDs add new agents.
func NewRegistry(appConfig *config.Config) *Registry {
	return &Registry{agents: build(appConfig)}
}

// Reload rebuilds the registry from appConfig's current overrides.
func (r *Registry) Reload(appConfig *config.Config) {
	agents := build(appConfig)
	r.mu.Lock()
	r.agents = agents
	r.mu.Unlock()
}

func build(appConfig *config.Config) []Agent {
	agents := Builtin()
	if appConfig == nil {
		return agents
	}
	overrides := appConfig.AgentOverrides()
	for _, agentID := range slices.Sorted(maps.Keys(overrides)) {
		override := overrides[agentID]
		index := slices.IndexFunc(agents, func(candidate Agent) bool { return candidate.ID == agentID })
		if index < 0 {
			agents = append(agents, Agent{ID: agentID, Name: agentID})
			index = len(agents) - 1
		}
		applyOverride(&agents[index], override)
	}
	return agents
}

// applyOverride replaces the fields of target that override sets.
func applyOverride(target *Agent, override config.AgentOverride) {
	if override.Name != "" {
		target.Name = override.Name
	}
	if override.ProjectDir != "" {
		target.ProjectDir = override.ProjectDir
	}
	if override.GlobalDir != "" {
		target.GlobalDir = override.GlobalDir
	}
}

// All returns every known agent.
func (r *Registry) All() []Agent {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return append([]Agent(nil), r.agents...)
}

// Get returns the agent with the given ID.
func (r *Registry) Get(agentID string) (Agent, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	for _, candidate := range r.agents {
		if candidate.ID == agentID {
			return candidate, true
		}
	}
	return Agent{}, false
}

// Lookup resolves agentIDs to agents, failing on the first unknown ID.
func (r *Registry) Lookup(agentIDs []string) ([]Agent, error) {
	found := make([]Agent, 0, len(agentIDs))
	for _, agentID := range agentIDs {
		known, ok := r.Get(agentID)
		if !ok {
			return nil, fmt.Errorf("unknown agent %q", agentID)
		}
		found = append(found, known)
	}
	return found, nil
}

// Detect returns the IDs of agents whose skills directory (or its parent
// configuration directory) already exists for the scope. It is used to
// preselect agents in the UI.
func (r *Registry) Detect(scope Scope, projectRoot, home string) []string {
	var detected []string
	for _, candidate := range r.All() {
		dir, err := candidate.Dir(scope, projectRoot, home)
		if err != nil {
			continue
		}
		if exists(dir) || exists(filepath.Dir(dir)) {
			detected = append(detected, candidate.ID)
		}
	}
	return detected
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}
