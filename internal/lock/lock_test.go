package lock_test

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/Joessst-Dev/faehigkeiten/internal/agent"
	"github.com/Joessst-Dev/faehigkeiten/internal/lock"
)

var _ = Describe("Lockfile", func() {
	var lockPath string

	BeforeEach(func() {
		lockPath = filepath.Join(GinkgoT().TempDir(), lock.FileName)
	})

	It("resolves the path for project scope", func() {
		// when
		resolved, err := lock.PathFor(agent.ScopeProject, "/repo", "/cfg")

		// then
		Expect(err).NotTo(HaveOccurred())
		Expect(resolved).To(Equal(filepath.Join("/repo", lock.FileName)))
	})

	It("resolves the path for global scope", func() {
		// when
		resolved, err := lock.PathFor(agent.ScopeGlobal, "", "/cfg")

		// then
		Expect(err).NotTo(HaveOccurred())
		Expect(resolved).To(Equal(filepath.Join("/cfg", lock.GlobalFileName)))
	})

	It("requires a project root for project scope", func() {
		// when
		_, err := lock.PathFor(agent.ScopeProject, "", "/cfg")

		// then
		Expect(err).To(HaveOccurred())
	})

	It("loads an empty lockfile when none exists", func() {
		// when
		lockfile, err := lock.Load(lockPath)

		// then
		Expect(err).NotTo(HaveOccurred())
		Expect(lockfile.Skills).To(BeEmpty())
		Expect(lockfile.Path()).To(Equal(lockPath))
	})

	It("round-trips entries sorted by name", func() {
		// given
		lockfile, _ := lock.Load(lockPath)
		now := time.Date(2026, 10, 8, 12, 0, 0, 0, time.UTC)
		lockfile.Upsert(lock.Entry{Name: "zeta", Source: "s", Path: "zeta", Agents: []string{"codex"}, Tracking: lock.TrackHash, Hash: "sha256:abc", InstalledAt: now})
		lockfile.Upsert(lock.Entry{Name: "alpha", Source: "s", Path: "alpha", Agents: []string{"claude-code"}, Tracking: lock.TrackVersion, Version: "1.0.0", InstalledAt: now})
		Expect(lockfile.Save()).To(Succeed())

		// when
		loaded, err := lock.Load(lockPath)

		// then
		Expect(err).NotTo(HaveOccurred())
		Expect(loaded.Skills).To(HaveLen(2))
		Expect(loaded.Skills[0].Name).To(Equal("alpha"))
		Expect(loaded.Skills[1].Hash).To(Equal("sha256:abc"))
		Expect(loaded.Skills[1].InstalledAt.Equal(now)).To(BeTrue())
	})

	It("replaces entries with the same name", func() {
		// given
		lockfile, _ := lock.Load(lockPath)
		lockfile.Upsert(lock.Entry{Name: "a", Version: "1"})

		// when
		lockfile.Upsert(lock.Entry{Name: "a", Version: "2"})

		// then
		Expect(lockfile.Skills).To(HaveLen(1))
		entry, ok := lockfile.Get("a")
		Expect(ok).To(BeTrue())
		Expect(entry.Version).To(Equal("2"))
	})

	It("keeps the file once the last entry is removed", func() {
		// given
		lockfile, _ := lock.Load(lockPath)
		lockfile.Upsert(lock.Entry{Name: "a"})
		Expect(lockfile.Save()).To(Succeed())
		Expect(lockfile.Remove("a")).To(BeTrue())

		// when
		err := lockfile.Save()

		// then
		Expect(err).NotTo(HaveOccurred())
		loaded, err := lock.Load(lockPath)
		Expect(err).NotTo(HaveOccurred())
		Expect(loaded.Exists()).To(BeTrue())
		Expect(loaded.Skills).To(BeEmpty())
	})

	Context("when the save hook fails", func() {
		var (
			lockfile    *lock.File
			hookFailure error
			hookCalls   [][]string
		)

		BeforeEach(func() {
			lockfile, _ = lock.Load(lockPath)
			lockfile.Upsert(lock.Entry{Name: "a"})
			Expect(lockfile.Save()).To(Succeed())

			hookCalls = nil
			hookFailure = errors.New("shared lockfile is busy")
			lockfile.OnSave = func(_ *lock.File, changed []string) error {
				hookCalls = append(hookCalls, changed)
				return hookFailure
			}
			lockfile.Upsert(lock.Entry{Name: "b"})
			Expect(lockfile.Remove("a")).To(BeTrue())
		})

		It("writes the lockfile and keeps the changes", func() {
			// when
			err := lockfile.Save()

			// then
			Expect(err).To(MatchError(hookFailure))
			Expect(err).To(MatchError(lock.ErrNotShared))
			Expect(lockfile.Changed()).To(Equal([]string{"a", "b"}))
		})

		It("lets a later run load the names that were not shared", func() {
			// given
			Expect(lockfile.Save()).To(MatchError(lock.ErrNotShared))

			// when
			loaded, err := lock.Load(lockPath)

			// then
			Expect(err).NotTo(HaveOccurred())
			Expect(loaded.Skills).To(HaveLen(1))
			Expect(loaded.Skills[0].Name).To(Equal("b"))
			Expect(loaded.Unshared).To(Equal([]string{"a", "b"}))
			Expect(loaded.Changed()).To(Equal([]string{"a", "b"}))
		})

		It("shares the kept changes in a later run", func() {
			// given
			Expect(lockfile.Save()).To(MatchError(lock.ErrNotShared))
			loaded, err := lock.Load(lockPath)
			Expect(err).NotTo(HaveOccurred())
			loaded.OnSave = func(_ *lock.File, changed []string) error {
				hookCalls = append(hookCalls, changed)
				return nil
			}

			// when
			err = loaded.Save()

			// then
			Expect(err).NotTo(HaveOccurred())
			Expect(hookCalls).To(Equal([][]string{{"a", "b"}, {"a", "b"}}))
			Expect(loaded.Changed()).To(BeEmpty())
			Expect(os.ReadFile(lockPath)).NotTo(ContainSubstring("unshared"))
		})
	})

	It("writes a new lockfile that holds only unshared removals", func() {
		// given
		lockfile, _ := lock.Load(lockPath)
		lockfile.Upsert(lock.Entry{Name: "a"})
		Expect(lockfile.Remove("a")).To(BeTrue())
		lockfile.OnSave = func(*lock.File, []string) error { return errors.New("busy") }

		// when
		err := lockfile.Save()

		// then
		Expect(err).To(MatchError(lock.ErrNotShared))
		loaded, err := lock.Load(lockPath)
		Expect(err).NotTo(HaveOccurred())
		Expect(loaded.Skills).To(BeEmpty())
		Expect(loaded.Changed()).To(Equal([]string{"a"}))
	})

	It("rejects invalid unshared names", func() {
		// given
		Expect(os.WriteFile(lockPath, []byte("version: 1\nskills: []\nunshared: [../x]\n"), 0o644)).To(Succeed())

		// when
		_, err := lock.Load(lockPath)

		// then
		Expect(err).To(MatchError(ContainSubstring("invalid skill name")))
	})

	It("loads a missing lockfile as not existing", func() {
		// when
		lockfile, _ := lock.Load(lockPath)

		// then
		Expect(lockfile.Exists()).To(BeFalse())
	})

	It("does not create a file for an empty lockfile", func() {
		// given
		lockfile, _ := lock.Load(lockPath)

		// when
		err := lockfile.Save()

		// then
		Expect(err).NotTo(HaveOccurred())
		_, err = os.Stat(lockPath)
		Expect(os.IsNotExist(err)).To(BeTrue())
	})

	It("initializes an empty lockfile", func() {
		// given
		lockfile, _ := lock.Load(lockPath)

		// when
		err := lockfile.Init()

		// then
		Expect(err).NotTo(HaveOccurred())
		data, err := os.ReadFile(lockPath)
		Expect(err).NotTo(HaveOccurred())
		Expect(string(data)).To(ContainSubstring("skills: []"))
	})

	It("loads an initialized lockfile as existing and empty", func() {
		// given
		lockfile, _ := lock.Load(lockPath)
		Expect(lockfile.Init()).To(Succeed())

		// when
		loaded, err := lock.Load(lockPath)

		// then
		Expect(err).NotTo(HaveOccurred())
		Expect(loaded.Exists()).To(BeTrue())
		Expect(loaded.Skills).To(BeEmpty())
	})

	It("refuses to initialize a loaded lockfile that exists", func() {
		// given
		lockfile, _ := lock.Load(lockPath)
		Expect(lockfile.Init()).To(Succeed())
		loaded, err := lock.Load(lockPath)
		Expect(err).NotTo(HaveOccurred())

		// when
		err = loaded.Init()

		// then
		Expect(err).To(MatchError(fs.ErrExist))
	})

	It("initializes a lockfile only once", func() {
		// given
		lockfile, _ := lock.Load(lockPath)
		Expect(lockfile.Init()).To(Succeed())

		// when
		err := lockfile.Init()

		// then
		Expect(err).To(MatchError(fs.ErrExist))
	})

	It("does not overwrite a lockfile created after loading when initializing", func() {
		// given
		stale, _ := lock.Load(lockPath)
		lockfile, _ := lock.Load(lockPath)
		lockfile.Upsert(lock.Entry{Name: "a"})
		Expect(lockfile.Save()).To(Succeed())

		// when
		err := stale.Init()

		// then
		Expect(err).To(MatchError(fs.ErrExist))
		loaded, err := lock.Load(lockPath)
		Expect(err).NotTo(HaveOccurred())
		Expect(loaded.Skills).To(HaveLen(1))
	})

	It("refuses lockfiles from newer releases", func() {
		// given
		Expect(os.WriteFile(lockPath, []byte("version: 99\nskills: []\n"), 0o644)).To(Succeed())

		// when
		_, err := lock.Load(lockPath)

		// then
		Expect(err).To(MatchError(ContainSubstring("upgrade")))
	})

	DescribeTable("rejects entries that escape the skill directories",
		func(name, path string) {
			// given
			Expect(os.WriteFile(lockPath, []byte("version: 1\nskills:\n  - name: "+name+"\n    path: "+path+"\n"), 0o644)).To(Succeed())

			// when
			_, err := lock.Load(lockPath)

			// then
			Expect(err).To(MatchError(ContainSubstring("invalid")))
		},
		Entry("parent name", "'../../victim'", "skills/x"),
		Entry("nested name", "'a/b'", "skills/x"),
		Entry("windows separator", `'a\b'`, "skills/x"),
		Entry("dot dot", "'..'", "skills/x"),
		Entry("empty name", "''", "skills/x"),
		Entry("parent path", "x", "'../../home/u/.ssh'"),
		Entry("absolute path", "x", "/etc"),
		Entry("hidden name", "'.ssh'", "skills/x"),
		Entry("drive or stream separator", "'c:x'", "skills/x"),
		Entry("escape sequence in name", `"x\e[2J"`, "skills/x"),
		Entry("escape sequence in path", "x", `"skills/\e[2J"`),
	)

	It("rejects control characters in other fields", func() {
		// given
		Expect(os.WriteFile(lockPath, []byte("version: 1\nskills:\n  - name: x\n    source: \"https://e.com/\\e]8;;x\"\n"), 0o644)).To(Succeed())

		// when
		_, err := lock.Load(lockPath)

		// then
		Expect(err).To(MatchError(ContainSubstring("invalid value")))
	})

	It("accepts root-level skills", func() {
		// given
		Expect(os.WriteFile(lockPath, []byte("version: 1\nskills:\n  - name: solo\n    path: .\n"), 0o644)).To(Succeed())

		// when
		_, err := lock.Load(lockPath)

		// then
		Expect(err).NotTo(HaveOccurred())
	})

	DescribeTable("ParseTracking accepts the tracking modes",
		func(input string, want lock.Tracking) {
			// when
			tracking, err := lock.ParseTracking(input)

			// then
			Expect(err).NotTo(HaveOccurred())
			Expect(tracking).To(Equal(want))
		},
		Entry("version", "version", lock.TrackVersion),
		Entry("hash uppercase", "HASH", lock.TrackHash),
		Entry("none", "none", lock.TrackNone),
	)

	DescribeTable("ParseTracking rejects unknown modes",
		func(input string) {
			// when
			_, err := lock.ParseTracking(input)

			// then
			Expect(err).To(HaveOccurred())
		},
		Entry("invalid", "sometimes"),
	)
})
