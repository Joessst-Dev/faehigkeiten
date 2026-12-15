package registry_test

import (
	"context"
	"errors"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/Joessst-Dev/faehigkeiten/internal/config"
	"github.com/Joessst-Dev/faehigkeiten/internal/registry"
	"github.com/Joessst-Dev/faehigkeiten/internal/source"
	"github.com/Joessst-Dev/faehigkeiten/internal/testutil"
)

type fakeFetcher map[string]string

func (f fakeFetcher) Fetch(ctx context.Context, sourceURL, _ string, _ bool) (*source.Checkout, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if f["block"] != "" && sourceURL == f["block"] {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	dir, ok := f[sourceURL]
	if !ok {
		return nil, errors.New("unreachable")
	}
	return &source.Checkout{URL: sourceURL, Dir: dir}, nil
}

var _ = Describe("Repos", func() {
	It("ships a non-empty builtin list sorted by popularity", func() {
		// when
		builtin := registry.Builtin()

		// then
		Expect(len(builtin)).To(BeNumerically(">=", 10))
		for i := 1; i < len(builtin); i++ {
			Expect(builtin[i-1].Stars).To(BeNumerically(">=", builtin[i].Stars))
		}
	})

	It("ships normalized URLs in the builtin list", func() {
		// when
		builtin := registry.Builtin()

		// then
		for _, repo := range builtin {
			Expect(source.Normalize(repo.URL)).To(Equal(repo.URL))
		}
	})

	It("returns a builtin list callers may change", func() {
		// given
		changed := registry.Builtin()
		url := changed[0].URL
		changed[0].URL = "changed"

		// when
		builtin := registry.Builtin()

		// then
		Expect(builtin[0].URL).To(Equal(url))
	})

	It("keeps the builtin repositories of Repos unchanged by callers of Builtin", func() {
		// given
		changed := registry.Builtin()
		url := changed[0].URL
		changed[0].URL = "changed"

		// when
		repos := registry.Repos(nil)

		// then
		Expect(repos[0].URL).To(Equal(url))
	})

	Context("with user repositories", func() {
		var appConfig *config.Config

		BeforeEach(func() {
			appConfig = &config.Config{}
			appConfig.AddRepo(config.Repo{URL: "https://github.com/me/skills"})
			appConfig.AddRepo(config.Repo{URL: "https://github.com/anthropics/skills", Name: "mine"})
		})

		It("puts user repos first", func() {
			// when
			repos := registry.Repos(appConfig)

			// then
			Expect(repos[0].Name).To(Equal("me/skills"))
			Expect(repos[0].Custom).To(BeTrue())
		})

		It("deduplicates repos by URL", func() {
			// when
			repos := registry.Repos(appConfig)

			// then
			Expect(reposWithURL(repos, "https://github.com/anthropics/skills")).To(HaveLen(1))
		})
	})
})

var _ = Describe("Index", func() {
	var (
		fetcher fakeFetcher
		repos   []registry.Repo
	)

	BeforeEach(func() {
		dirA, dirB := GinkgoT().TempDir(), GinkgoT().TempDir()
		Expect(testutil.WriteFiles(dirA, map[string]string{
			"skills/pdf/SKILL.md":  testutil.SkillMD("pdf", "Read and write PDF documents", "1.0.0"),
			"skills/docx/SKILL.md": testutil.SkillMD("docx", "Word documents", ""),
		})).To(Succeed())
		Expect(testutil.WriteFiles(dirB, map[string]string{
			"golang-testing/SKILL.md": testutil.SkillMD("golang-testing", "Write Go tests with pdf fixtures", ""),
		})).To(Succeed())
		fetcher = fakeFetcher{"https://x/a": dirA, "https://x/b": dirB}
		repos = []registry.Repo{{Name: "a", URL: "https://x/a"}, {Name: "b", URL: "https://x/b"}, {Name: "down", URL: "https://x/down"}}
	})

	It("reports the progress of every repository", func() {
		// given
		var calls, found int
		progress := func(done, total int, _ registry.Repo, entries []registry.Entry, _ error) {
			calls++
			found += len(entries)
			Expect(total).To(Equal(3))
		}

		// when
		registry.Build(context.Background(), fetcher, repos, false, progress)

		// then
		Expect(calls).To(Equal(3))
		Expect(found).To(Equal(3))
	})

	It("indexes all reachable repos and records failures", func() {
		// when
		index := registry.Build(context.Background(), fetcher, repos, false, nil)

		// then
		Expect(index.Entries).To(HaveLen(3))
		Expect(index.Errors).To(HaveKey("https://x/down"))
		Expect(index.Entries[0].Repo.Name).To(Equal("a"))
	})

	It("finishes and records errors when cancelled", func() {
		// given
		ctx, cancel := context.WithCancel(context.Background())
		cancel()

		// when
		index := registry.Build(ctx, fetcher, repos, false, nil)

		// then
		Expect(index.Entries).To(BeEmpty())
		Expect(index.Errors).To(HaveLen(3))
	})

	Context("searching", func() {
		var index *registry.Index

		BeforeEach(func() {
			index = registry.Build(context.Background(), fetcher, repos, false, nil)
		})

		It("ranks name matches before description matches", func() {
			// when
			hits := index.Search("pdf")

			// then
			Expect(hits).To(HaveLen(2))
			Expect(hits[0].Name).To(Equal("pdf"))
		})

		DescribeTable("requires all terms",
			func(query string, want int) {
				// when
				hits := index.Search(query)

				// then
				Expect(hits).To(HaveLen(want))
			},
			Entry("two terms in name and description", "word docx", 1),
			Entry("a term nothing matches", "nothing-matches", 0),
			Entry("no terms at all", "", 3),
		)
	})

	Context("with a license in a repository", func() {
		var index *registry.Index

		BeforeEach(func() {
			Expect(os.WriteFile(filepath.Join(fetcher["https://x/a"], "LICENSE"), []byte("Apache License\nVersion 2.0"), 0o644)).To(Succeed())
			index = registry.Build(context.Background(), fetcher, repos, false, nil)
		})

		It("records licenses and finds them by their family", func() {
			// when
			hits := index.Search("apache")

			// then
			Expect(hits).To(HaveLen(2))
			Expect(hits[0].License).To(Equal("Apache-2.0"))
		})

		It("finds licenses by their whole label", func() {
			// when
			hits := index.Search("apache-2.0")

			// then
			Expect(hits).To(HaveLen(2))
		})

		It("does not find licenses by a substring", func() {
			// when
			hits := index.Search("ache")

			// then
			Expect(hits).To(BeEmpty(), "licenses match by name, not substring")
		})
	})

	It("loads a cached index as fresh within the TTL", func() {
		// given
		indexPath := registry.IndexPath(GinkgoT().TempDir())
		Expect(registry.Build(context.Background(), fetcher, repos, false, nil).Save(indexPath)).To(Succeed())

		// when
		loaded, err := registry.LoadIndexAny(indexPath, time.Hour)

		// then
		Expect(err).NotTo(HaveOccurred())
		Expect(loaded.Fresh).To(BeTrue())
		Expect(loaded.Index.Entries).To(HaveLen(3))
	})

	It("loads a cached index older than the TTL as stale", func() {
		// given
		indexPath := registry.IndexPath(GinkgoT().TempDir())
		index := registry.Build(context.Background(), fetcher, repos, false, nil)
		index.BuiltAt = time.Now().Add(-2 * time.Hour)
		Expect(index.Save(indexPath)).To(Succeed())

		// when
		stale, err := registry.LoadIndexAny(indexPath, time.Hour)

		// then
		Expect(err).NotTo(HaveOccurred())
		Expect(stale.Fresh).To(BeFalse())
		Expect(stale.Index.Entries).To(HaveLen(3), "stale indexes are still returned")
	})

	It("loads no index when there is no cache", func() {
		// when
		missing, err := registry.LoadIndexAny(filepath.Join(GinkgoT().TempDir(), "none.json"), time.Hour)

		// then
		Expect(err).NotTo(HaveOccurred())
		Expect(missing.Index).To(BeNil())
	})

	It("merges per-repository results without touching the original", func() {
		// given
		index := registry.Build(context.Background(), fetcher, repos, false, nil)

		// when
		merged := index.Merge(repos[0], []registry.Entry{{Name: "new", Path: "new", Repo: repos[0]}}, nil)

		// then
		Expect(index.Entries).To(HaveLen(3))
		Expect(merged.Search("")).To(HaveLen(2))
		Expect(merged.Search("new")).To(HaveLen(1))
	})

	It("keeps the last good entries of a repository that fails", func() {
		// given
		index := registry.Build(context.Background(), fetcher, repos, false, nil)
		merged := index.Merge(repos[0], []registry.Entry{{Name: "new", Path: "new", Repo: repos[0]}}, nil)

		// when
		failed := merged.Merge(repos[1], nil, errors.New("boom"))

		// then
		Expect(failed.Entries).To(HaveLen(2), "keeps the last good entries")
		Expect(failed.Errors).To(HaveKeyWithValue("https://x/b", "boom"))
	})

	It("clears the error of a repository that is indexed again", func() {
		// given
		index := registry.Build(context.Background(), fetcher, repos, false, nil)
		merged := index.Merge(repos[0], []registry.Entry{{Name: "new", Path: "new", Repo: repos[0]}}, nil)
		failed := merged.Merge(repos[1], nil, errors.New("boom"))

		// when
		fixed := failed.Merge(repos[2], nil, nil)

		// then
		Expect(fixed.Errors).NotTo(HaveKey("https://x/down"))
	})

	It("marks repositories as scanned without touching the original", func() {
		// given
		index := registry.Build(context.Background(), fetcher, repos[:1], false, nil)
		extra := registry.Repo{Name: "c", URL: "https://x/c", Ref: "v1"}

		// when
		marked := index.WithScanned(extra)

		// then
		Expect(index.Scanned).NotTo(HaveKey("https://x/c#v1"))
		Expect(marked.Scanned).To(HaveKeyWithValue("https://x/c#v1", index.BuiltAt))
		Expect(marked.Scanned).To(HaveKeyWithValue("https://x/a", index.Scanned["https://x/a"]))
		Expect(marked.Missing([]registry.Repo{repos[0], extra})).To(BeEmpty())
	})

	It("reports repositories that were never indexed", func() {
		// given
		index := registry.Build(context.Background(), fetcher, repos[:2], false, nil)
		extra := registry.Repo{Name: "c", URL: "https://x/c"}

		// when
		missing := index.Missing(append(repos, extra))

		// then
		Expect(missing).To(Equal([]registry.Repo{repos[2], extra}))
	})

	It("does not report repositories that failed recently", func() {
		// given
		index := registry.Build(context.Background(), fetcher, repos, false, nil)

		// when
		missing := index.Missing(repos)

		// then
		Expect(missing).To(BeEmpty(), "recent failures are not retried")
	})

	It("reports repositories that failed long ago", func() {
		// given
		index := registry.Build(context.Background(), fetcher, repos, false, nil)
		index.Scanned["https://x/down"] = time.Now().Add(-2 * registry.ErrorRetry)

		// when
		missing := index.Missing(repos)

		// then
		Expect(missing).To(Equal([]registry.Repo{repos[2]}))
	})

	It("drops the entries and errors of repositories no longer configured", func() {
		// given
		index := registry.Build(context.Background(), fetcher, repos, false, nil)
		index.Scanned["https://x/down"] = time.Now().Add(-2 * registry.ErrorRetry)

		// when
		retained := index.Retain(repos[:1])

		// then
		Expect(retained.Entries).To(HaveLen(2))
		Expect(retained.Errors).To(BeEmpty())
	})

	It("reports a repository whose ref changed as missing", func() {
		// given
		index := registry.Build(context.Background(), fetcher, repos[:2], false, nil)
		moved := registry.Repo{Name: "a", URL: "https://x/a", Ref: "v2"}

		// when
		missing := index.Missing([]registry.Repo{moved, repos[1]})

		// then
		Expect(missing).To(Equal([]registry.Repo{moved}))
	})

	It("keeps the entries of a repository whose ref changed until it is re-indexed", func() {
		// given
		index := registry.Build(context.Background(), fetcher, repos[:2], false, nil)
		moved := registry.Repo{Name: "a", URL: "https://x/a", Ref: "v2"}

		// when
		retained := index.Retain([]registry.Repo{moved})

		// then
		Expect(retained.Entries).To(HaveLen(2), "old entries stay until re-indexed")
	})

	It("returns the index itself when no repository changed", func() {
		// given
		index := registry.Build(context.Background(), fetcher, repos[:2], false, nil)

		// when
		retained := index.Retain(repos[:2])

		// then
		Expect(retained).To(BeIdenticalTo(index), "unchanged repositories need no copy")
	})

	It("labels entries with the current repository details", func() {
		// given
		index := registry.Build(context.Background(), fetcher, repos[:2], false, nil)
		renamed := repos[0]
		renamed.Name = "renamed"

		// when
		retained := index.Retain([]registry.Repo{renamed, repos[1]})

		// then
		Expect(entryRepoNames(retained.Entries, renamed.URL)).To(HaveEach("renamed"))
		Expect(index.Entries[0].Repo.Name).NotTo(Equal("renamed"), "the original is untouched")
	})

	It("loads caches written before scan times were recorded", func() {
		// given
		indexPath := filepath.Join(GinkgoT().TempDir(), "index.json")
		Expect(os.WriteFile(indexPath, []byte(`{"built_at":"2020-01-01T00:00:00Z","entries":[{"name":"pdf","path":"pdf","repo":{"name":"a","url":"https://x/a"}}],"errors":{"https://x/down":"x"}}`), 0o644)).To(Succeed())

		// when
		cached, err := registry.LoadIndexAny(indexPath, time.Hour)

		// then
		Expect(err).NotTo(HaveOccurred())
		Expect(cached.Fresh).To(BeFalse())
		Expect(cached.Index.Missing(repos)).To(Equal([]registry.Repo{repos[1], repos[2]}))
	})

	It("saves atomically without leaving temp files", func() {
		// given
		dir := GinkgoT().TempDir()
		indexPath := registry.IndexPath(dir)
		index := registry.Build(context.Background(), fetcher, repos, false, nil)
		Expect(index.Save(indexPath)).To(Succeed())

		// when
		err := index.Save(indexPath)

		// then
		Expect(err).NotTo(HaveOccurred())
		Expect(os.ReadDir(dir)).To(HaveLen(1))
	})
})

var _ = Describe("Indexer", func() {
	var (
		fetcher countingFetcher
		repos   []registry.Repo
		indexer *registry.Indexer
	)

	BeforeEach(func() {
		dirA := GinkgoT().TempDir()
		Expect(testutil.WriteFiles(dirA, map[string]string{"pdf/SKILL.md": testutil.SkillMD("pdf", "PDF", "")})).To(Succeed())
		dirB := GinkgoT().TempDir()
		Expect(testutil.WriteFiles(dirB, map[string]string{"docx/SKILL.md": testutil.SkillMD("docx", "Word", "")})).To(Succeed())
		fetcher = countingFetcher{dirs: fakeFetcher{"https://x/a": dirA, "https://x/b": dirB}, calls: map[string]int{}}
		repos = []registry.Repo{{Name: "a", URL: "https://x/a"}, {Name: "b", URL: "https://x/b"}}
		indexer = &registry.Indexer{Fetcher: &fetcher, Path: registry.IndexPath(GinkgoT().TempDir()), Repos: func() []registry.Repo { return repos }, TTL: time.Hour}
	})

	// addRepoC adds a third reachable repository, https://x/c.
	addRepoC := func() {
		dirC := GinkgoT().TempDir()
		Expect(testutil.WriteFiles(dirC, map[string]string{"go/SKILL.md": testutil.SkillMD("go", "Go", "")})).To(Succeed())
		fetcher.dirs["https://x/c"] = dirC
		repos = append(repos, registry.Repo{Name: "c", URL: "https://x/c"})
	}

	// doneCount returns how many repositories the current build has indexed.
	doneCount := func() int { return statusOf(indexer).Done }

	It("builds once even when started concurrently and saves the result", func() {
		// given
		firstDone := indexer.Start(context.Background(), false, nil)

		// when
		secondDone := indexer.Start(context.Background(), false, nil)

		// then
		Eventually(firstDone).Should(BeClosed())
		Eventually(secondDone).Should(BeClosed())
		Expect(fetcher.count()).To(Equal(map[string]int{"https://x/a": 1, "https://x/b": 1}))
		Expect(statusOf(indexer).Building).To(BeFalse())
		Expect(statusOf(indexer).Done).To(Equal(2))
		Expect(indexOf(indexer).Entries).To(HaveLen(2))
		Expect(cacheIsFresh(indexer.Path)).To(BeTrue())
		Expect(loadCache(indexer.Path).Entries).To(HaveLen(2))
	})

	It("uses a fresh cache without fetching again", func() {
		// given
		_, err := indexer.Wait(context.Background(), false, nil)
		Expect(err).NotTo(HaveOccurred())
		second := &registry.Indexer{Fetcher: &fetcher, Path: indexer.Path, Repos: indexer.Repos, TTL: time.Hour}

		// when
		done := second.Start(context.Background(), false, nil)

		// then
		Eventually(done).Should(BeClosed())
		Expect(fetcher.count()).To(Equal(map[string]int{"https://x/a": 1, "https://x/b": 1}))
	})

	It("indexes only new repositories of a fresh cache", func() {
		// given
		_, err := indexer.Wait(context.Background(), false, nil)
		Expect(err).NotTo(HaveOccurred())
		second := &registry.Indexer{Fetcher: &fetcher, Path: indexer.Path, Repos: indexer.Repos, TTL: time.Hour}
		Eventually(second.Start(context.Background(), false, nil)).Should(BeClosed())
		addRepoC()

		// when
		index, err := second.Wait(context.Background(), false, nil)

		// then
		Expect(err).NotTo(HaveOccurred())
		Expect(index.Entries).To(HaveLen(3))
		Expect(fetcher.count()).To(Equal(map[string]int{"https://x/a": 1, "https://x/b": 1, "https://x/c": 1}))
	})

	It("converts a cache written before scan times were recorded", func() {
		// given
		pinned := registry.Repo{Name: "c", URL: "https://x/c", Ref: "v1"}
		repos = append(repos, pinned)
		built := time.Now().UTC().Add(-time.Minute).Format(time.RFC3339)
		old := `{"format":1,"built_at":"` + built + `","entries":[{"name":"pdf","path":"pdf","repo":{"name":"a","url":"https://x/a"}}],"errors":{"https://x/c":"boom"}}`
		Expect(os.WriteFile(indexer.Path, []byte(old), 0o644)).To(Succeed())

		// when
		index, err := indexer.Wait(context.Background(), false, nil)

		// then
		Expect(err).NotTo(HaveOccurred())
		Expect(fetcher.count()).To(Equal(map[string]int{"https://x/b": 1}),
			"c failed at its pinned ref; b left no trace, so it may be new")
		Expect(index.Errors).To(HaveKey("https://x/c"))
		Expect(loadCache(indexer.Path).Scanned).To(SatisfyAll(
			HaveKey("https://x/a"),
			HaveKey("https://x/b"),
			HaveKey("https://x/c#v1"),
		), "the converted cache is saved")
	})

	It("re-indexes a repository whose ref changed since an old cache was built", func() {
		// given
		repos[0].Ref = "v2"
		built := time.Now().UTC().Add(-time.Minute).Format(time.RFC3339)
		old := `{"format":1,"built_at":"` + built + `","entries":[{"name":"pdf","path":"pdf","repo":{"name":"a","url":"https://x/a"}},{"name":"docx","path":"docx","repo":{"name":"b","url":"https://x/b"}}]}`
		Expect(os.WriteFile(indexer.Path, []byte(old), 0o644)).To(Succeed())

		// when
		index, err := indexer.Wait(context.Background(), false, nil)

		// then
		Expect(err).NotTo(HaveOccurred())
		Expect(fetcher.count()).To(Equal(map[string]int{"https://x/a": 1}))
		Expect(index.Scanned).To(HaveKey("https://x/a#v2"))
	})

	It("saves a converted old cache in the background", func() {
		// given
		built := time.Now().UTC().Add(-time.Minute).Format(time.RFC3339)
		old := `{"format":1,"built_at":"` + built + `","entries":[{"name":"pdf","path":"pdf","repo":{"name":"a","url":"https://x/a"}},{"name":"docx","path":"docx","repo":{"name":"b","url":"https://x/b"}}]}`
		Expect(os.WriteFile(indexer.Path, []byte(old), 0o644)).To(Succeed())

		// when
		done := indexer.Start(context.Background(), false, nil)

		// then
		Eventually(done).Should(BeClosed())
		Expect(fetcher.count()).To(BeEmpty())
		Expect(statusOf(indexer).Building).To(BeFalse())
		Expect(statusOf(indexer).Err).NotTo(HaveOccurred())
		Expect(os.ReadFile(indexer.Path)).To(ContainSubstring(`"scanned"`))
	})

	Context("with a cache of an older format", func() {
		BeforeEach(func() {
			built := time.Now().UTC().Add(-time.Minute).Format(time.RFC3339)
			old := `{"built_at":"` + built + `","entries":[{"name":"pdf","path":"pdf","repo":{"name":"a","url":"https://x/a"}}],"scanned":{"https://x/a":"` + built + `","https://x/b":"` + built + `"}}`
			Expect(os.WriteFile(indexer.Path, []byte(old), 0o644)).To(Succeed())
		})

		It("serves the cache as stale", func() {
			// when
			cached, err := registry.LoadIndexAny(indexer.Path, time.Hour)

			// then
			Expect(err).NotTo(HaveOccurred())
			Expect(cached.Fresh).To(BeFalse())
			Expect(cached.Index.Entries).To(HaveLen(1), "still served while it is rebuilt")
		})

		It("rebuilds the cache", func() {
			// when
			index, err := indexer.Wait(context.Background(), false, nil)

			// then
			Expect(err).NotTo(HaveOccurred())
			Expect(fetcher.count()).To(Equal(map[string]int{"https://x/a": 1, "https://x/b": 1}))
			Expect(index.Format).To(Equal(registry.IndexFormat))
		})
	})

	It("serves requests made during a build before completing it", func() {
		// given
		fetcher.gate, fetcher.gateURL = make(chan struct{}), "https://x/b"
		done := indexer.Start(context.Background(), false, nil)
		Eventually(doneCount).Should(Equal(1))
		addRepoC()
		Expect(indexer.Start(context.Background(), true, nil)).To(Equal(done), "joins the running build")
		indexer.Start(context.Background(), false, nil)

		// when
		close(fetcher.gate)

		// then
		Eventually(done).Should(BeClosed())
		Expect(statusOf(indexer).Building).To(BeFalse())
		Expect(indexOf(indexer).Entries).To(HaveLen(3))
		Expect(fetcher.refreshed).To(Equal(3), "the queued refresh re-fetched every repository once")
	})

	It("reports progress to every queued caller and survives a cancelled one", func() {
		// given
		fetcher.gate, fetcher.gateURL = make(chan struct{}), "https://x/b"
		done := indexer.Start(context.Background(), false, nil)
		Eventually(doneCount).Should(Equal(1))
		var callsMu sync.Mutex
		calls := map[string]int{}
		counter := func(name string) registry.Progress {
			return func(int, int, registry.Repo, []registry.Entry, error) {
				callsMu.Lock()
				defer callsMu.Unlock()
				calls[name]++
			}
		}
		callCounts := func() map[string]int {
			callsMu.Lock()
			defer callsMu.Unlock()
			return maps.Clone(calls)
		}
		indexer.Start(context.Background(), true, counter("live"))
		dead, cancel := context.WithCancel(context.Background())
		cancel()
		indexer.Start(dead, false, counter("cancelled"))

		// when
		close(fetcher.gate)

		// then
		Eventually(done).Should(BeClosed())
		Expect(statusOf(indexer).Err).NotTo(HaveOccurred(), "the follow-up build ran with the live context")
		Expect(callCounts()).To(Equal(map[string]int{"live": 2, "cancelled": 2}))
	})

	It("retries when the joined build timed out through another caller", func() {
		// given
		fetcher.gate, fetcher.gateURL = make(chan struct{}), "https://x/b"
		ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
		defer cancel()
		done := indexer.Start(ctx, false, nil)
		Eventually(done).Should(BeClosed())
		Expect(statusOf(indexer).Err).To(MatchError(context.DeadlineExceeded))
		close(fetcher.gate)

		// when
		index, err := indexer.Wait(context.Background(), false, nil)

		// then
		Expect(err).NotTo(HaveOccurred())
		Expect(index.Entries).To(HaveLen(2))
	})

	It("drops removed repositories from a fresh index", func() {
		// given
		_, err := indexer.Wait(context.Background(), false, nil)
		Expect(err).NotTo(HaveOccurred())
		repos = repos[:1]

		// when
		index, err := indexer.Wait(context.Background(), false, nil)

		// then
		Expect(err).NotTo(HaveOccurred())
		Expect(index.Entries).To(HaveLen(1))
		Expect(index.Scanned).NotTo(HaveKey("https://x/b"))
		Expect(loadCache(indexer.Path).Entries).To(HaveLen(1), "the trimmed index is saved")
		Expect(loadCache(indexer.Path).Scanned).NotTo(HaveKey("https://x/b"))
	})

	It("does not fail when only saving a trimmed index fails", func() {
		// given
		_, err := indexer.Wait(context.Background(), false, nil)
		Expect(err).NotTo(HaveOccurred())
		dir := filepath.Dir(indexer.Path)
		Expect(os.RemoveAll(dir)).To(Succeed())
		Expect(os.WriteFile(dir, nil, 0o644)).To(Succeed(), "saving into it fails")
		repos = repos[:1]

		// when
		index, err := indexer.Wait(context.Background(), false, nil)

		// then
		Expect(err).NotTo(HaveOccurred())
		Expect(index.Entries).To(HaveLen(1))
	})

	Context("when a request queued during a cancelled build only drops repositories", func() {
		var (
			done   <-chan struct{}
			cancel context.CancelFunc
		)

		BeforeEach(func() {
			_, err := indexer.Wait(context.Background(), false, nil)
			Expect(err).NotTo(HaveOccurred())
			addRepoC()
			fetcher.gate, fetcher.gateURL = make(chan struct{}), "https://x/c"
			var ctx context.Context
			ctx, cancel = context.WithCancel(context.Background())
			done = indexer.Start(ctx, false, nil)
			DeferCleanup(func() {
				cancel()
				Eventually(done).Should(BeClosed())
			})
			Eventually(func() int { return fetcher.count()["https://x/c"] }).Should(Equal(1))
			repos = repos[:1] // drops b, which is indexed, and c
			indexer.Start(context.Background(), false, nil)
		})

		It("keeps the cancellation", func() {
			// when
			cancel()

			// then
			Eventually(done).Should(BeClosed())
			Expect(statusOf(indexer).Err).To(MatchError(context.Canceled), "saving does not hide the cancelled round")
			Expect(loadCache(indexer.Path).Entries).To(HaveLen(1), "the trimmed index is saved")
		})

		It("serves the trimmed index afterwards", func() {
			// given
			cancel()
			Eventually(done).Should(BeClosed())

			// when
			index, err := indexer.Wait(context.Background(), false, nil)

			// then
			Expect(err).NotTo(HaveOccurred())
			Expect(index.Entries).To(HaveLen(1))
		})
	})

	It("saves an index trimmed by a request queued during a build", func() {
		// given
		_, err := indexer.Wait(context.Background(), false, nil)
		Expect(err).NotTo(HaveOccurred())
		addRepoC()
		fetcher.gate, fetcher.gateURL = make(chan struct{}), "https://x/c"
		done := indexer.Start(context.Background(), false, nil)
		repos = repos[:1]
		indexer.Start(context.Background(), false, nil)

		// when
		close(fetcher.gate)

		// then
		Eventually(done).Should(BeClosed())
		Expect(loadCache(indexer.Path).Entries).To(HaveLen(1))
		Expect(loadCache(indexer.Path).Scanned).To(HaveLen(1))
	})

	It("rebuilds for a waiter whose build was cancelled by another caller", func() {
		// given
		fetcher.gate, fetcher.gateURL = make(chan struct{}), "https://x/b"
		ctx, cancel := context.WithCancel(context.Background())
		indexer.Start(ctx, false, nil)
		got := make(chan *registry.Index)
		go func() {
			defer GinkgoRecover()
			index, err := indexer.Wait(context.Background(), false, nil)
			Expect(err).NotTo(HaveOccurred())
			got <- index
		}()
		Eventually(doneCount).Should(Equal(1))
		cancel()
		var received *registry.Index

		// when
		close(fetcher.gate)

		// then
		Eventually(got).Should(Receive(&received))
		Expect(received.Entries).To(HaveLen(2))
	})

	It("completes a cancelled first build on the next start", func() {
		// given
		fetcher.gate, fetcher.gateURL = make(chan struct{}), "https://x/b"
		ctx, cancel := context.WithCancel(context.Background())
		done := indexer.Start(ctx, false, nil)
		Eventually(doneCount).Should(Equal(1))
		cancel()
		Eventually(done).Should(BeClosed())
		close(fetcher.gate)

		// when
		index, err := indexer.Wait(context.Background(), false, nil)

		// then
		Expect(err).NotTo(HaveOccurred())
		Expect(index.Entries).To(HaveLen(2))
		Expect(fetcher.count()).To(Equal(map[string]int{"https://x/a": 2, "https://x/b": 2}), "rebuilt fully")
	})

	Context("rebuilding a stale cache", func() {
		var (
			stale  *registry.Index
			done   <-chan struct{}
			cancel context.CancelFunc
		)

		BeforeEach(func() {
			stale = registry.Build(context.Background(), fetcher.dirs, repos, false, nil)
			stale.BuiltAt = time.Now().Add(-2 * time.Hour)
			Expect(stale.Save(indexer.Path)).To(Succeed())
			fetcher.dirs["block"] = "https://x/b"
			var ctx context.Context
			ctx, cancel = context.WithCancel(context.Background())
			done = indexer.Start(ctx, false, nil)
			DeferCleanup(func() {
				cancel()
				Eventually(done).Should(BeClosed())
			})
			Eventually(doneCount).Should(Equal(1))
		})

		It("serves the stale cache and partial results while rebuilding", func() {
			// when
			index, status := indexer.Snapshot()

			// then
			Expect(status.Building).To(BeTrue())
			Expect(status.Total).To(Equal(2))
			Expect(index.Entries).To(HaveLen(2), "stale entries stay searchable")
		})

		It("does not save a cancelled rebuild", func() {
			// when
			cancel()

			// then
			Eventually(done).Should(BeClosed())
			Expect(statusOf(indexer).Err).To(MatchError(context.Canceled))
			Expect(loadCache(indexer.Path).BuiltAt).To(BeTemporally("~", stale.BuiltAt, time.Second), "cancelled builds are not saved")
		})
	})
})

type countingFetcher struct {
	dirs fakeFetcher
	// gate, if set, holds fetches of gateURL until it is closed.
	gate    chan struct{}
	gateURL string

	mu        sync.Mutex
	calls     map[string]int
	refreshed int
}

func (c *countingFetcher) Fetch(ctx context.Context, sourceURL, ref string, refresh bool) (*source.Checkout, error) {
	c.mu.Lock()
	c.calls[sourceURL]++
	if refresh {
		c.refreshed++
	}
	gate := c.gate
	c.mu.Unlock()
	if gate != nil && sourceURL == c.gateURL {
		select {
		case <-gate:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return c.dirs.Fetch(ctx, sourceURL, ref, refresh)
}

func (c *countingFetcher) count() map[string]int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return maps.Clone(c.calls)
}

var _ = Describe("RemoteSearch", func() {
	It("queries the skills.sh search API", func() {
		// given
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			Expect(r.URL.Path).To(Equal("/api/search"))
			Expect(r.URL.Query().Get("q")).To(Equal("pdf"))
			w.Write([]byte(`{"skills":[{"id":"anthropics/skills/pdf","name":"pdf","installs":42,"source":"anthropics/skills"}]}`))
		}))
		DeferCleanup(server.Close)
		remoteSearch := &registry.RemoteSearch{BaseURL: server.URL, Client: server.Client()}

		// when
		hits, err := remoteSearch.Search(context.Background(), "pdf", 10)

		// then
		Expect(err).NotTo(HaveOccurred())
		Expect(hits).To(ConsistOf(registry.RemoteSkill{ID: "anthropics/skills/pdf", Name: "pdf", Installs: 42, Source: "anthropics/skills"}))
	})

	It("strips control characters from results", func() {
		// given
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Write([]byte(`{"skills":[{"id":"a/b/x","name":"x\u001b[2J","source":"a/b\u202e"}]}`))
		}))
		DeferCleanup(server.Close)
		remoteSearch := &registry.RemoteSearch{BaseURL: server.URL, Client: server.Client()}

		// when
		hits, err := remoteSearch.Search(context.Background(), "x", 1)

		// then
		Expect(err).NotTo(HaveOccurred())
		Expect(hits).To(ConsistOf(registry.RemoteSkill{ID: "a/b/x", Name: "x [2J", Source: "a/b"}))
	})

	It("reports HTTP errors", func() {
		// given
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusForbidden)
		}))
		DeferCleanup(server.Close)
		remoteSearch := &registry.RemoteSearch{BaseURL: server.URL, Client: server.Client()}

		// when
		_, err := remoteSearch.Search(context.Background(), "x", 1)

		// then
		Expect(err).To(MatchError(ContainSubstring("403")))
	})
})

