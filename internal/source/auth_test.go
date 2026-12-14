package source_test

import (
	"context"
	"net/http"
	"net/http/cgi"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/go-git/go-git/v5/plumbing/transport"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/Joessst-Dev/faehigkeiten/internal/source"
	"github.com/Joessst-Dev/faehigkeiten/internal/testutil"
)

var _ = Describe("Authentication", func() {
	var (
		ctx        context.Context
		sourceURL  string
		scratchDir string
	)

	BeforeEach(func() {
		gitBinary, err := exec.LookPath("git")
		if err != nil {
			Skip("git is not installed")
		}
		ctx = context.Background()
		root := GinkgoT().TempDir()
		repo, err := testutil.InitRepo(filepath.Join(root, "skills"), map[string]string{"skills/a/SKILL.md": testutil.SkillMD("a", "A", "")})
		Expect(err).NotTo(HaveOccurred())
		head, err := repo.Head()
		Expect(err).NotTo(HaveOccurred())
		_, err = repo.CreateTag("v1.0.0", head.Hash(), nil)
		Expect(err).NotTo(HaveOccurred())
		scratchDir = GinkgoT().TempDir()

		backend := &cgi.Handler{
			Path: gitBinary,
			Args: []string{"http-backend"},
			Env:  []string{"GIT_PROJECT_ROOT=" + root, "GIT_HTTP_EXPORT_ALL=1"},
		}
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if user, pass, ok := r.BasicAuth(); !ok || user != "me" || pass != "secret" {
				w.Header().Set("WWW-Authenticate", `Basic realm="git"`)
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			backend.ServeHTTP(w, r)
		}))
		DeferCleanup(server.Close)
		sourceURL = server.URL + "/skills/.git"

		// Isolate git from the developer's own configuration and helpers.
		GinkgoT().Setenv("HOME", GinkgoT().TempDir())
		GinkgoT().Setenv("XDG_CONFIG_HOME", GinkgoT().TempDir())
		GinkgoT().Setenv("GIT_CONFIG_NOSYSTEM", "1")
	})

	useHelper := func(helper string) {
		GinkgoT().Setenv("GIT_CONFIG_COUNT", "1")
		GinkgoT().Setenv("GIT_CONFIG_KEY_0", "credential.helper")
		GinkgoT().Setenv("GIT_CONFIG_VALUE_0", helper)
	}

	It("clones with credentials from git's credential helper", func() {
		// given
		useHelper("!f() { echo username=me; echo password=secret; }; f")
		dir := filepath.Join(GinkgoT().TempDir(), "clone")

		// when
		err := source.Clone(ctx, sourceURL, "", dir)

		// then
		Expect(err).NotTo(HaveOccurred())
		Expect(filepath.Join(dir, "skills", "a", "SKILL.md")).To(BeAnExistingFile())
	})

	It("pulls with credentials from git's credential helper", func() {
		// given
		useHelper("!f() { echo username=me; echo password=secret; }; f")
		dir := filepath.Join(GinkgoT().TempDir(), "clone")
		Expect(source.Clone(ctx, sourceURL, "", dir)).To(Succeed())

		// when
		err := source.Pull(ctx, dir)

		// then
		Expect(err).NotTo(HaveOccurred())
	})

	It("reports missing credentials instead of a missing ref", func() {
		// given
		dir := filepath.Join(GinkgoT().TempDir(), "clone")

		// when
		err := source.Clone(ctx, sourceURL, "main", dir)

		// then
		Expect(err).To(MatchError(transport.ErrAuthenticationRequired))
		Expect(err).NotTo(MatchError(ContainSubstring("not found")))
		Expect(err).To(MatchError(ContainSubstring("credential helper")))
	})

	It("looks up credentials once for the branch and tag attempts", func() {
		// given
		calls := filepath.Join(scratchDir, "calls")
		useHelper("!f() { echo call >> '" + calls + "'; echo username=me; echo password=secret; }; f")
		dir := filepath.Join(GinkgoT().TempDir(), "clone")

		// when
		err := source.Clone(ctx, sourceURL, "v1.0.0", dir)

		// then
		Expect(err).NotTo(HaveOccurred())
		Expect(os.ReadFile(calls)).To(Equal([]byte("call\n")))
	})

	It("asks the helper for the user named in the URL", func() {
		// given
		useHelper(`!f() { while read l; do [ "$l" = username=me ] && echo password=secret; done; }; f`)
		dir := filepath.Join(GinkgoT().TempDir(), "clone")

		// when
		err := source.Clone(ctx, strings.Replace(sourceURL, "://", "://me@", 1), "", dir)

		// then
		Expect(err).NotTo(HaveOccurred())
	})

	It("never opens a password dialog", func() {
		// given
		marker := filepath.Join(scratchDir, "asked")
		askpass := filepath.Join(scratchDir, "askpass.sh")
		Expect(os.WriteFile(askpass, []byte("#!/bin/sh\ntouch '"+marker+"'\necho secret\n"), 0o755)).To(Succeed())
		GinkgoT().Setenv("GIT_ASKPASS", askpass)
		GinkgoT().Setenv("SSH_ASKPASS", askpass)
		dir := filepath.Join(GinkgoT().TempDir(), "clone")

		// when
		err := source.Clone(ctx, sourceURL, "", dir)

		// then
		Expect(err).To(MatchError(transport.ErrAuthenticationRequired))
		Expect(marker).NotTo(BeAnExistingFile())
	})

	It("reports credentials the server rejects", func() {
		// given
		useHelper("!f() { echo username=me; echo password=wrong; }; f")
		dir := filepath.Join(GinkgoT().TempDir(), "clone")

		// when
		err := source.Clone(ctx, sourceURL, "", dir)

		// then
		Expect(err).To(MatchError(transport.ErrAuthenticationRequired))
		Expect(err).To(MatchError(ContainSubstring("credentials from git's credential helper were rejected")))
	})

	It("refuses user names that would add lines to the credential request", func() {
		// given
		calls := filepath.Join(scratchDir, "calls")
		useHelper("!f() { echo call >> '" + calls + "'; echo username=me; echo password=secret; }; f")
		dir := filepath.Join(GinkgoT().TempDir(), "clone")
		injected := strings.Replace(sourceURL, "://", "://x%0Ahost=example.com@", 1)

		// when
		err := source.Clone(ctx, injected, "", dir)

		// then
		Expect(err).To(MatchError(transport.ErrAuthenticationRequired))
		Expect(calls).NotTo(BeAnExistingFile(), "the credential helper was not asked")
	})
})
