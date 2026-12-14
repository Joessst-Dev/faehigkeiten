package agent_test

import (
	"os"
	"path/filepath"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/Joessst-Dev/faehigkeiten/internal/agent"
	"github.com/Joessst-Dev/faehigkeiten/internal/config"
)

var _ = Describe("Agent", func() {
	claude := agent.Agent{ID: "claude-code", ProjectDir: ".claude/skills", GlobalDir: ".claude/skills"}

	It("resolves the project directory", func() {
		// when
		dir, err := claude.Dir(agent.ScopeProject, "/repo", "/home/u")

		// then
		Expect(err).NotTo(HaveOccurred())
		Expect(dir).To(Equal(filepath.Join("/repo", ".claude", "skills")))
	})

	It("resolves the global directory", func() {
		// when
		dir, err := claude.Dir(agent.ScopeGlobal, "", "/home/u")

		// then
		Expect(err).NotTo(HaveOccurred())
		Expect(dir).To(Equal(filepath.Join("/home/u", ".claude", "skills")))
	})

	It("requires a project root for project scope", func() {
		// when
		_, err := claude.Dir(agent.ScopeProject, "", "/home/u")

		// then
		Expect(err).To(HaveOccurred())
	})

	It("rejects a scope the agent has no directory for", func() {
		// given
		projectOnly := agent.Agent{ID: "x", ProjectDir: "a"}

		// when
		_, err := projectOnly.Dir(agent.ScopeGlobal, "", "/h")

		// then
		Expect(err).To(HaveOccurred())
	})

	It("rejects an unknown scope", func() {
		// when
		_, err := claude.Dir("bogus", "/r", "/h")

		// then
		Expect(err).To(HaveOccurred())
	})
})

var _ = Describe("Registry", func() {
	It("contains the builtin agents with unique IDs", func() {
		// given
		registry := agent.NewRegistry(nil)

		// when
		agents := registry.All()

		// then
		seen := map[string]bool{}
		for _, known := range agents {
			Expect(seen).NotTo(HaveKey(known.ID))
			seen[known.ID] = true
		}
		Expect(seen).To(HaveKey("claude-code"))
	})

	It("applies overrides to builtin agents", func() {
		// given
		absoluteDir := filepath.Join(GinkgoT().TempDir(), "skills")
		appConfig := &config.Config{}
		appConfig.SetAgent("claude-code", config.AgentOverride{GlobalDir: absoluteDir})
		registry := agent.NewRegistry(appConfig)

		// when
		claude, ok := registry.Get("claude-code")

		// then
		Expect(ok).To(BeTrue())
		Expect(claude.GlobalDir).To(Equal(absoluteDir))
		Expect(claude.Dir(agent.ScopeGlobal, "", "/home/u")).To(Equal(absoluteDir))
	})

	It("adds custom agents from overrides", func() {
		// given
		appConfig := &config.Config{}
		appConfig.SetAgent("my-agent", config.AgentOverride{Name: "Mine", ProjectDir: ".mine/skills"})
		registry := agent.NewRegistry(appConfig)

		// when
		custom, ok := registry.Get("my-agent")

		// then
		Expect(ok).To(BeTrue())
		Expect(custom.Name).To(Equal("Mine"))
	})

	It("applies overrides added before a reload", func() {
		// given
		appConfig := &config.Config{}
		registry := agent.NewRegistry(appConfig)
		appConfig.SetAgent("my-agent", config.AgentOverride{ProjectDir: ".mine/skills"})
		appConfig.SetAgent("cursor", config.AgentOverride{ProjectDir: ".cursor/rules"})

		// when
		registry.Reload(appConfig)

		// then
		custom, ok := registry.Get("my-agent")
		Expect(ok).To(BeTrue())
		Expect(custom.ProjectDir).To(Equal(".mine/skills"))
		cursor, _ := registry.Get("cursor")
		Expect(cursor.ProjectDir).To(Equal(".cursor/rules"))
	})

	It("drops overrides removed before a reload", func() {
		// given
		appConfig := &config.Config{}
		registry := agent.NewRegistry(appConfig)
		appConfig.SetAgent("my-agent", config.AgentOverride{ProjectDir: ".mine/skills"})
		appConfig.SetAgent("cursor", config.AgentOverride{ProjectDir: ".cursor/rules"})
		registry.Reload(appConfig)
		appConfig.RemoveAgent("my-agent")
		appConfig.RemoveAgent("cursor")

		// when
		registry.Reload(appConfig)

		// then
		_, ok := registry.Get("my-agent")
		Expect(ok).To(BeFalse())
		cursor, _ := registry.Get("cursor")
		Expect(cursor.ProjectDir).To(Equal(".cursor/skills"))
	})

	It("looks up agents by ID", func() {
		// given
		registry := agent.NewRegistry(nil)

		// when
		agents, err := registry.Lookup([]string{"claude-code", "cursor"})

		// then
		Expect(err).NotTo(HaveOccurred())
		Expect(agents).To(HaveLen(2))
	})

	It("fails to look up an unknown agent ID", func() {
		// given
		registry := agent.NewRegistry(nil)

		// when
		_, err := registry.Lookup([]string{"nope"})

		// then
		Expect(err).To(MatchError(ContainSubstring("nope")))
	})

	It("detects agents already configured in a project", func() {
		// given
		root := GinkgoT().TempDir()
		Expect(os.MkdirAll(filepath.Join(root, ".claude"), 0o755)).To(Succeed())

		// when
		detected := agent.NewRegistry(nil).Detect(agent.ScopeProject, root, "")

		// then
		Expect(detected).To(Equal([]string{"claude-code"}))
	})
})