// reposWithURL returns the repositories of repos with the URL repoURL.
func reposWithURL(repos []registry.Repo, repoURL string) []registry.Repo {
	var matching []registry.Repo
	for _, repo := range repos {
		if repo.URL == repoURL {
			matching = append(matching, repo)
		}
	}
	return matching
}

// entryRepoNames returns the repository names of the entries from the
// repository with the URL repoURL.
func entryRepoNames(entries []registry.Entry, repoURL string) []string {
	var names []string
	for _, entry := range entries {
		if entry.Repo.URL == repoURL {
			names = append(names, entry.Repo.Name)
		}
	}
	return names
}

// statusOf returns the current status of indexer.
func statusOf(indexer *registry.Indexer) registry.IndexStatus {
	_, status := indexer.Snapshot()
	return status
}

// indexOf returns the current index of indexer.
func indexOf(indexer *registry.Indexer) *registry.Index {
	index, _ := indexer.Snapshot()
	return index
}

// loadCache returns the index cached at indexPath.
func loadCache(indexPath string) *registry.Index {
	GinkgoHelper()
	cached, err := registry.LoadIndexAny(indexPath, time.Hour)
	Expect(err).NotTo(HaveOccurred())
	return cached.Index
}

// cacheIsFresh reports whether the index cached at indexPath is younger than
// an hour.
func cacheIsFresh(indexPath string) bool {
	GinkgoHelper()
	cached, err := registry.LoadIndexAny(indexPath, time.Hour)
	Expect(err).NotTo(HaveOccurred())
	return cached.Fresh
}
