package config_test

import (
	"os"
	"path/filepath"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/Joessst-Dev/faehigkeiten/internal/config"
)

// readFileContent returns the content of the file at path.
func readFileContent(path string) string {
	GinkgoHelper()
	data, err := os.ReadFile(path)
	Expect(err).NotTo(HaveOccurred())
	return string(data)
}

var _ = Describe("Config", func() {
	var dir string

	BeforeEach(func() {
		dir = GinkgoT().TempDir()
		GinkgoT().Setenv(config.EnvConfigDir, dir)
		GinkgoT().Setenv(config.EnvCacheDir, filepath.Join(dir, "cache"))
	})

	Describe("directory overrides from the environment", func() {
		It("takes the config directory from the environment", func() {
			// when
			configDir, err := config.Dir()

			// then
			Expect(err).NotTo(HaveOccurred())
			Expect(configDir).To(Equal(dir))
		})

		It("takes the cache directory from the environment", func() {
			// when
			cacheDir, err := config.CacheDir()

			// then
			Expect(err).NotTo(HaveOccurred())
			Expect(cacheDir).To(Equal(filepath.Join(dir, "cache")))
		})

		It("puts the config file into the config directory", func() {
			// when
			path, err := config.Path()

			// then
			Expect(err).NotTo(HaveOccurred())
			Expect(path).To(Equal(filepath.Join(dir, "config.yaml")))
		})
	})

	It("returns an empty config when no file exists", func() {
		// when
		appConfig, err := config.Load()

		// then
		Expect(err).NotTo(HaveOccurred())
		Expect(appConfig.RepoList()).To(BeEmpty())
	})

	Describe("saving repos, default agents, agent overrides and favourites", func() {
		var appConfig *config.Config

		BeforeEach(func() {
			appConfig = &config.Config{}
			appConfig.SetDefaultAgents([]string{"claude-code"})
			appConfig.SetAgent("cursor", config.AgentOverride{ProjectDir: ".cursor/rules"})
			Expect(appConfig.AddRepo(config.Repo{Name: "mine", URL: "https://example.com/a.git", Ref: "dev"})).To(BeTrue())
			Expect(appConfig.AddFavourite(config.Favourite{Name: "pdf", URL: "https://example.com/a.git", Path: "skills/pdf"})).To(BeTrue())
		})

		It("writes them to the config file", func() {
			// given
			path, err := config.Path()
			Expect(err).NotTo(HaveOccurred())

			// when
			saveErr := appConfig.Save()

			// then
			Expect(saveErr).NotTo(HaveOccurred())
			Expect(readFileContent(path)).To(Equal(`repos:
  - name: mine
    url: https://example.com/a.git
    ref: dev
default_agents:
  - claude-code
agents:
  cursor:
    project_dir: .cursor/rules
favourites:
  - name: pdf
    url: https://example.com/a.git
    path: skills/pdf
`))
		})

		It("loads them back unchanged", func() {
			// given
			Expect(appConfig.Save()).To(Succeed())

			// when
			loaded, err := config.Load()

			// then
			Expect(err).NotTo(HaveOccurred())
			Expect(loaded).To(Equal(appConfig))
		})
	})

	Describe("repos", func() {
		var appConfig *config.Config

		BeforeEach(func() {
			appConfig = &config.Config{}
		})

		It("adds a repo with a new URL", func() {
			// when
			added := appConfig.AddRepo(config.Repo{URL: "u"})

			// then
			Expect(added).To(BeTrue())
		})

		It("does not add a second repo with the same URL", func() {
			// given
			Expect(appConfig.AddRepo(config.Repo{URL: "u"})).To(BeTrue())

			// when
			added := appConfig.AddRepo(config.Repo{URL: "u", Name: "again"})

			// then
			Expect(added).To(BeFalse())
			Expect(appConfig.RepoList()).To(Equal([]config.Repo{{URL: "u"}}))
		})

		It("removes a repo by URL", func() {
			// given
			Expect(appConfig.AddRepo(config.Repo{URL: "u"})).To(BeTrue())

			// when
			removed := appConfig.RemoveRepo("u")

			// then
			Expect(removed).To(BeTrue())
		})

		It("reports that a repo it does not have was not removed", func() {
			// given
			Expect(appConfig.AddRepo(config.Repo{URL: "u"})).To(BeTrue())
			Expect(appConfig.RemoveRepo("u")).To(BeTrue())

			// when
			removed := appConfig.RemoveRepo("u")

			// then
			Expect(removed).To(BeFalse())
			Expect(appConfig.RepoList()).To(BeEmpty())
		})

		Describe("updating", func() {
			BeforeEach(func() {
				appConfig.AddRepo(config.Repo{URL: "a"})
				appConfig.AddRepo(config.Repo{URL: "b"})
			})

			It("rejects a new URL another repo has", func() {
				// when
				err := appConfig.UpdateRepo("a", config.Repo{URL: "b"})

				// then
				Expect(err).To(MatchError(config.ErrRepoExists))
				Expect(appConfig.RepoList()).To(Equal([]config.Repo{{URL: "a"}, {URL: "b"}}))
			})

			It("rejects a repo that is not configured", func() {
				// when
				err := appConfig.UpdateRepo("missing", config.Repo{URL: "c"})

				// then
				Expect(err).To(MatchError(config.ErrRepoNotFound))
				Expect(appConfig.RepoList()).To(Equal([]config.Repo{{URL: "a"}, {URL: "b"}}))
			})

			It("changes a repo, keeping its URL or giving it a free one", func() {
				// given
				Expect(appConfig.UpdateRepo("a", config.Repo{Name: "x", URL: "a", Ref: "dev"})).To(Succeed())

				// when
				err := appConfig.UpdateRepo("b", config.Repo{URL: "c"})

				// then
				Expect(err).NotTo(HaveOccurred())
				Expect(appConfig.RepoList()).To(Equal([]config.Repo{{Name: "x", URL: "a", Ref: "dev"}, {URL: "c"}}))
			})
		})
	})

	Describe("favourites", func() {
		var appConfig *config.Config

		BeforeEach(func() {
			appConfig = &config.Config{}
			Expect(appConfig.AddFavourite(config.Favourite{Name: "a", URL: "u", Path: "a"})).To(BeTrue())
		})

		It("does not add a second favourite with the same URL and path", func() {
			// when
			added := appConfig.AddFavourite(config.Favourite{Name: "again", URL: "u", Path: "a", Ref: "dev"})

			// then
			Expect(added).To(BeFalse())
			Expect(appConfig.FavouriteList()).To(Equal([]config.Favourite{{Name: "a", URL: "u", Path: "a"}}))
		})

		It("adds a favourite with another path", func() {
			// when
			added := appConfig.AddFavourite(config.Favourite{Name: "b", URL: "u", Path: "b"})

			// then
			Expect(added).To(BeTrue())
		})

		It("reports a skill at a favourite's URL and path as favourite", func() {
			// when
			isFavourite := appConfig.IsFavourite("u", "a")

			// then
			Expect(isFavourite).To(BeTrue())
		})

		It("does not report a skill of another URL as favourite", func() {
			// when
			isFavourite := appConfig.IsFavourite("v", "a")

			// then
			Expect(isFavourite).To(BeFalse())
		})

		It("removes a favourite by URL and path and keeps the others", func() {
			// given
			Expect(appConfig.AddFavourite(config.Favourite{Name: "b", URL: "u", Path: "b"})).To(BeTrue())

			// when
			removed := appConfig.RemoveFavourite("u", "a")

			// then
			Expect(removed).To(BeTrue())
			Expect(appConfig.FavouriteList()).To(Equal([]config.Favourite{{Name: "b", URL: "u", Path: "b"}}))
		})

		It("reports that a favourite it does not have was not removed", func() {
			// given
			Expect(appConfig.RemoveFavourite("u", "a")).To(BeTrue())

			// when
			removed := appConfig.RemoveFavourite("u", "a")

			// then
			Expect(removed).To(BeFalse())
			Expect(appConfig.FavouriteList()).To(BeEmpty())
		})
	})

	It("sorts favourites by name, then by source and path", func() {
		// given
		favourites := []config.Favourite{
			{Name: "pdf", URL: "b", Path: "p"},
			{Name: "Docx", URL: "a", Path: "d"},
			{Name: "pdf", URL: "A", Path: "q"},
			{Name: "pdf", URL: "a", Path: "p"},
		}

		// when
		config.SortFavourites(favourites)

		// then
		Expect(favourites).To(Equal([]config.Favourite{
			{Name: "Docx", URL: "a", Path: "d"},
			{Name: "pdf", URL: "a", Path: "p"},
			{Name: "pdf", URL: "A", Path: "q"},
			{Name: "pdf", URL: "b", Path: "p"},
		}))
	})

	Describe("favourite URLs", func() {
		var appConfig *config.Config

		BeforeEach(func() {
			appConfig = &config.Config{}
			Expect(appConfig.AddFavourite(config.Favourite{URL: "https://github.com/Acme/Skills", Path: "a"})).To(BeTrue())
		})

		It("are compared ignoring case when adding", func() {
			// when
			added := appConfig.AddFavourite(config.Favourite{URL: "https://github.com/acme/skills", Path: "a"})

			// then
			Expect(added).To(BeFalse())
		})

		It("are compared ignoring case when looking a favourite up", func() {
			// when
			isFavourite := appConfig.IsFavourite("https://github.com/ACME/skills", "a")

			// then
			Expect(isFavourite).To(BeTrue())
		})

		It("are compared ignoring case, unlike paths", func() {
			// when
			isFavourite := appConfig.IsFavourite("https://github.com/acme/skills", "A")

			// then
			Expect(isFavourite).To(BeFalse(), "paths are case-sensitive")
		})

		It("are compared ignoring case when removing", func() {
			// when
			removed := appConfig.RemoveFavourite("https://github.com/acme/skills", "a")

			// then
			Expect(removed).To(BeTrue())
		})
	})

	Describe("agent overrides", func() {
		var appConfig *config.Config

		BeforeEach(func() {
			appConfig = &config.Config{}
		})

		It("stores an override by agent ID", func() {
			// when
			appConfig.SetAgent("x", config.AgentOverride{Name: "X"})

			// then
			Expect(appConfig.AgentOverrides()).To(HaveKeyWithValue("x", config.AgentOverride{Name: "X"}))
		})

		It("removes an override", func() {
			// given
			appConfig.SetAgent("x", config.AgentOverride{Name: "X"})

			// when
			removed := appConfig.RemoveAgent("x")

			// then
			Expect(removed).To(BeTrue())
			Expect(appConfig.AgentOverrides()).To(BeEmpty())
		})

		It("reports that an override it does not have was not removed", func() {
			// given
			appConfig.SetAgent("x", config.AgentOverride{Name: "X"})
			Expect(appConfig.RemoveAgent("x")).To(BeTrue())

			// when
			removed := appConfig.RemoveAgent("x")

			// then
			Expect(removed).To(BeFalse())
		})
	})

	Describe("default agents", func() {
		var appConfig *config.Config

		BeforeEach(func() {
			appConfig = &config.Config{}
		})

		It("sets the default agents", func() {
			// when
			appConfig.SetDefaultAgents([]string{"a", "b"})

			// then
			Expect(appConfig.DefaultAgentList()).To(Equal([]string{"a", "b"}))
		})

		It("clears the default agents", func() {
			// given
			appConfig.SetDefaultAgents([]string{"a", "b"})

			// when
			appConfig.SetDefaultAgents(nil)

			// then
			Expect(appConfig.DefaultAgentList()).To(BeEmpty())
		})
	})

	Describe("replacing all settings", func() {
		var appConfig, other *config.Config

		BeforeEach(func() {
			appConfig = &config.Config{}
			appConfig.AddRepo(config.Repo{URL: "a"})
			appConfig.SetDefaultAgents([]string{"x"})
			other = &config.Config{}
			other.AddRepo(config.Repo{URL: "b"})
			other.SetAgent("y", config.AgentOverride{Name: "Y"})
			other.AddFavourite(config.Favourite{URL: "b", Path: "p"})
		})

		It("takes all settings of the other config", func() {
			// when
			appConfig.Replace(other)

			// then
			Expect(appConfig).To(Equal(other))
		})

		It("shares nothing with the other config", func() {
			// given
			appConfig.Replace(other)

			// when
			other.AddRepo(config.Repo{URL: "c"})

			// then
			Expect(appConfig.RepoList()).To(HaveLen(1), "nothing is shared")
		})
	})
})
